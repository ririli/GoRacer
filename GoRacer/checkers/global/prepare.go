package global

import (
	"GoRacer/GoRacer/analysis"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
	"GoRacer/GoRacer/util"
	"strings"
)

var Map2gen map[ssa.Instruction]string
var Map2kill map[ssa.Instruction]string
var Map2before map[ssa.Instruction][]string
var Map2after map[ssa.Instruction][]string

func ListAllGlobals() {
	for _, pkg := range config.Prog.AllPackages() {
		if pkg == nil {
			continue
		}
		if config.IsPathIncluded(pkg.Pkg.Path()) == false {
			continue
		}

		//循环查找所有的member, 找到类型是 type 的 member
		for memName := range pkg.Members {
			//fmt.Println("memName", memName)
			memAsVar := pkg.Var(memName)
			if memAsVar != nil {
				// 判断是不是在待检测的项目中的 member，采用相对路径判断的方法
				if config.IsPathIncluded(memAsVar.String()) == false {
					continue
				}
				globalName := memAsVar.Name()
				if strings.Contains(globalName, "init$") {
					continue
				}
				vecAllGlobals = append(vecAllGlobals, globalName)
			}
		}
	}
}

func ListAllFunctions() []*ssa.Function {
	allFunctions := *new([]*ssa.Function)

	for fn := range ssautil.AllFunctions(config.Prog) {
		if fn.Pkg == nil {
			continue
		}

		if config.IsPathIncluded(fn.Pkg.Pkg.Path()) == false || strings.HasSuffix(fn.String(), ".init") {
			continue
		}

		allFunctions = append(allFunctions, fn)
	}

	return allFunctions
}

func prepareMyGlobals() {
	for _, method := range vecAllMethods {
		traverseFunc(method)
	}
}

func traverseFunc(fn *ssa.Function) {
	if fn.Blocks == nil {
		return
	}
	traverseBasisBlock(fn)
}

func traverseBasisBlock(fn *ssa.Function) {
	for _, bb := range fn.Blocks {
		for _, inst := range bb.Instrs {
			switch inst.(type) {
			case *ssa.UnOp, *ssa.Store, *ssa.Call:
				for _, global := range vecAllGlobals {
					if strings.Contains(inst.String(), global) {
						if isInstInteresting(inst) == false {
							continue
						}

						ptrGlobal := findGlobalPtr(global)
						listMutexes := getMutexScope(inst)
						ptrGlobal.Field[global][inst] = listMutexes
					}
				}
			}
		}
	}
}

func isGlobalUsage(strSameLine string, fieldName string) bool {
	return strings.Contains(strSameLine, fieldName)
}

func isInstInteresting(targetInst ssa.Instruction) bool {
	if instinfo.IsDefer(targetInst) { // if target_inst is a defer, it may not be possible to determine its previous locks, because there may be deferred lock/unlock
		return false
	}

	if inspectStmt(targetInst) == false {
		return false
	}

	return true
}

func inspectStmt(inst ssa.Instruction) bool {
	instPosition := config.Prog.Fset.Position(inst.Pos())
	filename := instPosition.Filename
	line := instPosition.Line

	if line < 1 {
		return false
	}

	strSameLine, err := util.ReadFileLine(filename, line)
	if err != nil {
		panic(err)
	}

	if strings.Contains(strSameLine, ".Lock()") || strings.Contains(strSameLine, ".Unlock()") ||
		strings.Contains(strSameLine, ".RLock()") || strings.Contains(strSameLine, ".RUnlock()") {
		return false
	}

	if strings.Contains(strSameLine, "make(") || strings.Contains(strSameLine, "new(") {
		return false
	}

	return true
}

func findGlobalPtr(global string) *myGlobal {
	var targetStructPtr *myGlobal

outer:
	for _, stru := range allMyGlobals {
		for fieldName := range stru.Field {
			if fieldName == global {
				targetStructPtr = stru

				break outer
			}
		}
	}

	return targetStructPtr
}

