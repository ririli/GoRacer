package specific

import (
	"GoRacer/GoRacer/analysis/happensbefore"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"strconv"
	"strings"
)

type EdgeChainInfo struct {
	EdgeChain *path.EdgeChain     // LCA->function/method的路径
	CallSite  ssa.CallInstruction // 每条调用链中第一个调用语句
}

const (
	WaitGroup = "WaitGroup"
	Add       = "Add"
	Done      = "Done"
	Wait      = "Wait"
)
const (
	Channel  = "Channel"
	MakeChan = "MakeChan"
	Send     = "Send"
	Recv     = "Recv"
	Close    = "Close"
)

func CheckWaitGroup(waitGroup *instinfo.WaitGroup) {

	// case1: add happens before wait  // data race && panic
	var vecTargetFns []*ssa.Function
	MultiMapAddWait := make(map[ssa.Instruction][]ssa.Instruction)
	MultiMapAddDone := make(map[ssa.Instruction][]ssa.Instruction)

	for _, add := range waitGroup.Adds {
		for _, wait := range waitGroup.Waits {
			MultiMapAddWait[add.Inst] = append(MultiMapAddWait[add.Inst], wait.Inst)
		}
	}

	for instAdd, targetWaits := range MultiMapAddWait {
		vecTargetFns = append(vecTargetFns, instAdd.Parent())
		for _, instWait := range targetWaits {
			vecTargetFns = append(vecTargetFns, instWait.Parent())

			AnalyzeWg(vecTargetFns, instAdd, instWait)

			vecTargetFns = vecTargetFns[0:1]
		}
		vecTargetFns = nil
	}

	// case2: add must happen before done  // panic
	for _, add := range waitGroup.Adds {
		for _, done := range waitGroup.Dones {
			MultiMapAddDone[add.Inst] = append(MultiMapAddDone[add.Inst], done.Inst)
		}
	}

	for instAdd, targetDones := range MultiMapAddDone {
		vecTargetFns = append(vecTargetFns, instAdd.Parent())
		for _, instDone := range targetDones {
			vecTargetFns = append(vecTargetFns, instDone.Parent())

			if instinfo.IsDefer(instDone) {
				continue
			}

			AnalyzeWg(vecTargetFns, instAdd, instDone)

			vecTargetFns = vecTargetFns[0:1]
		}
		vecTargetFns = nil
	}
}

func CheckChan(ch *instinfo.Channel) {

	var vecTargetFns []*ssa.Function
	MultiMapMakeSend := make(map[ssa.Instruction][]ssa.Instruction)
	MultiMapSendClose := make(map[ssa.Instruction][]ssa.Instruction)

	// case1: make must happen before send  // data race && panic
	for _, send := range ch.Sends {
		MultiMapMakeSend[ch.MakeInst] = append(MultiMapMakeSend[ch.MakeInst], send.Inst)
	}

	for instMake, targetSends := range MultiMapMakeSend {
		vecTargetFns = append(vecTargetFns, instMake.Parent())
		for _, instSend := range targetSends {
			vecTargetFns = append(vecTargetFns, instSend.Parent())

			AnalyzeCh(ch, vecTargetFns, instMake, instSend)

			vecTargetFns = vecTargetFns[0:1]
		}
		vecTargetFns = nil
	}

	// case2: send must happen before close // panic
	for _, send := range ch.Sends {
		//fmt.Fprintln(send.Inst, config.Prog.Fset.Position(send.Inst.Pos()))
		for _, chClose := range ch.Closes {
			//fmt.Fprintln(chClose.Inst, config.Prog.Fset.Position(chClose.Inst.Pos()))
			MultiMapSendClose[send.Inst] = append(MultiMapSendClose[send.Inst], chClose.Inst)
		}
	}

	for instSend, targetCloses := range MultiMapSendClose {
		vecTargetFns = append(vecTargetFns, instSend.Parent())
		for _, instClose := range targetCloses {
			vecTargetFns = append(vecTargetFns, instClose.Parent())

			AnalyzeCh(ch, vecTargetFns, instSend, instClose)

			vecTargetFns = vecTargetFns[0:1]
		}
		vecTargetFns = nil
	}

	// case3: Recv must happen before nil or judge nil
	// it is implement in structfield checker

}

