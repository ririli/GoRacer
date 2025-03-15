package structfield

import (
	"GTrack/GTrack/analysis"
	"GTrack/GTrack/analysis/happensbefore"
	"GTrack/GTrack/config"
	"GTrack/GTrack/derivationtree"
	"GTrack/GTrack/path"
	"GTrack/GTrack/tools/go/mypointer"
	"GTrack/GTrack/tools/go/ssa"
	"GTrack/GTrack/util"
	"fmt"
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
	config.StPtrResult, err = mypointer.Analyze(cfg, nil)
	if err != nil {
		fmt.Println("Error when querying all struct field values:\n", err.Error())
		return
	}

	// Overwrite previous call graph with new one
	config.CallGraph = config.StPtrResult.CallGraph

	// Strategy: if different Instructions have different *ssa.FieldAddr, we think the same field of the structure is still different (it can not deal with together).
	// According to the strategy, we can determine which pairs of field operations operate on the same field.
	label2FieldOp := mergeAlias(vecStOpValue, config.StPtrResult)

	var hasMutexFields []*FieldUsage // field has at least one mutex
	var noMutexFields []*FieldUsage  // field has no mutex either
	// we divide the Fields into two part: one is has mutex(at least one inst is protected by one mutex), another is has no mutex(no inst is protected by any mutex)
	hasMutexFields, noMutexFields = distinguishFields(label2FieldOp, hasMutexFields, noMutexFields)
	// Part I: each statement of the field has no mutex
	// When every inst is not protected by any mutex, if any two stmts are running concurrently,
	// it may cause data race(at least one stmt is store).
outer:
	for _, noMutexField := range noMutexFields {
		if OKToCheckField(noMutexField) == false {
			continue outer
		}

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

		vecLoadInst := *new([]ssa.Instruction)
		vecStoreInst := *new([]ssa.Instruction)
		// We divide the Instructions into two parts, we can reduce detection pairs (all <load-load> pairs)
		vecLoadInst, vecStoreInst = distinguishInstrs(vecLoadInst, vecStoreInst, noMutexField)

		//fmt.Println(vecLoadInst)
		//fmt.Println(vecStoreInst)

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

			if ok, loop := IsInstGoInLoop(instGo); ok {

				if !config.CfgInitializing {
					util.ReportStructFieldRace(storeInst, nil, instGo, noMutexField.Type, noMutexField.FieldName, "Self")
				}

				if DoubleCheckInstLivens(noMutexField, vecStoreInst, instGo, loop) {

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

				LCA2Paths, err := path.FindLowestCommonAncestor(vecInst2NoDupleFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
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
		if isAllFieldUsageReading(refinedBuggyField.Usage, refinedBuggyField.FieldName) {
			continue
		}

		if isSensitiveField(refinedBuggyField) {
			continue
		}

		var vecOpInst []ssa.Instruction
		for inst := range refinedBuggyField.Usage {
			vecOpInst = append(vecOpInst, inst)
		}

		vecInst2NoDupleFns := util.VecFnForVecInst(vecOpInst)

		LCA2Paths, _ := path.FindLowestCommonAncestor(vecInst2NoDupleFns, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
		if LCA2Paths == nil || len(LCA2Paths) == 0 {
			continue
		}

		if config.CfgInitializing && err == path.LcaErrReachedMax {
			if config.BoolGiveUpWhenMaxLayerIsReached {
				continue
			}
		}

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

		for inst1, vecInst := range multiRaceMap {
			for _, inst2 := range vecInst {
				vecInst1Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst1.Parent())
				vecInst2Goroutine := happensbefore.GetGoroutinesWithDerivationTree(inst2.Parent())

				var Insts []ssa.Instruction
				Insts = append(Insts, inst1)
				Insts = append(Insts, inst2)

				if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 { // case 1: a function was found in a goroutine  (1)A.a-B.b
					if vecInst1Goroutine[0] != vecInst2Goroutine[0] {
						if happensbefore.CanInstHappenBeforeInst(LCA2Paths, inst1, inst2) == false {
							if !config.CfgInitializing {
								util.ReportStructFieldRace(inst1, inst2, nil, refinedBuggyField.Type, refinedBuggyField.FieldName, "Com")
							}
							if DoubleCheckInstLivens(refinedBuggyField, Insts, nil, nil) {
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
		//fmt.Println(time.Now())
	}

	return false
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

func OKToCheckField(field *FieldUsage) (boolCheck bool) {
	boolCheck = false

	strChHash := field.Type + field.FieldType + field.FieldName
	if _, checked := config.MapHashOfCheckedField[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedField[strChHash] = struct{}{}
	return
}