func distinguishInstrs(loadInstrs []ssa.Instruction, storeInstrs []ssa.Instruction, noMutexGlobal *UsageOfGlobal) ([]ssa.Instruction, []ssa.Instruction) {
	for instr := range noMutexGlobal.Usage {
		switch instr.(type) {
		case *ssa.UnOp:
			//	fmt.Println(util.PosInst(instr), "unop")
			instPosition := config.Prog.Fset.Position(instr.Pos())
			filename := instPosition.Filename
			line := instPosition.Line
			if line < 1 {
				continue
			}

			str, err := util.ReadFileLine(filename, line)
			if err != nil {
				panic(err)
			}

			if strings.Contains(str, noMutexGlobal.GlobalName+"(") { //globalname(para)
				loadInstrs = append(loadInstrs, instr)
			}
			if strings.Contains(str, "=") {
				if strings.Contains(str, "==") || strings.Contains(str, "!=") {
					loadInstrs = append(loadInstrs, instr)
				} else {
					globalIndex := strings.Index(str, noMutexGlobal.GlobalName)
					equalIndex := strings.Index(str, "=")

					if globalIndex < equalIndex {
						storeInstrs = append(storeInstrs, instr)
					} else {
						loadInstrs = append(loadInstrs, instr)
					}
				}
			} else if isGlobalUsage(str, noMutexGlobal.GlobalName) { // such as: (f.field) || f.field || (f.field, d)
				if !config.CfgInitializing {
					if strings.Contains(str, ",") { // such as: (f.field, d)  // delete(map, key)
						//fmt.Println((fSet).Position(referrer.Pos()))
						storeInstrs = append(storeInstrs, instr)
					} else { // such as: (f.field) || f.field  // len(variable)
						loadInstrs = append(loadInstrs, instr)
					}
				}
			} else if instr.(*ssa.UnOp).Op.String() == "*" {
				loadInstrs = append(loadInstrs, instr)
			}

		case *ssa.Store:
			//	fmt.Println(util.PosInst(instr), "store")
			storeInstrs = append(storeInstrs, instr)

		case *ssa.Call: // 系统提供的函数的调用
			//	fmt.Println(util.PosInst(instr), "call")
			for fnName, fnType := range config.AtomicFunctions {
				if strings.Contains(instr.String(), fnName) {
					if fnType == "load" {
						loadInstrs = append(loadInstrs, instr)
					} else {
						storeInstrs = append(storeInstrs, instr)
					}
				}
			}
		}
	}

	return loadInstrs, storeInstrs
}

func getInstMakeClosure(targetInst ssa.Instruction) (callSite ssa.Instruction) {
	defer func() {
		config.RecursionNum = 0
	}()

	if config.RecursionNum > config.MaxDepth {
		config.RecursionNum = 0
		return
	}

	if targetInst == nil {
		return
	}

	node := config.CallGraph.Nodes[targetInst.Parent()]
	//posi := config.Prog.Fset.Position(targetInst.Parent().Pos())
	//fmt.Println("----", posi.Filename, strconv.Itoa(posi.Line))
	//change
	if node == nil {
		return
	}
	if node.In == nil {
		return
	}
	for _, eg := range node.In {
		switch eg.Site.(type) {
		case *ssa.Go:
			callSite = eg.Site
			return
		}

		config.RecursionNum++

		return getInstMakeClosure(eg.Site)
	}
	return
}

func IsInstGoInLoop(instGo ssa.Instruction) bool {
	if instGo == nil {
		return false
	}

	//loop := analysis.NewLoopAnalysis(instGo.Parent())
	//fmt.Println("NewLoopAnalysis: ", loop.MapLoopHead2BodyBB)
	//fmt.Println("NewLoopAnalysis: ", loop.MapBodyBb2LoopHead)

	loops := analysis.FindLoops(instGo.Parent())
	for _, loop := range loops {
		for bb := range loop {
			if bb == instGo.Block() {
				return true
			}
		}
	}

	return false
}

