package pointer

import (
	"GoRacer/GoRacer/analysis/objectflow"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/instinfo"
	"fmt"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
	"strings"
)

// AnalyzeAllSyncOp first finds all sync operations and corresponding values, which will be returned
// It then runs the pointer analysis for each value, and return the result
func AnalyzeAllSyncOp() (*objectflow.Result, []*instinfo.StOpValue) {
	var vecStOpValue []*instinfo.StOpValue
	//fmt.Println(len(ssautil.AllFunctions(config.Prog)))
	//	isVisit := make(map[string]bool)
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
		//isVisit[fn.Pkg.Pkg.Path()] = true
		//fmt.Println(fn.Pkg.Pkg.Path())
		// Note that we scan every available functions here, because we don't know where a chan will be passed to
		for _, bb := range fn.Blocks {
			for _, inst := range bb.Instrs {
				// case 1: WaitGroup
				//fmt.Println("1")
				v, comment := instinfo.ScanInstFindWaitGroupValue(inst)
				//fmt.Println("2")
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
				//fmt.Println("1")
				chs, comments := instinfo.ScanInstFindChanValue(inst)
				//fmt.Println("2")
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
	//fmt.Println("here 0")
	queries := make(map[ssa.Value]struct{})
	for _, stOpValue := range vecStOpValue {
		queries[stOpValue.Value] = struct{}{}
	}
	//fmt.Println("here 1")
	cfg := &objectflow.Config{
		OLDMains:        nil,
		Prog:            config.Prog,
		Reflection:      false,
		BuildCallGraph:  true,
		Queries:         queries,
		IndirectQueries: nil,
		Log:             nil,
	}
	//	fmt.Println("VEC", vecStOpValue)
	stPtrResult, err := objectflow.Analyze(cfg, nil)
	//	fmt.Println("AnalyzeAllSyncOp-objectflow.analyze")
	if err != nil {
		fmt.Println("Error when querying all channel values:\n", err.Error())
		return nil, nil
	}

	// Update config.CallGraph, and create a map from instruction to all it's corresponding out edges in CallGraph
	config.CallGraph = stPtrResult.CallGraph

	return stPtrResult, vecStOpValue
}

func WithdrawAllChan(stPtrResult *objectflow.Result, vecStOpValue []*instinfo.StOpValue) []*instinfo.Channel {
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

func WithdrawAllWaitGroup(stPtrResult *objectflow.Result, vecStOpValue []*instinfo.StOpValue) []*instinfo.WaitGroup {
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
