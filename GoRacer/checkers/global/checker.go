package global

import (
	"GoRacer/GoRacer/analysis/happensbefore"
	"GoRacer/GoRacer/checkers/structfield"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/callgraph"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"fmt"
	"strconv"
	"strings"
)

var vecAllGlobals []string
var allMyGlobals []*myGlobal
var vecAllMethods []*ssa.Function
var oldMaps []map[*derivationtree.Goroutine]*derivationtree.Goroutine

type myGlobal struct {
	Field map[string]map[ssa.Instruction][]string //map[fieldName](map[fieldUsage][]aliveMutexes)
}

type UsageOfGlobal struct {
	GlobalName   string
	Usage        map[ssa.Instruction][]string
	DebugUsage   map[string][]string
	NumLocked    int
	NumNotLocked int
}

func cleanup() {
	allMyGlobals = nil
	vecAllMethods = nil
	vecAllGlobals = nil
	oldMaps = nil
}

func Detect() {

	fmt.Println("--- [Checker]: global")

	defer cleanup()

	ListAllGlobals()                   // list all globals in the program
	vecAllMethods = ListAllFunctions() // list all functions in the program

	// construct the structArray to store the classified structs
	for _, normalGlobal := range vecAllGlobals {
		fieldMap := make(map[string]map[ssa.Instruction][]string)
		fieldMap[normalGlobal] = make(map[ssa.Instruction][]string)

		aStruct := myGlobal{
			Field: fieldMap,
		}
		allMyGlobals = append(allMyGlobals, &aStruct)
	}

	prepareMyGlobals()

	var hasMutexGlobals []*UsageOfGlobal                                                  // at least has one mutex
	var noMutexGlobals []*UsageOfGlobal                                                   // no mutex either
	hasMutexGlobals, noMutexGlobals = distinguishGlobals(hasMutexGlobals, noMutexGlobals) //distinguish all structs into two parts, one is has Mutex, another is has no mutex

outer:
	for _, noMutexGlobal := range noMutexGlobals {

		//if noMutexGlobal.GlobalName != "decoderPoolMap" {
		//	continue
		//}
		if OKToCheckGlobal(noMutexGlobal) == false {
			continue
		}

		//fmt.Println("Name:\t", noMutexGlobal.GlobalName)
		var vecLoadInsts []ssa.Instruction
		var vecStoreInsts []ssa.Instruction

		vecLoadInsts, vecStoreInsts = distinguishInstrs(vecLoadInsts, vecStoreInsts, noMutexGlobal)
		vecLoadInsts = util.DelDupInst(vecLoadInsts)
		vecStoreInsts = util.DelDupInst(vecStoreInsts)
		//for _, inst := range vecStoreInsts {
		//	fmt.Println(util.PosInst(inst), "store")
		//}
		//for _, inst := range vecLoadInsts {
		//	fmt.Println(util.PosInst(inst), "load")
		//}
		//change for var func related to local variables
		var localVar string
		var localVarInst ssa.Instruction
		var target ssa.Instruction
		var localFunc *ssa.Function
		var localFuncInst ssa.Instruction
		for instruction, _ := range noMutexGlobal.Usage {
			instPos := util.PosInst(instruction)
			fileName := instPos.Filename
			line := instPos.Line
			instStr, _ := util.ReadFileLine(fileName, line)

			if strings.Contains(instStr, noMutexGlobal.GlobalName+"(") {
				localFuncInst = instruction
				localFunc = instruction.Parent()
			}
			if strings.Contains(instStr, noMutexGlobal.GlobalName+" = func(") {
				target = instruction
				idx := strings.LastIndex(instStr, " =")
				for i := idx - 1; i > 0; i-- {
					char := instStr[i]
					if char == ' ' {
						localVar = instStr[i+1 : idx]
						break
					}
				}
				for _, block := range instruction.Parent().Blocks {
					for _, instr := range block.Instrs {
						instrPos := util.PosInst(instr)
						instrStr, _ := util.ReadFileLine(instrPos.Filename, instrPos.Line)
						if strings.Contains(instrStr, " "+localVar+" ") && !strings.Contains(instrStr, localVar+" = ") {
							localVarInst = instr
							break
						}
					}
				}
			}
		}
		if localFunc != nil && localVarInst != nil && target != nil && localVar != "" {
			//fmt.Println("findLCABETA")
			lcaPath, err := path.FindLCABeta([]*ssa.Function{localFunc, localVarInst.Parent()}, false, true, 4)
			//fmt.Println("out BETA")
			if err != nil {
				fmt.Println(err)
			}

			//fmt.Println("------")
			if !happensbefore.CanInstHappenBeforeInst(lcaPath, localFuncInst, localVarInst) {
				fmt.Println("osExit-1")
				util.ReportGlobalRace(target, localVarInst, nil, localVar, "NCom")
			}
		}
		//

		for _, loadInst := range vecLoadInsts {
			for _, storeInst := range vecStoreInsts {
				loadInstParent := loadInst.Parent()
				storeInstParent := storeInst.Parent()
				if !(isInit(loadInstParent) || isInit(storeInstParent)) {
					a1 := findAncestorsTest(loadInstParent, 8)
					a2 := findAncestorsTest(storeInstParent, 8)

					if a1 == nil || a2 == nil || len(a1) == 0 || len(a2) == 0 {
						continue
					}
					done := false
					for _, node1 := range a1 {
						for _, node2 := range a2 {
							f1 := node1.Func
							f2 := node2.Func
							if f1.Name() != f2.Name() {
								if hasTParallel(f1) && hasTParallel(f2) && loadInst != nil && storeInst != nil {
									fmt.Println("tParallel-1")
									util.ReportGlobalRace(loadInst, storeInst, nil, noMutexGlobal.GlobalName, "tParallel")
									done = true
									break
								}
							}
						}
						if done {
							break
						}
					}
				}
			}
		}
		//
		loadStoreInstCnt := len(vecLoadInsts) + len(vecStoreInsts)

		// only one statement is related with the field, and the statement is store
		// Previously, this part dealt with self-increment separately, but, it is optimized in later processing
		if loadStoreInstCnt == 1 && len(vecStoreInsts) == 1 {
			storeInst := vecStoreInsts[0]
			if util.IsAtomicInst(storeInst) {
				continue outer
			}
			// listMutex := getMutexScope(storeInst)
			instGo := getInstMakeClosure(storeInst)
			if instGo == nil {
				continue outer
			}
			if ok := IsInstGoInLoop(instGo); ok {
				switch storeInst.(type) {
				case *ssa.Return:
					continue outer
				default:
					util.ReportGlobalRace(storeInst, nil, instGo, noMutexGlobal.GlobalName, "Self")
				}
			}
		}

		// after this step, we can get the situation that at least two statements are related with a field.
		if loadStoreInstCnt >= 2 && len(vecStoreInsts) > 0 {

			var vecOpInsts []ssa.Instruction
			for _, loadInstr := range vecLoadInsts {
				vecOpInsts = append(vecOpInsts, loadInstr)
			}
			for _, storeInstr := range vecStoreInsts {
				vecOpInsts = append(vecOpInsts, storeInstr)
			}
			Insts2NoDupliFns := util.VecFnForVecInst(vecOpInsts)
			//fmt.Println("Insts2NoDupliFns")
			//for _, fn := range Insts2NoDupliFns {
			//	fmt.Println(util.PosFunc(fn))
			//}
			if len(Insts2NoDupliFns) == 1 { // all statements related with the field are in the function/method
				// We think: if (1)the function/method is created by the go func(){...} ,and (2)it is used in loops, it may cause data race

				storeInst := vecStoreInsts[0] // Pick a statement at random, just to find the function it is in
				instGo := getInstMakeClosure(storeInst)
				if instGo == nil {
					continue outer
				}
				if ok := IsInstGoInLoop(instGo); ok {
					// self-increment(it behaves as the load & store) || different load & store in the same function
					multiRaceMap := structfield.BuildMultiMapping(vecLoadInsts, vecStoreInsts)
					for inst1, insts := range multiRaceMap {
						for _, inst2 := range insts {
							if util.IsLoadInst(noMutexGlobal.GlobalName, inst1) && util.IsLoadInst(noMutexGlobal.GlobalName, inst2) {
								continue
							}
							util.ReportGlobalRace(inst1, inst2, instGo, noMutexGlobal.GlobalName, "NRRW")
						}
					}
				}

			} else if len(Insts2NoDupliFns) >= 2 { // at least two functions/methods access the field

				//change for osExit (var func)
				for i := 0; i < len(vecLoadInsts); i++ {
					for j := len(vecLoadInsts); j < len(Insts2NoDupliFns); j++ {

						//fmt.Println(util.PosFunc(Insts2NoDupliFns[i]), "para")
						//fmt.Println(util.PosFunc(Insts2NoDupliFns[j]), "para")
						//	fmt.Println("enter 2")
						lcaPaths, err := path.FindLCABeta([]*ssa.Function{Insts2NoDupliFns[i], Insts2NoDupliFns[j]}, false, true, 7)
						//	fmt.Println("outer 2")
						if err != nil {
							fmt.Println(err)
						}
						prepareLCA2Paths(lcaPaths)

						if !(hasDefer(vecOpInsts[i]) || hasDefer(vecOpInsts[j])) {
							continue
						}
						//	fmt.Println("isLCAOK", isLCA_OK())
						if len(syncEdgeChainInfos) == 1 && len(asyncEdgeChainInfos) == 1 {
							if !happensbefore.CanInstHappenBeforeInst(lcaPaths, vecOpInsts[i], vecOpInsts[j]) && isLCA_OK(lcaPaths, vecOpInsts[i], vecOpInsts[j]) {
								fmt.Println("osExit-2")
								util.ReportGlobalRace(vecOpInsts[i], vecOpInsts[j], nil, noMutexGlobal.GlobalName, "NCom")
							}
						}
					}
				}

				//

				// find the lowest common ancestor and the path from the lowest common ancestor to the functions
				// After the step, we can get the smallest detection scope
				//	fmt.Println("enter 3")
				LCA2Paths, err := path.FindLowestCommonAncestor(Insts2NoDupliFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
				//	fmt.Println("outer 3")
				//fmt.Println("global.checker: ", LCA2Paths)
				if LCA2Paths == nil || len(LCA2Paths) == 0 {
					continue outer //change continue outer
				}

				if err == path.LcaErrReachedMax && config.CfgInitializing {
					if config.BoolGiveUpWhenMaxLayerIsReached {
						//fmt.Println("continue outer")
						continue outer
					}
				}
				//	fmt.Println("ppp")
				prepareLCA2Paths(LCA2Paths)
				//	fmt.Println("pppp-1")
				var stmts []*ssa.Instruction
				var vecSafeFns []*ssa.Function

				if len(asyncEdgeChainInfos) == 0 {
					continue outer
				} else {
					if len(syncEdgeChainInfos) == 0 {
						stmts = getSafeStmts(LCA2Paths, vecLoadInsts, vecStoreInsts)
					} else if len(syncEdgeChainInfos) != 0 {

						stmts = getSafeStmts(LCA2Paths, vecLoadInsts, vecStoreInsts)
						//fmt.Println("stmts: ", stmts)
						for _, seci := range syncEdgeChainInfos {
							if seci.CallSite == nil {
								continue
							}

							if instinfo.IsDefer(seci.CallSite) {
								continue
							}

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

								safeFunc := seci.EdgeChain.Chain[len(seci.EdgeChain.Chain)-1].Callee.Func
								vecSafeFns = append(vecSafeFns, safeFunc)
							}
						}
					}
				}

				var definedLoadInstrs []ssa.Instruction
				var definedStoreInstrs []ssa.Instruction
				for _, load := range vecLoadInsts {
					if isInstInSlice(load, stmts) {
						continue
					}
					if !util.IsFuncInVec(load.Parent(), vecSafeFns) {
						definedLoadInstrs = append(definedLoadInstrs, load)
					}
				}

				//fmt.Println(definedLoadInstrs, definedStoreInstrs)

				for _, store := range vecStoreInsts {
					if isInstInSlice(store, stmts) {
						continue outer
					}
					if !util.IsFuncInVec(store.Parent(), vecSafeFns) {
						definedStoreInstrs = append(definedStoreInstrs, store)
					}
				}

				if len(definedLoadInstrs)+len(definedStoreInstrs) < 2 { // 如果只有一条指令
					continue outer
				}

				// 通过MultiMap获取待检测的Pair对，对Pair中的两条语句进行happens-before分析
				multiRaceMap := structfield.BuildMultiMapping(definedLoadInstrs, definedStoreInstrs)
				//fmt.Println(multiRaceMap)
				for inst1, vecInst := range multiRaceMap {
					//instPosition1 := config.Prog.Fset.Position(inst1.Pos())
					//str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)
					//fmt.Println("inst1: ", str1)
					for _, inst2 := range vecInst {
						//instPosition2 := config.Prog.Fset.Position(inst2.Pos())
						//str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
						//fmt.Println("inst2: ", str2)
						vecInst1Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst1.Parent())
						vecInst2Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst2.Parent())

						if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
							if vecInst1Goroutine[0] == vecInst2Goroutine[0] {
								//fmt.Println(vecInst1Goroutine[0].CreatFunction, vecInst2Goroutine[0].CreatFunction)
								continue
							} else {
								if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
									util.ReportGlobalRace(inst1, inst2, nil, noMutexGlobal.GlobalName, "NCom")
								}
							}
						} else { // case 2: a function was found in more than one goroutine
							// It will be realized as one stmt competing with oneself, or one stmt competing with others.
							// Classification: 	(1) Inst in function A is called by Goroutine1 and Goroutine2
							//					(2) Inst1 in functionA Inst2 in functionB

							// case 2.1 if the stmt is load || it is protected by mutex, we consider it is safe (1)A.a-B.a (2)A.b-B.b
							// vecInst(x)Goroutine: it represents that the goroutines that function can be found
							if len(vecInst1Goroutine) > 1 {
								if safe, msg := isInstLoadOrProtectedByMutex(inst1, noMutexGlobal); safe {
									fmt.Println(msg)
								} else {
									// according to msg, report the bug
								}
							}

							if len(vecInst2Goroutine) > 1 {
								if safe, msg := isInstLoadOrProtectedByMutex(inst2, noMutexGlobal); safe {
									fmt.Println(msg)
								} else {
									// according to msg, report the bug
								}
							}

							newMap := make(map[*derivationtree.Goroutine]*derivationtree.Goroutine)
							oldMaps = append(oldMaps, nil)
							boolReport := false
							// case 2.2 (1)A.a-B.b(A.b-B.a)
							for _, gor := range vecInst1Goroutine {
								for _, inGor := range vecInst2Goroutine {
									if gor != inGor {
										newMap[gor] = inGor
										for _, targetGoroutine := range oldMaps {
											if util.CompareTwoMaps(newMap, targetGoroutine) {
												boolReport = true
											}
										}
										if boolReport {
											if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
												util.ReportGlobalRace(inst1, inst2, nil, noMutexGlobal.GlobalName, "NCom")
											}
										}
										oldMaps = append(oldMaps, newMap)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 处理至少一处带有锁的情况
	for _, hasMutexField := range hasMutexGlobals {
		if OKToCheckGlobal(hasMutexField) == false {
			continue
		}
		for _, mutexs := range hasMutexField.Usage {
			if len(mutexs) > 0 {
				hasMutexField.NumLocked++
			} else {
				hasMutexField.NumNotLocked++
			}
		}
	}

	var buggyFields []*UsageOfGlobal
	for _, hasMutexField := range hasMutexGlobals {
		protected := float32(hasMutexField.NumLocked)
		unprotected := float32(hasMutexField.NumNotLocked)
		ratio := protected / (protected + unprotected)
		if ratio >= config.StructRatio && ratio < 1 {
			buggyFields = append(buggyFields, hasMutexField)
		}
	}

	// 检测没有加锁的部分是不是安全的， 通过判断是不是误报来筛选
	for _, buggyField := range buggyFields {
		for inst, mutexes := range buggyField.Usage {
			if len(mutexes) == 0 {
				if IsFalsePositive(inst) == true {
					buggyField.Usage[inst] = []string{"FP"}
					buggyField.NumNotLocked--
					buggyField.NumLocked++
				}
			}
		}
	}

	for _, buggyField := range buggyFields {
		for inst, mutexes := range buggyField.Usage {
			instPosition := config.Prog.Fset.Position(inst.Pos())
			str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
			buggyField.DebugUsage[str] = mutexes
		}
	}

	var refinedBuggyFields []*UsageOfGlobal
	for _, buggyField := range buggyFields {
		hasUnprotectedUsage := false
		for _, mutexes := range buggyField.Usage {
			if len(mutexes) == 0 {
				hasUnprotectedUsage = true
				break
			}
		}

		if hasUnprotectedUsage == false {
			continue
		}

		protected := float32(buggyField.NumLocked)
		unprotected := float32(buggyField.NumNotLocked)
		ratio := protected / (protected + unprotected)
		if ratio >= config.StructRatio && ratio < 1 {
			refinedBuggyFields = append(refinedBuggyFields, buggyField)
		}
	}

	for _, refinedBuggyField := range refinedBuggyFields {
		for inst, mutexes := range refinedBuggyField.Usage {
			instPosition := config.Prog.Fset.Position(inst.Pos())
			str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
			refinedBuggyField.DebugUsage[str] = mutexes
		}
	}

	for _, refinedBuggyField := range refinedBuggyFields {
		// 如果该 field 下的所有操作都是读操作，我们可以认为对于这个 field 不会发生数据竞争
		if isAllFieldUsageReading(refinedBuggyField.Usage, refinedBuggyField.GlobalName) {
			continue
		}

		var vecOpInst []ssa.Instruction
		multiRaceMap := make(map[ssa.Instruction][]ssa.Instruction)

		for inst, mutexes := range refinedBuggyField.Usage {
			vecOpInst = append(vecOpInst, inst)
			if len(mutexes) == 0 {
				if _, ok := inst.(*ssa.Store); ok {
					for ii := range refinedBuggyField.Usage {
						if ii != inst {
							multiRaceMap[inst] = append(multiRaceMap[inst], ii)
						}
					}
				}
			}
		}

		vecInst2NoDupleFns := util.VecFnForVecInst(vecOpInst)
		//	fmt.Println("enter 5")
		LCA2Paths, err := path.FindLowestCommonAncestor(vecInst2NoDupleFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
		//	fmt.Println("outer 5")
		//fmt.Println("global.checker: ", LCA2Paths)
		if LCA2Paths == nil || len(LCA2Paths) == 0 {
			continue
		}
		if err == path.LcaErrReachedMax {
			if config.BoolGiveUpWhenMaxLayerIsReached {
				continue
			}
		}
		//	fmt.Println("Global checker--")
		for inst1, vecInst := range multiRaceMap {
			for _, inst2 := range vecInst {
				vecInst1Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst1.Parent())
				vecInst2Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst2.Parent())

				if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
					if vecInst1Goroutine[0] == vecInst2Goroutine[0] {
						continue
					} else {
						if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
							util.ReportGlobalRace(inst1, inst2, nil, refinedBuggyField.GlobalName, "Com")
						}
					}
				} else { // case 2: a function was found in more than one goroutine
					// It will be realized as one stmt competing with oneself, or one stmt competing with others.
					// Classification: 	(1) Inst in function A is called by Goroutine1 and Goroutine2
					//					(2) Inst1 in functionA Inst2 in functionB

					// case 2.1 if the stmt is load || it is protected by mutex, we consider it is safe (1)A.a-B.a (2)A.b-B.b
					// vecInst(x)Goroutine: it represents that the goroutines that function can be found
					if len(vecInst1Goroutine) > 1 {
						if safe, msg := isInstLoadOrProtectedByMutex(inst1, refinedBuggyField); safe {
							fmt.Println(msg)
						} else {
							// according to msg, report the bug
						}
					}

					if len(vecInst2Goroutine) > 1 {
						if safe, msg := isInstLoadOrProtectedByMutex(inst2, refinedBuggyField); safe {
							fmt.Println(msg)
						} else {
							// according to msg, report the bug
						}
					}

					newMap := make(map[*derivationtree.Goroutine]*derivationtree.Goroutine)
					oldMaps = append(oldMaps, nil)
					boolReport := false
					// case 2.2 (1)A.a-B.b(A.b-B.a)
					for _, gor := range vecInst1Goroutine {
						for _, inGor := range vecInst2Goroutine {
							if gor != inGor {
								newMap[gor] = inGor
								for _, targetGoroutine := range oldMaps {
									if util.CompareTwoMaps(newMap, targetGoroutine) {
										boolReport = true
									}
								}
								if boolReport {
									if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
										util.ReportGlobalRace(inst1, inst2, nil, refinedBuggyField.GlobalName, "Com")
									}
								}
								oldMaps = append(oldMaps, newMap)
							}
						}
					}
				}
			}
		}
	}
}