func getMutexScope(targetInst ssa.Instruction) []string {
	Map2gen = make(map[ssa.Instruction]string)      //Map2gen[inst] lists the Mutex/RWMutex generated by this inst;
	Map2kill = make(map[ssa.Instruction]string)     //Map2kill[inst] lists the Mutex/RWMutex killed by this inst;
	Map2before = make(map[ssa.Instruction][]string) //Map2before[inst] lists Mutexes/RWMutexes that haven't been unlocked before this inst
	Map2after = make(map[ssa.Instruction][]string)  //Map2after[inst] lists Mutexes/RWMutexes that haven't been unlocked after this inst

	prepareMap1Map2(targetInst, false)

	flag := true
	for _, lockName := range Map2gen {
		if lockName != "" {
			flag = false
			break
		}
	}
	if flag == true {
		return []string{}
	}

	prepareMap3Map4(targetInst)

	headInst := findHeadInst(targetInst) // ; var ccr *testdata\3090\grpc3090_test.go.ccResolverWrapper @ 41:2 is ccr
	todo := *new([]*ssa.Instruction)
	todo = append(todo, headInst)

	for len(todo) > 0 {
		inst := *todo[0]

		var previousInsts []*ssa.Instruction
		previousInsts = findPreviousInsts(inst)

		var before []string
		if len(previousInsts) == 0 { //This is the first time this loop is invoked
			before = []string{}

		} else if len(previousInsts) == 1 {
			before = Map2after[*previousInsts[0]]

		} else { //Union the map4_after of all previous inst
			before = unionPrevInst(previousInsts)
		}

		Map2before[inst] = before

		gen := Map2gen[inst]
		kill := Map2kill[inst]
		after := calcAfter(before, gen, kill)

		todo = deleteTodo(todo, inst)
		if isEqual(Map2after[inst], after) == false {
			Map2after[inst] = after
			todo = addInOrderTodo(todo, inst) //The order is: if the following inst is the beginning of a BB, append it to the end of todo_list
			//		if the following inst is not the beginning of a BB, append it to the beginning of todo_list
		}
	}

	return Map2before[targetInst]
}

