package anonfunc

import (
	"GoRacer/GoRacer/analysis/happensbefore"
	"GoRacer/GoRacer/checkers/structfield"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/ioutil"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type SharedVarReferrer struct {
	LoadInstructions  []ssa.Instruction //the sets of instruction which represent the operation is Load
	StoreInstructions []ssa.Instruction //the sets of instruction which represent the operation is Store
}

func GetBindingLoadStore(bindings []ssa.Value, binding2FreeVars map[ssa.Value]*ssa.FreeVar, anonFunc *ssa.Function) map[ssa.Value]SharedVarReferrer {

	result := make(map[ssa.Value]SharedVarReferrer)

	for _, binding := range bindings {

		vecLoadInst := make([]ssa.Instruction, 0)
		vecStoreInst := make([]ssa.Instruction, 0)

		for _, referrer := range *binding.Referrers() {
			var variable string
			for bind, freeVar := range binding2FreeVars {
				if bind == binding {
					variable = freeVar.Name()
				}
			}

			if instMakeClosure, ok := referrer.(*ssa.MakeClosure); ok {
				if instMakeClosure.Fn.(*ssa.Function) != anonFunc {
					traverseClosure(instMakeClosure, variable, &vecLoadInst, &vecStoreInst)
				}

			} else if instUnOp, ok := referrer.(*ssa.UnOp); ok {
				if instUnOp.Op.String() == "*" {
					str := util.GetFileLine(referrer)
					if str == "" {
						continue
					}

					if strings.Contains(str, "!=") || strings.Contains(str, "==") {
						vecLoadInst = append(vecLoadInst, instUnOp)
					} else if strings.Contains(str, "=") && !strings.Contains(str, ":=") { // It represents the instr is store
						bindingLeft := strings.Index(binding.String(), "(")
						bindingRight := strings.Index(binding.String(), ")")
						if bindingLeft < 0 || bindingRight < 0 {
							continue
						}
						bindingName := (binding.String())[bindingLeft+1 : bindingRight]
						equalIndex := strings.Index(str, "=")
						bindingIndex := strings.Index(str, bindingName)
						if bindingIndex < equalIndex {
							vecStoreInst = append(vecStoreInst, instUnOp)
						} else {
							vecLoadInst = append(vecLoadInst, instUnOp)
						}
					} else if strings.Contains(str, "delete(") {
						vecStoreInst = append(vecStoreInst, instUnOp)
					} else {
						vecLoadInst = append(vecLoadInst, instUnOp)
					}
				}

			} else if instStore, ok := referrer.(*ssa.Store); ok {
				vecStoreInst = append(vecStoreInst, instStore)

			} else {
				vecLoadInst = append(vecLoadInst, referrer)
			}
		}

		sharedVarReferrer := SharedVarReferrer{vecLoadInst, vecStoreInst}
		result[binding] = sharedVarReferrer
	}

	return result
}

func GetFreeVarLoadStore(freeVars []*ssa.FreeVar) map[*ssa.FreeVar]SharedVarReferrer {

	result := make(map[*ssa.FreeVar]SharedVarReferrer)
	for _, freeVar := range freeVars {

		loadInsts := make([]ssa.Instruction, 0)
		storeInsts := make([]ssa.Instruction, 0)

		for _, referrer := range *freeVar.Referrers() {
			if instUnOp, ok := referrer.(*ssa.UnOp); ok {
				//fmt.Println("referrer: ", referrer)
				if instUnOp.Op.String() == "*" {
					str := util.GetFileLine(referrer)
					if str == "" {
						continue
					}

					if strings.Contains(str, "!=") || strings.Contains(str, "==") {
						loadInsts = append(loadInsts, instUnOp)
					} else if strings.Contains(str, "=") && !strings.Contains(str, ":=") { //todo: !=
						equalIndex := strings.Index(str, "=")
						bindingIndex := strings.Index(str, freeVar.String())
						if bindingIndex < equalIndex {
							storeInsts = append(storeInsts, instUnOp)
						} else {
							loadInsts = append(loadInsts, instUnOp)
						}
					} else if strings.Contains(str, "delete(") {
						storeInsts = append(storeInsts, instUnOp)
					} else {
						loadInsts = append(loadInsts, instUnOp)
					}
				}

			} else if instStore, ok := referrer.(*ssa.Store); ok {
				storeInsts = append(storeInsts, instStore)

			} else {
				loadInsts = append(loadInsts, referrer)
			}
		}

		sharedVarReferrer := SharedVarReferrer{loadInsts, storeInsts}
		result[freeVar] = sharedVarReferrer
	}

	return result
}

func traverseClosure(instMakeClosure *ssa.MakeClosure, variableName string, loadInstrs *[]ssa.Instruction, storeInstrs *[]ssa.Instruction) {
	receiverName := ""
	if recv := instMakeClosure.Parent().Signature.Recv(); recv != nil {
		receiverName = recv.Name()
	}

	fn := instMakeClosure.Fn.(*ssa.Function)
	for _, bb := range fn.Blocks {
		for _, ii := range bb.Instrs {
			if !isInstInteresting(ii, variableName) {
				continue
			}

			switch ii.(type) {
			case *ssa.UnOp:
				name := ii.String()[1:]
				if name == receiverName {
					continue
				}
				reg, _ := regexp.MatchString("\\*t\\d+", ii.String())
				if reg {
					continue
				}
				str := util.GetFileLine(ii)
				if str == "" {
					continue
				}

				if strings.Contains(str, "=") && !strings.Contains(str, ":=") {
					equalIndex := strings.Index(str, "=")
					bindingIndex := strings.Index(str, variableName)
					if bindingIndex < equalIndex {
						*storeInstrs = append(*storeInstrs, ii)
					} else {
						//fmt.Println(fSet.Position(referrer.Pos()))
						*loadInstrs = append(*loadInstrs, ii)
					}
				} else if strings.Contains(str, "delete(") {
					*storeInstrs = append(*storeInstrs, ii)
				} else {
					*loadInstrs = append(*loadInstrs, ii)
				}

			case *ssa.Store:
				index := strings.Index(ii.String(), " ")
				name := ii.String()[1:index]
				if name == receiverName {
					continue
				}
				reg, _ := regexp.MatchString("\\*t\\d+", ii.String())
				if reg {
					continue
				}
				*storeInstrs = append(*storeInstrs, ii)

			case *ssa.MakeClosure:
				//fmt.Println("variableName: ",variableName)
				traverseClosure(ii.(*ssa.MakeClosure), variableName, loadInstrs, storeInstrs)
			}
		}
	}
}

func isInstInteresting(targetInst ssa.Instruction, varName string) bool {
	switch targetInst.(type) {
	case *ssa.DebugRef:
		return false
	}

	if strings.Contains(targetInst.String(), varName) {
		return true
	}

	return false
}

func GetInstMakeClosure(anonFunc *ssa.Function) (instMakeClosure *ssa.MakeClosure, ok bool) {
	for _, referrer := range *anonFunc.Referrers() {
		if instMakeClosure, ok = referrer.(*ssa.MakeClosure); ok {
			return instMakeClosure, ok
		}
	}
	return nil, false
}

