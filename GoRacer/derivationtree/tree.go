package derivationtree

import "GoRacer/GoRacer/tools/go/ssa"

type DerivationTree struct {
	Root  *Node
	Nodes map[*Goroutine]*Node
}

// main goroutine created by Go program, it has no specific statement: go func(){...}

func New(root *Goroutine) *DerivationTree {
	t := &DerivationTree{Nodes: make(map[*Goroutine]*Node)}
	t.Root = t.CreatNode(root)
	return t
}

func (t *DerivationTree) CreatNode(gor *Goroutine) *Node {
	n := &Node{Gor: gor, Id: len(t.Nodes)}
	t.Nodes[gor] = n
	return n
}

type Node struct {
	Gor *Goroutine
	Id  int
	In  *Edge
	Out []*Edge
}

type Goroutine struct {
	CreatInst     *ssa.Go
	CreatFunction *ssa.Function
	RunTimeFns    []*ssa.Function
}

type Edge struct {
	Caller *Node
	Site   ssa.CallInstruction
	Callee *Node
}

func AddEdge(caller *Node, site ssa.CallInstruction, callee *Node) {
	e := &Edge{caller, site, callee}
	callee.In = e
	caller.Out = append(caller.Out, e)
}

func IsGoroutineInSlice(targetGoroutine *Goroutine, goroutines []*Goroutine) bool {
	for _, goroutine := range goroutines {
		if goroutine == targetGoroutine {
			return true
		}
	}

	return false
}
