package pointer

import (
	"GTrack/GTrack/config"
	"GTrack/GTrack/instinfo"
	"GTrack/GTrack/tools/go/mypointer"
	"GTrack/GTrack/tools/go/ssa"
	"GTrack/GTrack/tools/go/ssa/ssautil"
	"fmt"
	"strings"
)

// AnalyzeAllSyncOp first finds all sync operations and corresponding values, which will be returned
// It then runs the pointer analysis for each value, and return the result
func AnalyzeAllSyncOp() (*mypointer.Result, []*instinfo.StOpValue) {
	var vecStOpValue []*instinfo.StOpValue
	for fn := range ssautil.AllFunctions(config.Prog) {
		if fn == nil {
			continue
		}

		if fn.Pkg == nil {
			continue
		}

		if config.IsPathIncluded(fn.Pkg.Pkg.Path()) == false {
			continue
		}

		// Note that we scan every available functions here, because we don't know where a chan will be passed to
		for _, bb := range fn.Blocks {
			for _, inst := range bb.Instrs {

				// case 1: WaitGroup
				v, comment := instinfo.ScanInstFindWaitGroupValue(inst)
				if v != nil {
					newStOpValue := &instinfo.StOpValue{
						Inst:    inst,
						Value:   v,
						Comment: comment,
					}
					vecStOpValue = append(vecStOpValue, newStOpValue)
					continue
				}

				// case 2: channel
				chs, comments := instinfo.ScanInstFindChanValue(inst)
				for i, ch := range chs {
					if ch == nil {
						continue
					}
					newStOpValue := &instinfo.StOpValue{
						Inst:    inst,
						Value:   chs[i],
						Comment: comments[i],
					}
					vecStOpValue = append(vecStOpValue, newStOpValue)
				}
			}
		}
	}

	queries := make(map[ssa.Value]struct{})
	for _, stOpValue := range vecStOpValue {
		queries[stOpValue.Value] = struct{}{}
	}

	cfg := &mypointer.Config{
		OLDMains:        nil,
		Prog:            config.Prog,
		Reflection:      false,
		BuildCallGraph:  true,
		Queries:         queries,
		IndirectQueries: nil,
		Log:             nil,
	}
	//fmt.Println("VEC", vecStOpValue)
	stPtrResult, err := mypointer.Analyze(cfg, nil)
	//fmt.Println("stPtrResult", stPtrResult)
	if err != nil {
		fmt.Println("Error when querying all channel values:\n", err.Error())
		return nil, nil
	}

	// Update config.CallGraph, and create a map from instruction to all it's corresponding out edges in CallGraph
	config.CallGraph = stPtrResult.CallGraph

	return stPtrResult, vecStOpValue
}

