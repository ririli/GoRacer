package traditional

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
	"GoRacer/GoRacer/util"
	"fmt"
	"go/types"
	"strings"
)

type MyStruct struct {
	Name  string
	Field map[string]string
}

var map1_gen map[ssa.Instruction]string //example: "mypkg.mytype.mu_mutex","mypkg.mytype.rwmu_rwmutexR","mypkg.mytype.rwmu_rwmutexW"
var map2_kill map[ssa.Instruction]string
var map3_before map[ssa.Instruction][]string //example: ["mypkg.mytype.mu_mutex","mypkg.mytype.rwmu_rwmutexR","mypkg.mytype.rwmu_rwmutexW"]
var map4_after map[ssa.Instruction][]string

func loopPkgC3() {

	vecAllMethods := ListAllMethods()

	for _, pkg := range config.Prog.AllPackages() { //loop all packages
		if pkg == nil {
			continue
		}

		//Skip builtin packages, vendor packages. Test functions are automatically skipped. Include packages in "include"
		if config.IsPathIncluded(pkg.Pkg.Path()) {
		} else {
			continue
		}

		for memName, mem := range pkg.Members { //loop through all members; the member may be a func or a type; if it is type, loop through all its methods

			//check if this member is a type
			memAsType := pkg.Type(memName)
			if memAsType != nil {
				//This member is a type

				for _, method := range vecAllMethods {
					if method == nil || method.Pkg != pkg {
						continue
					}
					methodPrefix1 := "(*" + pkg.Pkg.Path() + "." + memName + ")."
					methodPrefix2 := "(" + pkg.Pkg.Path() + "." + memName + ")."
					ptrToType := types.NewPointer(mem.Type().Underlying())

					if strings.Contains(method.String(), methodPrefix1) {
						//this function is a method of mem_as_type, and it is in pkg
						insideMethod(method, ptrToType)
					} else if strings.Contains(method.String(), methodPrefix2) {
						//this function is a method of mem_as_type, and it is in pkg
						insideMethod(method, mem.Type())
					}
				}
			}

		} // end of member loop
	} //end of package loop
}

func insideMethod(fn *ssa.Function, typeReceiver types.Type) {

	if fn.Signature.Recv() == nil {
		//fmt.Println("\tfn.Signature.Recv() == nil") //This is an anonymous function inside our interested method
		return
	}

	receiverName := fn.Params[0].Name()

	if fn.Blocks == nil { //meaning this is external function. You will see a lot of them if you use Ssa_build_packages
		return
	}

	loopBb(*fn, receiverName) // loop through all BB in fn

}

func loopBb(fn ssa.Function, receiverName string) {

	//fmt.Println("------------Func:",fn.RelString(fn.Pkg.Pkg))

	for _, bb := range fn.Blocks { // loop all BBs

		insts := bb.Instrs

		for _, inst := range insts { // loop all instructions

			if isInstInteresting(inst, receiverName) == false {
				continue
			}

			ptrStruct, fieldName := findStructPtr(inst)
			if ptrStruct == nil {
				continue
			}
			listAliveMutexs := AliveMutexs(inst)
			ptrStruct.Field[fieldName][inst] = listAliveMutexs

		} // end of instruction loop
	} //end of BB loop
}

func isInstInteresting(targetInst ssa.Instruction, receiverName string) bool {

	if instinfo.IsDefer(targetInst) { // if target_inst is a defer, it may not be possible to determine its previous locks, because there may be deferred lock/unlock
		return false //we give up this target
	}
	instAsFa, ok := targetInst.(*ssa.FieldAddr)
	if !ok {
		return false
	}
	fieldName := instAsFa.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct).Field(instAsFa.Field).Name()

	if inspectStmt(targetInst, receiverName, fieldName) == false {
		return false
	}

	return true
}

