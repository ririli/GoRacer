package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"GoRacer/GoRacer/analysis/engine"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "GoRacer:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("GoRacer", flag.ContinueOnError)
	flags.SetOutput(errOut)
	dir := flags.String("path", ".", "project directory (module or GOPATH)")
	tests := flags.Bool("tests", true, "include test entry points")
	jsonOutput := flags.Bool("json", false, "write machine-readable report")
	output := flags.String("output", "", "optional report file (default: standard output)")
	timeout := flags.Duration("timeout", 0, "analysis deadline, for example 5m (0 disables)")
	modDir := flags.String("mod-abs-path", "", "compatibility alias for -path")
	pattern := flags.String("mod-module-path", "", "compatibility package pattern")
	flags.Bool("mod", true, "compatibility flag; loading follows the target's Go environment")
	checker := flags.String("checker", "all", "all, or colon-separated race:specific:fatal (legacy race checker names accepted)")
	callgraph := flags.String("call-graph", "vta", "call graph algorithm (vta)")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *callgraph != "vta" {
		return fmt.Errorf("only -call-graph=vta is supported; the pointer backend has been removed")
	}
	allowed := map[string]bool{"all": true, "race": true, "specific": true, "fatal": true, "global": true, "structfield": true, "anonfunc": true}
	checks := map[string]bool{}
	for _, name := range strings.Split(*checker, ":") {
		if !allowed[name] {
			return fmt.Errorf("unknown checker %q", name)
		}
		checks[name] = true
	}
	if *modDir != "" {
		*dir = *modDir
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	patterns := flags.Args()
	if len(patterns) == 0 {
		patterns = []string{"./..."}
		if *pattern != "" && !filepath.IsAbs(*pattern) {
			patterns = []string{*pattern}
		}
	}
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	start := time.Now()
	fmt.Fprintln(errOut, "Loading", abs, strings.Join(patterns, " "))
	loaded, err := packages.Load(&packages.Config{Context: ctx, Dir: abs, Mode: packages.LoadAllSyntax, Tests: *tests}, patterns...)
	if err != nil {
		return err
	}
	var loadErrors []string
	packages.Visit(loaded, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			loadErrors = append(loadErrors, e.Error())
		}
	})
	if len(loadErrors) > 0 {
		return fmt.Errorf("cannot analyze an ill-typed program:\n%s", strings.Join(loadErrors, "\n"))
	}
	if len(loaded) == 0 {
		return fmt.Errorf("no packages matched %v", patterns)
	}
	prog, initial := ssautil.AllPackages(loaded, ssa.InstantiateGenerics)
	prog.Build()
	opaquePackages := map[string]bool{}
	applicationPackages := map[string]bool{}
	packages.Visit(loaded, nil, func(p *packages.Package) {
		if p.Module != nil || within(abs, p.GoFiles) || within(abs, p.CompiledGoFiles) {
			applicationPackages[p.PkgPath] = true
		} else if len(p.GoFiles) > 0 {
			opaquePackages[p.PkgPath] = true
		}
	})
	for path := range applicationPackages {
		delete(opaquePackages, path)
	}
	var roots []*ssa.Function
	seen := map[string]bool{}
	// Prefer test-augmented packages over the duplicate ordinary package.
	for i := len(initial) - 1; i >= 0; i-- {
		p := initial[i]
		if p == nil || strings.HasSuffix(p.Pkg.Path(), ".test") {
			continue
		}
		for _, m := range p.Members {
			f, ok := m.(*ssa.Function)
			if !ok || f.Signature.Recv() != nil {
				continue
			}
			entry := p.Pkg.Name() == "main" && f.Name() == "main"
			if *tests && strings.HasPrefix(f.Name(), "Test") && f.Name() != "TestMain" && f.Signature.Params().Len() == 1 && f.Signature.Params().At(0).Type().String() == "*testing.T" {
				entry = true
			}
			if !entry {
				continue
			}
			key := prog.Fset.Position(f.Pos()).String() + "|" + f.Name()
			if !seen[key] {
				seen[key] = true
				roots = append(roots, f)
			}
		}
	}
	if len(roots) == 0 {
		return fmt.Errorf("no main or TestXxx(*testing.T) entry points; select a main package or enable -tests")
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].String() < roots[j].String() })
	fmt.Fprintf(errOut, "Analyzing %d entry points with VTA and object flow\n", len(roots))
	report, err := engine.Analyze(prog, engine.Options{Context: ctx, Roots: roots, Opaque: func(f *ssa.Function) bool { return opaquePackages[engine.PackagePath(f)] }})
	if err != nil {
		return err
	}
	if !checks["all"] {
		var filtered []engine.Finding
		for _, f := range report.Findings {
			keep := checks["specific"] && !strings.HasPrefix(f.Kind, "testing") && f.Kind != "data-race"
			keep = keep || checks["fatal"] && strings.HasPrefix(f.Kind, "testing")
			keep = keep || f.Kind == "data-race" && (checks["race"] || checks["global"] || checks["structfield"] || checks["anonfunc"])
			if keep {
				filtered = append(filtered, f)
			}
		}
		report.Findings = filtered
	}
	if *output != "" {
		file, err := os.Create(*output)
		if err != nil {
			return err
		}
		defer file.Close()
		out = file
	}
	if *jsonOutput {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return err
		}
	} else {
		for _, f := range report.Findings {
			fmt.Fprintf(out, "[%s] %s <-> %s\n  %s (%s)\n", f.Kind, f.First.String(), f.Second.String(), f.Reason, f.Relation)
		}
		fmt.Fprintf(out, "%d potential issues; %d candidate pairs, %d ordered, %d protected by common locks\n", len(report.Findings), report.Stats.CandidatePairs, report.Stats.OrderedPairs, report.Stats.LockedPairs)
		for _, d := range report.Diagnostics {
			fmt.Fprintln(out, "[incomplete]", d)
		}
	}
	fmt.Fprintf(errOut, "Finished in %s; %d goroutine contexts, %d events\n", time.Since(start).Round(time.Millisecond), report.Stats.Goroutines, report.Stats.Events)
	return nil
}
func within(dir string, files []string) bool {
	for _, f := range files {
		rel, err := filepath.Rel(dir, f)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
