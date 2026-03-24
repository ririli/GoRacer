package traditional

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/ssa"
	"strings"
)

func FpLoopPkg(callInsts []ssa.Instruction, targetInst ssa.Instruction) []ssa.Instruction {
	targetPkg := targetInst.Parent().Pkg
	vecAllMethods := ListAllMethods()

	for memName := range targetPkg.Members { //loop through all members; the member may be a func or a type; if it is type, loop through all its methods

		//check if this member is a type
		memAsType := targetPkg.Type(memName)
		if memAsType != nil {
			//This member is a type

			for _, method := range vecAllMethods {
				if method == nil || method.Pkg != targetPkg {
					continue
				}
				methodPrefix1 := "(*" + targetPkg.Pkg.Path() + "." + memName + ")."
				methodPrefix2 := "(" + targetPkg.Pkg.Path() + "." + memName + ")."
				if strings.Contains(method.String(), methodPrefix1) || strings.Contains(method.String(), methodPrefix2) {

					if method.Pkg != nil {
						if method.Pkg != targetPkg {
							continue
						}
					}
					//this function is a method of mem_as_type, and it is in pkg
					callInsts = FpInsideFunc(method, callInsts, targetInst)
				}
			}
		}

		//check if this member is a function
		memAsFunc := targetPkg.Func(memName)
		if memAsFunc != nil {
			//this member is a function
			callInsts = FpInsideFunc(memAsFunc, callInsts, targetInst)
		}

	}

	return callInsts
}

func FpInsideFunc(fn *ssa.Function, callInsts []ssa.Instruction, targetInst ssa.Instruction) []ssa.Instruction {
	targetPosition := (config.Prog.Fset).Position(targetInst.Pos())
	_ = targetPosition
	targetFnName := targetInst.Parent().Name()

	if fn.Blocks == nil { //meaning this is external function. You will see a lot of them if you use Ssa_build_packages
		return callInsts
	}

	for _, bb := range fn.Blocks { // loop all BBs

		insts := bb.Instrs
		for _, inst := range insts { // loop all instructions

			instAsCall, ok := inst.(*ssa.Call)
			if !ok {
				continue
			}
			callCommon := instAsCall.Call
			var instFnName string
			if callCommon.IsInvoke() == true { //This is a call to a method of an interface
				instFnName = callCommon.Method.Name()
			} else { //This is a normal static call
				instFn, ok := callCommon.Value.(*ssa.Function)
				if !ok {
					continue
				}
				instFnName = instFn.Name()
			}
			if targetFnName == instFnName {
				callInsts = append(callInsts, inst)
			}

		} // end of instruction loop
	} //end of BB loop

	return callInsts
}