func inspectStmt(inst ssa.Instruction, receiverName string, fieldName string) bool {
	instPosition := (config.Prog.Fset).Position(inst.Pos())
	filename := instPosition.Filename
	line := instPosition.Line
	flagSeeAboveLine := false
	if line < 1 {
		indexInBb := -1
		instsInBb := inst.Block().Instrs
		for index, bbInst := range instsInBb {
			if bbInst == inst {
				indexInBb = index
			}
		}
		for i := indexInBb + 1; i < len(instsInBb); i++ { //If we can find an bb_inst that is after inst and has line number, we will use bb_inst's line number
			// and filename, and we will also inspect the line before this line
			position := (config.Prog.Fset).Position(instsInBb[i].Pos())
			if position.Line > 0 {
				line = position.Line
				filename = position.Filename
				flagSeeAboveLine = true
				break
			}
		}

		if line < 1 {
			return false
		}
	}
	strSameLine, err := util.ReadFileLine(filename, line)
	if err != nil {
		fmt.Println("Error: during read file:", filename, "\tline:", line, "\tfor inst:", inst)
		panic(err)
	}

	if strings.Contains(strSameLine, ".Lock()") || strings.Contains(strSameLine, ".Unlock()") ||
		strings.Contains(strSameLine, ".RLock()") || strings.Contains(strSameLine, ".RUnlock()") {
		return false
	}

	if isFieldCalling(strSameLine, fieldName) == true {
		return false
	}
	//changed
	if strings.Contains(strSameLine, ":= make(") || strings.Contains(strSameLine, "new(") {
		return false
	}

	if strings.Contains(strSameLine, receiverName+".") {
		return true
	}

	if flagSeeAboveLine == true {
		line = line - 1
		strSameLine, err := util.ReadFileLine(filename, line)
		if err != nil {
			fmt.Println("Error: during read file:", filename, "\tline:", line, "\tfor inst:", inst)
			panic(err)
		}

		if strings.Contains(strSameLine, "make(") || strings.Contains(strSameLine, "new(") {
			return false
		}

		if strings.Contains(strSameLine, receiverName+".") {
			return true
		}
	}

	return false
}

func findStructPtr(targetInst ssa.Instruction) (*C3Struct, string) {
	var targetStructPtr *C3Struct

	targetFa, _ := targetInst.(*ssa.FieldAddr)
	targetStructPtrName := targetFa.X.Type().String()
	_, ok := targetFa.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct).Field(targetFa.Field).Type().(*types.Chan)
	if ok {
		return nil, ""
	}

	targetFieldName := targetFa.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct).Field(targetFa.Field).Name() // see https://godoc.org/golang.org/x/tools/go/ssa#FieldAddr

outer:
	for _, stru := range C3AllStructs {
		if "*"+stru.Name == targetStructPtrName {
			for fieldName, _ := range stru.Field {
				if fieldName == targetFieldName {
					targetStructPtr = stru

					break outer
				}
			}
		}

	}

	return targetStructPtr, targetFieldName
}

func isFieldCalling(strSameLine string, fieldName string) bool {
	indexField := strings.Index(strSameLine, fieldName)
	if indexField == -1 {
		return false
	}
	indexCall := strings.Index(strSameLine[indexField:], "(")
	if indexCall == -1 {
		return false
	}
	for i := indexField; i < indexCall; i++ {
		if strSameLine[i] == ' ' {
			return false
		}
	}
	return true

}