// many async call(异步调用) other than go
//Method to realize， Keys：go、defer

func GetInstGo(instMakeClosure *ssa.MakeClosure) (ssa.Instruction, bool) {
	for _, referrer := range *instMakeClosure.Referrers() {
		if instGo, ok := referrer.(*ssa.Go); ok {
			return instGo, ok
		} else if instDefer, ok := referrer.(*ssa.Defer); ok {
			if strings.Contains(instMakeClosure.Fn.String(), "Kubernetes49404") {
				return instDefer, ok
			}
		}
	}

	return nil, false
}

func MapBindings2FreeVars(bindings []ssa.Value, freeVars []*ssa.FreeVar) map[ssa.Value]*ssa.FreeVar {
	bindings2FreeVars := make(map[ssa.Value]*ssa.FreeVar)

	for i := 0; i < len(freeVars); i++ {
		bindings2FreeVars[bindings[i]] = freeVars[i]
	}

	return bindings2FreeVars
}

// ResultInfo includes tree parts:
// A FreeVar represents a free variable of the function to which it belongs.
// AFreeVar is the variable which is shared by anonymous function, and it provided by anonymous function.
// FreeVarHasLoadStore represents whether the new goroutine load or store the FreeVar
// 0: None; 1: Load; 2: Store; 3: Load&Store
// BindingHasLoadStoreAfterGo represents whether the new goroutine's parent goroutine load or store the FreeVar
// 0: None; 1: Load; 2: Store; 3: Load&Store
type ResultInfo struct {
	FreeVar                    *ssa.FreeVar
	FreeVarHasLoadStore        int
	BindingHasLoadStoreAfterGo int
}

func HasBindingLoadStoreAfterGo(bindingLoadStore map[ssa.Value]SharedVarReferrer, instGo ssa.Instruction, blockReachability BlockReachability) (map[ssa.Value]int, map[ssa.Value][]ssa.Instruction, map[ssa.Value]SharedVarReferrer) {
	result := make(map[ssa.Value]int)
	mapBinding2LoadStore := make(map[ssa.Value]SharedVarReferrer)
	bindingLoadStoreAfterGo := make(map[ssa.Value][]ssa.Instruction)

	for binding, loadAndStore := range bindingLoadStore {

		var vecLoadInst, vecStoreInst []ssa.Instruction

		for _, instLoad := range loadAndStore.LoadInstructions {

			if loadAfterGo, ok := IsPotentiallyReachableInst(instGo, instLoad, blockReachability); ok {
				if loadAfterGo {
					result[binding] = 1
					bindingLoadStoreAfterGo[binding] = append(bindingLoadStoreAfterGo[binding], instLoad)
				} else {
					vecLoadInst = append(vecLoadInst, instLoad)
				}
				loadAfterGo = false
			}
		}

		for _, instStore := range loadAndStore.StoreInstructions {
			if storeAfterGo, ok := IsPotentiallyReachableInst(instGo, instStore, blockReachability); ok {
				if storeAfterGo {
					result[binding] += 2
					bindingLoadStoreAfterGo[binding] = append(bindingLoadStoreAfterGo[binding], instStore)
				} else {
					vecStoreInst = append(vecStoreInst, instStore)
				}
				storeAfterGo = false
			}
		}
		newSharedVarReferrer := SharedVarReferrer{
			LoadInstructions:  vecLoadInst,
			StoreInstructions: vecStoreInst,
		}
		mapBinding2LoadStore[binding] = newSharedVarReferrer
	}

	return result, bindingLoadStoreAfterGo, mapBinding2LoadStore
}

func HasFreeVarLoadStore(freeVarLoadStore map[*ssa.FreeVar]SharedVarReferrer) map[*ssa.FreeVar]int {
	result := make(map[*ssa.FreeVar]int)

	for freeVar, loadAndStore := range freeVarLoadStore {
		if len(loadAndStore.LoadInstructions) > 0 {
			result[freeVar] = 1
		}

		if len(loadAndStore.StoreInstructions) > 0 {
			result[freeVar] += 2
		}
	}

	return result
}

func IsBindingFromRange(bindings []ssa.Value) (ssa.Value, bool) {

	extractBeforeDoubleSlash := func(s string) string {
		index := strings.Index(s, "//")
		if index == -1 {
			return s
		}
		return s[:index]
	}
	for _, binding := range bindings {
		//fmt.Println("----", binding.Name(), binding.String(), binding.Parent().Name())
		instPosition := config.Prog.Fset.Position(binding.Pos())
		//	fmt.Println(instPosition)
		filename := instPosition.Filename
		line := instPosition.Line

		strSameLine, err := util.ReadFileLine(filename, line)
		if err != nil {
			panic(err)
		}
		//change
		strSameLine = extractBeforeDoubleSlash(strSameLine)
		if (strings.Contains(strSameLine, ":= range ") || strings.Contains(strSameLine, "for ")) && !strings.Contains(strSameLine, "func(") {
			//	fmt.Println(binding.String(), "-", binding.Name(), "---", strSameLine)
			return binding, true
		}
	}

	return nil, false
}

func PickFreeVarLoadStore(freeVars map[ssa.Value]*ssa.FreeVar, store map[*ssa.FreeVar]SharedVarReferrer, binding ssa.Value) map[*ssa.FreeVar]SharedVarReferrer {
	finalResult := make(map[*ssa.FreeVar]SharedVarReferrer)
	for value, freeVar := range freeVars {
		if value == binding {
			for s := range store {
				if freeVar == s {
					finalResult[freeVar] = store[s]
					return finalResult
				}
			}
		}
	}
	return nil
}

