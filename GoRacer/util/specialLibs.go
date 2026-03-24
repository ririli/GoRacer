package util

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/ssa"
	"github.com/system-pclub/GCatch/GCatch/util"
	"strings"
)

func IsInstCallFatal(inst ssa.Instruction) bool {
	list_fatal := [6]string{"Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow"}

	call, ok := inst.(ssa.CallInstruction)
	if ok && !call.Common().IsInvoke() {
		callee, ok := call.Common().Value.(*ssa.Function)
		if ok {
			if callee.Pkg != nil && callee.Pkg.Pkg != nil {
				if callee.Pkg.Pkg.Name() == "testing" {
					name := callee.Name()
					for _, fatal := range list_fatal {
						if fatal == name {
							return true
						}
					}
				}
			}
		}
	}

	return false
}

func IsAtomicInst(targetInst ssa.Instruction) bool {
	instPosition := config.Prog.Fset.Position(targetInst.Pos())
	filename := instPosition.Filename
	line := instPosition.Line
	if line < 1 {
		return false
	}

	str, err := util.ReadFileLine(filename, line)
	if err != nil {
		panic(err)
	}
	for atomicFunc := range config.AtomicFunctions {
		if strings.Contains(str, atomicFunc) {
			return true
		}
	}
	return false
}