func unionPrevInst(previousInsts []*ssa.Instruction) []string {
	var result []string
	for _, previousInst := range previousInsts {
		for _, str := range Map2after[*previousInst] {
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

func addInOrderTodo(todo []*ssa.Instruction, inst ssa.Instruction) (result []*ssa.Instruction) {
	//if the next_inst is the head of a BB, append it to the end of todo_list
	//if the next_inst is not the head of a BB, append it to the beginning of todo_list
	var headInsts []*ssa.Instruction
	var notHeadInsts []*ssa.Instruction

	nextInsts := calcNextInsts(inst)
	for _, nextInst := range nextInsts {
		if isInstInSlice(*nextInst, todo) == true {
			continue
		}
		if bb := (*nextInst).Block(); bb.Instrs[0] == *nextInst { //next_inst is the head of a bb
			headInsts = append(headInsts, nextInst)
		} else {
			notHeadInsts = append(notHeadInsts, nextInst)
		}
	}

	for _, notHeadInst := range notHeadInsts {
		result = append(result, notHeadInst)
	}
	for _, oldInst := range todo {
		result = append(result, oldInst)
	}
	for _, headInst := range headInsts {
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
	if IsEndInst(inst) { //case1: inst is the end of whole function
		return []*ssa.Instruction{}
	}

	for _, bb := range inst.Parent().Blocks { //case2: inst is the end of a bb (but not the end of whole function)
		if inst == *calcLastInst(*bb) {
			var result []*ssa.Instruction
			for _, succ := range bb.Succs {
				result = append(result, calcFirstInst(*succ))
			}
			return result
		}
	}

	for _, bb := range inst.Parent().Blocks { //case3: inst is not the end of a bb
		for index := range bb.Instrs {
			if inst == bb.Instrs[index] {
				var result []*ssa.Instruction
				result = append(result, &bb.Instrs[index+1])
				return result
			}
		}
	}

	panic(inst)
}

func IsEndInst(inst ssa.Instruction) bool {
	parent := *inst.Parent()

	if len(parent.Blocks) == 0 {
		return false
	}

	for _, bb := range parent.Blocks {
		if len(bb.Succs) == 0 {
			lastInst := calcLastInst(*bb)
			if inst == *lastInst {
				return true
			}
		}
	}

	return false
}

func isEqual(slice1 []string, slice2 []string) bool {
	if len(slice1) != len(slice2) {
		return false
	}

	for _, str1 := range slice1 {
		flag := false

		for _, str2 := range slice2 {
			if str1 == str2 {
				flag = true
			}
		}

		if flag == false {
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
		after = addMutex(after, gen)
	}

	if kill != "" {
		after = removeMutex(after, kill)
	}

	return after
}

func removeMutex(targetSlice []string, delete string) []string {
	var result []string
	for _, str := range targetSlice {
		if str != delete {
			result = append(result, str)
		}
	}

	return result
}

func addMutex(targetSlice []string, add string) []string {
	for _, str := range targetSlice {
		if str == add {
			return targetSlice
		}
	}
	result := append(targetSlice, add)
	return result
}

func findPreviousInsts(inst ssa.Instruction) []*ssa.Instruction {
	if isHeadInst(inst) { //case1: inst is the head of whole function
		return []*ssa.Instruction{}
	}

	bb := inst.Block()
	if inst == bb.Instrs[0] { //case2: inst is the head of a bb (but not the head of whole function)
		var result []*ssa.Instruction
		for _, pred := range bb.Preds {
			result = append(result, calcLastInst(*pred))
		}
		return result
	}

	//case3: inst is not the head of a bb
	for index := range bb.Instrs {
		if inst == bb.Instrs[index] {
			var result []*ssa.Instruction
			result = append(result, &bb.Instrs[index-1])
			return result
		}
	}

	return []*ssa.Instruction{}
}

func calcLastInst(bb ssa.BasicBlock) *ssa.Instruction {
	vecInst := bb.Instrs
	if len(vecInst) == 0 {
		return nil
	}

	lastInst := vecInst[len(vecInst)-1]
	return &lastInst
}

func calcFirstInst(bb ssa.BasicBlock) *ssa.Instruction {
	vecInst := bb.Instrs
	if len(vecInst) == 0 {
		return nil
	}

	firstInst := vecInst[0]
	return &firstInst
}

func isHeadInst(inst ssa.Instruction) bool {
	bb := *inst.Parent().Blocks[0]
	return bb.Instrs[0] == inst
}

// if is_brutal == true, then when we decide whether a callee is Lock/Unlock, we use case_insensitive_contains
func prepareMap1Map2(targetInst ssa.Instruction, isBrutal bool) {
	for _, bb := range targetInst.Parent().Blocks {
		for _, inst := range bb.Instrs {

			if instinfo.IsDefer(inst) {
				if instinfo.IsMutexUnlock(inst) || instinfo.IsRwmutexUnlock(inst) || instinfo.IsRwmutexRunlock(inst) {
					continue
				}
			}

			var primitiveLocked string
			primitiveLocked = ""
			Map2gen[inst] = primitiveLocked

			var primitiveUnlocked string
			primitiveUnlocked = ""
			Map2kill[inst] = primitiveUnlocked

			if instinfo.IsMutexLock(inst) || instinfo.IsRwmutexLock(inst) || instinfo.IsRwmutexRlock(inst) ||
				((isBrutal == false && IsSelfLock(inst)) || (isBrutal == true && Is_self_lock_brutal(inst))) {

				var subPrimitiveLocked string
				if instinfo.IsMutexLock(inst) { // 可以找到项目中的 Lock 语句
					subPrimitiveLocked = FindMatchedStmt(inst) + "_mutex"
				} else if instinfo.IsRwmutexLock(inst) {
					subPrimitiveLocked = FindMatchedStmt(inst) + "_rwmutexW"
				} else if instinfo.IsRwmutexRlock(inst) {
					subPrimitiveLocked = FindMatchedStmt(inst) + "_rwmutexR"
				} else {
					subPrimitiveLocked = FindMatchedStmt(inst) + "_unknown"
				}

				Map2gen[inst] = subPrimitiveLocked

			} else if instinfo.IsMutexUnlock(inst) || instinfo.IsRwmutexUnlock(inst) || instinfo.IsRwmutexRunlock(inst) ||
				((isBrutal == false && IsSelfUnlock(inst)) || (isBrutal == true && Is_self_unlock_brutal(inst))) {
				primitiveLocked = ""
				Map2gen[inst] = primitiveLocked

				var subPrimitiveUnlocked string
				if instinfo.IsMutexUnlock(inst) { // 可以找到项目中的 Unlock 语句
					subPrimitiveUnlocked = FindMatchedStmt(inst) + "_mutex"
				} else if instinfo.IsRwmutexUnlock(inst) {
					subPrimitiveUnlocked = FindMatchedStmt(inst) + "_rwmutexW"
				} else if instinfo.IsRwmutexRunlock(inst) {
					subPrimitiveUnlocked = FindMatchedStmt(inst) + "_rwmutexR"
				} else {
					subPrimitiveUnlocked = FindMatchedStmt(inst) + "_unknown"
				}

				Map2kill[inst] = subPrimitiveUnlocked

			} else if flag, unlockedPrimitive := unlockedGoCalling(inst, isBrutal); flag == true { // 是 go fn(), 并且没有加保护
				primitiveLocked = ""
				Map2gen[inst] = primitiveLocked
				Map2kill[inst] = unlockedPrimitive
			}
		}
	}
}

func unlockedGoCalling(inst ssa.Instruction, isBrutal bool) (bool, string) {
	instAsGo, ok := inst.(*ssa.Go)
	if !ok {
		return false, ""
	}
	callCommon := instAsGo.Call
	var go_fn *ssa.Function = nil
	if callCommon.IsInvoke() == true { //If this is a call to method, we can't track
		return false, ""
	} else {
		callCommon_fn, ok := callCommon.Value.(*ssa.Function)
		if ok {
			go_fn = callCommon_fn
		} else {
			closure, ok := callCommon.Value.(*ssa.MakeClosure)
			if ok {
				closure_fn, ok := closure.Fn.(*ssa.Function)
				if ok {
					go_fn = closure_fn
				}
			}
		}
	}
	if go_fn == nil {
		return false, ""
	}

	//Now go_fn is the function being called by go statement
	go_fn.DomPreorder()
	for _, bb := range go_fn.Blocks {
		for _, inst := range bb.Instrs {
			if instinfo.IsMutexUnlock(inst) || instinfo.IsRwmutexUnlock(inst) || instinfo.IsRwmutexRunlock(inst) ||
				((isBrutal == false && IsSelfUnlock(inst)) || (isBrutal == true && Is_self_unlock_brutal(inst))) {
				primitive_unlocked := ""
				if instinfo.IsMutexUnlock(inst) {
					primitive_unlocked = FindMatchedStmt(inst) + "_mutex"
				} else if instinfo.IsRwmutexUnlock(inst) {
					primitive_unlocked = FindMatchedStmt(inst) + "_rwmutexW"
				} else if instinfo.IsRwmutexRunlock(inst) {
					primitive_unlocked = FindMatchedStmt(inst) + "_rwmutexR"
				} else {
					primitive_unlocked = FindMatchedStmt(inst) + "_unknown"
				}
				return true, primitive_unlocked
			}
		}
	}

	return false, ""
}

func FindMatchedStmt(inst ssa.Instruction) string {
	strSameLine := inst.String()

	var mutexName string
	if strings.Index(strSameLine, "(")+1 == strings.Index(strSameLine, ")") {
		mutexName = "nil" + "."
	} else {
		if indexLock := strings.Index(strSameLine, ".Lock"); indexLock > -1 {
			//fmt.Println(inst, config.Prog.Fset.Position(inst.Pos()))
			//fmt.Println(strSameLine)
			mutexName = strSameLine[indexLock+5:len(strSameLine)-1] + "."
		} else if indexUnlock := strings.Index(strSameLine, "Unlock"); indexUnlock > -1 {
			mutexName = strSameLine[indexUnlock+7:len(strSameLine)-1] + "."
		} else if indexRUnlock := strings.Index(strSameLine, "RUnlock"); indexRUnlock > -1 {
			mutexName = strSameLine[indexRUnlock+8:len(strSameLine)-1] + "."
		}
	}

	return mutexName
}

func prepareMap3Map4(targetInst ssa.Instruction) {
	for _, bb := range targetInst.Parent().Blocks {
		for _, inst := range bb.Instrs {

			var s []string
			Map2before[inst] = s
			var s2 = []string{"init"}
			Map2after[inst] = s2
		}
	}
}

// 返回 待检查语句所在 function/method 的第一句
func findHeadInst(targetInst ssa.Instruction) *ssa.Instruction {
	for _, bb := range targetInst.Parent().Blocks {
		for _, inst := range bb.Instrs {
			return &inst
		}
	}

	return nil
}

//If target_inst is a ssa.Call and it is calling a method or function containing string "lock", we believe it is calling a function containing a lock

func Is_self_lock_brutal(targetInst ssa.Instruction) bool {
	call, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}

	if call.Call.IsInvoke() == true {
		if caseInsensitiveContains(call.Call.Method.Name(), "lock") {
			return true
		}

	} else {
		callee, ok := call.Call.Value.(*ssa.Function)
		if ok {
			if caseInsensitiveContains(callee.Name(), "lock") {
				return true
			}
		}
	}

	return false
}

func caseInsensitiveContains(s string, substr string) bool {
	s = strings.ToUpper(s)
	substr = strings.ToUpper(substr)

	return strings.Contains(s, substr)
}

// If target_inst is a ssa.Call and it is calling a method naming "*.Lock()", we believe it is calling a function containing a lock
// If it is calling a function that has a Mis-Unlock behavior, we believe it is calling a function containing a lock

func IsSelfLock(targetInst ssa.Instruction) bool {
	call, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}

	if call.Call.IsInvoke() == true {
		if call.Call.Method.Name() == "Lock" {
			return true
		}

	} else {
		callee, ok := call.Call.Value.(*ssa.Function)
		if !ok {
			return false
		}
		if callee.Name() != "Lock" {
			return false
		}
		instReturn := find_one_return(callee)
		if instReturn == nil {
			return false
		}
		if len(getMutexScope(instReturn)) == 0 {
			return false
		} else {
			return true
		}

	}

	return false
}

//If target_inst is a ssa.Call and it is calling a method or function containing "unlock", we believe it is calling a function containing a Unlock

func Is_self_unlock_brutal(targetInst ssa.Instruction) bool {
	call, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}

	if call.Call.IsInvoke() == true {
		if caseInsensitiveContains(call.Call.Method.Name(), "unlock") {
			return true
		}

	} else {
		callee, ok := call.Call.Value.(*ssa.Function)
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
	call, ok := targetInst.(*ssa.Call)
	if !ok {
		return false
	}

	if call.Call.IsInvoke() == true {
		if call.Call.Method.Name() == "Unlock" {
			return true
		}

	} else {
		callee, ok := call.Call.Value.(*ssa.Function)
		if !ok {
			return false
		}
		if callee.Name() == "Unlock" {
			return true
		}

	}

	return false
}

func find_one_return(fn *ssa.Function) ssa.Instruction {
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

func distinguishGlobals(hasMutexFields []*UsageOfGlobal, noMutexFields []*UsageOfGlobal) ([]*UsageOfGlobal, []*UsageOfGlobal) {
	for _, aGlobal := range allMyGlobals {
		for fieldName, fieldMap := range aGlobal.Field {
			flagSusp := false

			for _, mutexes := range fieldMap {
				if len(mutexes) > 0 {
					flagSusp = true
				}
			}

			if flagSusp {
				suspField := UsageOfGlobal{
					GlobalName:   fieldName,
					Usage:        fieldMap,
					DebugUsage:   make(map[string][]string),
					NumLocked:    0,
					NumNotLocked: 0,
				}

				hasMutexFields = append(hasMutexFields, &suspField)

			} else { // 后来添加的内容, 用来保存那些根本没有锁保护的 struct fields
				suspField := UsageOfGlobal{
					GlobalName:   fieldName,
					Usage:        fieldMap,
					DebugUsage:   make(map[string][]string),
					NumLocked:    0,
					NumNotLocked: 0,
				}

				noMutexFields = append(noMutexFields, &suspField)
			}
		}
	}
	return hasMutexFields, noMutexFields
}

// IsFalsePositive A strategy to reduce FP: if the unprotected instruction meets one of the following conditions, then it is FP:
// (1) When its parent is called, there is a mutex alive
// (2) call_inst is the instruction in another function that calls its parent
func IsFalsePositive(targetInst ssa.Instruction) bool {
	flag := recursive(targetInst, 0)
	return flag
}

// 递归判断是不是误报
func recursive(targetInst ssa.Instruction, count int) bool {
	// strategy 1: when its parent is called, there is a mutex alive
	if count >= config.StructFpLayer {
		return true
	}

	if len(getMutexScope(targetInst)) > 0 {
		return true
	}

	// 以下的操作是递归查看之前的调用是不是加锁的情况
	callInsts := listCallInsts(targetInst)
	numCallInsts := len(callInsts)
	if numCallInsts == 0 {
		return false
	}

	numFpCallInst := 0
	for _, callInst := range callInsts {
		if len(getMutexScope(callInst)) > 0 {
			numFpCallInst++
			continue
		}

		if callInst.Parent().Name() == targetInst.Parent().Name() { // This will cause recursively visit the same function
			continue
		}

		count++
		if recursive(callInst, count) == true {
			numFpCallInst++
			continue
		}
	}

	if float32(numFpCallInst)/float32(numCallInsts) > config.StructFpRatio {
		return true
	} else {
		return false
	}
}

func listCallInsts(targetInst ssa.Instruction) []ssa.Instruction {
	var callInsts []ssa.Instruction

	callInsts = FP_loop_pkg(callInsts, targetInst)
	return callInsts
}

func FP_loop_pkg(callInsts []ssa.Instruction, targetInst ssa.Instruction) []ssa.Instruction {
	targetPkg := targetInst.Parent().Pkg

	for memName := range targetPkg.Members {
		// check if this member is a var
		memVar := targetPkg.Var(memName)
		if memVar != nil {
			for _, method := range vecAllMethods {
				if method == nil || method.Pkg == targetPkg {
					continue
				}
				callInsts = FP_inside_func(method, callInsts, targetInst)
			}
		}
	}

	return callInsts
}

func FP_inside_func(fn *ssa.Function, callInsts []ssa.Instruction, targetInst ssa.Instruction) []ssa.Instruction {
	targetFnName := targetInst.Parent().Name()

	if fn.Blocks == nil { //meaning this is external function. You will see a lot of them if you use Ssa_build_packages
		return callInsts
	}

	for _, bb := range fn.Blocks { // loop all BBs
		for _, inst := range bb.Instrs { // loop all instructions

			call, ok := inst.(*ssa.Call)
			if !ok {
				continue
			}
			callCommon := call.Call

			var instFnName string
			if callCommon.IsInvoke() == true { //This is a call to a method of an interface
				instFnName = callCommon.Method.Name()
			} else { //This is a normal static call
				instFn, ok := callCommon.Value.(*ssa.Function)
				if !ok {
					continue
				}
				instFnName = instFn.Name()
			}
			if targetFnName == instFnName {
				callInsts = append(callInsts, inst)
			}
		}
	}

	return callInsts
}

func isAllFieldUsageReading(usage map[ssa.Instruction][]string, fieldName string) bool {
	loadCnt := 0
	for instr := range usage {
		if isInstLoad(fieldName, instr) {
			loadCnt++
		}
	}

	if len(usage) == loadCnt {
		return true
	}

	return false
}

func isInstLoad(fieldName string, instr ssa.Instruction) bool {
	switch instr.(type) {
	case *ssa.UnOp:
		instPosition := config.Prog.Fset.Position(instr.Pos())
		filename := instPosition.Filename
		line := instPosition.Line
		if line < 1 {
			return false
		}

		str, err := util.ReadFileLine(filename, line)
		if err != nil {
			panic(err)
		}

		if strings.Contains(str, "=") {
			if strings.Contains(str, "==") {
				return true
			} else {
				globalIndex := strings.Index(str, fieldName)
				equalIndex := strings.Index(str, "=")

				if globalIndex < equalIndex { // 变量位于等号的左侧
					return false
				} else { // 变量位于等号的右侧
					return true
				}
			}
		} else if isGlobalUsage(str, fieldName) { // such as: (f.field) || f.field || (f.field, d)
			if strings.Contains(str, ",") { // such as: (f.field, d)  // delete(map, key)
				return false
			} else { // such as: (f.field) || f.field  // len(variable)
				return true
			}
		} else if instr.(*ssa.UnOp).Op.String() == "*" {
			return true
		}

	case *ssa.Call: // 系统提供的函数的调用
		for fnName, fnType := range config.AtomicFunctions {
			if strings.Contains(instr.String(), fnName) {
				if fnType == "load" {
					return true
				} else {
					return false
				}
			}
		}
	}
	return false
}

var LCA *ssa.Function
var asyncEdgeChainInfos []*EdgeChainInfo // 含有异步调用的调用链
var syncEdgeChainInfos []*EdgeChainInfo  // 不含异步调用的调用链，没有go func(){...}调用

type EdgeChainInfo struct {
	EdgeChain *path.EdgeChain     // LCA->function/method的路径
	CallSite  ssa.CallInstruction // 每条调用链中第一个调用语句
}

func prepareLCA2Paths(LCA2Paths map[*ssa.Function][]*path.EdgeChain) {
	asyncEdgeChainInfos = *new([]*EdgeChainInfo)
	syncEdgeChainInfos = *new([]*EdgeChainInfo)

	for lca, ecs := range LCA2Paths {
		if len(ecs) == 1 {
			continue
		} else {
			LCA = lca
			for _, ec := range ecs {
				if len(ec.Chain) == 0 {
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

func getSafeStmts(LCA2Paths map[*ssa.Function][]*path.EdgeChain, loadInstrs []ssa.Instruction, storeInstrs []ssa.Instruction) []*ssa.Instruction {

	operations := getStmtsFromLCA(LCA, loadInstrs, storeInstrs)
	//fmt.Println(operations)

	callSites, asyncCallSites := getCallSiteFromLCA(LCA2Paths)
	//fmt.Println(callSites, asyncCallSites)

	stmts := opHappensBeforeAllCallSite(operations, callSites, asyncCallSites)
	//fmt.Println(stmts)
	return stmts
}

func getStmtsFromLCA(fn *ssa.Function, loadInstrs []ssa.Instruction, storeInstrs []ssa.Instruction) (stmts []ssa.Instruction) {
	for _, load := range loadInstrs {
		if load.Parent() == fn {
			stmts = append(stmts, load)
		}
	}
	for _, store := range storeInstrs {
		if store.Parent() == fn {
			stmts = append(stmts, store)
		}
	}
	return
}

func getCallSiteFromLCA(LCA2Paths map[*ssa.Function][]*path.EdgeChain) (callSite []ssa.CallInstruction, asyncCallSite []ssa.CallInstruction) {
	for _, edgeChains := range LCA2Paths {
	outer:
		for _, edgeChain := range edgeChains {
			for _, chain := range edgeChain.Chain {
				switch chain.Site.(type) {
				case *ssa.Go:
					asyncCallSite = append(asyncCallSite, chain.Site)
					continue outer
				default:
					callSite = append(callSite, chain.Site)
					continue outer
				}
			}
		}
	}
	return
}

func opHappensBeforeAllCallSite(operations []ssa.Instruction, callSites []ssa.CallInstruction, asyncCallSites []ssa.CallInstruction) (safeStmt []*ssa.Instruction) {
	for _, op := range operations {
		isSafe := true

		for _, callSite := range callSites {
			if op.Block().Index < callSite.Block().Index {
				continue
			} else if op.Block().Index == callSite.Block().Index {
				if calcStmtCallSiteOrder(op, callSite) {
					continue
				} else {
					isSafe = false
				}
			} else {
				isSafe = false
			}
		}

		for _, asyncCallSite := range asyncCallSites {
			if op.Block().Index < asyncCallSite.Block().Index {
				continue
			} else if op.Block().Index == asyncCallSite.Block().Index {
				if calcStmtCallSiteOrder(op, asyncCallSite) {
					continue
				} else {
					isSafe = false
				}
			} else {
				isSafe = false
			}
		}

		if isSafe {
			safeStmt = append(safeStmt, &op)
		}
	}

	return
}

func calcStmtCallSiteOrder(stmt ssa.Instruction, callSite ssa.CallInstruction) bool {
	var tmp1, tmp2 int
	for idx, inst := range stmt.Block().Instrs {
		if inst == stmt { // Send
			tmp1 = idx
		}
		if inst == callSite { // Inst
			tmp2 = idx
		}
	}

	return tmp1 < tmp2
}

func isInstLoadOrProtectedByMutex(inst ssa.Instruction, field *UsageOfGlobal) (bool, string) {
	for usage, mutex := range field.Usage {
		if usage == inst {
			if len(mutex) > 0 {
				return true, "mutex"
			} else if isInstLoad(field.GlobalName, inst) {
				return true, "load"
			}
		}
	}
	return false, ""
}