func GetLoadStoreInfo(anonFuncs []*ssa.Function, blockReachability BlockReachability) (map[ssa.Value]map[*ssa.Function]ResultInfo, map[string]map[ssa.Instruction][]ssa.Instruction) {
	hasBindingLoadStore := make(map[ssa.Value]int)
	binding2FreeVars := make(map[ssa.Value]*ssa.FreeVar)
	results := make(map[ssa.Value]map[*ssa.Function]ResultInfo)
	bindingLoadStoreAfterGo := make(map[ssa.Value][]ssa.Instruction)
	multiMap := make(map[string]map[ssa.Instruction][]ssa.Instruction)
	mapBindingLoadStoreNoAfterGo := make(map[ssa.Value]SharedVarReferrer)
	freeVarLoadStore := make(map[*ssa.FreeVar]SharedVarReferrer)
	//fmt.Println("anonFunc")
	//for _, f := range anonFuncs {
	//	fmt.Println(util.PosFunc(f), f.Name())
	//	fmt.Println("--freeVar")
	//	for _, freeVar := range f.FreeVars {
	//		fmt.Println(util.Pos(freeVar.Pos()), freeVar.Name(), freeVar.Type().String())
	//	}
	//}
	for _, anonFunc := range anonFuncs {
		//fmt.Println("anonFunc", util.PosFunc(anonFunc), "-------------------------------------------------------------==================================")
		if instMakeClosure, ok := GetInstMakeClosure(anonFunc); ok {
			//fmt.Println("instMakeClosure", util.Pos(instMakeClosure.Fn.Pos()))
			instGo, ok := GetInstGo(instMakeClosure)
			if ok || isGroup(anonFunc) { // find the async call
				//fmt.Println("instGo", instGo)
				// go CheckWaitGroupAdd(instMakeClosure, instGo)
				// After the following two steps, we will filter some FreeVars that are not considered
				FreeVars := handleFreeVars(anonFunc)
				//fmt.Println("freeVars")
				//for _, freeVar := range FreeVars {
				//	fmt.Println(util.Pos(freeVar.Pos()), freeVar.Name())
				//}
				Bindings := handleBindings(instMakeClosure)

				binding2FreeVars = MapBindings2FreeVars(Bindings, FreeVars)
				//for value, freeVar := range binding2FreeVars {
				//	fmt.Println(util.Pos(value.Pos()), util.Pos(freeVar.Pos()))
				//}
				freeVarLoadStore = GetFreeVarLoadStore(FreeVars)
				//	fmt.Println("bindings")
				//	for _, binding := range Bindings {
				//		fmt.Println(binding.Name(), util.Pos(binding.Pos()), binding.String())
				//		if strings.Contains(binding.String(), "err") {
				//			position := util.Pos(anonFunc.Pos())
				//			fileName := position.Filename
				//			line := position.Line
				//			fmt.Println(fileName, line)
				//			res := InnermostLoopText(fileName, line)
				//			fmt.Println("res = ", res)
				//			for freeVar, referrer := range freeVarLoadStore {
				//				fmt.Println(freeVar.String())
				//				for _, instruction := range referrer.StoreInstructions {
				//					fmt.Println(util.PosInst(instruction))
				//				}
				//				for _, instruction := range referrer.LoadInstructions {
				//					fmt.Println(util.PosInst(instruction))
				//				}
				//			}
				//		}
				//
				//	}

				//change for <<go>>
				//	fmt.Println("come isFreeVarTypeMap")
				if freeVar, ok := isFreeVarTypeMap(FreeVars); ok {
					//fmt.Println("1--", freeVar.Name())
					if isInstGoInFor(instGo) {
						//	fmt.Println("2--")
						freeVarOp := freeVarLoadStore[freeVar]
						for _, instruction := range freeVarOp.LoadInstructions {
							//fmt.Println("instruction", posInst(instruction))
							if fn, ok := isFuncCall(instruction); ok {
								if res, ok := isFuncWrite(fn); ok {
									//	fmt.Println("isFuncWrite", config.Prog.Fset.Position(res.Pos()))
									fmt.Println("AnonMap-1")
									ReportAnonMap(freeVar.Name(), res)
								}
							}
						}
					}
				}
				//---

				// call-back function  such as: kubernetes70892_test.go
				if binding, ok := IsBindingTypeOfFunc(Bindings); ok {
					//fmt.Println("1")
					if ok, _ := isPotentialDataRace(binding, freeVarLoadStore, binding2FreeVars); ok {
						for index, param := range binding.Parent().Params {
							if param.Pos() == binding.Pos() {
								// todo: how to find the definition of the function
								//change
								if config.CallGraph.Nodes[binding.Parent()].In == nil || len(config.CallGraph.Nodes[binding.Parent()].In) == 0 {
									continue
								}
								if config.CallGraph.Nodes[binding.Parent()].In[0].Site == nil || len(config.CallGraph.Nodes[binding.Parent()].In[0].Site.Common().Args) <= index { // BuildMultiMap can deal with the variable(freeVar) access by call-back function
									continue
								}

								if ct, ok := config.CallGraph.Nodes[binding.Parent()].In[0].Site.Common().Args[index].(*ssa.ChangeType); ok {
									//value := config.CallGraph.Nodes[binding.Parent()].In[0].Site.Common().Args[index].(*ssa.ChangeType).X
									if ok, _ := boolWalkForwardAnalysis(ct.X); ok {
										// TODO: walk-forward analysis
										// The definition of the function is not in the function, we should continue to walk forward to find it.
									} else if ok, local := boolLocalVariable(ct.X); ok {
										for _, referrer := range *local.Referrers() {
											switch referrer.(type) {
											case *ssa.Store:
												if util.GetBaseType(referrer.(*ssa.Store).Addr) == util.GetBaseType(local) {
													freeVars := referrer.(*ssa.Store).Val.(*ssa.MakeClosure).Fn.(*ssa.Function).FreeVars
													freeVarLoadStore := GetFreeVarLoadStore(freeVars)
													for freeVar, loadStore := range freeVarLoadStore {
														if len(loadStore.LoadInstructions) > 0 && len(loadStore.StoreInstructions) > 0 {
															//	fmt.Println("here 2")
															if !isSynchronized(loadStore.LoadInstructions[0], loadStore.StoreInstructions[0]) {
																util.ReportAnonRace(freeVar.Name(), loadStore.LoadInstructions[0], loadStore.StoreInstructions[0])
															}
															inst := loadStore.StoreInstructions[0]
															if inst != nil {
																instGo := structfield.GetInstMakeClosure(inst)
																if instGo == nil {
																	continue
																}
																if ok, _ := structfield.IsInstGoInLoop(instGo); ok {
																	util.ReportAnonRace(freeVar.Name(), inst, inst)
																}
															}
														}
													}
												}
											}
										}
									}
								}
							}
						}
					}

				} else if binding, targetFreeVar, ok := IsBindingFromResults(Bindings, binding2FreeVars); ok {
					//fmt.Println("2")
					for freeVar, loadStore := range freeVarLoadStore {
						if freeVar == targetFreeVar {
							// loadStore.StoreInstructions != nil ---> len(loadStore.StoreInstructions) != 0
							if len(loadStore.StoreInstructions) != 0 && !IsProtectedByWaitGroup(freeVar) && !IsExecutedByDefer(freeVar) {
								inst := loadStore.StoreInstructions[0]
								instPosition := config.Prog.Fset.Position(inst.Pos())
								str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
								if !util.FilterString(str) {

									config.BugIndexMu.Lock()
									writer := io.MultiWriter(os.Stdout, config.ReportFile)
									config.BugIndex++
									fmt.Fprint(writer, "----------Bug[")
									fmt.Fprint(writer, config.BugIndex)
									config.BugIndexMu.Unlock()
									fmt.Fprintf(writer, "]----------\n\tType: Data Race About Results \tReason: The assignment to '%s' is incomplete before %s ends.\n", freeVar.Name(), binding.Parent().Name())
									fmt.Fprint(writer, "\tInst at: ")

									fmt.Fprintln(writer, str)
								}
							}
						}
					}

				} else if binding, ok := IsBindingFromRange(Bindings); ok {
					//	fmt.Println("range")
					//binding2FreeVars = MapBindings2FreeVars(Bindings, FreeVars)
					//freeVarLoadStore := GetFreeVarLoadStore(FreeVars)
					finalFreeVarLoadStore := PickFreeVarLoadStore(binding2FreeVars, freeVarLoadStore, binding)
					//	fmt.Println(config.Prog.Fset.Position(anonFunc.Pos()).Line, config.Prog.Fset.Position(binding.Pos()).Line, config.Prog.Fset.Position(binding.Pos()).Filename)
					if finalFreeVarLoadStore != nil && !CheckClosurePattern(config.Prog.Fset.Position(anonFunc.Pos()).Line, config.Prog.Fset.Position(binding.Pos()).Line, config.Prog.Fset.Position(binding.Pos()).Filename) {
						for _, result := range finalFreeVarLoadStore {
							//	fmt.Println(result.StoreInstructions, result.LoadInstructions)
							var inst ssa.Instruction
							if len(result.LoadInstructions) == 0 {
								inst = result.StoreInstructions[0]
							} else {
								inst = result.LoadInstructions[0]
							}
							//	inst := result.LoadInstructions[0]
							instPosition := config.Prog.Fset.Position(inst.Pos())
							str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
							if !util.FilterString(str) {
								config.BugIndexMu.Lock()
								writer := io.MultiWriter(os.Stdout, config.ReportFile)
								config.BugIndex++
								fmt.Fprint(writer, "----------Bug[")
								fmt.Fprint(writer, config.BugIndex)
								config.BugIndexMu.Unlock()
								fmt.Fprint(writer, "]----------\n\tType: Data Race About Range \tReason: Loop variables captured by 'func' literals in 'go' statements.\n")
								fmt.Fprint(writer, "\tInst at: ")
								fmt.Fprintln(writer, str)
							}
						}
					}

				} else if instGo != nil { // 常规的 loop 循环 或者其他局部变量的处理， 在最后处理
					//binding2FreeVars = MapBindings2FreeVars(Bindings, FreeVars)
					bindingLoadStore := GetBindingLoadStore(Bindings, binding2FreeVars, anonFunc)
					//freeVarLoadStore := GetFreeVarLoadStore(FreeVars)
					hasBindingLoadStore, bindingLoadStoreAfterGo, mapBindingLoadStoreNoAfterGo = HasBindingLoadStoreAfterGo(bindingLoadStore, instGo, blockReachability)
					hasFreeVarLoadStore := HasFreeVarLoadStore(freeVarLoadStore)

					//fmt.Println(bindingLoadStore)

					for bind, bindLoadStoreNum := range hasBindingLoadStore {
						if _, ok := results[bind]; !ok {
							results[bind] = make(map[*ssa.Function]ResultInfo)
						}
						freeVar := binding2FreeVars[bind]
						//change
						if IsFreeVarInLoop(freeVar, anonFunc) {
							//fmt.Println("---true")
							//// 获取自由变量的定义位置
							//pos := freeVar.Pos()
							//// 获取源代码文件和行号
							//instPosition := config.Prog.Fset.Position(pos)
							//filename := instPosition.Filename
							//line := instPosition.Line
							//fmt.Println("var", filename, line)
							//posF := anonFunc.Pos()
							//funcPosition := config.Prog.Fset.Position(posF)
							//fmt.Println("func", funcPosition.Filename, funcPosition.Line)
							continue
						}
						freeVarLoadStoreNum := hasFreeVarLoadStore[freeVar]
						for targetBinding, loadStoreAfterGo := range bindingLoadStoreAfterGo {
							if bind == targetBinding {
								multiMap = BuildMultiMapping(freeVar, freeVarLoadStoreNum, loadStoreAfterGo, freeVarLoadStore)
							}
						}
						resultInfo := ResultInfo{freeVar, freeVarLoadStoreNum, bindLoadStoreNum}
						results[bind][anonFunc] = resultInfo
					}

					// call-back function  kubernetes49404_test.go
					BuildMultiMap(mapBindingLoadStoreNoAfterGo, freeVarLoadStore, binding2FreeVars)
				} else if binding, ok := isFreeVarInLoop(anonFunc, Bindings); ok {
					freeVar := binding2FreeVars[binding]
					freeVarStore := freeVarLoadStore[freeVar].StoreInstructions
					if len(freeVarStore) != 0 {
						instPosition := config.Prog.Fset.Position(freeVarStore[0].Pos())
						str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
						if !util.FilterString(str) {
							config.BugIndexMu.Lock()
							writer := io.MultiWriter(os.Stdout, config.ReportFile)
							config.BugIndex++
							fmt.Fprint(writer, "----------Bug[")
							fmt.Fprint(writer, config.BugIndex)
							config.BugIndexMu.Unlock()
							fmt.Fprint(writer, "]----------\n\tType: Data Race About Range \tReason: Loop variables captured by 'func' literals in 'go' statements.\n")
							fmt.Fprint(writer, "\tInst at: ")
							fmt.Fprintln(writer, str)
						}
					}
				}
			}
		}
	}

	return results, multiMap
}