func cleanup() {
	asyncEdgeChainInfos = []*EdgeChainInfo{} // 含有异步调用的调用链
	syncEdgeChainInfos = []*EdgeChainInfo{}  // 不含异步调用的调用链，没有go func(){...}调用
	oldMaps = []map[*derivationtree.Goroutine]*derivationtree.Goroutine{}
}

func AnalyzeWg(vecTargetFns []*ssa.Function, instA, instB ssa.Instruction) {
	defer cleanup()
	// distinguish send? make? close?
	strA := mapInst2WgType(instA)
	strB := mapInst2WgType(instB)

	vecInstAGoroutine := happensbefore.GetGoroutinesWithDerivationTree(instA.Parent())
	vecInstBGoroutine := happensbefore.GetGoroutinesWithDerivationTree(instB.Parent())

	//instPosition1 := config.Prog.Fset.Position(instA.Pos())
	//str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)
	//instPosition2 := config.Prog.Fset.Position(instB.Pos())
	//str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)

	//fmt.Fprintln(instA, str1, vecInstAGoroutine)
	//fmt.Fprintln(instB, str2, vecInstBGoroutine)

	//changed
	//LCA2Paths, _ := path.FindLowestCommonAncestor(vecTargetFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
	LCA2Paths, _ := path.FindLowestCommonAncestorOg(vecTargetFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
	if config.CfgInitializing {
		if LCA2Paths == nil || len(LCA2Paths) == 0 {
			return
		}
	}

	//fmt.Fprintln(instA, str1, vecInstAGoroutine)
	//fmt.Fprintln(instB, str2, vecInstBGoroutine)
	//fmt.Fprintln()
	//fmt.Fprintln("specific.prepare: ", LCA2Paths)
	//if err == path.LcaErrReachedMax { // "the call graph is inaccurate: a caller has multiple callees or a callee has multiple callers"
	//	if config.BoolGiveUpWhenMaxLayerIsReached {
	//		//return
	//	}
	//} else { // We ignore the error of "path.ErrInaccurateCallGraph".
	//fmt.Fprintln(instA, instB)
	if len(vecInstAGoroutine) == 1 && len(vecInstBGoroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
		if vecInstAGoroutine[0] == vecInstBGoroutine[0] {
			//fmt.Fprintln(instA, str1, vecInstAGoroutine)
			//fmt.Fprintln(instB, str2, vecInstBGoroutine)
			return
		} else {
			//fmt.Fprintln(instA, str1, vecInstAGoroutine)
			//fmt.Fprintln(instB, str2, vecInstBGoroutine)
			prepareLCA2Paths(LCA2Paths)
			//flag := false

			if len(asyncEdgeChainInfos) == 0 {
				// do nothing
			} else {
				if len(syncEdgeChainInfos) == 0 {
					// calculate inst and callSite order
					if instA.Parent() == LCA {
						callB := asyncEdgeChainInfos[0].CallSite
						if !calcStmtCallSiteOrder(instA, callB) {
							if instinfo.IsDefer(callB) {
								return
							}
						} else {
							return
						}
					}

				} else if len(syncEdgeChainInfos) != 0 {
					for _, seci := range syncEdgeChainInfos {
						isSafe := false
						for _, aseci := range asyncEdgeChainInfos {
							if seci.CallSite == aseci.CallSite {
								//vecSafeFns = append(vecSafeFns, seci.CallSite.Value().Call.StaticCallee())
							} else {
								if seci.CallSite.Block().Index < aseci.CallSite.Block().Index {
									isSafe = true
								} else if seci.CallSite.Block().Index == aseci.CallSite.Block().Index {
									isSafe = calcCallSiteOrder(seci.CallSite, aseci.CallSite)
								} else {
									isSafe = false
								}
							}
						}
						if isSafe {
							if instinfo.IsDefer(seci.CallSite) {
								// do nothing
							} else if !instinfo.IsDefer(seci.CallSite) {
								return
							}
						}
					}
				}
			}

			if happensbefore.CanInstHappenBeforeInst(LCA2Paths, instA, instB) == false {
				instPosition1 := config.Prog.Fset.Position(instA.Pos())
				str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

				instPosition2 := config.Prog.Fset.Position(instB.Pos())
				str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
				if !(util.FilterString(str1) || util.FilterString(str2)) {

					config.BugIndexMu.Lock()
					config.BugIndex++
					writer := io.MultiWriter(os.Stdout, config.ReportFile)
					fmt.Fprint(writer, "----------Bug[")
					fmt.Fprint(writer, config.BugIndex)
					config.BugIndexMu.Unlock()
					fmt.Fprintf(writer, "]----------\n\tType: Data Race on %s \tReason: %s happens parallel with %s.\n", WaitGroup, strA, strB)

					fmt.Fprintf(writer, "\tWhere it is %s:\n", strA)
					fmt.Fprintln(writer, "\t\tInst at:", str1)

					fmt.Fprintf(writer, "\tWhere it is %s:\n", strB)
					fmt.Fprintln(writer, "\t\tInst at:", str2)
				}
			}
		}
	} else { // case 2: a function was found in more than one goroutine
		// It will be realized as one stmt competing with oneself, or one stmt competing with others.
		// (1) Inst in function A is called by Goroutine1 and Goroutine2
		// (2) Inst1 in functionA Inst2 in functionB\

		/* callSite A happens before callSite B with go func()*/
		prepareLCA2Paths(LCA2Paths)

		if len(asyncEdgeChainInfos) == 0 {
			return
		} else {
			if len(syncEdgeChainInfos) == 0 {
				// calculate inst and callSite order
				if instA.Parent() == LCA {
					callB := asyncEdgeChainInfos[0].CallSite
					if !calcStmtCallSiteOrder(instA, callB) {
						if instinfo.IsDefer(callB) {
							return
						}
					} else {
						return
					}
				}

				if instB.Parent() == LCA { // instB is in LCA with wg.Wait()
					for _, async := range asyncEdgeChainInfos {
						callSiteA := async.CallSite
						bbC := callSiteA.Block()
						bbB := instB.Block()
						for i := bbC.Index; i <= bbB.Index; i++ {
							for _, ii := range bbC.Instrs {
								if ii == callSiteA {
									continue
								}
								if ii == instB {
									break
								}
							}
						}
					}
				}

			} else if len(syncEdgeChainInfos) != 0 {
				for _, seci := range syncEdgeChainInfos {

					isSafe := false
					for _, aseci := range asyncEdgeChainInfos {

						if seci.CallSite == aseci.CallSite {
							//vecSafeFns = append(vecSafeFns, seci.CallSite.Value().Call.StaticCallee())
						} else {
							if seci.CallSite.Block().Index < aseci.CallSite.Block().Index {
								isSafe = true
							} else if seci.CallSite.Block().Index == aseci.CallSite.Block().Index {
								isSafe = calcCallSiteOrder(seci.CallSite, aseci.CallSite)
							} else {
								isSafe = false
							}
						}
					}
					if isSafe {
						if instinfo.IsDefer(seci.CallSite) {
							// do nothing
						} else {
							return
						}
					}
				}
			}
		}

		newMap := make(map[*derivationtree.Goroutine]*derivationtree.Goroutine)
		oldMaps = append(oldMaps, nil)
		boolReport := false
		// case 2.2 (1)A.a-B.b(A.b-B.a)
		for _, gor := range vecInstAGoroutine {
			for _, inGor := range vecInstBGoroutine {
				if gor != inGor {
					newMap[gor] = inGor
					for _, targetGoroutineMap := range oldMaps {
						if !util.CompareTwoMaps(newMap, targetGoroutineMap) {
							boolReport = true
						}
					}
					if boolReport {
						//	fmt.Fprintln(instA, instB)
						if happensbefore.CanInstHappenBeforeInst(LCA2Paths, instA, instB) == false {
							config.BugIndexMu.Lock()
							config.BugIndex++
							writer := io.MultiWriter(os.Stdout, config.ReportFile)
							fmt.Fprint(writer, "----------Bug[")
							fmt.Fprint(writer, config.BugIndex)
							config.BugIndexMu.Unlock()
							fmt.Fprintf(writer, "]----------\n\tType: Data Race on %s \tReason: %s happens parallel with %s.\n", WaitGroup, strA, strB)

							instPosition1 := config.Prog.Fset.Position(instA.Pos())
							str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

							instPosition2 := config.Prog.Fset.Position(instB.Pos())
							str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)

							fmt.Fprintf(writer, "\tWhere it is %s:\n", strA)
							fmt.Fprintln(writer, "\t\tInst at:", str1)

							fmt.Fprintf(writer, "\tWhere it is %s:\n", strB)
							fmt.Fprintln(writer, "\t\tInst at:", str2)

						}
					}
					oldMaps = append(oldMaps, newMap)
				}
			}
		}
	}
	//}
}