func OKToCheckGlobal(field *UsageOfGlobal) (boolCheck bool) {
	boolCheck = false

	strChHash := field.GlobalName
	if _, checked := config.MapHashOfCheckedGlobal[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedGlobal[strChHash] = struct{}{}
	return
}
func filter(f1, f2 *ssa.Function) bool { //defer and Test
	f1Pos := util.PosFunc(f1)
	f2Pos := util.PosFunc(f2)
	f1Str, err := util.ReadFileLine(f1Pos.Filename, f1Pos.Line)
	if err != nil {
		return false
	}
	f2Str, err := util.ReadFileLine(f2Pos.Filename, f2Pos.Line)
	if err != nil {
		return false
	}
	if strings.Contains(f1Str, "(t *testing.T) ") && strings.Contains(f2Str, "defer func() {") {
		return true
	}
	if strings.Contains(f2Str, "(t *testing.T) ") && strings.Contains(f1Str, "defer func() {") {
		return true
	}
	return false
}
func hasDefer(inst ssa.Instruction) bool {

	instPos := util.PosInst(inst)
	instStr, err := util.ReadFileLine(instPos.Filename, instPos.Line)
	if err != nil {
		return false
	}
	if strings.Contains(instStr, "defer func() {") {
		return true
	} else {
		return false
	}
}

// findAncestorsTest 找到函数的Test（）根结点
func findAncestorsTest(fn *ssa.Function, depth int) []*callgraph.Node {

	startNode, ok := config.CallGraph.Nodes[fn]
	if !ok {
		return nil
	}
	ancestors := make([]*callgraph.Node, 0)
	queueN := []*callgraph.Node{startNode}
	visited := make(map[*callgraph.Node]bool)
	visited[startNode] = true

	//
	isTest := map[*ssa.Function]bool{}
	isTestFunc := func(f *ssa.Function) bool {
		if v, ok := isTest[f]; ok {
			return v
		}
		pos := util.PosFunc(f)
		str, err := util.ReadFileLine(pos.Filename, pos.Line)
		if err != nil {
			return false
		}
		if strings.Contains(str, "func Test") && strings.Contains(str, "(t *testing.T)") {
			isTest[f] = true
			return true
		}
		return false
	}

	for level := 0; level <= depth && len(queueN) > 0; level++ {
		next := make([]*callgraph.Node, 0)
		for _, node := range queueN {
			for _, edge := range node.In {
				caller := edge.Caller
				if !visited[caller] {
					visited[caller] = true
					if isTestFunc(caller.Func) {
						ancestors = append(ancestors, caller)
					} else {
						next = append(next, caller)
					}
				}
			}
		}
		queueN = next
	}

	return ancestors
}

func hasTParallel(f *ssa.Function) bool {
	pos := util.PosFunc(f)
	str, err := util.ReadFileLine(pos.Filename, pos.Line+1)
	if err != nil {
		return false
	}
	if strings.Contains(str, "t.Parallel()") {
		return true
	}
	return false
}

func isInit(f *ssa.Function) bool {
	pos := util.PosFunc(f)
	str, err := util.ReadFileLine(pos.Filename, pos.Line)
	if err != nil {
		return false
	}
	if strings.Contains(str, "func init() {") {
		return true
	}
	return false
}

func isLCA_OK(LCA map[*ssa.Function][]*path.EdgeChain, inst1, inst2 ssa.Instruction) bool {

	var f1, f2 bool

	for _, edgeChains := range LCA {
		for _, edgeChain := range edgeChains {
			for _, edge := range edgeChain.Chain {
				if edge.Callee.Func.Name() == inst1.Parent().Name() {
					f1 = true
				}
				if edge.Callee.Func.Name() == inst2.Parent().Name() {
					f2 = true
				}
			}
		}
	}
	if f1 && f2 {
		return true
	}
	return false
}
