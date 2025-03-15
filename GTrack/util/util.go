package util

import (
	"GTrack/GTrack/tools/go/ssa"
)

func IsFuncInVec(fun *ssa.Function, vec []*ssa.Function) bool {
	for _, fn := range vec {
		if fn == fun {
			return true
		}
	}

	return false
}

func VecFnForVecInst(vecInst []ssa.Instruction) []*ssa.Function {
	var result []*ssa.Function

	mapFn := make(map[*ssa.Function]struct{})
	for _, inst := range vecInst {
		mapFn[inst.Parent()] = struct{}{}
	}

	for fn, _ := range mapFn {
		result = append(result, fn)
	}

	return result
}