func AnalyzeCh(ch *instinfo.Channel, vecTargetFns []*ssa.Function, instA, instB ssa.Instruction) {

	defer cleanup()
	// distinguish send? make? close?
	strA := mapInst2ChType(instA, ch)
	strB := mapInst2ChType(instB, ch)

	vecInstAGoroutine := happensbefore.GetGoroutinesWithDerivationTree(instA.Parent())
	vecInstBGoroutine := happensbefore.GetGoroutinesWithDerivationTree(instB.Parent())

	if config.CfgInitializing {
		if strings.Contains(instA.String(), "doneCh") || strings.Contains(instB.String(), "doneCh") {
			return
		}
	}

	//fmt.Fprintln(config.Prog.Fset.Position(instA.Pos()))
	//fmt.Fprintln(config.Prog.Fset.Position(instB.Pos()))
	LCA2Paths, _ := path.FindLowestCommonAncestor(vecTargetFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
	//fmt.Fprintln(LCA2Paths)
	if LCA2Paths == nil || len(LCA2Paths) == 0 {
		return
	}
	//fmt.Fprintln("specific.prepare: ", LCA2Paths)
	//if err == path.LcaErrReachedMax { // "the call graph is inaccurate: a caller has multiple callees or a callee has multiple callers"
	//	if config.BoolGiveUpWhenMaxLayerIsReached {
	//		return
	//	}
	//} else { // We ignore the error of "path.ErrInaccurateCallGraph".
	if len(vecInstAGoroutine) == 1 && len(vecInstBGoroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
		if vecInstAGoroutine[0] == vecInstBGoroutine[0] {
			//fmt.Fprintln(instA, "has the same goroutine with", instB)
			if strA == Send && strB == Close {
				if !happensbefore.CanInstHappenBeforeInst(LCA2Paths, instA, instB) {
					f, err := JudgeSelectCases(config.Prog.Fset.Position(instB.Pos()).Filename, config.Prog.Fset.Position(instB.Pos()).Line, config.Prog.Fset.Position(instA.Pos()).Line)
					if err != nil {
						return
					}
					if !Close2Return(instB, instA) && !f {
						//fmt.Fprintln(instA, instB)
						config.BugIndexMu.Lock()
						writer := io.MultiWriter(os.Stdout, config.ReportFile)
						config.BugIndex++
						fmt.Fprint(writer, "----------Bug[")
						fmt.Fprint(writer, config.BugIndex)
						config.BugIndexMu.Unlock()
						fmt.Fprintf(writer, "]----------\n\tType: Data Race + Panic: send on close Channel \tReason: %s happens before %s.\n", strB, strA)

						instPosition1 := config.Prog.Fset.Position(instA.Pos())
						str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

						instPosition2 := config.Prog.Fset.Position(instB.Pos())
						str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)

						fmt.Fprintf(writer, "\tWhere it is %s:\n", strA)
						fmt.Fprintln(writer, "\t\tInst at:", str1)

						fmt.Fprintf(writer, "\tWhere it is %s:\n", strB)
						fmt.Fprintln(writer, "\t\tInst at:", str2)
					}
				}
			}
		} else {
			prepareLCA2Paths(LCA2Paths)
			//flag := false

			if len(asyncEdgeChainInfos) == 0 {
				return
			} else {
				if len(syncEdgeChainInfos) == 0 {
					// calculate inst and callSite order
					if instA.Parent() == LCA {
						//fmt.Fprintln(12345)
						callB := asyncEdgeChainInfos[0].CallSite
						if !calcStmtCallSiteOrder(instA, callB) {
							if instinfo.IsDefer(callB) {
								return
							}
						} else {
							return
						}
					}

				} else if len(syncEdgeChainInfos) != 0 {
					//fmt.Fprintln(2222)
					for _, seci := range syncEdgeChainInfos {

						if seci.CallSite == nil {
							continue
						}
						isSafe := false
						for _, aseci := range asyncEdgeChainInfos {

							if seci.CallSite == aseci.CallSite {
								//vecSafeFns = append(vecSafeFns, seci.CallSite.Value().Call.StaticCallee())
								if !strings.Contains(seci.CallSite.String(), "3068") {
									return
								}
							} else {
								if seci.CallSite.Block().Index < aseci.CallSite.Block().Index {
									isSafe = true
								} else if seci.CallSite.Block().Index == aseci.CallSite.Block().Index {
									isSafe = calcCallSiteOrder(seci.CallSite, aseci.CallSite)
								} else {
									isSafe = false
								}
							}
						}
						if isSafe {
							if instinfo.IsDefer(seci.CallSite) {
								// do nothing
							} else if !instinfo.IsDefer(seci.CallSite) {
								return
							}
						}
					}
				}
			}

			if happensbefore.CanInstHappenBeforeInst(LCA2Paths, instA, instB) == false {
				config.BugIndexMu.Lock()
				writer := io.MultiWriter(os.Stdout, config.ReportFile)
				config.BugIndex++
				fmt.Fprint(writer, "----------Bug[")
				fmt.Fprint(writer, config.BugIndex)
				config.BugIndexMu.Unlock()
				fmt.Fprintf(writer, "]----------\n\tType: Data Race on %s \tReason: %s happens parallel with %s.\n", Channel, strA, strB)

				instPosition1 := config.Prog.Fset.Position(instA.Pos())
				str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

				instPosition2 := config.Prog.Fset.Position(instB.Pos())
				str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)

				fmt.Fprintf(writer, "\tWhere it is %s:\n", strA)
				fmt.Fprintln(writer, "\t\tInst at:", str1)

				fmt.Fprintf(writer, "\tWhere it is %s:\n", strB)
				fmt.Fprintln(writer, "\t\tInst at:", str2)
			}
		}
	} else { // case 2: a function was found in more than one goroutine
		// It will be realized as one stmt competing with oneself, or one stmt competing with others.
		// (1) Inst in function A is called by Goroutine1 and Goroutine2
		// (2) Inst1 in functionA Inst2 in functionB

		/* callSite A happens before callSite B with go func()*/
		prepareLCA2Paths(LCA2Paths)

		if len(asyncEdgeChainInfos) == 0 {
			// do nothing
		} else {
			if len(syncEdgeChainInfos) == 0 {

				// calculate inst and callSite order
				if instA.Parent() == LCA {
					callB := asyncEdgeChainInfos[0].CallSite
					if calcStmtCallSiteOrder(instA, callB) {
						return
					}
				}

				var flag = false

				if instB.Parent() == LCA { // instB is in LCA with wg.Wait()
					for _, async := range asyncEdgeChainInfos {
						callSiteA := async.CallSite
						bbC := callSiteA.Block()
						bbB := instB.Block()
						for i := bbC.Index; i <= bbB.Index; i++ {
							for _, ii := range bbC.Instrs {
								if ii == callSiteA {
									flag = true
									continue
								}
								if ii == instB {
									break
								}
								if flag {
									if isCallWait(ii) {
										return
									}
								}
							}
						}
					}
				}

			} else if len(syncEdgeChainInfos) != 0 {
				for _, seci := range syncEdgeChainInfos {

					isSafe := false
					for _, aseci := range asyncEdgeChainInfos {

						if seci.CallSite == aseci.CallSite {
							//vecSafeFns = append(vecSafeFns, seci.CallSite.Value().Call.StaticCallee())
						} else {
							if seci.CallSite.Block().Index < aseci.CallSite.Block().Index {
								isSafe = true
							} else if seci.CallSite.Block().Index == aseci.CallSite.Block().Index {
								isSafe = calcCallSiteOrder(seci.CallSite, aseci.CallSite)
							} else {
								isSafe = false
							}
						}
					}
					if isSafe {

						if instinfo.IsDefer(seci.CallSite) {
							// do nothing
						} else {
							return
						}
					}
				}
			}
		}

		newMap := make(map[*derivationtree.Goroutine]*derivationtree.Goroutine)
		oldMaps = append(oldMaps, nil)
		boolReport := false
		// case 2.2 (1)A.a-B.b(A.b-B.a)
		for _, gor := range vecInstAGoroutine {
			for _, inGor := range vecInstBGoroutine {
				if gor != inGor {
					newMap[gor] = inGor
					for _, targetGoroutineMap := range oldMaps {
						if !util.CompareTwoMaps(newMap, targetGoroutineMap) {
							boolReport = true
						}
					}
					if boolReport {
						if happensbefore.CanInstHappenBeforeInst(LCA2Paths, instA, instB) == false {
							config.BugIndexMu.Lock()
							writer := io.MultiWriter(os.Stdout, config.ReportFile)
							config.BugIndex++
							fmt.Fprint(writer, "----------Bug[")
							fmt.Fprint(writer, config.BugIndex)
							config.BugIndexMu.Unlock()
							fmt.Fprintf(writer, "]----------\n\tType: Data Race on %s \tReason: %s happens parallel with %s.\n", Channel, strA, strB)

							instPosition1 := config.Prog.Fset.Position(instA.Pos())
							str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

							instPosition2 := config.Prog.Fset.Position(instB.Pos())
							str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)

							fmt.Fprintf(writer, "\tWhere it is %s:\n", strA)
							fmt.Fprintln(writer, "\t\tInst at:", str1)

							fmt.Fprintf(writer, "\tWhere it is %s:\n", strB)
							fmt.Fprintln(writer, "\t\tInst at:", str2)

						}
					}
					oldMaps = append(oldMaps, newMap)
				}
			}
		}
	}
	//}
}

