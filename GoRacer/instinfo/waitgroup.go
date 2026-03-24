package instinfo

import (
	"GoRacer/GoRacer/tools/go/ssa"
)

type WaitGroup struct {
	Name  string
	Adds  []*AddOp
	Dones []*DoneOp
	Waits []*WaitOp
	Pkg   string // Don't use *ssa.Package here! It's not reliable
}

func (w *WaitGroup) AllOps() []WaitGroupOp {
	var vecOp []WaitGroupOp
	for _, add := range w.Adds {
		vecOp = append(vecOp, add)
	}
	for _, done := range w.Dones {
		vecOp = append(vecOp, done)
	}
	for _, wait := range w.Waits {
		vecOp = append(vecOp, wait)
	}
	return vecOp
}

// Define interface WaitGroupOp and its two implementations
//
//	Define WaitGroupOp
type WaitGroupOp interface {
	Instr() ssa.Instruction
	Prim() *WaitGroup
}

// Define AddOp
type AddOp struct {
	Name    string
	Inst    ssa.Instruction
	IsDefer bool

	Parent *WaitGroup
}

func (a *AddOp) Instr() ssa.Instruction {
	return a.Inst
}

func (a *AddOp) Prim() *WaitGroup {
	return a.Parent
}

// Define WaitOp
type WaitOp struct {
	Name    string
	Inst    ssa.Instruction
	IsDefer bool

	Parent *WaitGroup
}

func (w *WaitOp) Instr() ssa.Instruction {
	return w.Inst
}

func (w *WaitOp) Prim() *WaitGroup {
	return w.Parent
}

// Define DoneOp
type DoneOp struct {
	Name    string
	Inst    ssa.Instruction
	IsDefer bool

	Parent *WaitGroup
}

func (d *DoneOp) Instr() ssa.Instruction {
	return d.Inst
}

func (d *DoneOp) Prim() *WaitGroup {
	return d.Parent
}

func IsWaitGroupAdd(inputInst ssa.Instruction) bool {
	var fnCall *ssa.CallCommon

	instCall, ok := inputInst.(*ssa.Call)

	if ok {
		fnCall = instCall.Common()
	}

	instDefer, ok := inputInst.(*ssa.Defer)
	if ok {
		fnCall = instDefer.Common()
	}

	if fnCall != nil {
		callName := GetCallName(fnCall)
		if callName == "(*sync.WaitGroup).Add" {
			return true
		}
	}

	return false
}

func IsWaitGroupDone(inputInst ssa.Instruction) bool {
	var fnCall *ssa.CallCommon

	instCall, ok := inputInst.(*ssa.Call)

	if ok {
		fnCall = instCall.Common()
	}

	instDefer, ok := inputInst.(*ssa.Defer)
	if ok {
		fnCall = instDefer.Common()
	}

	if fnCall != nil {
		callName := GetCallName(fnCall)
		if callName == "(*sync.WaitGroup).Done" {
			return true
		}
	}

	return false
}

func IsWaitGroupWait(inputInst ssa.Instruction) bool {
	//fmt.Println("IsWaitGroupWait-in")
	var fnCall *ssa.CallCommon

	instCall, ok := inputInst.(*ssa.Call)

	if ok {
		fnCall = instCall.Common()
	}

	instDefer, ok := inputInst.(*ssa.Defer)
	if ok {
		fnCall = instDefer.Common()
	}

	if fnCall != nil {
		callName := GetCallName(fnCall)
		if callName == "(*sync.WaitGroup).Wait" {
			//fmt.Println("IsWaitGroupWait-out")
			return true
		}
	}
	//fmt.Println("IsWaitGroupWait-out")
	return false
}