func WithdrawAllChan(stPtrResult *mypointer.Result, vecStOpValue []*instinfo.StOpValue) []*instinfo.Channel {
	var result []*instinfo.Channel
	var vecStChanOpAndValue []*instinfo.StOpValue
	for _, syncInstValue := range vecStOpValue {
		switch syncInstValue.Comment {
		case instinfo.Send, instinfo.Recv, instinfo.MakeChan, instinfo.Close:
			vecStChanOpAndValue = append(vecStChanOpAndValue, syncInstValue)
		default: // Select
			if strings.Contains(syncInstValue.Comment, "Select_") {
				vecStChanOpAndValue = append(vecStChanOpAndValue, syncInstValue)
			}
		}
	}

	label2ChOp := mergeAlias(vecStChanOpAndValue, stPtrResult)
	for _, chOps := range label2ChOp {
		var chPrim *instinfo.Channel
		chPrim = &instinfo.Channel{
			Name:     "",
			MakeInst: nil,
			Pkg:      "",
			Sends:    nil,
			Recvs:    nil,
			Closes:   nil,
		}
		result = append(result, chPrim)

		for _, chOp := range chOps {
			switch chOp.Comment {
			case instinfo.MakeChan:
				newMake := &instinfo.ChMake{
					ChOp: instinfo.ChOp{
						Parent: chPrim,
						Inst:   chOp.Inst,
					},
				}
				///DELETE
				if chOp.Inst.Parent().Name() == "TestPipeListener" {
					fmt.Print()
				}

				chPrim.Make = newMake
				chPrim.MakeInst = chOp.Inst.(*ssa.MakeChan)
				pkg := chOp.Inst.Parent().Pkg
				if pkg != nil {
					chPrim.Pkg = pkg.String()
				} else {
					chPrim.Pkg = ""
				}

			case instinfo.Send:
				newSend := &instinfo.ChSend{
					ChOp: instinfo.ChOp{
						Parent: chPrim,
						Inst:   chOp.Inst,
					},
				}
				chPrim.Sends = append(chPrim.Sends, newSend)
			case instinfo.Recv:
				newRecv := &instinfo.ChRecv{
					ChOp: instinfo.ChOp{
						Parent: chPrim,
						Inst:   chOp.Inst,
					},
				}
				chPrim.Recvs = append(chPrim.Recvs, newRecv)
			case instinfo.Close:
				_, boolIsDefer := chOp.Inst.(*ssa.Defer)
				newClose := &instinfo.ChClose{
					IsDefer: boolIsDefer,
					ChOp: instinfo.ChOp{
						Parent: chPrim,
						Inst:   chOp.Inst,
					},
				}
				chPrim.Closes = append(chPrim.Closes, newClose)
			default: //Select
				if i := strings.Index(chOp.Comment, "Select_Send_"); i > -1 {
					newSend := &instinfo.ChSend{
						ChOp: instinfo.ChOp{
							Parent: chPrim,
							Inst:   chOp.Inst,
						},
					}
					chPrim.Sends = append(chPrim.Sends, newSend)
				} else if i := strings.Index(chOp.Comment, "Select_Recv_"); i > -1 {
					newRecv := &instinfo.ChRecv{
						ChOp: instinfo.ChOp{
							Parent: chPrim,
							Inst:   chOp.Inst,
						},
					}
					chPrim.Recvs = append(chPrim.Recvs, newRecv)
				}
			}
		}
	}

	return result
}

func WithdrawAllWaitGroup(stPtrResult *mypointer.Result, vecStOpValue []*instinfo.StOpValue) []*instinfo.WaitGroup {
	result := []*instinfo.WaitGroup{}
	vecStTradOpAndValue := []*instinfo.StOpValue{}
	for _, stOpValue := range vecStOpValue {
		switch stOpValue.Comment {
		case instinfo.Add, instinfo.Done, instinfo.Wait:
			vecStTradOpAndValue = append(vecStTradOpAndValue, stOpValue)
		}
	}

	label2WaitGroupOp := mergeAlias(vecStTradOpAndValue, stPtrResult)
	for label, waitGroupOps := range label2WaitGroupOp {
		newWaitGroup := &instinfo.WaitGroup{
			Name:  "",
			Adds:  nil,
			Dones: nil,
			Waits: nil,
			Pkg:   "",
		}
		strFnLabel := label.Value().Parent()
		if strFnLabel != nil && strFnLabel.Pkg != nil {
			newWaitGroup.Pkg = strFnLabel.Pkg.Pkg.String()
		}
		for _, waitGroupOp := range waitGroupOps {
			switch waitGroupOp.Comment {
			case instinfo.Add:
				newAdd := &instinfo.AddOp{
					Name:    "",
					Inst:    waitGroupOp.Inst,
					IsDefer: false,
					Parent:  newWaitGroup,
				}
				if _, ok := waitGroupOp.Inst.(*ssa.Defer); ok {
					newAdd.IsDefer = true
				}
				newWaitGroup.Adds = append(newWaitGroup.Adds, newAdd)

			case instinfo.Done:
				newDone := &instinfo.DoneOp{
					Name:    "",
					Inst:    waitGroupOp.Inst,
					IsDefer: false,
					Parent:  newWaitGroup,
				}
				if _, ok := waitGroupOp.Inst.(*ssa.Defer); ok {
					newDone.IsDefer = true
				}
				newWaitGroup.Dones = append(newWaitGroup.Dones, newDone)

			case instinfo.Wait:
				newWait := &instinfo.WaitOp{
					Name:    "",
					Inst:    waitGroupOp.Inst,
					IsDefer: false,
					Parent:  newWaitGroup,
				}
				if _, ok := waitGroupOp.Inst.(*ssa.Defer); ok {
					newWait.IsDefer = true
				}
				newWaitGroup.Waits = append(newWaitGroup.Waits, newWait)
			}
		}

		result = append(result, newWaitGroup)
	}

	return result
}