func ListAllStruct(prog *ssa.Program) []*MyStruct {
	allStructs := *new([]*MyStruct)

	for _, pkg := range prog.AllPackages() { //loop all packages
		if pkg == nil {
			continue
		}

		if config.IsPathIncluded(pkg.Pkg.Path()) == false {
			continue
		}

		for memName := range pkg.Members { //loop through all members; the member may be a func, a type, etc

			//check if this member is a type
			memAsType := pkg.Type(memName)
			if memAsType != nil {

				//check if this member is in our interested path
				if config.IsPathIncluded(memAsType.String()) == false {
					continue
				}

				structName := memAsType.String()
				fieldsStr := memAsType.Object().Type().Underlying().String()

				if !strings.HasPrefix(fieldsStr, "struct{") || fieldsStr == "struct{}" {
					continue
				}
				fieldsStr = strings.Replace(fieldsStr, "struct{", "", 1)
				fieldsStr = fieldsStr[:len(fieldsStr)-1] //delete the last char, which is "}"
				fields := strings.Split(fieldsStr, "; ")
				if len(fields) == 0 {
					continue
				} else {
					str := strings.ReplaceAll(fields[0], " ", "")
					if len(str) == 0 {
						continue
					}
				}

				structField := make(map[string]string)
				for _, field := range fields {
					fieldElement := strings.Split(field, " ")
					var fieldName, fieldType string
					if len(fieldElement) == 1 { //this is an anonymous field
						fieldName = fieldElement[0]
						lastDotIndex := strings.LastIndex(fieldName, ".") // from "*github.com/coreos/etcd/mvcc.store", we only want "store"
						fieldName = fieldName[lastDotIndex+1:]
						//fmt.Println("Anonymous field:",field_element[0],"\trefined:",field_name,"\tstruct.Name:",struct_name)

						fieldType = fieldElement[0]
						if fieldElement[0] == "chan" && len(fieldElement) > 1 {
							fieldType = "chan " + fieldElement[1]
						}
					} else {
						fieldName = fieldElement[0]
						fieldType = fieldElement[1]
						if fieldElement[1] == "chan" && len(fieldElement) > 2 {
							fieldType = "chan " + fieldElement[2]
						}
					}
					structField[fieldName] = fieldType
				}
				newStructPtr := &MyStruct{
					Name:  structName,
					Field: structField,
				}

				allStructs = append(allStructs, newStructPtr)

			}
		}
	}

	return allStructs
}

func ListAllMethods() []*ssa.Function {
	methodset := *new([]*ssa.Function)

	fnsInProg := ssautil.AllFunctions(config.Prog)
	for fnInProg := range fnsInProg { // a cumbersome loop, looping through all functions in the program
		methodPrefix := ")."
		var str string
		if fnInProg.Pkg == nil {
			str = fnInProg.String()

		} else {
			if config.IsPathIncluded(fnInProg.Pkg.Pkg.Path()) == false {
				continue
			}
			str = fnInProg.RelString(fnInProg.Pkg.Pkg)
		}
		if strings.Contains(str, methodPrefix) {
			//this function is a method of mem_as_type, and it is in pkg
			methodset = append(methodset, fnInProg)
		}
	}

	var result = *new([]*ssa.Function)
	for _, method := range methodset {
		if method.Pkg != nil && method.Synthetic == "" {
			result = append(result, method)
		}
	}

	return result
}

func AliveMutexs(targetInst ssa.Instruction) []string {

	//There are 4 maps for every inst in target_inst.Parent(); map1_gen[inst] lists the mutex/rwmutex generated by this inst;
	//map2_kill[inst] lists the mutex/rwmutex killed by this inst; map3_before[inst] lists mutexes/rwmutexes that haven't been unlocked before this inst
	//map4_after[inst] lists mutexes/rwmutexes that haven't been unlocked after this inst
	map1_gen = make(map[ssa.Instruction]string)
	map2_kill = make(map[ssa.Instruction]string)
	map3_before = make(map[ssa.Instruction][]string)
	map4_after = make(map[ssa.Instruction][]string)

	//fill map1 and map2
	prepareMap1Map2(targetInst, false)
	flagEmptyMap1 := true
	for _, lockName := range map1_gen {
		if lockName != "" {
			flagEmptyMap1 = false
			break
		}
	}
	if flagEmptyMap1 == true {
		return []string{}
	}

	//fill map3 and map4, let
	prepareMap3Map4(targetInst)
	ptrHeadInst := findHeadInst(targetInst)
	todo := *new([]*ssa.Instruction)
	todo = append(todo, ptrHeadInst)

	for len(todo) > 0 {
		inst := *todo[0]

		var previousInsts []*ssa.Instruction
		previousInsts = calcPreviousInsts(inst)
		var before []string
		if len(previousInsts) == 0 { //This is the first time this loop is invoked
			before = []string{}

		} else if len(previousInsts) == 1 {
			before = map4_after[*previousInsts[0]]
		} else { //Union the map4_after of all previous inst
			before = unionPrevInst(previousInsts)
		}
		map3_before[inst] = before

		gen := map1_gen[inst]
		kill := map2_kill[inst]
		after := calcAfter(before, gen, kill)

		todo = deleteTodo(todo, inst)
		if stringSliceEqual(map4_after[inst], after) == false {
			map4_after[inst] = after
			todo = appendInOrderTodo(todo, inst) //The order is: if the following inst is the beginning of a BB, append it to the end of todo_list
			//		if the following inst is not the beginning of a BB, append it to the beginning of todo_list
		}

	}

	return map3_before[targetInst]

}