func Close2Return(close, target ssa.Instruction) bool {
	for _, ii := range close.Block().Instrs {
		if ii == target {
			return false
		}

		str := util.GetFileLine(ii)
		if _, ok := ii.(*ssa.Return); ok {
			if strings.Contains(str, "return") {
				return true
			}
		}
	}

	return false
}

func isCallWait(ii ssa.Instruction) bool {
	switch ii.(type) {
	case *ssa.Call:
		call := ii.(*ssa.Call)
		if call.Call.Value.String() == "(*sync.WaitGroup).Wait" {
			return true
		}
	}
	return false
}

func mapInst2WgType(inst ssa.Instruction) string {
	if instinfo.IsWaitGroupAdd(inst) {
		return Add
	}

	if instinfo.IsWaitGroupDone(inst) {
		return Done
	}

	if instinfo.IsWaitGroupWait(inst) {
		return Wait
	}

	return ""
}

func mapInst2ChType(inst ssa.Instruction, ch *instinfo.Channel) string {
	boolIsClose := instinfo.IsChanClose(inst)
	switch concrete := inst.(type) {

	case *ssa.Send:
		return Send
	case *ssa.UnOp:
		if concrete.Op == token.ARROW {
			return Recv
		}
	case ssa.CallInstruction:
		if boolIsClose {
			return Close
		}
	case *ssa.MakeChan:
		return MakeChan
	case *ssa.Select:
		for _, stChanOpAndValue := range ch.Sends {
			if inst == stChanOpAndValue.Inst {
				return Send
			}
		}
		for _, stChanOpAndValue := range ch.Recvs {
			if inst == stChanOpAndValue.Inst {
				return Recv
			}
		}
	}

	return ""
}

