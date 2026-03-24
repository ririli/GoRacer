package instinfo

import (
	"GoRacer/GoRacer/tools/go/ssa"
	"go/token"
)

func IsDefer(inst ssa.Instruction) bool {
	_, ok := inst.(*ssa.Defer)
	return ok
}

func IsFirstDefer(ii ssa.Instruction) bool {

	if len(ii.Parent().Blocks) == 0 {
		return false
	}

	bb := ii.Parent().Blocks[0]

	if bb != ii.Block() {
		return false
	}

	for _, i := range bb.Instrs {
		if _, ok := i.(*ssa.Defer); ok {
			if i == ii {
				return true
			}
		}
	}

	return false
}

func IsReadInst(targetInst ssa.Instruction) bool {
	if loadInst, ok := targetInst.(*ssa.UnOp); ok {
		// const token.MUL = *
		if loadInst.Op == token.MUL {
			return true
		}
	}
	return false
}