func unionPrevInst(previousInsts []*ssa.Instruction) []string {
	var result []string
	for _, previousInst := range previousInsts {
		for _, str := range map4_after[*previousInst] {
			if isStrInSlice(str, result) == false && str != "init" { //"init" is the initial value in map4_after, see func prepare_map3_map4()
				result = append(result, str)
			}
		}
	}
	return result
}

func isStrInSlice(str string, slice []string) bool {
	for _, sliceStr := range slice {
		if sliceStr == str {
			return true
		}
	}
	return false
}

func appendInOrderTodo(todo []*ssa.Instruction, inst ssa.Instruction) (result []*ssa.Instruction) {
	//if the next_inst is the head of a BB, append it to the end of todo_list
	//if the next_inst is not the head of a BB, append it to the beginning of todo_list

	nextInsts := calcNextInsts(inst)
	var headOfBbInsts []*ssa.Instruction
	var notHeadOfBbInsts []*ssa.Instruction
	for _, nextInst := range nextInsts {
		if isInstInSlice(*nextInst, todo) == true {
			continue
		}
		if bb := (*nextInst).Block(); bb.Instrs[0] == *nextInst { //next_inst is the head of a bb
			headOfBbInsts = append(headOfBbInsts, nextInst)
		} else {
			notHeadOfBbInsts = append(notHeadOfBbInsts, nextInst)
		}
	}

	for _, notHeadInst := range notHeadOfBbInsts {
		result = append(result, notHeadInst)
	}
	for _, oldInst := range todo {
		result = append(result, oldInst)
	}
	for _, headInst := range headOfBbInsts {
		result = append(result, headInst)
	}

	return
}

func isInstInSlice(inst ssa.Instruction, slice []*ssa.Instruction) bool {
	for _, sliceInst := range slice {
		if *sliceInst == inst {
			return true
		}
	}
	return false
}

func calcNextInsts(inst ssa.Instruction) []*ssa.Instruction {
	if IsInstEndOfFn(inst) { //case1: inst is the end of whole function
		return []*ssa.Instruction{}
	}

	for _, bb := range inst.Parent().Blocks { //case2: inst is the end of a bb (but not the end of whole function)
		if inst == *lastInstBb(*bb) {
			var result []*ssa.Instruction
			for _, succBb := range bb.Succs {
				result = append(result, firstInstBb(*succBb))
			}
			return result
		}
	}

	for _, bb := range inst.Parent().Blocks { //case3: inst is not the end of a bb
		for index, _ := range bb.Instrs {
			if inst == bb.Instrs[index] {
				var result []*ssa.Instruction
				result = append(result, &bb.Instrs[index+1])
				return result
			}
		}
	}

	fmt.Println("Error when calculating previous insts for inst:", inst)
	panic(inst)

}

func IsInstEndOfFn(inst ssa.Instruction) bool {
	fnParent := *inst.Parent()
	allBbs := fnParent.Blocks
	if len(allBbs) == 0 {
		return false
	}

	for _, bb := range allBbs {
		if len(bb.Succs) == 0 {
			lastInst := lastInstBb(*bb)
			if inst == *lastInst {
				return true
			}
		}
	}

	return false
}

func stringSliceEqual(slice1 []string, slice2 []string) bool {
	if len(slice1) != len(slice2) {
		return false
	}
	for _, str1 := range slice1 {
		flagFound := false
		for _, str2 := range slice2 {
			if str1 == str2 {
				flagFound = true
			}
		}
		if flagFound == false {
			return false
		}
	}
	return true
}

func deleteTodo(todo []*ssa.Instruction, inst ssa.Instruction) []*ssa.Instruction {
	var result []*ssa.Instruction
	for _, todoInst := range todo {
		if *todoInst != inst {
			result = append(result, todoInst)
		}
	}

	return result
}