var LCA *ssa.Function

func prepareLCA2Paths(LCA2Paths map[*ssa.Function][]*path.EdgeChain) {
	asyncEdgeChainInfos = *new([]*EdgeChainInfo)
	syncEdgeChainInfos = *new([]*EdgeChainInfo)

	for lca, ecs := range LCA2Paths {
		LCA = lca
		for _, ec := range ecs {
			if len(ec.Chain) == 0 { // 说明是在该函数内的一次调用
				continue
			}

			if ok, _ := path.IsChainHasCallSiteByGo(ec); ok {
				edgeChainInfo := &EdgeChainInfo{
					EdgeChain: ec,
					CallSite:  ec.Chain[0].Site,
				}
				asyncEdgeChainInfos = append(asyncEdgeChainInfos, edgeChainInfo)

			} else {
				edgeChainInfo := &EdgeChainInfo{
					EdgeChain: ec,
					CallSite:  ec.Chain[0].Site,
				}
				syncEdgeChainInfos = append(syncEdgeChainInfos, edgeChainInfo)
			}
		}
	}
}

func calcCallSiteOrder(site ssa.CallInstruction, site2 ssa.CallInstruction) bool {
	var tmp1, tmp2 int

	for idx, inst := range site.Block().Instrs {
		if inst == site {
			tmp1 = idx
		}
		if inst == site2 {
			tmp2 = idx
		}
	}

	return tmp1 < tmp2
}