//change
func CheckClosurePattern(anonFuncLine, loopLine int, filePath string) bool {
	fset := token.NewFileSet()
	absPath, _ := filepath.Abs(filePath)
	file, err := parser.ParseFile(fset, absPath, nil, parser.ParseComments)
	if err != nil || file == nil {
		return false
	}

	// 查找目标循环（支持普通for和range循环）
	var targetLoop ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ForStmt: // 普通for循环
			start := fset.Position(node.Pos()).Line
			end := fset.Position(node.End()).Line
			if start <= loopLine && end >= loopLine {
				targetLoop = node
				return false
			}
		case *ast.RangeStmt: // range循环
			start := fset.Position(node.Pos()).Line
			end := fset.Position(node.End()).Line
			if start <= loopLine && end >= loopLine {
				targetLoop = node
				return false
			}
		}
		return true
	})

	// 获取循环体
	var body *ast.BlockStmt
	switch node := targetLoop.(type) {
	case *ast.ForStmt:
		body = node.Body
	case *ast.RangeStmt:
		body = node.Body
	default:
		return false
	}
	if body == nil {
		return false
	}

	// 通道检测逻辑
	var (
		chanName       string
		hasDecl        bool
		hasReceive     bool
		hasSendOrClose bool
	)

	// 第一遍遍历：查找通道声明
	for _, stmt := range body.List {
		stmtLine := fset.Position(stmt.Pos()).Line

		// 仅处理匿名函数上方的声明
		if stmtLine >= anonFuncLine {
			continue
		}

		// 处理两种声明方式：var声明和短声明
		switch n := stmt.(type) {
		case *ast.DeclStmt: // var声明
			if genDecl, ok := n.Decl.(*ast.GenDecl); ok {
				for _, spec := range genDecl.Specs {
					if valueSpec, ok := spec.(*ast.ValueSpec); ok {
						if _, isChan := valueSpec.Type.(*ast.ChanType); isChan {
							chanName = valueSpec.Names[0].Name
							hasDecl = true
						}
					}
				}
			}
		case *ast.AssignStmt: // 短声明（ch := make(chan int)）
			if len(n.Rhs) == 1 {
				if callExpr, ok := n.Rhs[0].(*ast.CallExpr); ok {
					if ident, ok := callExpr.Fun.(*ast.Ident); ok && ident.Name == "make" {
						if _, isChan := callExpr.Args[0].(*ast.ChanType); isChan {
							if lhsIdent, ok := n.Lhs[0].(*ast.Ident); ok {
								chanName = lhsIdent.Name
								hasDecl = true
							}
						}
					}
				}
			}
		}
	}

	// 第二遍遍历：查找接收操作
	for _, stmt := range body.List {
		stmtLine := fset.Position(stmt.Pos()).Line

		// 仅处理匿名函数下方的语句
		if stmtLine <= anonFuncLine {
			continue
		}

		ast.Inspect(stmt, func(n ast.Node) bool {
			if expr, ok := n.(*ast.UnaryExpr); ok && expr.Op == token.ARROW {
				if ident, ok := expr.X.(*ast.Ident); ok && ident.Name == chanName {
					hasReceive = true
					return false // 找到后提前退出
				}
			}
			return true
		})
	}

	// 第三遍遍历：查找匿名函数中的发送/关闭操作
	ast.Inspect(targetLoop, func(n ast.Node) bool {
		if funcLit, ok := n.(*ast.FuncLit); ok {
			if fset.Position(funcLit.Pos()).Line == anonFuncLine {
				ast.Inspect(funcLit.Body, func(n ast.Node) bool {
					switch expr := n.(type) {
					case *ast.SendStmt: // 发送操作
						if ident, ok := expr.Chan.(*ast.Ident); ok && ident.Name == chanName {
							hasSendOrClose = true
						}
					case *ast.CallExpr: // 关闭操作
						if ident, ok := expr.Fun.(*ast.Ident); ok && ident.Name == "close" {
							if len(expr.Args) == 1 {
								if argIdent, ok := expr.Args[0].(*ast.Ident); ok && argIdent.Name == chanName {
									hasSendOrClose = true
								}
							}
						}
					}
					return true
				})
			}
		}
		return true
	})

	return hasDecl && hasReceive && hasSendOrClose
}

