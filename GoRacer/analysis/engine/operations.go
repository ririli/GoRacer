package engine

import (
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"GoRacer/GoRacer/analysis/objectflow"
	"golang.org/x/tools/go/ssa"
)

func isTest(f *ssa.Function) bool {
	if f == nil || f.Signature.Recv() != nil || !strings.HasPrefix(f.Name(), "Test") || len(f.Params) != 1 {
		return false
	}
	t, ok := f.Params[0].Type().Underlying().(*types.Pointer)
	if !ok {
		return false
	}
	n, ok := t.Elem().(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "testing" && n.Obj().Name() == "T"
}
func receiver(c *ssa.CallCommon) ssa.Value {
	if c.IsInvoke() {
		return c.Value
	}
	if len(c.Args) > 0 {
		return c.Args[0]
	}
	return nil
}
func (a *analysis) locations(v ssa.Value) objectflow.Set {
	s := a.flow.PointsTo(v)
	if len(s) == 0 {
		if c, ok := v.(*ssa.Const); ok && c.IsNil() {
			return s
		}
		if v != nil {
			a.diagnostics["unresolved object: "+v.String()] = true
		}
		return objectflow.Set{{Unknown: true}: {}}
	}
	return s
}
func (a *analysis) classify(e *event) {
	switch i := e.inst.(type) {
	case *ssa.Store:
		e.kind = "access"
		e.value = i.Addr
		e.write = true
	case *ssa.UnOp:
		if i.Op == token.MUL {
			e.kind = "access"
			e.value = i.X
		}
		if i.Op == token.ARROW {
			e.kind = "recv"
			e.value = i.X
		}
	case *ssa.Send:
		e.kind = "send"
		e.value = i.Chan
	case *ssa.MapUpdate:
		e.kind = "access"
		e.value = i.Map
		e.write = true
	case *ssa.Lookup:
		e.kind = "access"
		e.value = i.X
	case *ssa.Range:
		if _, ok := i.X.Type().Underlying().(*types.Map); ok {
			e.kind = "access"
			e.value = i.X
		}
	case *ssa.Convert:
		if _, ok := i.X.Type().Underlying().(*types.Slice); ok {
			copy := *e
			copy.kind = "access"
			copy.value = i.X
			copy.locations = elementLocations(a.locations(i.X))
			a.events = append(a.events, &copy)
		}
	case *ssa.Select:
		// Selected cases are mutually exclusive. They participate in candidate
		// generation but never provide unconditional synchronization edges.
		for _, state := range i.States {
			copy := *e
			copy.conditional = true
			copy.value = state.Chan
			copy.kind = "recv"
			if state.Dir == types.SendOnly {
				copy.kind = "send"
			}
			copy.locations = a.locations(copy.value)
			a.events = append(a.events, &copy)
		}
	case ssa.CallInstruction:
		if _, ok := i.(*ssa.Go); ok && e.f.fn == i.Parent() {
			return
		}
		c := i.Common()
		if b, ok := c.Value.(*ssa.Builtin); ok {
			switch b.Name() {
			case "close":
				e.kind = "close"
				e.value = c.Args[0]
			case "delete", "clear":
				e.kind = "access"
				e.value = c.Args[0]
				e.write = true
			case "len":
				if _, ok := c.Args[0].Type().Underlying().(*types.Map); ok {
					e.kind = "access"
					e.value = c.Args[0]
				}
			case "copy", "append":
				for n, v := range c.Args {
					if _, ok := v.Type().Underlying().(*types.Slice); !ok {
						continue
					}
					copy := *e
					copy.kind = "access"
					copy.value = v
					copy.write = n == 0
					copy.locations = elementLocations(a.locations(v))
					a.events = append(a.events, &copy)
				}
			}
			break
		}
		targets := a.targets(i)
		if len(targets) != 1 {
			return
		}
		fn := targets[0]
		pkg := PackagePath(fn)
		e.value = receiver(c)
		if pkg == "sync" && fn.Signature.Recv() != nil {
			t := fn.Signature.Recv().Type()
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			n, _ := t.(*types.Named)
			name := ""
			if n != nil {
				name = n.Obj().Name()
			}
			if name == "Mutex" || name == "RWMutex" {
				switch fn.Name() {
				case "Lock", "Unlock", "RLock", "RUnlock":
					e.kind = fn.Name()
				case "TryLock", "TryRLock":
					e.kind = "trylock"
				}
			}
			if name == "WaitGroup" {
				switch fn.Name() {
				case "Add", "Done", "Wait":
					e.kind = "wg" + fn.Name()
				}
			}
		}
		if pkg == "sync/atomic" {
			e.kind = "access"
			e.atomic = true
			e.write = !strings.HasPrefix(fn.Name(), "Load")
		}
		if pkg == "testing" {
			switch fn.Name() {
			case "Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow":
				e.kind = "testexit"
			case "Log", "Logf":
				e.kind = "testlog"
			case "Parallel":
				e.kind = "parallel"
			case "Run":
				a.diagnostics["testing.T.Run callback scheduling is not modeled"] = true
			}
		}
		if _, ok := i.(*ssa.Defer); ok && e.kind != "" {
			e.deferred = true
		}
	}
	if e.kind != "" && e.value != nil {
		e.locations = a.locations(e.value)
	}
}
func elementLocations(s objectflow.Set) objectflow.Set {
	out := objectflow.Set{}
	for l := range s {
		if !l.Unknown {
			l.Path += "[*]"
		}
		out[l] = struct{}{}
	}
	return out
}
func integer(v ssa.Value) (int64, bool) {
	c, ok := v.(*ssa.Const)
	if !ok || c.Value == nil {
		return 0, false
	}
	return constant.Int64Val(c.Value)
}
func (a *analysis) unique(l objectflow.Label) bool {
	if l.Unknown || l.Root == nil || strings.Contains(l.Path, "[*]") {
		return false
	}
	if _, ok := l.Root.(*ssa.Global); ok {
		return true
	}
	fn := l.Root.Parent()
	if fn == nil || a.instances[fn] != 1 {
		return false
	}
	for _, f := range a.frames {
		if f.fn == fn {
			for context := f; context != nil; context = context.parent {
				if context.repeated || context.g.repeated {
					return false
				}
			}
			if in, ok := l.Root.(ssa.Instruction); ok && f.blocks[in.Block()] {
				return false
			}
		}
	}
	return true
}
func (a *analysis) sameObject(x, y *event) bool {
	if len(x.locations) != 1 || len(y.locations) != 1 || !x.locations.Known() || !y.locations.Known() {
		return false
	}
	for l := range x.locations {
		_, ok := y.locations[l]
		return ok && a.unique(l)
	}
	return false
}