func calcAfter(before []string, gen string, kill string) []string {

	var after []string
	after = before
	//before + gen
	if gen != "" {
		after = addMutexToMutexs(after, gen)
	}

	if kill != "" {
		after = removeMutexFromMutexs(after, kill)
	}

	return after

}

func removeMutexFromMutexs(targetSlice []string, delete string) []string {
	var result []string
	for _, str := range targetSlice {
		if str != delete {
			result = append(result, str)
		}
	}

	return result
}

func addMutexToMutexs(targetSlice []string, add string) []string {
	for _, str := range targetSlice {
		if str == add {
			return targetSlice
		}
	}
	result := append(targetSlice, add)
	return result
}

func calcPreviousInsts(inst ssa.Instruction) []*ssa.Instruction {
	if isInstHeadOfFn(inst) { //case1: inst is the head of whole function
		return []*ssa.Instruction{}
	}

	bb := inst.Block()
	if inst == bb.Instrs[0] { //case2: inst is the head of a bb (but not the head of whole function)
		var result []*ssa.Instruction
		for _, predBb := range bb.Preds {
			result = append(result, lastInstBb(*predBb))
		}
		return result
	}

	//case3: inst is not the head of a bb
	for index, _ := range bb.Instrs {
		if inst == bb.Instrs[index] {
			var result []*ssa.Instruction
			result = append(result, &bb.Instrs[index-1])
			return result
		}
	}

	fmt.Println("Error when calculating previous insts for inst:", inst)
	return []*ssa.Instruction{}

}

func lastInstBb(bb ssa.BasicBlock) *ssa.Instruction {
	insts := bb.Instrs
	if len(insts) == 0 {
		return nil
	}

	lastInst := insts[len(insts)-1]
	return &lastInst
}

func firstInstBb(bb ssa.BasicBlock) *ssa.Instruction {
	insts := bb.Instrs
	if len(insts) == 0 {
		return nil
	}

	firstInst := insts[0]
	return &firstInst
}

func isInstHeadOfFn(inst ssa.Instruction) bool {
	bb := *inst.Parent().Blocks[0]
	return bb.Instrs[0] == inst
}

func IsSensitiveField(field *FieldUsage) bool {
	if field.FieldName == "ID" || field.FieldName == "lb" || field.FieldName == "Meta" || field.FieldName == "GossipInterval" || field.FieldName == "nlHandle" {
		return true
	}
	return false
}

// if is_brutal == true, then when we decide whether a callee is Lock/Unlock, we use case_insensive_contains
func prepareMap1Map2(targetInst ssa.Instruction, isBrutal bool) {
	targetPosition := (config.Prog.Fset).Position(targetInst.Pos())
	_ = targetPosition
	allBbs := targetInst.Parent().Blocks
	for _, bb := range allBbs {
		for _, inst := range bb.Instrs {

			//inst_position := (config.Prog.Fset).Position(inst.Pos())
			var primitiveLocked string
			primitiveLocked = ""
			map1_gen[inst] = primitiveLocked

			var primitiveUnlocked string
			primitiveUnlocked = ""
			map2_kill[inst] = primitiveUnlocked

			if instinfo.IsDefer(inst) {

			} else if instinfo.IsMutexLock(inst) || instinfo.IsRwmutexLock(inst) || instinfo.IsRwmutexRlock(inst) ||
				((isBrutal == false && IsSelfLock(inst)) || (isBrutal == true && IsSelfLockBrutal(inst))) {
				var primitive_locked string
				if instinfo.IsMutexLock(inst) {
					primitive_locked = string(FindStmtMatch(inst) + "_mutex")

				} else if instinfo.IsRwmutexLock(inst) {
					primitive_locked = string(FindStmtMatch(inst) + "_rwmutexW")

				} else if instinfo.IsRwmutexRlock(inst) {
					primitive_locked = string(FindStmtMatch(inst) + "_rwmutexR")
				} else {

					primitive_locked = string(FindStmtMatch(inst) + "_unknown")
				}
				map1_gen[inst] = primitive_locked

			} else if instinfo.IsMutexUnlock(inst) || instinfo.IsRwmutexUnlock(inst) || instinfo.IsRwmutexRunlock(inst) ||
				((isBrutal == false && IsSelfUnlock(inst)) || (isBrutal == true && IsSelfUnlockBrutal(inst))) {
				primitiveLocked = ""
				map1_gen[inst] = primitiveLocked

				var primitive_unlocked string
				if instinfo.IsMutexUnlock(inst) {
					primitive_unlocked = string(FindStmtMatch(inst) + "_mutex")

				} else if instinfo.IsRwmutexUnlock(inst) {
					primitive_unlocked = string(FindStmtMatch(inst) + "_rwmutexW")

				} else if instinfo.IsRwmutexRunlock(inst) {
					primitive_unlocked = string(FindStmtMatch(inst) + "_rwmutexR")
				} else {
					primitive_unlocked = string(FindStmtMatch(inst) + "_unknown")
				}

				map2_kill[inst] = primitive_unlocked
			} else if flagIsGoUnlock, primitive_unlocked := isGoUnlock(inst, isBrutal); flagIsGoUnlock == true {
				primitiveLocked = ""
				map1_gen[inst] = primitiveLocked
				map2_kill[inst] = primitive_unlocked
			}
		}
	}
}