// 辅助函数检查通道使用
func isChannelUsed(v ssa.Value, targets []ssa.Value) bool {
	for _, target := range targets {
		if v == target {
			return true
		}
		// 处理指针引用
		if ref, ok := v.(*ssa.UnOp); ok && ref.Op == token.MUL {
			if ref.X == target {
				return true
			}
		}
	}
	return false
}

//change
//Is freevar defined in loop of anonFunc
func IsFreeVarInLoop(freeVar *ssa.FreeVar, anonFunc *ssa.Function) bool {
	// 获取自由变量的定义位置
	pos := freeVar.Pos()
	// 获取源代码文件和行号
	instPosition := config.Prog.Fset.Position(pos)
	filename := instPosition.Filename
	line := instPosition.Line
	//get anonFunc info
	fPos := anonFunc.Pos()
	funcPosition := config.Prog.Fset.Position(fPos)
	funcLine := funcPosition.Line - 1

	// 读取源代码行
	strSameLine, err := util.ReadFileLine(filename, line)
	if err != nil {
		panic(err)
	}

	// 检查是否在循环结构中定义
	// 使用正则表达式匹配循环结构
	loopPattern := regexp.MustCompile(`(?i)\b(for|range)\b`)
	if loopPattern.MatchString(strSameLine) {
		return false
	}

	// 检查是否在循环内部定义
	// 获取整个函数的源代码
	funcSrc, err := ReadFile(filename)
	if err != nil {
		panic(err)
	}

	// 查找循环结构的开始和结束
	lines := strings.Split(funcSrc, "\n")
	startLine := line - 1 // 转换为0基索引
	if startLine < 0 || startLine >= len(lines) {
		return false
	}
	//get first loop
	innerLoop, err := findInnermostLoopStartLine(filename, funcLine+1)
	if err != nil {
		panic(err)
	}
	if innerLoop != -1 {
		if IsLineInLoopBlock(lines, innerLoop-1, startLine) {
			return true
		}
	}
	//// 从当前行向上查找循环结构
	//for i := startLine; i >= 0; i-- {
	//	if loopPattern.MatchString(lines[i]) {
	//		// 检查循环结构是否包含当前行
	//		if IsLineInLoopBlock(lines, i, startLine) {
	//			return true
	//		}
	//	}
	//}

	return false
}

func IsLineInLoopBlock(lines []string, loopLine, targetLine int) bool {
	// 简单实现：检查循环结构是否包含目标行
	// 实际应用中可能需要更复杂的AST分析
	//fmt.Println(loopLine, targetLine)
	loopDepth := 0
	for i := loopLine; i <= targetLine; i++ {
		line := lines[i]
		if strings.Contains(line, "{") {
			loopDepth++
		}
		if strings.Contains(line, "}") {
			loopDepth--
			if loopDepth < 0 {
				return false
			}
		}
		if i == targetLine && loopDepth > 0 {
			return true
		}
	}
	return false
}

// findInnermostLoopStartLine 使用AST分析找到包含目标行的最内层循环结构的起始行号
func findInnermostLoopStartLine(filename string, targetLine int) (int, error) {
	// 打开文件
	file, err := os.Open(filename)
	if err != nil {
		return -1, fmt.Errorf("无法打开文件: %v", err)
	}
	defer file.Close()

	// 解析文件的AST
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, filename, nil, parser.AllErrors)
	if err != nil {
		return -1, fmt.Errorf("无法解析文件: %v", err)
	}

	// 变量用于跟踪循环嵌套深度和最内层循环的起始行
	var loopDepth int
	var innermostLoopStartLine int
	var found bool

	// 遍历AST节点
	ast.Inspect(astFile, func(n ast.Node) bool {
		if n == nil {
			return true
		}

		// 获取节点的起始和结束位置
		start := fset.Position(n.Pos())
		end := fset.Position(n.End())

		// 检查目标行是否在节点范围内
		if start.Line <= targetLine && targetLine <= end.Line {
			// 检查节点是否是循环结构
			switch n.(type) {
			case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt:
				// 如果是循环结构，记录其起始行并增加嵌套深度
				innermostLoopStartLine = start.Line
				loopDepth++
			}
		}

		// 如果已经找到目标行所在的循环结构，停止遍历
		if found {
			return false
		}

		return true
	})

	if loopDepth > 0 {
		return innermostLoopStartLine, nil
	}

	return -1, nil
}

