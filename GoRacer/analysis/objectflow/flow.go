// Package objectflow implements a field-sensitive, inclusion-based object-flow
// analysis over SSA. Constraints are solved to a fixed point, without a depth
// cutoff. Allocation sites summarize dynamic objects, NOT runtime identities.
package objectflow

import (
	"context"
	"fmt"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// Label denotes a storage location within a static allocation site. Path uses
// .fN for fields and [*] for index-insensitive array/slice elements.
type Label struct {
	Root    ssa.Value
	Path    string
	Unknown bool
}

func (l Label) Value() ssa.Value { return l.Root }
func (l Label) String() string {
	if l.Unknown {
		return "unknown"
	}
	if l.Root == nil {
		return l.Path
	}
	return l.Root.String() + l.Path
}
func Overlap(a, b Label) bool {
	if a.Unknown || b.Unknown {
		return true
	}
	if a.Root != b.Root {
		return false
	}
	return a.Path == b.Path || strings.HasPrefix(a.Path, b.Path+".") || strings.HasPrefix(b.Path, a.Path+".") || strings.HasPrefix(a.Path, b.Path+"[") || strings.HasPrefix(b.Path, a.Path+"[")
}

type Set map[Label]struct{}

func (s Set) Labels() []*Label {
	out := make([]*Label, 0, len(s))
	for l := range s {
		l := l
		out = append(out, &l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}
func (s Set) MayAlias(t Set) bool {
	for a := range s {
		for b := range t {
			if Overlap(a, b) {
				return true
			}
		}
	}
	return false
}
func (s Set) Known() bool {
	if len(s) == 0 {
		return false
	}
	for l := range s {
		if l.Unknown {
			return false
		}
	}
	return true
}

type Pointer struct{ set Set }

func (p Pointer) PointsTo() Set { return p.set }

type Result struct {
	Queries     map[ssa.Value]Pointer
	CallGraph   *callgraph.Graph
	Diagnostics []string
	engine      *solver
}

func (r *Result) PointsTo(v ssa.Value) Set {
	if r == nil || v == nil {
		return nil
	}
	return r.engine.nodes[r.engine.value(v, "")].pts
}
func (r *Result) MayAlias(a, b ssa.Value) bool { return r.PointsTo(a).MayAlias(r.PointsTo(b)) }

// Config retains the small query interface used by the legacy checkers. The
// new pipeline supplies one immutable VTA graph and reuses one Result.
type Config struct {
	Prog                       *ssa.Program
	Graph                      *callgraph.Graph
	Functions                  map[*ssa.Function]bool
	Queries                    map[ssa.Value]struct{}
	Opaque                     func(*ssa.Function) bool
	Seeds                      map[ssa.Value]Label
	Context                    context.Context
	OLDMains                   []*ssa.Package
	Reflection, BuildCallGraph bool
	IndirectQueries            map[ssa.Value]struct{}
	Log                        interface{}
}
type node struct {
	pts     Set
	edges   map[int]bool
	watches []func(Label)
	queued  bool
}
type valueKey struct {
	v    ssa.Value
	path string
}
type solver struct {
	nodes       []node
	values      map[valueKey]int
	memory      map[Label]int
	queue       []int
	diagnostics map[string]bool
	cfg         *Config
	result      *Result
}

func Analyze(cfg *Config, _ interface{}) (*Result, error) {
	if cfg == nil || cfg.Prog == nil {
		return nil, fmt.Errorf("objectflow: missing SSA program")
	}
	if cfg.Context == nil {
		cfg.Context = context.Background()
	}
	if err := cfg.Context.Err(); err != nil {
		return nil, err
	}
	fns := cfg.Functions
	if fns == nil {
		fns = ssautil.AllFunctions(cfg.Prog)
	}
	cg := cfg.Graph
	if cg == nil {
		cg = vta.CallGraph(fns, cha.CallGraph(cfg.Prog))
	}
	s := &solver{values: map[valueKey]int{}, memory: map[Label]int{}, diagnostics: map[string]bool{}, cfg: cfg}
	r := &Result{Queries: map[ssa.Value]Pointer{}, CallGraph: cg, engine: s}
	s.result = r
	for v, l := range cfg.Seeds {
		s.seed(s.value(v, ""), l)
	}
	for _, p := range cfg.Prog.AllPackages() {
		for _, m := range p.Members {
			if g, ok := m.(*ssa.Global); ok {
				s.seed(s.value(g, ""), Label{Root: g})
			}
		}
	}
	for f := range fns {
		if err := cfg.Context.Err(); err != nil {
			return nil, err
		}
		if cfg.Opaque != nil && cfg.Opaque(f) {
			continue
		}
		for _, b := range f.Blocks {
			for _, i := range b.Instrs {
				s.instruction(i)
			}
		}
	}
	for len(s.queue) > 0 {
		if err := cfg.Context.Err(); err != nil {
			return nil, err
		}
		id := s.queue[0]
		s.queue = s.queue[1:]
		s.nodes[id].queued = false
		// Snapshot facts because callbacks may create nodes and constraints.
		facts := make([]Label, 0, len(s.nodes[id].pts))
		for l := range s.nodes[id].pts {
			facts = append(facts, l)
		}
		edges := make([]int, 0, len(s.nodes[id].edges))
		for d := range s.nodes[id].edges {
			edges = append(edges, d)
		}
		watches := append([]func(Label){}, s.nodes[id].watches...)
		for _, l := range facts {
			for _, d := range edges {
				s.seed(d, l)
			}
			for _, w := range watches {
				w(l)
			}
		}
	}
	for k, n := range s.values {
		if k.path == "" {
			r.Queries[k.v] = Pointer{s.nodes[n].pts}
		}
	}
	for d := range s.diagnostics {
		r.Diagnostics = append(r.Diagnostics, d)
	}
	sort.Strings(r.Diagnostics)
	return r, nil
}
func (s *solver) newNode() int {
	id := len(s.nodes)
	s.nodes = append(s.nodes, node{pts: Set{}, edges: map[int]bool{}})
	return id
}
func (s *solver) value(v ssa.Value, p string) int {
	k := valueKey{v, p}
	if n, ok := s.values[k]; ok {
		return n
	}
	n := s.newNode()
	s.values[k] = n
	if f, ok := v.(*ssa.Function); ok && p == "" {
		s.seed(n, Label{Root: f})
	}
	return n
}
func (s *solver) mem(l Label) int {
	if n, ok := s.memory[l]; ok {
		return n
	}
	n := s.newNode()
	s.memory[l] = n
	if l.Unknown {
		s.seed(n, l)
	}
	return n
}
func (s *solver) seed(n int, l Label) {
	if _, ok := s.nodes[n].pts[l]; ok {
		return
	}
	s.nodes[n].pts[l] = struct{}{}
	s.enqueue(n)
}
func (s *solver) enqueue(n int) {
	if !s.nodes[n].queued {
		s.nodes[n].queued = true
		s.queue = append(s.queue, n)
	}
}
func (s *solver) edge(a, b int) {
	if a == b || s.nodes[a].edges[b] {
		return
	}
	s.nodes[a].edges[b] = true
	for l := range s.nodes[a].pts {
		s.seed(b, l)
	}
}
func (s *solver) watch(n int, w func(Label)) {
	seen := map[Label]bool{}
	s.nodes[n].watches = append(s.nodes[n].watches, func(l Label) {
		if !seen[l] {
			seen[l] = true
			w(l)
		}
	})
	s.enqueue(n)
}
func child(l Label, p string) Label {
	if !l.Unknown {
		l.Path += p
	}
	return l
}

// slots flattens by-value aggregates. Pointer fields are leaves, so recursive
// Go types do not produce infinitely long field paths.
func slots(t types.Type, p string, visit func(string)) {
	if t == nil {
		return
	}
	switch t := t.Underlying().(type) {
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			slots(t.Field(i).Type(), p+".f"+strconv.Itoa(i), visit)
		}
	case *types.Array:
		slots(t.Elem(), p+"[*]", visit)
	case *types.Tuple:
		for i := 0; i < t.Len(); i++ {
			slots(t.At(i).Type(), p+".t"+strconv.Itoa(i), visit)
		}
	default:
		visit(p)
	}
}
func (s *solver) copy(dst ssa.Value, dp string, src ssa.Value, sp string, t types.Type) {
	if dst == nil || src == nil {
		return
	}
	slots(t, "", func(p string) { s.edge(s.value(src, sp+p), s.value(dst, dp+p)) })
}
func (s *solver) load(dst ssa.Value, dp string, ptr ssa.Value, path string, t types.Type) {
	slots(t, "", func(p string) {
		d := s.value(dst, dp+p)
		s.watch(s.value(ptr, ""), func(l Label) { s.edge(s.mem(child(l, path+p)), d) })
	})
}
func (s *solver) store(ptr ssa.Value, path string, src ssa.Value, t types.Type) {
	slots(t, "", func(p string) {
		v := s.value(src, p)
		s.watch(s.value(ptr, ""), func(l Label) { s.edge(v, s.mem(child(l, path+p))) })
	})
}
func (s *solver) address(dst, src ssa.Value, path string) {
	d := s.value(dst, "")
	s.watch(s.value(src, ""), func(l Label) { s.seed(d, child(l, path)) })
}
func (s *solver) unknown(v ssa.Value, reason string) {
	s.diagnostics[reason] = true
	if v != nil {
		slots(v.Type(), "", func(p string) { s.seed(s.value(v, p), Label{Unknown: true}) })
	}
}
func (s *solver) instruction(inst ssa.Instruction) {
	switch i := inst.(type) {
	case *ssa.Alloc:
		s.seed(s.value(i, ""), Label{Root: i})
	case *ssa.MakeChan:
		s.seed(s.value(i, ""), Label{Root: i})
	case *ssa.MakeMap:
		s.seed(s.value(i, ""), Label{Root: i})
	case *ssa.MakeSlice:
		s.seed(s.value(i, ""), Label{Root: i})
	case *ssa.Phi:
		for _, e := range i.Edges {
			s.copy(i, "", e, "", i.Type())
		}
	case *ssa.FieldAddr:
		s.address(i, i.X, ".f"+strconv.Itoa(i.Field))
	case *ssa.IndexAddr:
		s.address(i, i.X, "[*]")
	case *ssa.Field:
		s.copy(i, "", i.X, ".f"+strconv.Itoa(i.Field), i.Type())
	case *ssa.Index:
		s.copy(i, "", i.X, "[*]", i.Type())
	case *ssa.Slice:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.SliceToArrayPointer:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.ChangeType:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.ChangeInterface:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.Convert:
		if types.Identical(i.Type().Underlying(), types.Typ[types.UnsafePointer]) || types.Identical(i.X.Type().Underlying(), types.Typ[types.UnsafePointer]) {
			s.unknown(i, "unsafe.Pointer conversion")
			break
		}
		s.copy(i, "", i.X, "", i.Type())
		if array, ok := i.Type().Underlying().(*types.Array); ok {
			if _, slice := i.X.Type().Underlying().(*types.Slice); slice {
				s.load(i, "[*]", i.X, "[*]", array.Elem())
			}
		}
		if _, ok := i.Type().Underlying().(*types.Slice); ok {
			s.seed(s.value(i, ""), Label{Root: i})
		}
	case *ssa.MultiConvert:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.MakeInterface:
		// Interface boxes preserve dynamic type and by-value aggregate fields.
		s.seed(s.value(i, ""), Label{Root: i})
		s.store(i, "$box", i.X, i.X.Type())
	case *ssa.TypeAssert:
		p := ""
		if i.CommaOk {
			p = ".t0"
		}
		s.unbox(i, p, i.X, i.AssertedType)
	case *ssa.Extract:
		s.copy(i, "", i.Tuple, ".t"+strconv.Itoa(i.Index), i.Type())
	case *ssa.Store:
		s.store(i.Addr, "", i.Val, i.Val.Type())
	case *ssa.UnOp:
		p := ""
		t := i.Type()
		if i.CommaOk {
			p = ".t0"
			t = t.(*types.Tuple).At(0).Type()
		}
		if i.Op == token.MUL {
			s.load(i, p, i.X, "", t)
		}
		if i.Op == token.ARROW {
			s.load(i, p, i.X, "$message", t)
		}
	case *ssa.Send:
		s.store(i.Chan, "$message", i.X, i.X.Type())
	case *ssa.Select:
		r := 0
		for _, state := range i.States {
			if state.Dir == types.SendOnly {
				s.store(state.Chan, "$message", state.Send, state.Send.Type())
			} else {
				t := state.Chan.Type().Underlying().(*types.Chan).Elem()
				s.load(i, ".t"+strconv.Itoa(2+r), state.Chan, "$message", t)
				r++
			}
		}
	case *ssa.MapUpdate:
		s.store(i.Map, "$key", i.Key, i.Key.Type())
		s.store(i.Map, "$value", i.Value, i.Value.Type())
	case *ssa.Lookup:
		p := ""
		t := i.Type()
		if i.CommaOk {
			p = ".t0"
			t = t.(*types.Tuple).At(0).Type()
		}
		s.load(i, p, i.X, "$value", t)
	case *ssa.Range:
		s.copy(i, "", i.X, "", i.Type())
	case *ssa.Next:
		if !i.IsString {
			t := i.Type().(*types.Tuple)
			s.load(i, ".t1", i.Iter, "$key", t.At(1).Type())
			s.load(i, ".t2", i.Iter, "$value", t.At(2).Type())
		}
	case *ssa.MakeClosure:
		s.seed(s.value(i, ""), Label{Root: i})
		fn := i.Fn.(*ssa.Function)
		for n, b := range i.Bindings {
			s.copy(fn.FreeVars[n], "", b, "", b.Type())
		}
	case ssa.CallInstruction:
		s.call(i)
	}
}
func (s *solver) unbox(dst ssa.Value, dp string, src ssa.Value, t types.Type) {
	s.watch(s.value(src, ""), func(l Label) {
		if l.Unknown {
			slots(t, "", func(p string) { s.seed(s.value(dst, dp+p), l) })
			return
		}
		box, ok := l.Root.(*ssa.MakeInterface)
		if !ok {
			return
		}
		if _, ok := t.Underlying().(*types.Interface); ok {
			if types.AssignableTo(box.X.Type(), t) {
				s.seed(s.value(dst, dp), l)
			}
			return
		}
		if !types.Identical(box.X.Type(), t) {
			return
		}
		slots(t, "", func(p string) { s.edge(s.mem(child(l, "$box"+p)), s.value(dst, dp+p)) })
	})
}
func (s *solver) call(i ssa.CallInstruction) {
	c := i.Common()
	if b, ok := c.Value.(*ssa.Builtin); ok {
		s.builtin(i, b.Name())
		return
	}
	targets := map[*ssa.Function]bool{}
	if f := c.StaticCallee(); f != nil {
		targets[f] = true
	}
	if n := s.result.CallGraph.Nodes[i.Parent()]; n != nil {
		for _, e := range n.Out {
			if e.Site == i {
				targets[e.Callee.Func] = true
			}
		}
	}
	if len(targets) == 0 {
		s.unknown(callValue(i), "unresolved call: "+c.String())
		s.havoc(c.Args)
		return
	}
	for f := range targets {
		if len(f.Blocks) == 0 || (s.cfg.Opaque != nil && s.cfg.Opaque(f)) {
			if !s.summary(i, f) {
				s.unknown(callValue(i), "opaque call: "+f.String())
				s.havoc(c.Args)
			}
			continue
		}
		offset := 0
		if c.IsInvoke() && len(f.Params) > 0 {
			s.unbox(f.Params[0], "", c.Value, f.Params[0].Type())
			offset = 1
		}
		for n, a := range c.Args {
			if n+offset < len(f.Params) {
				s.copy(f.Params[n+offset], "", a, "", a.Type())
			}
		}
		if i.Value() == nil {
			continue
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if ret, ok := in.(*ssa.Return); ok {
					for n, v := range ret.Results {
						p := ""
						if f.Signature.Results().Len() > 1 {
							p = ".t" + strconv.Itoa(n)
						}
						s.copy(i.Value(), p, v, "", v.Type())
					}
				}
			}
		}
	}
}
func (s *solver) havoc(args []ssa.Value) {
	// Model writes through escaped references. Unknown pointees propagate through
	// subsequent loads; diagnostics also prevent claiming whole-program safety.
	for _, a := range args {
		if t, ok := a.Type().Underlying().(*types.Pointer); ok {
			slots(t.Elem(), "", func(p string) {
				s.watch(s.value(a, ""), func(l Label) { s.seed(s.mem(child(l, p)), Label{Unknown: true}) })
			})
		}
	}
}
func (s *solver) summary(i ssa.CallInstruction, f *ssa.Function) bool {
	p := ""
	if f.Pkg != nil {
		p = f.Pkg.Pkg.Path()
	}
	// Synchronization effects are modeled by the event analysis, not heap internals.
	if p == "sync" && f.Signature.Recv() != nil {
		switch f.Name() {
		case "Lock", "Unlock", "RLock", "RUnlock", "TryLock", "TryRLock", "Add", "Done", "Wait":
			return true
		}
	}
	if p == "testing" {
		switch f.Name() {
		case "Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow", "Log", "Logf", "Parallel":
			return true
		}
	}
	if p == "sync/atomic" {
		args := i.Common().Args
		if len(args) == 0 {
			return false
		}
		path := ""
		if f.Signature.Recv() != nil {
			path = "$atomic"
		}
		switch {
		case strings.HasPrefix(f.Name(), "Load"):
			if v := callValue(i); v != nil {
				s.load(v, "", args[0], path, v.Type())
			}
		case strings.HasPrefix(f.Name(), "Store"):
			if len(args) > 1 {
				s.store(args[0], path, args[1], args[1].Type())
			}
		case strings.HasPrefix(f.Name(), "Swap"):
			if v := callValue(i); v != nil {
				s.load(v, "", args[0], path, v.Type())
			}
			if len(args) > 1 {
				s.store(args[0], path, args[1], args[1].Type())
			}
		case strings.HasPrefix(f.Name(), "CompareAndSwap"):
			if len(args) > 2 {
				s.store(args[0], path, args[2], args[2].Type())
			}
		case strings.HasPrefix(f.Name(), "Add"):
		default:
			return false
		}
		return true
	}
	return false
}
func (s *solver) builtin(i ssa.CallInstruction, name string) {
	a := i.Common().Args
	v := callValue(i)
	switch name {
	case "append":
		if len(a) < 2 {
			return
		}
		s.copy(v, "", a[0], "", v.Type())
		s.seed(s.value(v, ""), Label{Root: v})
		t := v.Type().Underlying().(*types.Slice).Elem()
		// append may reuse or allocate backing storage; copy both old and new elements.
		for _, src := range a[:2] {
			slots(t, "", func(p string) {
				s.watch(s.value(src, ""), func(l Label) {
					from := s.mem(child(l, "[*]"+p))
					s.watch(s.value(v, ""), func(d Label) { s.edge(from, s.mem(child(d, "[*]"+p))) })
				})
			})
		}
	case "copy":
		if len(a) != 2 {
			return
		}
		t, ok := a[0].Type().Underlying().(*types.Slice)
		if !ok {
			return
		}
		slots(t.Elem(), "", func(p string) {
			s.watch(s.value(a[1], ""), func(l Label) {
				from := s.mem(child(l, "[*]"+p))
				s.watch(s.value(a[0], ""), func(d Label) { s.edge(from, s.mem(child(d, "[*]"+p))) })
			})
		})
	case "recover":
		s.unknown(v, "panic/recover value flow is not modeled")
	case "len", "cap", "close", "delete", "clear", "print", "println", "panic", "min", "max", "complex", "real", "imag":
	default:
		s.unknown(v, "unsupported builtin: "+name)
	}
}
func callValue(i ssa.CallInstruction) ssa.Value {
	if v := i.Value(); v != nil {
		return v
	}
	return nil
}
