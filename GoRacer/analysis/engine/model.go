// Package engine implements the paper's operation-pair / goroutine-derivation
// method on top of VTA and objectflow. Reports are static candidates, not proofs
// of a feasible racy execution. Unknown behavior is retained in diagnostics.
package engine

import (
	"context"
	"fmt"
	"go/token"
	"go/types"
	"sort"

	"GoRacer/GoRacer/analysis/objectflow"
	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

type Options struct {
	Roots []*ssa.Function
	// Opaque marks external bodies whose effects need summaries. It must agree
	// with the boundary supplied to objectflow.
	Opaque  func(*ssa.Function) bool
	Context context.Context
}
type Finding struct {
	Kind      string         `json:"kind"`
	First     token.Position `json:"first"`
	Second    token.Position `json:"second"`
	Reason    string         `json:"reason"`
	Relation  string         `json:"relation"`
	Uncertain bool           `json:"uncertain"`
}
type Statistics struct{ Functions, Goroutines, Events, CandidatePairs, OrderedPairs, LockedPairs int }
type Report struct {
	Findings    []Finding  `json:"findings"`
	Diagnostics []string   `json:"diagnostics"`
	Stats       Statistics `json:"stats"`
}
type goroutine struct {
	id          int
	parent      *goroutine
	spawn       *event
	root        *ssa.Function
	repeated    bool
	parallel    bool
	entry, exit int
}
type frame struct {
	fn          *ssa.Function
	g           *goroutine
	caller      *event
	parent      *frame
	repeated    bool
	entry, exit int
	events      map[ssa.Instruction]*event
	blocks      map[*ssa.BasicBlock]bool
}
type event struct {
	inst                               ssa.Instruction
	f                                  *frame
	start, end                         int
	registrationStart, registrationEnd int
	kind                               string
	value                              ssa.Value
	locations                          objectflow.Set
	write, atomic                      bool
	conditional, deferred              bool
	repeated                           bool
	locks                              map[objectflow.Label]string
}

func (e *event) in() int {
	if e.deferred {
		return e.registrationStart
	}
	return e.start
}
func (e *event) out() int {
	if e.deferred {
		return e.registrationEnd
	}
	return e.end
}

type graph struct{ edges []map[int]bool }

func (g *graph) node() int { n := len(g.edges); g.edges = append(g.edges, map[int]bool{}); return n }
func (g *graph) add(a, b int) {
	if a != b {
		g.edges[a][b] = true
	}
}
func (g *graph) reaches(a, b int) bool {
	if a == b {
		return true
	}
	seen := map[int]bool{a: true}
	q := []int{a}
	for len(q) > 0 {
		n := q[len(q)-1]
		q = q[:len(q)-1]
		for d := range g.edges[n] {
			if d == b {
				return true
			}
			if !seen[d] {
				seen[d] = true
				q = append(q, d)
			}
		}
	}
	return false
}

type analysis struct {
	prog         *ssa.Program
	options      Options
	flow         *objectflow.Result
	cg           *callgraph.Graph
	hb           graph
	frames       []*frame
	gors         []*goroutine
	events       []*event
	report       Report
	diagnostics  map[string]bool
	instances    map[*ssa.Function]int
	seenFindings map[string]bool
}

func Analyze(prog *ssa.Program, options Options) (*Report, error) {
	if prog == nil || len(options.Roots) == 0 {
		return nil, fmt.Errorf("analysis requires an SSA program and at least one entry point")
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if err := options.Context.Err(); err != nil {
		return nil, err
	}
	fns := ssautil.AllFunctions(prog)
	cg := vta.CallGraph(fns, cha.CallGraph(prog))
	// Only generate heap constraints for reachable bodies. Imported library
	// bodies behind an explicit opaque boundary are never partially analyzed.
	reachableFns := map[*ssa.Function]bool{}
	pendingFns := append([]*ssa.Function(nil), options.Roots...)
	for _, f := range options.Roots {
		if f.Pkg != nil {
			if init := f.Pkg.Func("init"); init != nil {
				pendingFns = append(pendingFns, init)
			}
		}
	}
	for len(pendingFns) > 0 {
		f := pendingFns[len(pendingFns)-1]
		pendingFns = pendingFns[:len(pendingFns)-1]
		if reachableFns[f] {
			continue
		}
		reachableFns[f] = true
		if options.Opaque != nil && options.Opaque(f) {
			continue
		}
		if n := cg.Nodes[f]; n != nil {
			for _, e := range n.Out {
				pendingFns = append(pendingFns, e.Callee.Func)
			}
		}
	}
	seeds := map[ssa.Value]objectflow.Label{}
	for _, f := range options.Roots {
		for _, p := range f.Params {
			seeds[p] = objectflow.Label{Root: p, Unknown: !isTest(f)}
		}
	}
	flow, err := objectflow.Analyze(&objectflow.Config{Prog: prog, Graph: cg, Functions: reachableFns, Opaque: options.Opaque, Seeds: seeds, Context: options.Context}, nil)
	if err != nil {
		return nil, err
	}
	a := &analysis{prog: prog, options: options, flow: flow, cg: cg, diagnostics: map[string]bool{}, instances: map[*ssa.Function]int{}, seenFindings: map[string]bool{}}
	a.report.Findings = []Finding{}
	a.report.Diagnostics = []string{}
	for _, d := range flow.Diagnostics {
		a.diagnostics[d] = true
	}
	roots := append([]*ssa.Function(nil), options.Roots...)
	sort.Slice(roots, func(i, j int) bool { return roots[i].String() < roots[j].String() })
	for _, root := range roots {
		g := a.newGoroutine(nil, nil, root, false)
		// Package initialization executes before its entry. Initialization is
		// ordinary analyzed code, not a blanket "single write is safe" exception.
		before := g.entry
		if root.Pkg != nil && root.Name() != "init" {
			if init := root.Pkg.Func("init"); init != nil {
				f := a.expand(init, g, nil, nil, false, map[*ssa.Function]*frame{})
				if f != nil {
					a.hb.add(before, f.entry)
					before = f.exit
				}
			}
		}
		f := a.expand(root, g, nil, nil, false, map[*ssa.Function]*frame{})
		if f != nil {
			a.hb.add(before, f.entry)
			a.hb.add(f.exit, g.exit)
		}
	}
	if err := options.Context.Err(); err != nil {
		return nil, err
	}
	for _, f := range a.frames {
		a.instances[f.fn]++
	}
	for _, e := range a.events {
		for f := e.f; f != nil; f = f.parent {
			e.repeated = e.repeated || f.repeated
		}
		e.repeated = e.repeated || e.f.g.repeated
	}
	// Instruction repetition in one goroutine is sequential. Only repeated
	// spawn contexts denote multiple concurrent goroutine instances.
	for _, g := range a.gors {
		if g.parent != nil {
			g.repeated = g.repeated || g.parent.repeated || g.spawn.repeated
		}
	}
	for _, e := range a.events {
		e.repeated = e.repeated || e.f.g.repeated
	}
	a.markParallelTests()
	a.computeLocks()
	a.synchronization()
	if err := a.checkPairs(); err != nil {
		return nil, err
	}
	a.testingAPIs()
	for d := range a.diagnostics {
		a.report.Diagnostics = append(a.report.Diagnostics, d)
	}
	sort.Strings(a.report.Diagnostics)
	sort.Slice(a.report.Findings, func(i, j int) bool {
		x, y := a.report.Findings[i], a.report.Findings[j]
		if x.First.String() != y.First.String() {
			return x.First.String() < y.First.String()
		}
		if x.Second.String() != y.Second.String() {
			return x.Second.String() < y.Second.String()
		}
		return x.Kind < y.Kind
	})
	a.report.Stats.Functions = len(a.frames)
	a.report.Stats.Goroutines = len(a.gors)
	a.report.Stats.Events = len(a.events)
	return &a.report, nil
}

// PackagePath also handles SSA wrappers without a Pkg field.
func PackagePath(f *ssa.Function) string {
	if f == nil {
		return ""
	}
	if f.Pkg != nil {
		return f.Pkg.Pkg.Path()
	}
	if obj := f.Object(); obj != nil && obj.Pkg() != nil {
		return obj.Pkg().Path()
	}
	if f.Parent() != nil {
		return PackagePath(f.Parent())
	}
	if r := f.Signature.Recv(); r != nil {
		t := r.Type()
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil {
			return n.Obj().Pkg().Path()
		}
	}
	return ""
}
func (a *analysis) newGoroutine(parent *goroutine, spawn *event, root *ssa.Function, repeated bool) *goroutine {
	g := &goroutine{id: len(a.gors), parent: parent, spawn: spawn, root: root, repeated: repeated, entry: a.hb.node(), exit: a.hb.node()}
	a.gors = append(a.gors, g)
	return g
}
func (a *analysis) opaque(f *ssa.Function) bool {
	return f == nil || len(f.Blocks) == 0 || (a.options.Opaque != nil && a.options.Opaque(f))
}
func (a *analysis) targets(i ssa.CallInstruction) []*ssa.Function {
	m := map[*ssa.Function]bool{}
	if f := i.Common().StaticCallee(); f != nil {
		m[f] = true
	}
	if n := a.cg.Nodes[i.Parent()]; n != nil {
		for _, e := range n.Out {
			if e.Site == i {
				m[e.Callee.Func] = true
			}
		}
	}
	out := make([]*ssa.Function, 0, len(m))
	for f := range m {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}
func cyclic(b *ssa.BasicBlock) bool {
	seen := map[*ssa.BasicBlock]bool{}
	q := append([]*ssa.BasicBlock{}, b.Succs...)
	for len(q) > 0 {
		n := q[len(q)-1]
		q = q[:len(q)-1]
		if n == b {
			return true
		}
		if !seen[n] {
			seen[n] = true
			q = append(q, n.Succs...)
		}
	}
	return false
}
func (a *analysis) expand(fn *ssa.Function, g *goroutine, parent *frame, caller *event, repeated bool, stack map[*ssa.Function]*frame) *frame {
	if a.options.Context.Err() != nil || a.opaque(fn) {
		return nil
	}
	if old := stack[fn]; old != nil {
		// Recursive execution is summarized at the existing frame. No arbitrary
		// recursion bound, and no same-instance/HB proof through this summary.
		for f := parent; f != nil; f = f.parent {
			f.repeated = true
			if f == old {
				break
			}
		}
		if old.g != g {
			g.repeated = true
			old.g.repeated = true
		}
		a.diagnostics["recursive execution summarized: "+fn.String()] = true
		return nil
	}
	f := &frame{fn: fn, g: g, parent: parent, caller: caller, repeated: repeated, entry: a.hb.node(), exit: a.hb.node(), events: map[ssa.Instruction]*event{}, blocks: map[*ssa.BasicBlock]bool{}}
	a.frames = append(a.frames, f)
	stack[fn] = f
	defer delete(stack, fn)
	for _, b := range fn.Blocks {
		f.blocks[b] = cyclic(b)
		for _, in := range b.Instrs {
			e := &event{inst: in, f: f, start: a.hb.node(), end: a.hb.node(), repeated: repeated || f.blocks[b], locks: map[objectflow.Label]string{}}
			f.events[in] = e
			a.events = append(a.events, e)
			a.hb.add(e.start, e.end)
			a.classify(e)
			if e.deferred {
				e.registrationStart = a.hb.node()
				e.registrationEnd = a.hb.node()
				a.hb.add(e.registrationStart, e.registrationEnd)
			}
		}
	}
	for _, b := range fn.Blocks {
		if len(b.Instrs) == 0 {
			continue
		}
		first := f.events[b.Instrs[0]]
		if b.Index == 0 {
			a.hb.add(f.entry, first.in())
		} else if d := b.Idom(); d != nil && len(d.Instrs) > 0 {
			a.hb.add(f.events[d.Instrs[len(d.Instrs)-1]].out(), first.in())
		}
		for n, in := range b.Instrs {
			e := f.events[in]
			if n > 0 {
				a.hb.add(f.events[b.Instrs[n-1]].out(), e.in())
			}
			ci, ok := in.(ssa.CallInstruction)
			if !ok || e.kind != "" {
				continue
			}
			if _, ok := ci.Common().Value.(*ssa.Builtin); ok {
				continue
			}
			targets := a.targets(ci)
			for _, target := range targets {
				if _, ok := in.(*ssa.Go); ok {
					child := a.newGoroutine(g, e, target, e.repeated || g.repeated)
					a.hb.add(e.start, child.entry)
					cf := a.expand(target, child, f, e, child.repeated, stack)
					if cf != nil {
						a.hb.add(child.entry, cf.entry)
						a.hb.add(cf.exit, child.exit)
					} else if a.opaque(target) {
						a.externalGo(ci, target, child, f, e)
					}
				} else if _, ok := in.(*ssa.Defer); ok {
					a.diagnostics["deferred user call has conservative ordering: "+target.String()] = true
					a.expand(target, g, f, e, true, stack)
				} else {
					cf := a.expand(target, g, f, e, e.repeated, stack)
					if cf != nil {
						a.hb.add(e.start, cf.entry)
						if len(targets) == 1 {
							a.hb.add(cf.exit, e.end)
						}
					}
				}
			}
		}
	}
	// Only operations dominating every normal return can establish order into
	// the caller. Branch-specific synchronization must not become unconditional.
	var returns []*ssa.BasicBlock
	reachable := map[*ssa.BasicBlock]bool{}
	pending := []*ssa.BasicBlock{fn.Blocks[0]}
	for len(pending) > 0 {
		b := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if !reachable[b] {
			reachable[b] = true
			pending = append(pending, b.Succs...)
		}
	}
	for _, b := range fn.Blocks {
		if reachable[b] && len(b.Instrs) > 0 {
			if _, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
				returns = append(returns, b)
			}
		}
	}
	for _, b := range fn.Blocks {
		all := len(returns) > 0
		for _, r := range returns {
			all = all && b.Dominates(r)
		}
		if all && len(b.Instrs) > 0 {
			a.hb.add(f.events[b.Instrs[len(b.Instrs)-1]].out(), f.exit)
		}
	}
	// Deferred synchronization executes on normal return, in LIFO order. Only
	// unconditional, non-loop defers are eligible for ordering proofs.
	for _, e := range f.events {
		if !e.deferred {
			continue
		}
		all := len(returns) > 0 && !e.repeated
		for _, r := range returns {
			all = all && e.inst.Block().Dominates(r)
		}
		e.conditional = !all
		if all {
			for _, b := range fn.Blocks {
				dominates := true
				for _, r := range returns {
					dominates = dominates && b.Dominates(r)
				}
				if dominates && len(b.Instrs) > 0 {
					a.hb.add(f.events[b.Instrs[len(b.Instrs)-1]].out(), e.start)
				}
			}
			a.hb.add(e.end, f.exit)
		}
	}
	for _, early := range f.events {
		if !early.deferred || early.conditional {
			continue
		}
		for _, late := range f.events {
			if late == early || !late.deferred || late.conditional {
				continue
			}
			if instructionReaches(early.inst, late.inst) && !instructionReaches(late.inst, early.inst) {
				a.hb.add(late.end, early.start)
			}
		}
	}
	return f
}
func (a *analysis) externalGo(ci ssa.CallInstruction, target *ssa.Function, g *goroutine, parent *frame, spawn *event) {
	f := &frame{fn: target, g: g, parent: parent, caller: spawn, entry: g.entry, exit: g.exit, repeated: g.repeated, events: map[ssa.Instruction]*event{}, blocks: map[*ssa.BasicBlock]bool{}}
	e := &event{inst: ci, f: f, start: a.hb.node(), end: a.hb.node(), repeated: g.repeated, locks: map[objectflow.Label]string{}}
	a.classify(e)
	f.events[ci] = e
	a.frames = append(a.frames, f)
	a.events = append(a.events, e)
	a.hb.add(g.entry, e.start)
	a.hb.add(e.start, e.end)
	a.hb.add(e.end, g.exit)
	if e.kind == "" {
		a.diagnostics["goroutine body is opaque: "+target.String()] = true
	}
}