func isGoUnlock(inst ssa.Instruction, isBrutal bool) (bool, string) {
	instAsGo, ok := inst.(*ssa.Go)
	if !ok {
		return false, ""
	}
	callCommon := instAsGo.Call
	var goFn *ssa.Function = nil
	if callCommon.IsInvoke() == true { //If this is a call to method, we can't track
		return false, ""
	} else {
		callcommonFn, ok := callCommon.Value.(*ssa.Function) //callCommon.Value can be *ssa.Function or *ssa.Closure or other types that we don't care
		if ok {
			goFn = callcommonFn
		} else {
			closure, ok := callCommon.Value.(*ssa.MakeClosure)
			if ok {
				closureFn, ok := closure.Fn.(*ssa.Function)
				if ok {
					goFn = closureFn
				}
			}
		}
	}
	if goFn == nil {
		return false, ""
	}

	//Now go_fn is the function being called by go statement
	goFn.DomPreorder()
	for _, bb := range goFn.Blocks {
		for _, inst := range bb.Instrs {
			if instinfo.IsMutexUnlock(inst) || instinfo.IsRwmutexUnlock(inst) || instinfo.IsRwmutexRunlock(inst) ||
				((isBrutal == false && IsSelfUnlock(inst)) || (isBrutal == true && IsSelfUnlockBrutal(inst))) {
				primitive_unlocked := ""
				if instinfo.IsMutexUnlock(inst) {
					primitive_unlocked = FindStmtMatch(inst) + "_mutex"

				} else if instinfo.IsRwmutexUnlock(inst) {
					primitive_unlocked = FindStmtMatch(inst) + "_rwmutexW"

				} else if instinfo.IsRwmutexRunlock(inst) {
					primitive_unlocked = FindStmtMatch(inst) + "_rwmutexR"
				} else {
					primitive_unlocked = FindStmtMatch(inst) + "_unknown"
				}
				return true, primitive_unlocked
			}
		}
	}
	return false, ""
}

func FindStmtMatch(inst ssa.Instruction) string {
	instPosition := (config.Prog.Fset).Position(inst.Pos())
	filename := instPosition.Filename
	line := instPosition.Line
	if line < 1 {
		return ""
	}

	strSameLine, err := util.ReadFileLine(filename, line)
	if err != nil {
		fmt.Println("Error: during read file:", filename, "\tline:", line, "\tfor inst:", inst)
		return ""
	}

	if indexComment := strings.Index(strSameLine, "//"); indexComment > -1 {
		strSameLine = strSameLine[:indexComment]
	}
	var mutexName string
	if indexLock := strings.Index(strSameLine, "Lock"); indexLock > -1 {
		mutexName = strSameLine[:indexLock]
	} else if indexUnlock := strings.Index(strSameLine, "Unlock"); indexUnlock > -1 {
		mutexName = strSameLine[:indexUnlock]
	} else if indexRunlock := strings.Index(strSameLine, "RUnlock"); indexRunlock > -1 {
		mutexName = strSameLine[:indexRunlock]
	} else if indexLastDot := strings.LastIndex(strSameLine, "."); indexLastDot > -1 {
		mutexName = strSameLine[:indexLastDot]
	}

	if strings.Contains(mutexName, "defer") {
		strSplit := strings.Split(mutexName, " ")
		mutexName = strSplit[len(strSplit)-1]
	}
	mutexName = strings.TrimSpace(mutexName)

	return mutexName

}