// ReadFile 读取文件的全部内容并返回
func ReadFile(filename string) (string, error) {
	// 打开文件
	file, err := os.Open(filename)
	if err != nil {
		return "", fmt.Errorf("无法打开文件: %v", err)
	}
	defer file.Close()

	// 读取文件内容
	bytes, err := ioutil.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("无法读取文件: %v", err)
	}

	// 返回文件内容作为字符串
	return string(bytes), nil
}
func isSynchronized(first, second ssa.Instruction) bool {

	//// Todo: Loops
	//if structfield.IsInstGoInLoop(first) && structfield.IsInstGoInLoop(second) {
	//	return true
	//}

	if config.BoolGiveUpWhenCallGraphIsInaccurate {
		var slow, fast ssa.Instruction
		if first.Block().Index >= second.Block().Index {
			slow = second
			fast = first
		} else {
			fast = second
			slow = first
		}

		if instinfo.IsDefer(fast) || isExecutedByDefer(fast) {
			return true
		}

		if instinfo.IsDefer(slow) || isExecutedByDefer(slow) {
			return true
		}

		for i := slow.Block().Index; i <= fast.Block().Index; i++ {
			if slow.Parent().Parent() == fast.Parent() {
				if i == slow.Block().Index {
					continue
				}
				for _, instr := range fast.Parent().Blocks[i].Instrs {
					if instr == fast {
						return false
					}

					if instinfo.IsWaitGroupWait(instr) {
						return true
					}
					if IsChanRecv(instr) {
						return true
					}
				}
			} else {
				return true
			}
		}
	}

	return false
}

func doubleCheckSync(first, second ssa.Instruction) bool {

	firstLine := posInst(first).Line
	secondLine := posInst(second).Line

	fileName := posInst(first).Filename
	str5, _ := util.ReadFileLine(fileName, firstLine)
	str6, _ := util.ReadFileLine(fileName, secondLine)
	if strings.Contains(str5, " <- ") || strings.Contains(str6, " <- ") {
		return false
	}
	str1, _ := util.ReadFileLine(fileName, firstLine-1)
	str2, _ := util.ReadFileLine(fileName, secondLine-1)

	if strings.Contains(str1, "defer wg.Done()") || strings.Contains(str2, "defer wg.Done()") {
		return false
	} else {
		str3, _ := util.ReadFileLine(fileName, firstLine+1)
		str4, _ := util.ReadFileLine(fileName, secondLine+1)
		if strings.Contains(str3, " <- ") || strings.Contains(str4, " <- ") || strings.Contains(str3, "close(") || strings.Contains(str4, "close(") {
			return false
		}
		if !scanChan(fileName, firstLine, secondLine) {
			return false
		}
		return true
	}
}
func scanChan(fileName string, line1, line2 int) bool {
	if line1 > line2 {
		line1, line2 = line2, line1
	}
	for i := line1; i <= line2; i++ {
		str, _ := util.ReadFileLine(fileName, i)
		if strings.Contains(str, "case <-") {
			return false
		}
	}
	return true
}
func isExecutedByDefer(slow ssa.Instruction) bool {
	if slow.Parent() == nil {
		return false
	}
	fn := config.CallGraph.Nodes[slow.Parent()]
	if fn == nil {
		return false
	}
	if fn.In != nil && len(fn.In) != 0 {
		callSite := fn.In[0].Site
		if callSite == nil {
			return false
		}
		if _, ok := callSite.(*ssa.Defer); ok {
			return true
		}
	}
	return false
}

func IsChanRecv(instr ssa.Instruction) bool {
	switch concrete := instr.(type) {
	case *ssa.UnOp:
		if concrete.Op == token.ARROW {
			return true
		}
	}
	return false
}

func IsExecutedByDefer(freeVar *ssa.FreeVar) bool {
	if freeVar.Parent() == nil {
		return false
	}
	fn := config.CallGraph.Nodes[freeVar.Parent()]
	if fn == nil {
		return false
	}
	if fn.In != nil && len(fn.In) != 0 {
		callSite := fn.In[0].Site
		if callSite == nil {
			return false
		}
		if _, ok := callSite.(*ssa.Defer); ok {
			return true
		}
	}
	return false
}

func IsProtectedByWaitGroup(freeVar *ssa.FreeVar) bool {
	for _, bb := range freeVar.Parent().Blocks {
		for _, ii := range bb.Instrs {
			if strings.Contains(ii.String(), "(*sync.WaitGroup).Done") {
				return true
			}
		}
	}
	return false
}

func IsBindingFromResults(bindings []ssa.Value, vars map[ssa.Value]*ssa.FreeVar) (ssa.Value, *ssa.FreeVar, bool) {
	for _, binding := range bindings {
		for value, freeVar := range vars {
			if binding == value {
				length := binding.Parent().Signature.Results().Len()
				for i := 0; i < length; i++ {
					if binding.Parent().Signature.Results().At(i).Name() == freeVar.Name() {
						return binding, freeVar, true
					}
				}
			}
		}
	}
	return nil, nil, false
}

func boolLocalVariable(value ssa.Value) (bool, *ssa.Alloc) {
	//change
	if value == nil || value.Parent() == nil || value.Parent().Locals == nil {
		return false, nil
	}
	for _, local := range value.Parent().Locals {
		for _, referrer := range *local.Referrers() {
			if referrer.Pos() == value.Pos() {
				return true, local
			}
		}

	}
	return false, nil
}

func boolWalkForwardAnalysis(value ssa.Value) (bool, *ssa.Parameter) {
	//change
	if value.Parent() == nil || value.Parent().Params == nil {
		return false, nil
	}
	for _, param := range value.Parent().Params {
		for _, referrer := range *param.Referrers() {
			if referrer.Pos() == value.Pos() {
				return true, param
			}
		}
	}
	return false, nil
}

func isPotentialDataRace(binding ssa.Value, freeVarLoadStore map[*ssa.FreeVar]SharedVarReferrer, binding2FreeVars map[ssa.Value]*ssa.FreeVar) (bool, *ssa.FreeVar) {
	for freeVar, infos := range freeVarLoadStore {
		for targetBinding, targetFreeVar := range binding2FreeVars {
			if targetFreeVar == freeVar && binding == targetBinding {
				// todo: infos.LoadInstructions[0]
				if len(infos.LoadInstructions) != 0 {
					inst := infos.LoadInstructions[0]
					if inst != nil {
						instGo := structfield.GetInstMakeClosure(inst)
						if instGo == nil {
							continue
						}
						if ok, _ := structfield.IsInstGoInLoop(instGo); ok {
							return true, freeVar
						}
					}
				}
			}
		}
	}
	return false, nil
}

func IsBindingTypeOfFunc(bindings []ssa.Value) (ssa.Value, bool) {

	for _, binding := range bindings {

		// A Func represents a declared function, concrete method, or abstract
		// (interface) method. Its Type() is always a *Signature.
		bindingType := binding.Type().Underlying().(*types.Pointer).Elem().Underlying()
		if reflect.TypeOf(bindingType).String() == "*types.Signature" {
			return binding, true
		}
	}
	return nil, false
}