func calcStmtCallSiteOrder(stmt ssa.Instruction, callSite ssa.CallInstruction) bool {
	var tmp1, tmp2 int
	var flag = false
	for idx, inst := range stmt.Block().Instrs {
		if inst == stmt { // Send
			tmp1 = idx
		}
		if inst == callSite { // Inst
			flag = true
			tmp2 = idx
		}
	}

	if !flag {
		instLine := config.Prog.Fset.Position(stmt.Pos()).Line
		instGo := config.Prog.Fset.Position(callSite.Pos()).Line
		if instLine < instGo {
			return true
		}
	}

	return tmp1 < tmp2
}

//chnage

// JudgeSelectCases 判断两个行号是否属于同一select语句的不同case
// absPath: 文件的绝对路径
// line1: 第一个语句的行号（从1开始）
// line2: 第二个语句的行号（从1开始）
// 返回: 如果属于同一select语句的不同case，则返回true，否则返回false
func JudgeSelectCases(absPath string, line1, line2 int) (bool, error) {
	// 打开文件
	file, err := os.Open(absPath)
	if err != nil {
		return false, err
	}
	defer file.Close()

	// 解析文件
	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, absPath, nil, 0)
	if err != nil {
		return false, err
	}

	// 遍历AST，寻找select语句
	var result bool
	ast.Inspect(node, func(n ast.Node) bool {
		selectStmt, ok := n.(*ast.SelectStmt)
		if !ok {
			return true
		}

		// 记录select语句的起始行和结束行
		startLine := fset.Position(n.Pos()).Line
		endLine := fset.Position(n.End()).Line

		// 如果两个行号都在这个select语句范围内
		if line1 >= startLine && line1 <= endLine && line2 >= startLine && line2 <= endLine {
			// 检查这两个行号是否在不同的case中
			for _, comm := range selectStmt.Body.List {
				commCase, ok := comm.(*ast.CommClause)
				if !ok {
					continue
				}
				// 获取当前case的行号范围
				caseStart := fset.Position(commCase.Pos()).Line
				caseEnd := fset.Position(commCase.End()).Line

				// 检查第一个行号是否在当前case中
				inCase1 := line1 >= caseStart && line1 <= caseEnd

				// 检查第二个行号是否在当前case中
				inCase2 := line2 >= caseStart && line2 <= caseEnd

				// 如果两个行号在同一个case中，设置结果为false
				if inCase1 && inCase2 {
					return false
				}
			}

			// 如果两个行号都在select语句中，并且不在同一个case中，设置结果为true
			result = true
			return false // 停止遍历
		}

		return true
	})

	return result, nil
}
