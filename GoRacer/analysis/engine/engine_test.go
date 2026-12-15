package engine

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

func checkSource(t *testing.T, source string, roots ...string) *Report {
	t.Helper()
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "fixture.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := ssautil.BuildPackage(&types.Config{Importer: importer.Default()}, fs, types.NewPackage("fixture", "main"), []*ast.File{f}, ssa.InstantiateGenerics)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) == 0 {
		roots = []string{"main"}
	}
	var entries []*ssa.Function
	for _, name := range roots {
		entries = append(entries, p.Func(name))
	}
	r, err := Analyze(p.Prog, Options{Roots: entries})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func hasKind(r *Report, kind string) bool {
	for _, f := range r.Findings {
		if f.Kind == kind {
			return true
		}
	}
	return false
}
func TestRaceSemantics(t *testing.T) {
	cases := []struct {
		name, source string
		race         bool
	}{
		{"parent-child", `package main;var x int;func main(){go func(){x++}();x++}`, true},
		{"sequential-loop", `package main;var x int;func main(){for i:=0;i<10;i++{x++}}`, false},
		{"sequential-recursion", `package main;var x int;func work(n int){if n>0{work(n-1)};x++};func main(){work(3)}`, false},
		{"initialization-before-spawn", `package main;var x int;func main(){x=1;go func(){println(x)}()}`, false},
		{"single-write-is-not-initialization", `package main;var x int;func main(){go func(){println(x)}();x=1}`, true},
		{"siblings", `package main;var x int;func main(){go func(){x=1}();go func(){x=2}()}`, true},
		{"read-read", `package main;var x int;func main(){go func(){println(x)}();println(x)}`, false},
		{"distinct-objects", `package main;type S struct{x int};func main(){a:=new(S);b:=new(S);go func(){a.x=1}();b.x=1}`, false},
		{"distinct-fields", `package main;type S struct{x,y int};func main(){a:=new(S);go func(){a.x=1}();a.y=1}`, false},
		{"alias-through-argument", `package main;type S struct{x int};func work(a *S){a.x++};func main(){a:=new(S);go work(a);work(a)}`, true},
		{"same-instruction-two-goroutines", `package main;var x int;func work(){x++};func main(){go work();go work()}`, true},
		{"loop-goroutines", `package main;var x int;func main(){for i:=0;i<2;i++{go func(){x++}()}}`, true},
		{"same-goroutine", `package main;var x int;func work(){x++};func main(){work();work()}`, false},
		{"close-signal", `package main;var x int;func main(){c:=make(chan struct{});go func(){x=1;close(c)}();<-c;println(x)}`, false},
		{"send-receive", `package main;var x int;func main(){c:=make(chan int);go func(){x=1;c<-1}();<-c;println(x)}`, false},
		{"buffered-send-receive", `package main;var x int;func main(){c:=make(chan int,1);go func(){x=1;c<-1}();<-c;println(x)}`, false},
		{"unbuffered-reverse", `package main;var x int;func main(){c:=make(chan int);go func(){x=1;<-c}();c<-1;println(x)}`, false},
		{"buffered-no-reverse", `package main;var x int;func main(){c:=make(chan int,1);go func(){x=1;<-c}();c<-1;println(x)}`, true},
		{"conditional-sync", `package main;var x int;var condition bool;func main(){c:=make(chan int,1);go func(){x=1;c<-1}();if condition{<-c};println(x)}`, true},
		{"select-not-mandatory", `package main;var x int;func main(){c:=make(chan int,1);go func(){x=1;c<-1}();select{case <-c:default:};println(x)}`, true},
		{"mutex", `package main;import "sync";var x int;var m sync.Mutex;func main(){go func(){m.Lock();x++;m.Unlock()}();m.Lock();x++;m.Unlock()}`, false},
		{"deferred-unlock", `package main;import "sync";var x int;var m sync.Mutex;func work(){m.Lock();defer m.Unlock();x++};func main(){go work();go work()}`, false},
		{"different-locks", `package main;import "sync";var x int;var m,n sync.Mutex;func main(){go func(){m.Lock();x++;m.Unlock()}();n.Lock();x++;n.Unlock()}`, true},
		{"rwmutex-read-lock-does-not-protect-writes", `package main;import "sync";var x int;var m sync.RWMutex;func work(){m.RLock();x++;m.RUnlock()};func main(){go work();go work()}`, true},
		{"waitgroup", `package main;import "sync";var x int;func main(){var w sync.WaitGroup;w.Add(1);go func(){x=1;w.Done()}();w.Wait();println(x)}`, false},
		{"waitgroup-deferred", `package main;import "sync";var x int;func main(){var w sync.WaitGroup;w.Add(1);go func(){defer w.Done();x=1}();w.Wait();println(x)}`, false},
		{"waitgroup-missing-done", `package main;import "sync";var x int;func main(){var w sync.WaitGroup;w.Add(1);go func(){x=1}();w.Wait();println(x)}`, true},
		{"atomic-atomic", `package main;import "sync/atomic";var x int32;func main(){go func(){atomic.AddInt32(&x,1)}();atomic.LoadInt32(&x)}`, false},
		{"atomic-plain", `package main;import "sync/atomic";var x int32;func main(){go func(){atomic.AddInt32(&x,1)}();println(x)}`, true},
		{"exclusive-branches", `package main;var x int;var b bool;func main(){if b{go func(){x++}()}else{go func(){x++}()}}`, false},
		{"map-access", `package main;func main(){m:=make(map[int]int);go func(){m[0]=1}();println(m[0])}`, true},
		{"generic-function", `package main;func write[T ~int](p *T){*p=1};func main(){p:=new(int);go write(p);println(*p)}`, true},
		{"interface-dispatch", `package main;type I interface{write()};type S struct{x int};func(s *S)write(){s.x=1};func main(){p:=new(S);var i I=p;go i.write();println(p.x)}`, true},
		{"helper-synchronization", `package main;var x int;func wait(c chan int){<-c};func main(){c:=make(chan int);go func(){x=1;c<-1}();wait(c);println(x)}`, false},
		{"ambiguous-channel", `package main;var x int;var b bool;func main(){c:=make(chan int,1);d:=make(chan int,1);chosen:=c;if b{chosen=d};go func(){x=1;chosen<-1}();<-c;println(x)}`, true},
		{"ambiguous-lock", `package main;import "sync";var x int;var b bool;var m,n sync.Mutex;func main(){p:=&m;if b{p=&n};go func(){p.Lock();x++;p.Unlock()}();m.Lock();x++;m.Unlock()}`, true},
		{"conditional-unlock", `package main;import "sync";var x int;var b bool;var m sync.Mutex;func main(){go func(){m.Lock();if b{m.Unlock()};x++}();m.Lock();x++;m.Unlock()}`, true},
		{"trylock-not-assumed", `package main;import "sync";var x int;var m sync.Mutex;func main(){go func(){m.TryLock();x++}();m.Lock();x++;m.Unlock()}`, true},
		{"repeated-allocation-not-runtime-identity", `package main;import "sync";var x int;func work(){m:=new(sync.Mutex);m.Lock();x++;m.Unlock()};func main(){go work();go work()}`, true},
		{"recursive-summary", `package main;var x int;func work(n int){if n>0{go work(n-1)};x++};func main(){work(2)}`, true},
		{"slice-backing", `package main;func main(){s:=make([]int,1);a:=s[:];go func(){a[0]=1}();println(s[0])}`, true},
		{"slice-copy-write", `package main;func main(){s:=make([]int,1);go func(){copy(s,[]int{1})}();println(s[0])}`, true},
		{"channel-of-pointers", `package main;func main(){c:=make(chan *int,1);p:=new(int);c<-p;go func(){q:=<-c;*q=1}();println(*p)}`, true},
		{"goroutine-exit-not-join", `package main;var x int;func main(){go func(){x=1}();println(x)}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := checkSource(t, tc.source)
			if got := hasKind(r, "data-race"); got != tc.race {
				t.Fatalf("race=%v want %v\nfindings=%+v\ndiagnostics=%v", got, tc.race, r.Findings, r.Diagnostics)
			}
		})
	}
}
func TestSpecificAndTesting(t *testing.T) {
	t.Run("send-close", func(t *testing.T) {
		r := checkSource(t, `package main;func main(){c:=make(chan int);go func(){c<-1}();close(c)}`)
		if !hasKind(r, "channel-send-close") {
			t.Fatal(r)
		}
	})
	t.Run("done-before-add", func(t *testing.T) {
		r := checkSource(t, `package main;import "sync";func main(){var w sync.WaitGroup;go func(){w.Done()}();w.Add(1)}`)
		if !hasKind(r, "waitgroup-order") {
			t.Fatal(r)
		}
	})
	t.Run("fatal-child", func(t *testing.T) {
		r := checkSource(t, `package main;import "testing";func TestA(t *testing.T){go func(){t.Fatal("bad")}()}`, "TestA")
		if !hasKind(r, "testing-goroutine") {
			t.Fatal(r)
		}
	})
	t.Run("parallel-tests", func(t *testing.T) {
		r := checkSource(t, `package main;import "testing";var x int;func TestA(t *testing.T){t.Parallel();x++};func TestB(t *testing.T){t.Parallel();x++}`, "TestA", "TestB")
		if !hasKind(r, "data-race") {
			t.Fatal(r)
		}
	})
	t.Run("serial-tests", func(t *testing.T) {
		r := checkSource(t, `package main;import "testing";var x int;func TestA(t *testing.T){x++};func TestB(t *testing.T){x++}`, "TestA", "TestB")
		if hasKind(r, "data-race") {
			t.Fatal(r)
		}
	})
	t.Run("direct-go-fatal", func(t *testing.T) {
		r := checkSource(t, `package main;import "testing";func TestA(t *testing.T){go t.Fatal("bad")}`, "TestA")
		if !hasKind(r, "testing-goroutine") {
			t.Fatal(r)
		}
	})
	t.Run("counter-underflow", func(t *testing.T) {
		r := checkSource(t, `package main;import "sync";func main(){var w sync.WaitGroup;w.Add(1);w.Done();w.Done()}`)
		if !hasKind(r, "waitgroup-counter") {
			t.Fatal(r)
		}
	})
	t.Run("concurrent-waits-are-legal", func(t *testing.T) {
		r := checkSource(t, `package main;import "sync";func main(){var w sync.WaitGroup;w.Add(1);go w.Done();go w.Wait();w.Wait()}`)
		if len(r.Findings) > 0 {
			t.Fatal(r)
		}
	})
}