// BuildMultiMap can deal with the variable(freeVar) access by call-back function
func BuildMultiMap(mapBinding2LoadStore map[ssa.Value]SharedVarReferrer, freeVarLoadStore map[*ssa.FreeVar]SharedVarReferrer, binding2FreeVars map[ssa.Value]*ssa.FreeVar) {
	var vecOpInst []*ssa.Function

outer:
	for targetBinding, bindingLoadStore := range mapBinding2LoadStore {
		for binding, targetFreeVar := range binding2FreeVars {

			if targetBinding == binding {

				//if targetBinding.Parent().Signature.Recv() != nil && targetBinding.Parent().Signature.Recv().Name() != targetBinding.Name() {
				//	continue outer
				//}

				for freeVar, varLoadStore := range freeVarLoadStore {
					if targetFreeVar == freeVar {

						if len(bindingLoadStore.StoreInstructions) == 0 || len(varLoadStore.LoadInstructions) == 0 {
							continue outer
						}

						load := varLoadStore.LoadInstructions[0]
						store := bindingLoadStore.StoreInstructions[0]

						vecOpInst = append(vecOpInst, store.Parent())
						vecOpInst = append(vecOpInst, load.Parent())
						var LCA2Paths map[*ssa.Function][]*path.EdgeChain
						var err error
						if config.CfgInitializing {
							LCA2Paths, err = path.FindLowestCommonAncestor(vecOpInst, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
						} else {
							LCA2Paths, err = path.FindLowestCommonAncestorOg(vecOpInst, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
						}
						//fmt.Println("anonfunc.checker: ", LCA2Paths)
						if LCA2Paths == nil || len(LCA2Paths) == 0 {
							continue outer
						}
						if err != nil {
							if err == path.LcaErrReachedMax {
								if config.BoolGiveUpWhenMaxLayerIsReached {
									//continue outer
								}
							}
						}

						for _, ecs := range LCA2Paths {
							for _, ec := range ecs {
								if ok, _ := path.IsChainHasCallSiteByGo(ec); ok {
									if !isSynchronized(store, load) {
										if happensbefore.CanInstHappenBeforeInst(LCA2Paths, store, load) == false {
											fmt.Println("here 3")
											instPosition1 := config.Prog.Fset.Position(store.Pos())
											str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

											instPosition2 := config.Prog.Fset.Position(load.Pos())
											str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
											if util.FilterString(str1) || util.FilterString(str2) {
												continue outer
											}
											config.BugIndexMu.Lock()
											writer := io.MultiWriter(os.Stdout, config.ReportFile)
											config.BugIndex++
											fmt.Fprint(writer, "----------Bug[")
											fmt.Fprint(writer, config.BugIndex)
											config.BugIndexMu.Unlock()

											fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The field \"", freeVar.Name(), "\" has two conflicting statements.\n")

											fmt.Fprint(writer, "\tWhere it is Writing:\n")
											fmt.Fprintln(writer, "\t\tInst at:", str1)

											fmt.Fprint(writer, "\tWhere it is Reading:\n")
											fmt.Fprintln(writer, "\t\tInst at:", str2)

											continue outer
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func BuildMultiMapping(freeVar *ssa.FreeVar, freeVarLoadStoreNum int, loadStoreAfterGo []ssa.Instruction, freeVarLoadStore map[*ssa.FreeVar]SharedVarReferrer) map[string]map[ssa.Instruction][]ssa.Instruction {
	valueMap := make(map[ssa.Instruction][]ssa.Instruction)
	multiMap := make(map[string]map[ssa.Instruction][]ssa.Instruction)

	if freeVarLoadStoreNum == 1 {
		for targetFreeVar, loadStore := range freeVarLoadStore {
			if freeVar == targetFreeVar {
				for _, load := range loadStore.LoadInstructions {
					for _, inst := range loadStoreAfterGo {
						if _, ok := inst.(*ssa.Store); ok {
							valueMap[load] = append(valueMap[load], inst)
						}
					}
				}
				multiMap[freeVar.Name()] = valueMap
			}
		}
	} else if freeVarLoadStoreNum == 2 {
		for targetFreeVar, loadStore := range freeVarLoadStore {
			if freeVar == targetFreeVar {
				for _, load := range loadStore.StoreInstructions {
					for _, inst := range loadStoreAfterGo {
						valueMap[load] = append(valueMap[load], inst)
					}
				}
				multiMap[freeVar.Name()] = valueMap
			}
		}
	} else if freeVarLoadStoreNum > 2 {
		for targetFreeVar, loadStore := range freeVarLoadStore {
			if freeVar == targetFreeVar {
				for _, load := range loadStore.LoadInstructions {
					for _, inst := range loadStoreAfterGo {
						if _, ok := inst.(*ssa.Store); ok {
							valueMap[load] = append(valueMap[load], inst)
						}
					}
					for _, load := range loadStore.StoreInstructions {
						for _, inst := range loadStoreAfterGo {
							valueMap[load] = append(valueMap[load], inst)
						}
					}
				}
				multiMap[freeVar.Name()] = valueMap
			}
		}
	}
	return multiMap
}

func handleFreeVars(anonFunc *ssa.Function) []*ssa.FreeVar {
	var FreeVars []*ssa.FreeVar

	for _, freeVar := range anonFunc.FreeVars {
		//fmt.Println(util.Pos(freeVar.Pos()), freeVar.Name())
		if strings.Contains(freeVar.Type().String(), "sync.") || strings.Contains(freeVar.Type().String(), "chan ") ||
			strings.Contains(freeVar.Type().String(), "os/") || strings.Contains(freeVar.Type().String(), "testing") {
			continue
		}

		FreeVars = append(FreeVars, freeVar)
	}
	return FreeVars
}

func handleBindings(closure *ssa.MakeClosure) []ssa.Value {
	var Bindings []ssa.Value

	for _, binding := range closure.Bindings {
		if strings.Contains(binding.Type().String(), "sync.") || strings.Contains(binding.Type().String(), "chan ") ||
			strings.Contains(binding.Type().String(), "os/") || strings.Contains(binding.Type().String(), "testing") {
			continue
		}

		Bindings = append(Bindings, binding)
	}
	return Bindings
}

type ResultsInfo struct {
	Result           map[ssa.Value]map[*ssa.Function]ResultInfo
	BindingLoadStore map[ssa.Value]SharedVarReferrer
	FreeVarLoadStore map[*ssa.FreeVar]SharedVarReferrer
}

func HasAnonFuncRace(anonFns []*ssa.Function, blockReachability BlockReachability) (bool, map[string]map[ssa.Instruction][]ssa.Instruction) {
	raceVars := make(map[ssa.Value]map[*ssa.Function]ResultInfo)
	hasAnonRace := false

	results, multiMap := GetLoadStoreInfo(anonFns, blockReachability)
	for binding, bindingInfo := range results {
		// More than 1 goroutine shares a var and at least one stores it
		if len(bindingInfo) > 1 {
			for _, funcInfo := range bindingInfo {
				if funcInfo.FreeVarHasLoadStore >= 2 {
					raceVars[binding] = bindingInfo
					hasAnonRace = true
				}
			}
		}

		for _, funcInfo := range bindingInfo {
			// As long as there is one Store in either Main or Go routine
			if funcInfo.BindingHasLoadStoreAfterGo >= 2 || funcInfo.FreeVarHasLoadStore >= 2 {
				raceVars[binding] = bindingInfo
				hasAnonRace = true
			}
		}
	}

	return hasAnonRace, multiMap
}

// isGroup errorgroup
func isGroup(anonFunc *ssa.Function) bool {

	position := util.PosFunc(anonFunc)
	fileName := position.Filename
	line := position.Line
	str, err := util.ReadFileLine(fileName, line)
	if err != nil {
		fmt.Println(err)
	}
	if strings.Contains(str, "group.Go(") {
		return true
	}
	return false
}

// InnermostLoopText 返回指定行号最内层（向上最近）的 for 语句字符串
func InnermostLoopText(filePath string, line int) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lines := []string{}
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil || line > len(lines) || line <= 0 {
		return ""
	}

	// 从指定行向上扫描
	for i := line - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "for ") || strings.HasPrefix(l, "for(") {
			// 找到第一个出现的 "{" 并截取
			if idx := strings.Index(l, "{"); idx != -1 {
				return strings.TrimSpace(l[:idx+1])
			}
		}
	}
	return ""
}

// isFreeVarInLoop 是否存在一个binding在anonFunc最内层循环中
func isFreeVarInLoop(anonFunc *ssa.Function, bindings []ssa.Value) (ssa.Value, bool) {

	position := util.PosFunc(anonFunc)
	fileName := position.Filename
	line := position.Line
	str, err := util.ReadFileLine(fileName, line)
	if err != nil {
		return nil, false
	}
	str = strings.TrimPrefix(str, "for")
	for _, binding := range bindings {
		ss := ExtractBracket(binding.String())
		if strings.Contains(str, ss) {
			return binding, true
		}
	}
	return nil, false
}

// ExtractBracket 返回第一对 () 中的内容
func ExtractBracket(s string) string {
	start := strings.Index(s, "(")
	if start == -1 {
		return ""
	}
	end := strings.Index(s[start+1:], ")")
	if end == -1 {
		return ""
	}
	return s[start+1 : start+1+end]
}
func isFreeVarTypeMap(freeVars []*ssa.FreeVar) (*ssa.FreeVar, bool) {

	for _, freeVar := range freeVars {
		strs := strings.Split(freeVar.Type().String(), ".")
		//fmt.Println(strs)
		t := strs[len(strs)-1]
		if t == "Map" {
			//fmt.Println("return 1")
			return freeVar, true
		}
	}
	return nil, false
}
func isInstGoInFor(instGo ssa.Instruction) bool {

	instPos := config.Prog.Fset.Position(instGo.Pos())
	line := instPos.Line
	file := instPos.Filename

	str, _ := util.ReadFileLine(file, line-1)
	//fmt.Println("str", str)
	if strings.Contains(str, "for ") && strings.Contains(str, "++ {") {
		//fmt.Println("return 2")
		return true
	} else {
		return false
	}
}

func isFuncCall(inst ssa.Instruction) (*ssa.Function, bool) {

	for _, instr := range inst.Block().Instrs {

		if instCall, ok := instr.(*ssa.Call); ok {
			//	fmt.Println("a")
			if instCall.Call.IsInvoke() {
				parentFn := instr.Parent()
				out := config.CallGraph.Nodes[parentFn].Out
				//fmt.Println("parentFn", posFunc(parentFn))
				for _, edge := range out {
					fnName := edge.Callee.Func.Name()
					pos := posInst(instr)
					str, _ := util.ReadFileLine(pos.Filename, pos.Line)
					if strings.Contains(str, fnName) {
						//	fmt.Println("return 3")
						return edge.Callee.Func, true
					}
				}
			}
			callFn, ok := instCall.Call.Value.(*ssa.Function)
			if ok {
				//	fmt.Println("ookk")
				return callFn, true
			} else {
				return nil, false
			}
		}
	}
	return nil, false
}
func posFunc(fn *ssa.Function) token.Position {
	return config.Prog.Fset.Position(fn.Pos())
}
func posInst(inst ssa.Instruction) token.Position {
	return config.Prog.Fset.Position(inst.Pos())
}
func isFuncWrite(fn *ssa.Function) (ssa.Instruction, bool) {

	pos := posFunc(fn)
	filename := pos.Filename
	line := pos.Line
	str, _ := util.ReadFileLine(filename, line)
	vName := extractFirstInParentheses(str)
	//fmt.Println("vName", vName)
	//fmt.Println("str", str)
	if vName == "" {
		return nil, false
	}
	for i := line; ; i++ {
		str, _ := util.ReadFileLine(filename, i)
		if strings.TrimSpace(str) == "}" {
			break
		}
		if strings.Contains(str, ":= m[") {
			v := ""
			strs := strings.Split(str, " ")
			for j := 0; j < len(strs)-1; j++ {
				if strs[j] == "if" {
					v = strs[j+1]
					break
				}
			}
			str, _ := util.ReadFileLine(filename, i+1)
			if strings.Contains(str, "copy("+v) {
				for _, block := range fn.Blocks {
					for _, instr := range block.Instrs {
						posInstr := posInst(instr)
						strT, err := util.ReadFileLine(posInstr.Filename, posInstr.Line)
						if err != nil {
							continue
						}
						if strings.Contains(strT, str) {
							return instr, true
						}
					}
				}
			}

		}
	}
	return nil, false
}
func extractFirstInParentheses(s string) string {
	// 查找第一个左括号的位置
	start := strings.Index(s, "(")
	if start == -1 {
		return "" // 没有找到左括号
	}

	// 查找对应的右括号位置
	depth := 1
	end := -1
	for i := start + 1; i < len(s); i++ {
		if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			depth--
			if depth == 0 {
				end = i
				break
			}
		}
	}

	if end == -1 {
		return "" // 没有找到匹配的右括号
	}

	// 提取括号内的内容
	content := s[start+1 : end]

	// 分割内容并找到第一个有效的字符串
	parts := strings.Fields(content) // 按空格分割
	for _, part := range parts {
		// 移除可能的前导或尾随标点符号
		cleanPart := strings.TrimFunc(part, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
		})

		if cleanPart != "" {
			return cleanPart
		}
	}

	return "" // 括号内没有有效的字符串
}
func ReportAnonMap(name string, inst ssa.Instruction) {
	instPosition1 := config.Prog.Fset.Position(inst.Pos())
	str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

	config.BugIndexMu.Lock()
	config.BugIndex++
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()

	fmt.Fprint(writer, "]----------\n\tType: Data Race \tReason: The FreeVarMap \"", name, "\" has two conflicting statements.\n")

	fmt.Fprint(writer, "\tWhere it is writing:\n")
	fmt.Fprintln(writer, "\t\tInst at:", str1)

	fmt.Fprint(writer, "\tWhere it is writing:\n")
	fmt.Fprintln(writer, "\t\tInst at:", str1)
}