func prepareMap3Map4(target_inst ssa.Instruction) {
	allBbs := target_inst.Parent().Blocks
	for _, bb := range allBbs {
		for _, inst := range bb.Instrs {

			var s []string
			map3_before[inst] = s
			var s2 = []string{"init"}
			map4_after[inst] = s2
		}
	}
}

func findHeadInst(targetInst ssa.Instruction) *ssa.Instruction {
	allBbs := targetInst.Parent().Blocks
	for _, bb := range allBbs {
		for _, inst := range bb.Instrs {
			return &inst
		}
	}
	fmt.Println("Error: can't find head_inst for target_inst:", targetInst)
	return nil
}

// If target_inst is a ssa.Call and it is calling a method or function containing string "lock", we believe it is calling a function containing a lock
func IsSelfLockBrutal(target_inst ssa.Instruction) bool {
	instAsCall, ok := target_inst.(*ssa.Call)
	if !ok {
		return false
	}
	if instAsCall.Call.IsInvoke() == true {
		if caseInsensitiveContains(instAsCall.Call.Method.Name(), "lock") {
			return true
		}
	} else {
		callee, ok := instAsCall.Call.Value.(*ssa.Function)
		if ok {
			if caseInsensitiveContains(callee.Name(), "lock") {
				return true
			}
		}
	}
	return false
}

func caseInsensitiveContains(s, substr string) bool {
	s, substr = strings.ToUpper(s), strings.ToUpper(substr)
	return strings.Contains(s, substr)
}

// If target_inst is a ssa.Call and it is calling a method naming "*.Lock()", we believe it is calling a function containing a lock
//
//	If it is calling a function that has a Mis-Unlock behavior, we believe it is calling a function containing a lock
func IsSelfLock(target_inst ssa.Instruction) bool {
	instAsCall, ok := target_inst.(*ssa.Call)
	if !ok {
		return false
	}
	if instAsCall.Call.IsInvoke() == true {
		if instAsCall.Call.Method.Name() == "Lock" {
			return true
		}
	} else {
		callee, ok := instAsCall.Call.Value.(*ssa.Function)
		if !ok {
			return false
		}
		if callee.Name() != "Lock" {
			return false
		}
		instReturn := findOneReturn(callee)
		if instReturn == nil {
			return false
		}
		if len(AliveMutexs(instReturn)) == 0 {
			return false
		} else {
			return true
		}

	}
	return false
}

// If target_inst is a ssa.Call and it is calling a method or function containing "unlock", we believe it is calling a function containing a Unlock
func IsSelfUnlockBrutal(targetInst ssa.Instruction) bool {
	instAsCall, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}
	if instAsCall.Call.IsInvoke() == true {
		if caseInsensitiveContains(instAsCall.Call.Method.Name(), "unlock") {
			return true
		}
	} else {
		callee, ok := instAsCall.Call.Value.(*ssa.Function)
		if ok {
			if caseInsensitiveContains(callee.Name(), "unlock") {
				return true
			}
		}
	}
	return false
}

// If target_inst is a ssa.Call and it is calling something naming "*.Unlock()", we believe it is calling a function containing a Unlock
func IsSelfUnlock(targetInst ssa.Instruction) bool {
	instAsCall, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}
	if instAsCall.Call.IsInvoke() == true {
		if instAsCall.Call.Method.Name() == "Unlock" {
			return true
		}
	} else {
		callee, ok := instAsCall.Call.Value.(*ssa.Function)
		if !ok {
			return false
		}
		if callee.Name() == "Unlock" {
			return true
		}

	}
	return false
}

func findOneReturn(fn *ssa.Function) ssa.Instruction {
	for _, bb := range fn.Blocks {
		for _, inst := range bb.Instrs {
			_, ok := inst.(*ssa.Return)
			if ok {
				return inst
			}
		}
	}
	return nil
}
