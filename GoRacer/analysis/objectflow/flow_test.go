package objectflow

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

func analyzeSource(t *testing.T, source string) (*ssa.Package, *Result) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "fixture.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := ssautil.BuildPackage(&types.Config{Importer: importer.Default()}, fset, types.NewPackage("fixture", "main"), []*ast.File{f}, ssa.InstantiateGenerics)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Analyze(&Config{Prog: p.Prog}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p, r
}
func values(f *ssa.Function) map[string]ssa.Value {
	out := map[string]ssa.Value{}
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			if c, ok := in.(*ssa.Call); ok {
				if fn := c.Common().StaticCallee(); fn != nil && fn.Name() == "observe" {
					for n, v := range c.Common().Args {
						out[string(rune('a'+n))] = v
					}
				}
			}
		}
	}
	return out
}
func TestObjectPropagation(t *testing.T) {
	p, r := analyzeSource(t, `package main
type S struct { p *int; q *int }
func id[T any](p *T) *T { return p }
func observe(a,b,c,d,e,f *int) {}
func main() { a:=new(int); b:=new(int); s:=&S{p:a,q:b}; m:=map[int]*int{0:s.p}; ch:=make(chan *int,1); ch<-m[0]; f:=func()*int{return id(s.p)}; var v any=f(); observe(a,<-ch,f(),v.(*int),s.q,b) }
`)
	v := values(p.Func("main"))
	for _, k := range []string{"b", "c", "d"} {
		if !r.MayAlias(v["a"], v[k]) {
			t.Errorf("a should alias %s", k)
		}
	}
	if r.MayAlias(v["a"], v["e"]) {
		t.Error("distinct fields/allocations merged")
	}
	if !r.MayAlias(v["e"], v["f"]) {
		t.Error("field load lost")
	}
}
func TestAggregateCopyAndSliceBacking(t *testing.T) {
	p, r := analyzeSource(t, `package main
type S struct { p *int }
func observe(a,b,c,d,e *int) {}
func main(){a:=new(int);s:=S{a};copy:=s;xs:=[]*int{a}; ys:=xs[:]; zs:=append(ys,a); dst:=make([]*int,1);copySlice(dst,zs);observe(a,copy.p,ys[0],zs[0],dst[0])}
func copySlice(a,b []*int){copy(a,b)}
`)
	v := values(p.Func("main"))
	for _, k := range []string{"b", "c", "d", "e"} {
		if !r.MayAlias(v["a"], v[k]) {
			t.Errorf("aggregate/container lost %s", k)
		}
	}
}
func TestRecursiveConstraintsTerminate(t *testing.T) {
	p, r := analyzeSource(t, `package main
type N struct{ next *N }
func link(a,b *N)*N{a.next=b;return b.next}
func observe(a,b *N){}
func main(){a:=new(N);b:=new(N);a.next=b;b.next=a;observe(a,link(a,b))}
`)
	v := values(p.Func("main"))
	if !r.MayAlias(v["a"], v["b"]) {
		t.Fatal("cyclic heap propagation lost")
	}
}
func TestUnknownCallDoesNotMeanDisjoint(t *testing.T) {
	p, r := analyzeSource(t, `package main
func external() *int
func observe(a,b *int){}
func main(){observe(new(int),external())}
`)
	v := values(p.Func("main"))
	if !r.MayAlias(v["a"], v["b"]) || len(r.Diagnostics) == 0 {
		t.Fatal("unknown result treated as empty")
	}
}
func TestPropagationBeyondLegacyDepthLimits(t *testing.T) {
	source := "package main\nfunc observe(a,b *int){}\nfunc main(){a:=new(int);observe(a,f0(a))}\n"
	for n := 0; n < 40; n++ {
		source += fmt.Sprintf("func f%d(p *int)*int{return f%d(p)}\n", n, n+1)
	}
	source += "func f40(p *int)*int{return p}\n"
	p, r := analyzeSource(t, source)
	v := values(p.Func("main"))
	if !r.MayAlias(v["a"], v["b"]) {
		t.Fatal("long call chain lost object flow")
	}
}
func TestMapIterationAndArrayConversion(t *testing.T) {
	p, r := analyzeSource(t, `package main
func observe(a,b,c *int){}
func main(){a:=new(int);m:=map[int]*int{0:a};s:=[]*int{a};arr:=[1]*int(s);for _,v:=range m{observe(a,v,arr[0])}}
`)
	v := values(p.Func("main"))
	for _, k := range []string{"b", "c"} {
		if !r.MayAlias(v["a"], v[k]) {
			t.Errorf("lost %s", k)
		}
	}
}
func TestExternalMutationBecomesUnknown(t *testing.T) {
	p, r := analyzeSource(t, `package main
func external(p **int)
func observe(a,b *int){}
func main(){a:=new(int);b:=new(int);external(&b);observe(a,b)}
`)
	v := values(p.Func("main"))
	if !r.MayAlias(v["a"], v["b"]) || len(r.Diagnostics) == 0 {
		t.Fatal("external write was silently ignored")
	}
}
func TestUnsafePointerCycleHasFiniteUnknown(t *testing.T) {
	p, r := analyzeSource(t, `package main
import "unsafe"
type N struct{p *N};type P unsafe.Pointer
func observe(a,b *N){}
func main(){a:=new(N);b:=a;for i:=0;i<3;i++{b=(*N)(P(unsafe.Pointer(&b.p)))};observe(a,b)}
`)
	v := values(p.Func("main"))
	if !r.MayAlias(v["a"], v["b"]) || len(r.Diagnostics) == 0 {
		t.Fatal("unsafe cast must be unknown")
	}
}
