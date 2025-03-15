package anonfunc

import (
	"GTrack/GTrack/analysis/happensbefore"
	"GTrack/GTrack/checkers/structfield"
	"GTrack/GTrack/config"
	"GTrack/GTrack/instinfo"
	"GTrack/GTrack/path"
	"GTrack/GTrack/tools/go/ssa"
	"GTrack/GTrack/util"
	"fmt"
	"go/token"
	"go/types"
	"io"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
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
	for _, binding := range bindings {

		instPosition := config.Prog.Fset.Position(binding.Pos())
		filename := instPosition.Filename
		line := instPosition.Line

		strSameLine, err := util.ReadFileLine(filename, line)
		if err != nil {
			panic(err)
		}

		if strings.Contains(strSameLine, ":= range ") {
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

	for _, anonFunc := range anonFuncs {
		if instMakeClosure, ok := GetInstMakeClosure(anonFunc); ok {
			if instGo, ok := GetInstGo(instMakeClosure); ok { // find the async call

				// go CheckWaitGroupAdd(instMakeClosure, instGo)
				// After the following two steps, we will filter some FreeVars that are not considered
				FreeVars := handleFreeVars(anonFunc)
				Bindings := handleBindings(instMakeClosure)

				binding2FreeVars = MapBindings2FreeVars(Bindings, FreeVars)
				freeVarLoadStore = GetFreeVarLoadStore(FreeVars)

				// call-back function  such as: kubernetes70892_test.go
				if binding, ok := IsBindingTypeOfFunc(Bindings); ok {
					if ok, _ := isPotentialDataRace(binding, freeVarLoadStore, binding2FreeVars); ok {
						for index, param := range binding.Parent().Params {
							if param.Pos() == binding.Pos() {
								// todo: how to find the definition of the function

								if config.CallGraph.Nodes[binding.Parent()].In[0].Site == nil || len(config.CallGraph.Nodes[binding.Parent()].In[0].Site.Common().Args) <= index {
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
					for freeVar, loadStore := range freeVarLoadStore {
						if freeVar == targetFreeVar {
							// loadStore.StoreInstructions != nil ---> len(loadStore.StoreInstructions) != 0
							if len(loadStore.StoreInstructions) != 0 && !IsProtectedByWaitGroup(freeVar) && !IsExecutedByDefer(freeVar) {
								config.BugIndexMu.Lock()
								writer := io.MultiWriter(os.Stdout, config.ReportFile)
								config.BugIndex++
								fmt.Fprint(writer, "--- Bug[")
								fmt.Fprint(writer, config.BugIndex)
								config.BugIndexMu.Unlock()
								fmt.Fprintf(writer, "]----------\n\tType: Data Race About Results \tReason: The assignment to '%s' is incomplete before %s ends.\n", freeVar.Name(), binding.Parent().Name())
								fmt.Fprint(writer, "\tInst at: ")
								inst := loadStore.StoreInstructions[0]
								instPosition := config.Prog.Fset.Position(inst.Pos())
								str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
								fmt.Println(str)
							}
						}
					}

				} else if binding, ok := IsBindingFromRange(Bindings); ok {
					//binding2FreeVars = MapBindings2FreeVars(Bindings, FreeVars)
					//freeVarLoadStore := GetFreeVarLoadStore(FreeVars)
					finalFreeVarLoadStore := PickFreeVarLoadStore(binding2FreeVars, freeVarLoadStore, binding)
					if finalFreeVarLoadStore != nil {
						config.BugIndexMu.Lock()
						writer := io.MultiWriter(os.Stdout, config.ReportFile)
						config.BugIndex++
						fmt.Fprint(writer, "--- Bug[")
						fmt.Fprint(writer, config.BugIndex)
						config.BugIndexMu.Unlock()
						fmt.Fprint(writer, "]----------\n\tType: Data Race About Range \tReason: Loop variables captured by 'func' literals in 'go' statements.\n")
						fmt.Fprint(writer, "\tInst at: ")
						for _, result := range finalFreeVarLoadStore {
							inst := result.LoadInstructions[0]
							instPosition := config.Prog.Fset.Position(inst.Pos())
							str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
							fmt.Println(str)
						}
					}

				} else { // 常规的 loop 循环 或者其他局部变量的处理， 在最后处理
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
				}
			}
		}
	}

	return results, multiMap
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
						LCA2Paths, err := path.FindLowestCommonAncestor(vecOpInst, config.BoolGiveUpWhenCallGraphIsInaccurate, config.BoolGiveUpWhenMaxLayerIsReached, config.MaxLcaLayer)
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
											config.BugIndexMu.Lock()
											writer := io.MultiWriter(os.Stdout, config.ReportFile)
											config.BugIndex++
											fmt.Fprint(writer, "--- Bug[")
											fmt.Fprint(writer, config.BugIndex)
											config.BugIndexMu.Unlock()

											instPosition1 := config.Prog.Fset.Position(store.Pos())
											str1 := instPosition1.Filename + ":" + strconv.Itoa(instPosition1.Line)

											instPosition2 := config.Prog.Fset.Position(load.Pos())
											str2 := instPosition2.Filename + ":" + strconv.Itoa(instPosition2.Line)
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
