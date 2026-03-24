package tools

import (
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/tools/go/ssa"
	"go/token"
	"go/types"
	"strconv"
)

const Send, Recv, Close, MakeChan = "Send", "Recv", "Close", "MakeChan"

func GatherSRPoints(fn *ssa.Function) ssa.Instruction {
	for _, blk := range fn.Blocks {
		for _, ins := range blk.Instrs {
			if pt := ScanInstFindChanValue(ins); pt != nil {
				return pt.ssaIns
			}
		}
	}

	return nil
}

// ScanInstFindChanValue return multiple values and strings, only when inst is Select
func ScanInstFindChanValue(inst ssa.Instruction) *SRPoint {
	if inst.Parent().Pkg == nil {
		return nil
	}

	boolIsClose := IsChanClose(inst)

	switch concrete := inst.(type) {
	case *ssa.Send:
		return getSRPoint(inst, inst.Parent(), []ssa.Value{concrete.Chan}, []string{Send})
	case *ssa.UnOp:
		if concrete.Op == token.ARROW {
			return getSRPoint(inst, inst.Parent(), []ssa.Value{concrete.X}, []string{Recv})
		}
	case ssa.CallInstruction:
		if boolIsClose {
			return getSRPoint(inst, inst.Parent(), concrete.Common().Args, []string{Close})
		}
	case *ssa.Select:
		// Return one value and comment for each case in Select
		var vecSsaValue []ssa.Value
		var vecComment []string
		for i, state := range concrete.States {
			vecSsaValue = append(vecSsaValue, state.Chan)
			if concrete.Blocking {
				if state.Dir == types.SendOnly {
					vecComment = append(vecComment, "Blocking_Select_Send_"+strconv.Itoa(i))
				} else {
					vecComment = append(vecComment, "Blocking_Select_Recv_"+strconv.Itoa(i))
				}
			} else {
				if state.Dir == types.SendOnly {
					vecComment = append(vecComment, "Non_Blocking_Select_Send_"+strconv.Itoa(i))
				} else {
					vecComment = append(vecComment, "Non_Blocking_Select_Recv_"+strconv.Itoa(i))
				}
			}
		}
		return getSRPoint(inst, inst.Parent(), vecSsaValue, vecComment)
	}

	return nil
}

func getSRPoint(inst ssa.Instruction, f *ssa.Function, v []ssa.Value, chanType []string) *SRPoint {
	if len(chanType) == 1 {
		switch chanType[0] {
		case Send:
			return &SRPoint{ssaIns: inst, parent: f, kind: chanType, chanelVal: v}
		case Recv:
			return &SRPoint{ssaIns: inst, parent: f, kind: chanType, chanelVal: v}
		case Close:
			return &SRPoint{ssaIns: inst, parent: f, kind: chanType, chanelVal: v}
		}
	} else { // Select

	}
	return nil
}

func IsChanClose(inst ssa.Instruction) bool {
	var call *ssa.CallCommon
	instCall, ok := inst.(*ssa.Call)

	if ok {
		call = instCall.Common()
	}

	deferIns, ok := inst.(*ssa.Defer)
	if ok {
		call = deferIns.Common()
	}

	if call != nil {
		if !call.IsInvoke() {
			callName := instinfo.GetCallName(call)
			if callName == "close" {
				return true
			}
		}
	}

	return false
}
