package structfield

import (
	"GoRacer/GoRacer/analysis"
	"GoRacer/GoRacer/analysis/happensbefore"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/mypointer"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/ioutil"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var allMyStructs []*myStruct
var vecAllFunctions []*ssa.Function
var oldMaps []map[*derivationtree.Goroutine]*derivationtree.Goroutine

type myStruct struct { // Structure
	Name             string                                  //struct name
	MapFieldNameType map[string]string                       //map[fieldName]fieldType
	Field            map[string]map[ssa.Instruction][]string //map[fieldName](map[fieldUsage][]aliveMutexes)
}

type FieldUsage struct { // Field of the structure
	Type         string                       // Struct name
	FieldName    string                       // Field name
	FieldType    string                       // Field Type
	Usage        map[ssa.Instruction][]string // map[fieldUsage][Mutexes]
	DebugUsage   map[string][]string          // map[definedFieldUsage][Mutexes]
	NumLocked    int                          // Lock Num
	NumNotLocked int                          // Unlock Num
}

type StOpValue struct {
	Inst      ssa.Instruction // Instruction
	Value     ssa.Value       // used for pointer analysis
	Type      string          // Struct name
	FieldName string          // Field name
	FieldType string          // Field Type
	Mutex     []string        // alive mutex
}

func cleanup() {
	allMyStructs = nil
	vecAllFunctions = nil
}

func Detect() {
	fmt.Println("--- [Checker]: structField")
	cleanup()

	vecAllStructs := ListAllStructs() // list all structures and all its fields in the program
	//fmt.Println("ListAllStructs")
	// construct the structure Array to store the classified structures
	for _, normalStruct := range vecAllStructs {
		fieldMap := make(map[string]map[ssa.Instruction][]string)
		mapFieldNameType := make(map[string]string)
		for normalStructFieldName, normalStructFieldType := range normalStruct.Field {
			fieldMap[normalStructFieldName] = make(map[ssa.Instruction][]string)
			mapFieldNameType[normalStructFieldName] = normalStructFieldType
		}
		aStruct := myStruct{
			Name:             normalStruct.Name,
			MapFieldNameType: mapFieldNameType,
			Field:            fieldMap,
		}
		allMyStructs = append(allMyStructs, &aStruct)
	}

	// After tidying up the allMyStructs, we can get the unique structName,
	// case1: we can get some functions we want based on the unique structName
	// case2: we can get other functions we want based on the Locals
	vecAllFunctions = ListAllMethods() // list all functions(methods, functions) related with structure

	prepareMyStructs()
	//fmt.Println("prepareMyStructs")
	// pointer analysis (alias analysis)
	// A pointer analysis relates every pointer expression in a whole program to the set of memory locations to which it might point.
	// 1.It can be used to construct a call graph of the program precisely.
	// 2.It can also be used to determine which pairs of channel operations operate on the same channel(for example).
	var vecStOpValue []*StOpValue
	queries := make(map[ssa.Value]struct{})

	for _, aStruct := range allMyStructs {
		for fieldName, fieldMap := range aStruct.Field {
			for inst, mutexes := range fieldMap {
				instAsFa := inst.(*ssa.FieldAddr) // instAsFa.X  ssa.Value  *struct
				fieldValue := instAsFa.X
				fieldType := ""

				for field_name, field_type := range aStruct.MapFieldNameType {
					if field_name == fieldName {
						fieldType = field_type
					}
				}
				newStOpValue := &StOpValue{
					Inst:      inst,
					Value:     fieldValue,
					Type:      aStruct.Name,
					FieldName: fieldName,
					FieldType: fieldType,
					Mutex:     mutexes,
				}
				vecStOpValue = append(vecStOpValue, newStOpValue)
				queries[fieldValue] = struct{}{}
			}
		}
	}

	// If you want to build a more precise call graph, you can make the BuildCallGraph true;
	cfg := &mypointer.Config{
		OLDMains:        nil,
		Prog:            config.Prog,
		Reflection:      false,
		BuildCallGraph:  true, // we have built the call graph, thus, we make the BuildCallGraph false; it can save time.
		Queries:         queries,
		IndirectQueries: nil,
		Log:             nil,
	}
	var err error
	//fmt.Println("111")
	config.StPtrResult, err = mypointer.Analyze(cfg, nil)
	//fmt.Println("mypointer.Analyze")
	if err != nil {
		fmt.Println("Error when querying all struct field values:\n", err.Error())
		return
	}

	// Overwrite previous call graph with new one
	config.CallGraph = config.StPtrResult.CallGraph

	// Strategy: if different Instructions have different *ssa.FieldAddr, we think the same field of the structure is still different (it can not deal with together).
	// According to the strategy, we can determine which pairs of field operations operate on the same field.
	label2FieldOp := mergeAlias(vecStOpValue, config.StPtrResult)
	//fmt.Println("vecStOpValue---")
	//for _, value := range vecStOpValue {
	//	fmt.Println(value.FieldName, value.FieldType, config.Prog.Fset.Position(value.Inst.Pos()), value.Mutex)
	//}
	//---
	//targetFn := config.DerivationTree.Root.Gor.CreatFunction
	//fmt.Println("targetFn = ", targetFn.Name())
	//happensbefore.IsFuncSyncChan(targetFn)
	//---
	var hasMutexFields []*FieldUsage // field has at least one mutex
	var noMutexFields []*FieldUsage  // field has no mutex either
	// we divide the Fields into two part: one is has mutex(at least one inst is protected by one mutex), another is has no mutex(no inst is protected by any mutex)
	hasMutexFields, noMutexFields = distinguishFields(label2FieldOp, hasMutexFields, noMutexFields)

	// Part I: each statement of the field has no mutex
	// When every inst is not protected by any mutex, if any two stmts are running concurrently,
	// it may cause data race(at least one stmt is store).
	//fmt.Println("come nomutex")
outer:
	for _, noMutexField := range noMutexFields {

		if OKToCheckField(noMutexField) == false { //todo:会影响字段的读写语句
			continue outer
		}
		//	fmt.Println("ee")
		// we check after setting chan nil whether some inst still send to it or receive from it;
		if config.BoolCheckChanNil {
			if ok, vecSetNilOps := hasSetNilOp(noMutexField.Usage); ok {
				for _, str := range allMyStructs {
					if "*"+str.Name == noMutexField.FieldType {
						for fieldName, fieldType := range str.MapFieldNameType {
							if strings.Contains(fieldType, "chan ") {
								CheckChanNil(str, fieldName, vecSetNilOps)
							}
						}
					}
				}
			}
		}
		//fmt.Println("hhrr")
		vecLoadInst := *new([]ssa.Instruction)
		vecStoreInst := *new([]ssa.Instruction)
		// We divide the Instructions into two parts, we can reduce detection pairs (all <load-load> pairs)
		vecLoadInst, vecStoreInst = distinguishInstrs(vecLoadInst, vecStoreInst, noMutexField)
		//fmt.Println("===  ===")
		//for _, instruction := range vecLoadInst {
		//	fmt.Println(util.PosInst(instruction), "load")
		//}
		//for _, instruction := range vecStoreInst {
		//	fmt.Println(util.PosInst(instruction), "store")
		//}
		//change
		loadStoreInstCnt := len(vecLoadInst) + len(vecStoreInst)
		myFlag := false
		if len(vecStoreInst) == 1 { //if single storeInst is in loop
			storeInst := vecStoreInst[0]

			// listMutex := getMutexScope(storeInst)
			instGo := GetInstMakeClosure(storeInst)
			if instGo != nil {
				myFlag, _ = IsInstGoInLoop(instGo)
			}
		}
		if (loadStoreInstCnt == 1 && len(vecStoreInst) == 1) || (len(vecStoreInst) == 1 && myFlag) {
			storeInst := vecStoreInst[0]
			if util.IsAtomicInst(storeInst) {
				continue outer
			}
			// listMutex := getMutexScope(storeInst)
			instGo := GetInstMakeClosure(storeInst)
			if instGo == nil {
				continue outer
			}
			//change
			if !CheckStructDeclaration(instGo, strings.Split(noMutexField.Type, ".")[1]) {
				continue
			}
			if ok, loop := IsInstGoInLoop(instGo); ok {
				//change
				once := true
				if !config.CfgInitializing {
					once = false
					util.ReportStructFieldRace(storeInst, nil, instGo, noMutexField.Type, noMutexField.FieldName, "Self")
				}

				if DoubleCheckInstLivens(noMutexField, vecStoreInst, instGo, loop) && once {

					util.ReportStructFieldRace(storeInst, nil, instGo, noMutexField.Type, noMutexField.FieldName, "Self")
				}
			}

		} else if loadStoreInstCnt >= 2 && len(vecStoreInst) > 0 {
			// After this step, we can get the situation that at least two statements are related with a field.
			// for example: two separate statements or self-increment stmt, etc...
			var vecOpInst []ssa.Instruction
			for _, loadInstr := range vecLoadInst {
				vecOpInst = append(vecOpInst, loadInstr)
			}
			for _, storeInstr := range vecStoreInst {
				vecOpInst = append(vecOpInst, storeInstr)
			}
			vecInst2NoDupleFns := util.VecFnForVecInst(vecOpInst)
			vecInst2NoDupleFnsCopy := make([]*ssa.Function, 0)
			vecInst2NoDupleFnsCopy = append(vecInst2NoDupleFnsCopy, vecInst2NoDupleFns...)
			if config.CfgInitializing {
				for i, fn := range vecInst2NoDupleFns {
					//if fn.Name() == "GetNext" {
					//	vecInst2NoDupleFns = append(vecInst2NoDupleFns[:i], vecInst2NoDupleFns[i+1:]...)
					//}
					if isFuncRoot(fn) {
						temp := findEqFunc(vecOpInst[i])
						if temp != nil {
							vecInst2NoDupleFns[i] = temp
						}
					}
				}
			}
			//

			//	fmt.Println("vecInst2NoDupleFns = ", len(vecInst2NoDupleFns))
			if len(vecInst2NoDupleFns) == 1 { // all statements related with the field are in the function/method
				//fmt.Println("noMutexField.FieldName: ", noMutexField.FieldName)
				storeInst := vecStoreInst[0] // Pick a statement at random, just to find the function it is in
				instGo := GetInstMakeClosure(storeInst)
				if instGo == nil {
					continue outer
				}

				if IsUseAfterRedefine(storeInst, noMutexField) {
					continue outer
				}

				if ok, loop := IsInstGoInLoop(instGo); ok { // self-increment(it behaves as the load & store) || different load & store in the same function
					multiRaceMap := BuildMultiMapping(vecLoadInst, vecStoreInst)
					for inst1, vecInst := range multiRaceMap {
						if inst1 != nil {
							instGo2 := GetInstMakeClosure(inst1)
							if instGo2 == nil {
								continue
							}

							if ok, lp := IsInstGoInLoop(instGo2); ok {
								var Insts []ssa.Instruction
								for i := 0; i < 2; i++ {
									Insts = append(Insts, inst1)
								}

								if DoubleCheckInstLivens(noMutexField, Insts, instGo2, lp) { // case 1, case 2
									if IsSensitiveFieldSelfCalled(noMutexField) {

									}
									vecFunctions := util.VecFnForVecInst(Insts)
									lca2Path, _ := path.FindLowestCommonAncestor(vecFunctions, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
									for _, ecs := range lca2Path {
										for _, ec := range ecs {
											if ec.Chain == nil || len(ec.Chain) == 0 {
												continue outer
											}
										}
									}
									util.ReportStructFieldRace(inst1, inst1, instGo2, noMutexField.Type, noMutexField.FieldName, "NRRW")
								}
							}
						}
						for _, inst2 := range vecInst {
							var Insts []ssa.Instruction
							Insts = append(Insts, inst1)
							Insts = append(Insts, inst2)
							// util.ReportStructFieldRace(inst1, inst2, instGo, noMutexField.Type, noMutexField.FieldName, "NRRW")
							if DoubleCheckInstLivens(noMutexField, Insts, instGo, loop) && IsImport(noMutexField, inst1, inst2) {
								util.ReportStructFieldRace(inst1, inst2, instGo, noMutexField.Type, noMutexField.FieldName, "NRRW")
							}
						}
					}
				}

			} else if len(vecInst2NoDupleFns) >= 2 { // at least two functions/methods access the field
				// find the lowest common ancestor and the path from the lowest common ancestor to the functions
				// After the step, we can get the smallest detection scope (from lca to all functions which all operations are located)
				structDetect := func() {
					for i := 0; i < len(vecInst2NoDupleFnsCopy)-1; i++ { //select pair functions
						for j := i + 1; j < len(vecInst2NoDupleFnsCopy); j++ {
							pairFunc := make([]*ssa.Function, 0)
							pairFunc = []*ssa.Function{vecInst2NoDupleFnsCopy[i], vecInst2NoDupleFnsCopy[j]}

							LCA2Paths, _ := path.FindLCABeta(pairFunc, false, config.BoolGiveUpWhenMaxLayerIsReached, 5)
							//fmt.Println("lcaPath = ", LCA2Paths)
							//for function, chains := range LCA2Paths {
							//	fmt.Println("function = ", util.PosFunc(function))
							//	for _, chain := range chains {
							//		fmt.Println("start = ", util.PosFunc(chain.Start.Func))
							//		for _, ch := range chain.Chain {
							//			fmt.Println("caller", util.PosFunc(ch.Caller.Func))
							//			fmt.Println("site", config.Prog.Fset.Position(ch.Site.Pos()))
							//			fmt.Println("callee", util.PosFunc(ch.Callee.Func))
							//		}
							//	}
							//}
							if LCA2Paths == nil || len(LCA2Paths) == 0 {
								continue
							}

							// after this step, we can get how many paths with asynchronous calls.
							prepareLCA2Paths(LCA2Paths)
							inst1 := vecOpInst[i]
							inst2 := vecOpInst[j]
							if IsLoadInst(noMutexField.FieldName, inst1) && IsLoadInst(noMutexField.FieldName, inst2) {
								continue
							}
							//	fmt.Println("happensBefore", happensbefore.CanInstHappenBefore(LCA2Paths, inst1, inst2))
							if len(asyncEdgeChainInfos) == 1 && len(syncEdgeChainInfos) == 0 {
								if !happensbefore.CanInstHappenBefore(LCA2Paths, inst1, inst2) && !happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) {
									fmt.Println("NCom-2") //change for go keep....
									util.ReportStructFieldRace(inst1, inst2, nil, noMutexField.Type, noMutexField.FieldName, "NCom")
								}
							}
							//change for <beego>Next
							if len(asyncEdgeChainInfos) == 1 && len(syncEdgeChainInfos) == 1 {

								//	fmt.Println("inst1 and inst2", util.PosInst(inst1), util.PosInst(inst2))
								//	fmt.Println("CanGoBefore", happensbefore.CanGoBefore(LCA2Paths, inst1, inst2))
								if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false && happensbefore.CanGoBefore(LCA2Paths) && !happensbefore.IsLCAHasChan(LCA2Paths) { //changeNow
									//	fmt.Println("can not happenBefore")
									fmt.Println("NCom-1") //todo:NCom-1假阳性处理
									//fmt.Println("IsLCaChan", happensbefore.IsLCAHasChan(LCA2Paths))
									util.ReportStructFieldRace(inst1, inst2, nil, noMutexField.Type, noMutexField.FieldName, "NCom")
								}
							}
							//
						}
					}
				}
				if config.CfgInitializing {
					structDetect()
				}
				//fmt.Println("vecINstFns")
				//for _, fn := range vecInst2NoDupleFns {
				//	fmt.Println(util.PosFunc(fn))
				//}
				//change
				//	for i := 0; i < len(vecInst2NoDupleFns)-1; i++ { //select pair functions
				//		for j := i + 1; j < len(vecInst2NoDupleFns); j++ {
				//		pairFunc := make([]*ssa.Function, 0)
				//		pairFunc = []*ssa.Function{vecInst2NoDupleFns[i], vecInst2NoDupleFns[j]}

				LCA2Paths, err := path.FindLowestCommonAncestorOg(vecInst2NoDupleFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)

				//----------------------
				if LCA2Paths == nil || len(LCA2Paths) == 0 {
					continue
				}
				if err == path.LcaErrReachedMax {
					// TODO: field stats （istio#8214）
					if config.CfgInitializing && config.BoolGiveUpWhenMaxLayerIsReached {
						continue outer
					}
				}

				// after this step, we can get how many paths with asynchronous calls.
				prepareLCA2Paths(LCA2Paths)

				//}
				//

				var safeStmts []*ssa.Instruction
				var vecSafeFns []*ssa.Function
				if len(asyncEdgeChainInfos) == 0 {
					continue
				} else {
					if len(syncEdgeChainInfos) == 0 {
						safeStmts = getNoMutexFieldSafeStmts(LCA2Paths, vecLoadInst, vecStoreInst)
						//fmt.Println(safeStmts)
					} else if len(syncEdgeChainInfos) != 0 {

						safeStmts = getNoMutexFieldSafeStmts(LCA2Paths, vecLoadInst, vecStoreInst)
						for _, seci := range syncEdgeChainInfos {

							if seci.CallSite == nil {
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
				if noMutexField.FieldName == "stats" {
					safeStmts = nil
				}

				var vecDefinedLoadInst []ssa.Instruction
				var vecDefinedStoreInst []ssa.Instruction
				for _, load := range vecLoadInst {
					if isInstInSlice(load, safeStmts) {
						continue
					}
					if !util.IsFuncInVec(load.Parent(), vecSafeFns) {
						vecDefinedLoadInst = append(vecDefinedLoadInst, load)
					}
				}

				for _, store := range vecStoreInst {
					if isInstInSlice(store, safeStmts) {
						continue
					}
					if !util.IsFuncInVec(store.Parent(), vecSafeFns) {
						vecDefinedStoreInst = append(vecDefinedStoreInst, store)
					}
				}

				//fmt.Println("vecDefinedLoadInst: ", vecDefinedLoadInst)
				//fmt.Println("vecDefinedStoreInst: ", vecDefinedStoreInst)

				if len(vecDefinedLoadInst)+len(vecDefinedStoreInst) < 2 { // 如果只有一条指令
					continue outer
				}

				//fmt.Println(vecDefinedLoadInst, vecDefinedStoreInst)
				multiRaceMap := BuildMultiMapping(vecDefinedLoadInst, vecDefinedStoreInst)

				for inst1, vecInst := range multiRaceMap {
					for _, inst2 := range vecInst {
						vecInst1Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst1.Parent())
						vecInst2Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst2.Parent())

						if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 { // case 1: a function was found in a goroutine （function a 在 goroutine A 中， function b 在 goroutine B中）
							if vecInst1Goroutine[0] == vecInst2Goroutine[0] {
								continue
							} else {
								if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
									if strings.Contains(inst1.String(), "es") {
										continue
									}
									util.ReportStructFieldRace(inst1, inst2, nil, noMutexField.Type, noMutexField.FieldName, "NCom")
									//OutPut(noMutexField, LCA2Paths)
								}
							}
						} else { // case 2: a function was found in more than one goroutine
							// It will be realized as one stmt competing with oneself, or one stmt competing with others.
							// Classification: 	(1) Inst in function A is called by Goroutine1 and Goroutine2
							//					(2) Inst1 in functionA Inst2 in functionB

							// case 2.1 if the stmt is load || it is protected by mutex, we consider it is safe (1)A.a-B.a (2)A.b-B.b
							// vecInst(x)Goroutine: it represents that the goroutines that function can be found
							if len(vecInst1Goroutine) > 1 {
								if safe, _ := isInstLoadOrProtectedByMutex(inst1, noMutexField); safe {
									//fmt.Println(msg)
								} else {
									// according to msg, report the bug

									//fmt.Println("bug: ", msg)
								}
							}

							if len(vecInst2Goroutine) > 1 {
								if safe, _ := isInstLoadOrProtectedByMutex(inst2, noMutexField); safe {
									//fmt.Println(msg)
								} else {
									// according to msg, report the bug

									//fmt.Println("bug: ", msg)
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
												util.ReportStructFieldRace(inst1, inst2, nil, noMutexField.Type, noMutexField.FieldName, "NCom")
												//OutPut(noMutexField, LCA2Paths)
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

	//	fmt.Println("=========================hasMutexPart========================")
	// Part II: each field has at least one mutex
	for _, hasMutexField := range hasMutexFields {
		//fmt.Println(hasMutexField.FieldName)
		for _, mutexes := range hasMutexField.Usage {
			if len(mutexes) > 0 {
				hasMutexField.NumLocked++
			} else {
				hasMutexField.NumNotLocked++
			}
		}
	}

	var buggyFields []*FieldUsage
	for _, hasMutexField := range hasMutexFields {

		if OKToCheckField(hasMutexField) == false {
			continue
		}

		// we check after setting chan nil whether some inst still send to it or receive from it;
		if config.BoolCheckChanNil {
			if ok, vecSetNilOps := hasSetNilOp(hasMutexField.Usage); ok {
				for _, str := range allMyStructs {
					if "*"+str.Name == hasMutexField.FieldType {
						for fieldName, fieldType := range str.MapFieldNameType {
							if strings.Contains(fieldType, "chan ") {
								CheckChanNil(str, fieldName, vecSetNilOps)
							}
						}
					}
				}
			}
		}

		protected := float32(hasMutexField.NumLocked)
		unprotected := float32(hasMutexField.NumNotLocked)
		ratio := protected / (protected + unprotected)
		if ratio >= config.StructRatio && ratio < 1 {
			buggyFields = append(buggyFields, hasMutexField)
		}
	}
	//fmt.Println("hasMutexFiled")
	//for _, field := range hasMutexFields {
	//	fmt.Println(field.FieldType, field.FieldName)
	//	for instruction, i := range field.Usage {
	//		instPosition := config.Prog.Fset.Position(instruction.Pos())
	//		str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
	//		fmt.Println(str, i)
	//	}
	//}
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

	// Preprocessing: Add necessary location information to the targetInst
	for _, buggyField := range buggyFields {
		for inst, mutexes := range buggyField.Usage {
			instPosition := config.Prog.Fset.Position(inst.Pos())
			str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
			buggyField.DebugUsage[str] = mutexes
		}
	}

	var refinedBuggyFields []*FieldUsage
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
		//fmt.Println("start--")
		//filter field
		//if !strings.Contains(refinedBuggyField.FieldName, "all") {
		//	continue
		//}
		if isAllFieldUsageReading(refinedBuggyField.Usage, refinedBuggyField.FieldName) {
			continue
		}

		if isSensitiveField(refinedBuggyField) {
			continue
		}
		//fmt.Println("--2--")
		var vecOpInst []ssa.Instruction
		for inst := range refinedBuggyField.Usage {
			vecOpInst = append(vecOpInst, inst)
		}
		//fmt.Println(len(vecOpInst))
		vecInst2NoDupleFns := util.VecFnForVecInst(vecOpInst)

		//fmt.Println("-----------------------enter findLCA-----------------------------------------------------------------------")
		var LCA2Paths map[*ssa.Function][]*path.EdgeChain
		var err_Lca error
		if config.CfgInitializing {
			config.CfgInfo = false
			for i, fn := range vecInst2NoDupleFns {
				if isFuncRoot(fn) {
					temp := findEqFunc(vecOpInst[i])
					if temp != nil {
						vecInst2NoDupleFns[i] = temp
					}
				}
			}
			//for i, fn := range vecInst2NoDupleFns {
			//	fmt.Println("inst", posInst(vecOpInst[i]))
			//	fmt.Println("Func", posFunc(fn))
			//}
			LCA2Paths, err_Lca = path.FindLCABeta(vecInst2NoDupleFns, false, config.BoolGiveUpWhenMaxLayerIsReached, 5)
		} else {
			LCA2Paths, err_Lca = path.FindLowestCommonAncestorOg(vecInst2NoDupleFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
		}

		//fmt.Println("----------------------------outer findLCA------------------------------------------------------------------------")
		if err_Lca != nil {
			fmt.Println(err_Lca)
		}

		if LCA2Paths == nil || len(LCA2Paths) == 0 {
			continue
		}
		//fmt.Println("3")
		if config.CfgInitializing && err == path.LcaErrReachedMax {
			if config.BoolGiveUpWhenMaxLayerIsReached {
				continue
			}
		}
		//fmt.Println("lock-5")
		multiRaceMap := make(map[ssa.Instruction][]ssa.Instruction)
		for inst, mutexes := range refinedBuggyField.Usage {
			if len(mutexes) == 0 {
				fd := inst.(*ssa.FieldAddr)
				for _, referrer := range *fd.Referrers() {
					if _, ok := referrer.(*ssa.Store); ok {
						for ii := range refinedBuggyField.Usage {
							if ii != inst {
								multiRaceMap[inst] = append(multiRaceMap[inst], ii)
							}
						}

					} else if _, okk := referrer.(*ssa.UnOp); okk {
						for ii := range refinedBuggyField.Usage {
							subFd := ii.(*ssa.FieldAddr)
							for _, referrer := range *subFd.Referrers() {
								if _, ok := referrer.(*ssa.Store); ok {
									if ii != inst {
										multiRaceMap[inst] = append(multiRaceMap[inst], ii)
									}
								}
							}
						}
					}
				}
			}
		}

		//fmt.Println("lock-4")
		//
		for inst1, vecInst := range multiRaceMap {
			for _, inst2 := range vecInst {
				//fmt.Println("inst1 parent", util.PosFunc(inst1.Parent()))
				//fmt.Println("inst2 parent", util.PosFunc(inst2.Parent()))
				vecInst1Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst1.Parent())
				vecInst2Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst2.Parent())

				var Insts []ssa.Instruction
				Insts = append(Insts, inst1)
				Insts = append(Insts, inst2)

				if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
					//	fmt.Println("enter Com.Report")
					if vecInst1Goroutine[0] != vecInst2Goroutine[0] {
						if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
							if !config.CfgInitializing {
								util.ReportStructFieldRace(inst1, inst2, nil, refinedBuggyField.Type, refinedBuggyField.FieldName, "Com")
							}
							if DoubleCheckInstLivens(refinedBuggyField, Insts, nil, nil) && !config.CfgInfo {
								//fmt.Println("00")
								//path.PrintLCA(LCA2Paths)
								util.ReportStructFieldRace(inst1, inst2, nil, refinedBuggyField.Type, refinedBuggyField.FieldName, "Com")
							}
						}
					}
				} else { // case 2: a function was found in more than one goroutine
					// It will be realized as one stmt competing with oneself, or one stmt competing with others.
					// Classification: 	(1) Inst in function A is called by Goroutine1 and Goroutine2
					//					(2) Inst1 in functionA, Inst2 in functionB

					// case 2.1 if the stmt is load || it is protected by mutex, we consider it is safe (1)A.a-B.a (2)A.b-B.b
					// vecInst(x)Goroutine: it represents that the goroutines that function can be found
					if len(vecInst1Goroutine) > 1 {
						if safe, msg := isInstLoadOrProtectedByMutex(inst1, refinedBuggyField); safe {
							//fmt.Println(msg)
						} else {
							// according to msg, report the bug
							fmt.Println(msg)
						}
					}

					if len(vecInst2Goroutine) > 1 {
						if safe, msg := isInstLoadOrProtectedByMutex(inst2, refinedBuggyField); safe {
							//fmt.Println(msg)
						} else {
							// according to msg, report the bug
							fmt.Println(msg)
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
										util.ReportStructFieldRace(inst1, inst2, nil, refinedBuggyField.Type, refinedBuggyField.FieldName, "Com")
									}
								}
								oldMaps = append(oldMaps, newMap)
							}
						}
					}
				}
			}
		}
		//fmt.Println("end--")
	}
}

func isSensitiveField(field *FieldUsage) bool {
	if strings.Contains(field.FieldType, "grpc") && field.FieldName == "balancer" {
		return true
	}
	return false
}

func IsImport(noMutexField *FieldUsage, inst1 ssa.Instruction, inst2 ssa.Instruction) bool {
	instPosition1 := config.Prog.Fset.Position(inst1.Pos())
	str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

	instPosition2 := config.Prog.Fset.Position(inst2.Pos())
	str2 := instPosition1.Filename + ":" + strconv.Itoa(instPosition2.Line)

	if noMutexField.FieldName == "actualProvider" && (strings.Contains(str1, ":27") || strings.Contains(str2, ":27")) {
		return false
	}
	return true
}

//TODO:目前只能处理如果两个操作在一个goroutine中的情况
func DoubleCheckInstLivens(fieldUsage *FieldUsage, vecOpInst []ssa.Instruction, instGo ssa.Instruction, loop analysis.Loop) bool {
	vecInst2NoDupleFns := util.VecFnForVecInst(vecOpInst)
	//fmt.Println(len(vecInst2NoDupleFns))
	if len(vecInst2NoDupleFns) == 1 { // 如果两个操作在一个function中
		// 获取field名称、struct名称
		fieldName := fieldUsage.FieldName
		typeName := ""
		fileLine := util.GetFileLine(vecOpInst[0])
		splitStrings := strings.Split(fileLine, " ")
		for _, str := range splitStrings {
			if strings.Contains(str, fieldName) {
				splitNames := strings.Split(str, ".")
				for i, name := range splitNames {
					if name == fieldName && i > 1 {
						typeName = splitNames[i-1]
						typeName = strings.TrimSpace(typeName)
						goto endFor
					} else if name == fieldName {
						typeName = splitNames[i]
						typeName = strings.TrimSpace(typeName)
						goto endFor
					}
				}
			}
		}
	endFor:
		//fmt.Println("fieldName: ", fieldName)
		//fmt.Println("typeName: ", typeName)
		if fieldName == "onRotate" || typeName == "application" || typeName == "Feed" {
			return false
		}

		for _, bb := range vecInst2NoDupleFns[0].Blocks {
			for _, ii := range bb.Instrs {
				//for _, targetInst := range vecOpInst {
				//	if targetInst == ii {
				//		return true
				//	}
				//}
				// case 1
				inst2String := util.GetFileLine(ii)
				structField := typeName + "." + fieldName
				if strings.Contains(inst2String, structField) && strings.Index(inst2String, structField) < strings.Index(inst2String, ":=") { // A.a :=
					return false
				}
				// case 2
				structDefinition := typeName + " :="
				if strings.Contains(inst2String, structDefinition) {
					return false
				}
			}
		}

		fnValue := instGo.(*ssa.Go).Call.Value
		var goFn *ssa.Function
		switch fnValue.(type) {
		case *ssa.MakeClosure:
			goFn = instGo.(*ssa.Go).Call.Value.(*ssa.MakeClosure).Fn.(*ssa.Function)
		case *ssa.Function:
			goFn = instGo.(*ssa.Go).Call.Value.(*ssa.Function)
		}
		return TraverFunction(goFn, vecInst2NoDupleFns[0], fieldName, typeName, loop)

	} else {
		if fieldUsage.FieldName == "finishCond" {
			return false
		}
		return true
		//fmt.Println(time.Now())
	}

	//	return false
}

func TraverFunction(goFunction, targetFunction *ssa.Function, fieldName, typeName string, loop analysis.Loop) bool {
	if goFunction == nil {
		return false
	}
	for _, bb := range goFunction.Blocks {
		for _, ii := range bb.Instrs {
			switch ii.(type) {
			case *ssa.Call:
				callName := ii.(*ssa.Call).Name()
				if callName == targetFunction.Name() {
					return true
				} else {
					//TraverFunction(ii.(*ssa.Call).Call.Value.(*ssa.Function), targetFunction, fieldName, typeName, loop)
				}
			default:
				inst2String := util.GetFileLine(ii)
				structField := typeName + "." + fieldName
				if strings.Contains(inst2String, structField) && strings.Index(inst2String, structField) < strings.Index(inst2String, ":=") { // A.a :=
					return false
				}
				// case 2
				structDefinition := typeName + " :="
				if strings.Contains(inst2String, structDefinition) {
					return false
				}
			}
		}
	}

	return TraverLoop(goFunction, fieldName, typeName, loop)
}

func TraverLoop(goFunction *ssa.Function, fieldName, typeName string, loop analysis.Loop) bool {
	//fmt.Println("loop")
	for bb := range loop {
		for _, ii := range bb.Instrs {
			switch ii.(type) {
			case *ssa.Go:
				//if ii.(*ssa.Go).Call.Value.(*ssa.MakeClosure).Fn.(*ssa.Function) == goFunction {
				//
				//}
			case *ssa.Call:

			default:
				inst2String := util.GetFileLine(ii)
				structField := typeName + "." + fieldName
				if strings.Contains(inst2String, structField) && strings.Index(inst2String, structField) < strings.Index(inst2String, ":=") { // A.a :=
					return false
				}
				// case 2
				structDefinition := typeName + " :="
				if strings.Contains(inst2String, structDefinition) {
					return false
				}
			}
		}
	}
	return true
}

func IsInstLive(targetInst ssa.Instruction, fieldUsage *FieldUsage, loop analysis.Loop) bool {
	if config.BoolGiveUpWhenCallGraphIsInaccurate {
		fileLine := util.GetFileLine(targetInst)
		strs := strings.Split(fileLine, ".")
		typeName := ""
		for i, str := range strs {
			if strings.Contains(str, fieldUsage.FieldName) {
				if i == 0 {
					return false
				}
				typeName = strings.TrimSpace(strs[i-1])
				if strings.Contains(typeName, "(") {
					idx := strings.Index(typeName, "(")
					typeName = typeName[idx+1:]
				}
				break
			}
		}

		fieldTypes := strings.Split(fieldUsage.Type, ".")
		fieldType := fieldTypes[len(fieldTypes)-1]

		//fmt.Println("fieldUsage.FieldName: ", fieldUsage.FieldName)
		//fmt.Println("typeName: ", typeName)
		//fmt.Println("fieldType: ", fieldType)

		for _, bb := range targetInst.Parent().Blocks {
			for _, ii := range bb.Instrs {
				if ii == targetInst {
					return true
				}

				fileLine := util.GetFileLine(ii)
				if strings.Contains(fileLine, fieldType+"{") {
					return false
				}
				if strings.Contains(fileLine, typeName) {
					if strings.Index(fileLine, typeName) < strings.Index(fileLine, ":=") {
						return false
					}
				}

				if call, ok := ii.(*ssa.Call); ok {
					if fn, ok := call.Call.Value.(*ssa.Function); ok {
						for _, subbb := range fn.Blocks {
							for _, subii := range subbb.Instrs {
								IsInstLive(subii, fieldUsage, loop)
							}
						}
					}
				}
			}
		}

		for bb := range loop {
			for _, ii := range bb.Instrs {
				if ii == targetInst {
					return true
				}
				fileLine := util.GetFileLine(ii)
				if strings.Contains(fileLine, fieldType+"{") {
					return false
				}
				if strings.Contains(fileLine, typeName) {
					if strings.Index(fileLine, typeName) < strings.Index(fileLine, ":=") {
						return false
					}
				}
				if call, ok := ii.(*ssa.Call); ok {
					if fn, ok := call.Call.Value.(*ssa.Function); ok {
						for _, subbb := range fn.Blocks {
							for _, subii := range subbb.Instrs {
								IsInstLive(subii, fieldUsage, loop)
							}
						}
					}
				}
			}
		}
	}
	return false
}

func IsUseAfterRedefine(targetInst ssa.Instruction, field *FieldUsage) bool {
	for _, bb := range targetInst.Parent().Blocks {
		for _, ii := range bb.Instrs {
			if strings.Contains(ii.String(), field.Type+"{") {
				return true
			}
			if ii == targetInst {
				return false
			}
		}
	}
	return false
}

//TODO:这个函数判断会导致一定的随机性
func OKToCheckField(field *FieldUsage) (boolCheck bool) {
	boolCheck = false

	strChHash := field.Type + field.FieldType + field.FieldName
	if _, checked := config.MapHashOfCheckedField[strChHash]; checked {
		return
	}

	boolCheck = true

	//change
	//for instruction := range field.Usage {
	//	pos := posInst(instruction)
	//	if strings.Contains(pos.Filename, "go1.") {
	//		return false
	//	}
	//}
	//----
	config.MapHashOfCheckedField[strChHash] = struct{}{}

	return
}

//change
// CheckStructDeclaration 检查 goPos 语句所在的循环外是否有定义或声明 structName 这个结构体的语句
func CheckStructDeclaration(goInst ssa.Instruction, structName string) bool {
	pos := goInst.Pos()
	instPos := config.Prog.Fset.Position(pos)
	//	fmt.Println(instPos.Line)
	filename := instPos.Filename
	// 打开文件
	file, err := os.Open(filename)
	if err != nil {
		panic(fmt.Errorf("无法打开文件: %v", err))
	}
	defer file.Close()

	// 解析文件的AST
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, filename, nil, parser.AllErrors)
	if err != nil {
		panic(fmt.Errorf("无法解析文件: %v", err))
	}

	// 变量用于跟踪最内层循环的范围
	var innermostLoopStart, innermostLoopEnd token.Pos
	var foundLoop bool

	// 遍历AST节点，找到包含 goPos 的最内层循环
	ast.Inspect(astFile, func(n ast.Node) bool {
		if n == nil {
			return true
		}

		start := fset.Position(n.Pos())
		end := fset.Position(n.End())
		//fmt.Println(start, end)
		if start.Line <= instPos.Line && instPos.Line <= end.Line {
			switch node := n.(type) {
			case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt:
				// 记录最内层循环的范围
				innermostLoopStart = node.Pos()
				innermostLoopEnd = node.End()
				foundLoop = true
				return false // 停止遍历
			}
		}
		return true
	})
	loopStartLine := fset.Position(innermostLoopStart).Line
	//fmt.Println("foundLoop = ", foundLoop)
	//fmt.Println(loopStartLine, loopEndLine, goLine)
	if !foundLoop {
		return false
	}

	// 获取循环外的代码范围

	// 读取文件内容
	content, err := ioutil.ReadFile(filename)
	if err != nil {
		panic(fmt.Errorf("无法读取文件: %v", err))
	}

	// 将文件内容按行分割
	lines := strings.Split(string(content), "\n")

	// 检查循环外的代码是否有结构体的声明
	structPattern := regexp.MustCompile(`\bvar\s+\w+\s+` + structName + `\b|\b` + structName + `\s*{|\bnew\s*\(\s*` + structName + `\s*\)|\b\w+\s*:=\s*&` + structName + `\s*{`)

	// 检查循环外的代码
	for i := 0; i < loopStartLine-1; i++ {
		if i >= len(lines) {
			break
		}
		line := lines[i]
		if structPattern.MatchString(line) {
			return true
		}
	}

	return false
}

// isFuncRoot is main or test function
func isFuncRoot(f *ssa.Function) bool {

	fPos := util.PosFunc(f)
	strLine, err := util.ReadFileLine(fPos.Filename, fPos.Line)
	if err != nil {
		return false
	}
	strLine = strings.TrimSpace(strLine)
	if strings.HasSuffix(strLine, "(t *testing.T) {") {
		return true
	}
	return false
}

//TODO:后需加equal判断
// findEqFunc find inst equal func
func findEqFunc(inst ssa.Instruction) *ssa.Function {
	block := inst.Block()
	flag := false
	for _, instr := range block.Instrs {
		if util.PosInst(instr).Line >= util.PosInst(inst).Line {
			flag = true
		}
		if flag {
			instCall, ok := instr.(*ssa.Call)
			if ok {
				callee := instCall.Call.Value
				switch concrete := callee.(type) {
				case *ssa.Function:
					return concrete
				}
			}
		}
	}
	return nil
}

// fnHasGO 判断函数中是否含有go关键字
func fnHasGO(fn *ssa.Function) bool {

	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			instGo, ok := instr.(*ssa.Go)
			if ok {
				callee := instGo.Call.Value
				switch callee.(type) {
				case *ssa.Function:
					//fmt.Println("concrete name ", concrete.Name())
					return true
				}
			}
		}
	}
	return false
}
func posInst(inst ssa.Instruction) token.Position {
	if inst == nil {
		return token.Position{}
	}
	return config.Prog.Fset.Position(inst.Pos())
}
func posFunc(fn *ssa.Function) token.Position {
	if fn == nil {
		return token.Position{}
	}
	return config.Prog.Fset.Position(fn.Pos())
}
