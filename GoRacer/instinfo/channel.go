package instinfo

import (
	"GoRacer/GoRacer/tools/go/ssa"
)

// Define Channel
type Channel struct {
	Name     string
	MakeInst *ssa.MakeChan
	Make     *ChMake
	Pkg      string
	Sends    []*ChSend
	Recvs    []*ChRecv
	Closes   []*ChClose
}

func (ch *Channel) AllOps() []ChanOp {
	var result []ChanOp
	result = append(result, ch.Make)
	for _, send := range ch.Sends {
		result = append(result, send)
	}
	for _, recv := range ch.Recvs {
		result = append(result, recv)
	}
	for _, c := range ch.Closes {
		result = append(result, c)
	}
	return result
}

// Define interface ChanOp, and its implementation ChOp, which is inherited by all concrete implementations
type ChanOp interface {
	Prim() *Channel
	Instr() ssa.Instruction
}

type ChOp struct {
	Parent *Channel
	Inst   ssa.Instruction
}

func (op *ChOp) Prim() *Channel {
	return op.Parent
}

func (op *ChOp) Instr() ssa.Instruction {
	return op.Inst
}

// Define operation ChMake, a concrete implementation of ChanOp
type ChMake struct {
	ChOp // inst can only be MakeChan
}

// Define operation ChSend, a concrete implementation of ChanOp
type ChSend struct {
	Name string
	ChOp // this can be *ssa.Send or *ssa.Select
}

// Define operation ChRecv, a concrete implementation of ChanOp
type ChRecv struct {
	Name string
	ChOp // inst can be *ssa.UnOp or *ssa.Select
}

// Define operation ChClose, a concrete implementation of ChanOp
type ChClose struct {
	Name    string
	IsDefer bool
	ChOp    // inst can be *ssa.Call or *ssa.Defer
}
