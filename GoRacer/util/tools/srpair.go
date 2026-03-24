package tools

import "GoRacer/GoRacer/tools/go/ssa"

type empty struct{}
type srPointType int

type SRPoint struct {
	ssaIns ssa.Instruction
	parent *ssa.Function
	//callC     ssa.CallCommon
	kind      []string
	chanelVal []ssa.Value
}

type SRPair struct {
	send *SRPoint
	recv *SRPoint
	reg  map[*ssa.BasicBlock]empty
	fn   *ssa.Function
}

func (srp *SRPair) sPoint() *SRPoint {
	return srp.send
}

func (srp *SRPair) rPoint() *SRPoint {
	return srp.recv
}

func (srp *SRPair) region() map[*ssa.BasicBlock]empty {
	return srp.reg
}
