package traditional

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/callgraph"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

var StructRatio float32 = 0.75

var C3AllStructs []*C3Struct
var C3ReportedFields []*FieldUsage

type C3Struct struct {
	Name  string
	Field map[string]map[ssa.Instruction][]string //map[field_name](map[inst_used_field][]str_alive_mutexs)
}

type FieldUsage struct {
	Type        string
	FieldName   string
	Usage       map[ssa.Instruction][]string
	DebugUsage  map[string][]string
	NuLocked    int
	NuNotLocked int
}

type DebugUsage struct {
	Type        string
	FieldName   string
	Usage       map[string][]string
	NuLocked    int
	NuNotLocked int
}

func C3Cleanup() {
	C3AllStructs = *new([]*C3Struct)
	C3ReportedFields = *new([]*FieldUsage)
}

func Detect() {
	fmt.Println("--- [checker]: traditional")

	C3Cleanup()
	//mainStart := time.Now()
	timer := time.NewTimer(300 * time.Second)
	go func() {
		select {
		case <-timer.C:
			return
		}
	}()

	vecAllStruct := ListAllStruct(config.Prog)

	for _, normalStruct := range vecAllStruct {
		fieldMap := make(map[string]map[ssa.Instruction][]string)
		for normalStructFieldName := range normalStruct.Field {
			fieldMap[normalStructFieldName] = make(map[ssa.Instruction][]string)
		}
		C3AStruct := C3Struct{
			Name:  normalStruct.Name,
			Field: fieldMap,
		}
		C3AllStructs = append(C3AllStructs, &C3AStruct)
	}

	loopPkgC3() //this step is to prepare C3_all_structs; after this step, for every usage of every field in C3_all_structs;
	//we have a []string, containing all alive mutex/rwmutex

	var suspFields []*FieldUsage
	suspFields = pickupSuspFields(suspFields) //from all structs, append fields whose map contains at least one mutex

	for _, suspField := range suspFields {
		for _, mutexs := range suspField.Usage {
			if len(mutexs) > 0 {
				suspField.NuLocked++
			} else {
				suspField.NuNotLocked++
			}
		}
	}

	var buggyFields []*FieldUsage
	for _, suspField := range suspFields {
		protected := float32(suspField.NuLocked)
		unprotected := float32(suspField.NuNotLocked)
		ratio := protected / (protected + unprotected)
		if ratio >= StructRatio && ratio < 1 { //保护的比例要占四分之三以上且不达到1才可以
			buggyFields = append(buggyFields, suspField)
		}

	}

	for _, buggyField := range buggyFields {
		for inst, mutexs := range buggyField.Usage {
			if len(mutexs) == 0 {
				if is_FP(inst, buggyField.Type, buggyField.FieldName) == true {
					buggyField.Usage[inst] = []string{"FP"}
					buggyField.NuNotLocked--
					buggyField.NuLocked++

				}
			}
		}
	}
	checkFn := func(buggyField *FieldUsage) bool {
		res := true
		instrsWithM := make([]ssa.Instruction, 0)
		instrsWithoutM := make([]ssa.Instruction, 0)
		for instruction, mutex := range buggyField.Usage {
			if len(mutex) == 0 {
				instrsWithoutM = append(instrsWithoutM, instruction)
			} else {
				instrsWithM = append(instrsWithM, instruction)
			}
		}
		for _, instr1 := range instrsWithoutM {
			str1 := getParaFirst(instr1)
			for _, instr2 := range instrsWithM {
				str2 := getParaFirst(instr2)
				if str1 != str2 {
					res = false
					break
				}
			}
		}
		if len(instrsWithoutM) == 0 {
			return res
		} else {
			str1 := getParaFirst(instrsWithoutM[0])
			for _, instr2 := range instrsWithoutM {
				str2 := getParaFirst(instr2)
				if str1 != str2 {
					res = true
					break
				}
			}
		}
		return res
	}
	var refinedBuggyFields []*FieldUsage
	for _, buggyField := range buggyFields {
		hasUnprotectedUsage := false
		for _, mutexs := range buggyField.Usage {
			if len(mutexs) == 0 {
				hasUnprotectedUsage = true
				break
			}
		}
		if hasUnprotectedUsage == false {
			continue
		}
		protected := float32(buggyField.NuLocked)
		unprotected := float32(buggyField.NuNotLocked)
		ratio := protected / (protected + unprotected)
		if ratio >= StructRatio && ratio < 1 && checkFn(buggyField) {
			refinedBuggyFields = append(refinedBuggyFields, buggyField)
		}
	}
	for _, refinedBuggyField := range refinedBuggyFields {
		for inst, mutexs := range refinedBuggyField.Usage {
			instPosition := (config.Prog.Fset).Position(inst.Pos())
			str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
			refinedBuggyField.DebugUsage[str] = mutexs
		}
		//for i, i2 := range refinedBuggyField.DebugUsage {
		//	fmt.Println(i, i2)
		//}
		//change
		protectInst := make([]string, 0)
		unprotectInst := make([]string, 0)
		for inst, mutex := range refinedBuggyField.DebugUsage {
			if len(inst) > 0 {
				if len(mutex) > 0 {
					protectInst = append(protectInst, strings.Split(inst, ".go")[0])
				} else {
					unprotectInst = append(unprotectInst, strings.Split(inst, ".go")[0])
				}
			}
		}
		//	fmt.Println(protectInst, unprotectInst)
		//fmt.Println("mainString = ", mainString)
		if !isOk(unprotectInst, returnMainStr(protectInst)) {
			refinedBuggyField.DebugUsage = make(map[string][]string)
		}
	}

outer:
	for _, refinedBuggyField := range refinedBuggyFields {
		for _, reportedField := range C3ReportedFields {
			if reportedField.Type == refinedBuggyField.Type && reportedField.FieldName == refinedBuggyField.FieldName && reportedField.FieldName == "lb" {
				continue outer
			}
		}
		if AtomicFieldOp(refinedBuggyField) {
			continue outer
		}

		if config.SpecificProject {
			if len(refinedBuggyField.DebugUsage) < 4 || len(refinedBuggyField.DebugUsage) > 5 || IsSensitiveField(refinedBuggyField) {
				continue outer
			}
		} else {
			if len(refinedBuggyField.DebugUsage) < 4 {
				continue outer
			}
		}

		if OKToCheckField(refinedBuggyField) == false {
			continue outer
		}

		if refinedBuggyField.FieldName == "ctx" || refinedBuggyField.FieldName == "cached" {
			continue outer
		}

		C3ReportedFields = append(C3ReportedFields, refinedBuggyField)
		ff := false
		for instStr, mutexs := range refinedBuggyField.DebugUsage {
			if len(mutexs) == 0 {
				if util.FilterString(instStr) {
					ff = true
					break
				}
			}
		}
		if ff == false {

			vecFunc := make([]*ssa.Function, 0)
			var instWithoutMutex ssa.Instruction
			tempInst := make([]ssa.Instruction, 0)
			para := ""
			mm := make(map[string]bool)
			for inst, mutexs := range refinedBuggyField.Usage {
				if len(mutexs) == 0 {
					tempInst = append(tempInst, inst)
				} else {
					if !mm[inst.Parent().Name()] {
						mm[inst.Parent().Name()] = true
						vecFunc = append(vecFunc, inst.Parent())
						para = getParaFirst(inst)
					}
				}
			}
			if len(tempInst) == 1 {
				instWithoutMutex = tempInst[0]
			} else {
				for _, instruction := range tempInst {
					if getParaFirst(instruction) == para {
						instWithoutMutex = instruction
					}
				}
			}
			//fmt.Println(instWithoutMutex.Parent().Name(), instWithoutMutex.Parent().Parent().Name())
			//if instWithoutMutex.Parent().Parent() == nil {
			//	continue
			//}
			tarFn := instWithoutMutex.Parent()
			node := config.CallGraph.Nodes[tarFn]
			//fmt.Println("in len", len(node.In))
			//for _, edge := range node.In {
			//	fmt.Println("site", config.Prog.Fset.Position(edge.Pos()))
			//}
			flag := false
			for _, function := range vecFunc {
				pairFunc := []*ssa.Function{function, instWithoutMutex.Parent()}
				lca, err := path.FindLCABeta(pairFunc, false, true, 7)
				if err != nil {
					fmt.Println(err)
				}
				//if lca != nil {
				//	fmt.Println("LCA", lca)
				//	for function, chains := range lca {
				//		fmt.Println("function = ", util.PosFunc(function))
				//		for _, chain := range chains {
				//			fmt.Println("start = ", util.PosFunc(chain.Start.Func))
				//			for _, ch := range chain.Chain {
				//				fmt.Println("caller", util.PosFunc(ch.Caller.Func))
				//				fmt.Println("site", config.Prog.Fset.Position(ch.Site.Pos()))
				//				if isGOFunc(ch.Site) {
				//					fmt.Println("   ", "goroutine")
				//				}
				//				fmt.Println("callee", util.PosFunc(ch.Callee.Func))
				//			}
				//		}
				//	}
				//}
				if isConcurrent(lca, node, err) {
					flag = true
				}
			}
			if flag == false {
				continue
			}
			config.BugIndexMu.Lock()
			writer := io.MultiWriter(os.Stdout, config.ReportFile)
			config.BugIndex++
			fmt.Fprint(writer, "----------Bug[")
			fmt.Fprint(writer, config.BugIndex)
			config.BugIndexMu.Unlock()
			fmt.Fprint(writer, "]----------\n\tType: Inconsistent Field Protection \tReason: a field in a structure is sometimes protected by Mutex, but sometimes unprotected.\n")
			fmt.Fprint(writer, "\tStructure:", refinedBuggyField.Type, "\tField:", refinedBuggyField.FieldName, "\n")
			fmt.Fprint(writer, "\tWhere it is unprotected:\n")
			for instStr, mutexs := range refinedBuggyField.DebugUsage {
				if len(mutexs) == 0 {
					fmt.Fprint(writer, "\t\tInst at ", instStr, "\n")
				}
			}
			fmt.Fprint(writer, "\tWhere it is protected:\n")
			for instStr, mutexs := range refinedBuggyField.DebugUsage {
				if len(mutexs) > 0 {
					fmt.Fprint(writer, "\t\tInst at ", instStr, "\tProtected by:", mutexs, "\n")
				}
			}
		}
	}
}

func AtomicFieldOp(fieldUsage *FieldUsage) bool {
	for instStr, mutexs := range fieldUsage.DebugUsage {
		if len(mutexs) == 0 {
			for fn := range config.AtomicFunctions {
				if strings.Contains(instStr, fn) {
					return true
				}
			}
		}
	}
	return false
}

func OKToCheckField(field *FieldUsage) (boolCheck bool) {
	boolCheck = false

	strChHash := field.Type + field.FieldName
	if _, checked := config.MapHashOfCheckedTraditionalField[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedTraditionalField[strChHash] = struct{}{}
	return
}

// A strategy to reduce FP: if the unprotected instruction meets one of the following contitions, then it is a FP:
// (1) Its parent function contains a key word in config.C3ExcludeSlice
// (2) When its parent is called, there is a mutex alive
// (3) call_inst is the instruction in another function that calls its parent. Recursively inspect (1) and (2) of all call_inst.
//
//	The layer of inspecting and the ratio is determined by config.STRUCT_FP_LAYER and config.STRUCT_FP_RATIO
func is_FP(targetInst ssa.Instruction, type_name string, field_name string) bool {
	targetPosition := (config.Prog.Fset).Position(targetInst.Pos())
	_ = targetPosition
	var excludeStr []string
	excludeStr = []string{"init", "close", "start", "new", "lockfree", "shutdown"}
	count := 0

	return recursive_is_FP(targetInst, excludeStr, count)

}

func recursive_is_FP(targetInst ssa.Instruction, excludeStr []string, count int) bool {
	targetPosition := (config.Prog.Fset).Position(targetInst.Pos())
	_ = targetPosition
	if count >= config.StructFpLayer {
		return true
	}

	if isParentExclude(targetInst, excludeStr) == true {
		return true
	}

	if len(AliveMutexs(targetInst)) > 0 {
		return true
	}

	callInsts := listCallInsts(targetInst)
	numCallInsts := len(callInsts)
	if numCallInsts == 0 {
		return false
	}
	numFpCallInst := 0
	for _, callInst := range callInsts {
		callPosition := (config.Prog.Fset).Position(callInst.Pos())
		_ = callPosition
		if isParentExclude(callInst, excludeStr) == true {
			numFpCallInst++
			continue
		}
		if len(AliveMutexs(callInst)) > 0 {
			numFpCallInst++
			continue
		}

		if callInst.Parent().Name() == targetInst.Parent().Name() { // This will cause recursively visit the same function
			continue
		}

		count++
		if recursive_is_FP(callInst, excludeStr, count) == true {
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

	callInsts = FpLoopPkg(callInsts, targetInst)
	return callInsts
}

func isParentExclude(targetInst ssa.Instruction, excludeStr []string) bool {
	for _, str := range excludeStr {
		if caseInsensitiveContains(targetInst.Parent().Name(), str) {
			return true
		}
	}
	return false

}

func pickupSuspFields(suspFields []*FieldUsage) []*FieldUsage {
	for _, C3Struct := range C3AllStructs {
		for fieldName, fieldMap := range C3Struct.Field {
			flagSusp := false
			for _, mutexs := range fieldMap {
				if len(mutexs) > 0 {
					flagSusp = true
				}
			}

			if flagSusp {
				suspField := FieldUsage{
					Type:        C3Struct.Name,
					FieldName:   fieldName,
					Usage:       fieldMap,
					DebugUsage:  make(map[string][]string),
					NuLocked:    0,
					NuNotLocked: 0,
				}

				suspFields = append(suspFields, &suspField)
			}
		}
	}
	return suspFields
}

//change
func returnMainStr(strs []string) string {
	if len(strs) == 0 {
		return ""
	}
	mm := make(map[string]int)
	for _, str := range strs {
		mm[str]++
	}
	max := math.MinInt32
	max_str := ""
	for str, value := range mm {
		if value > max {
			max = value
			max_str = str
		}
	}
	if float64(max)/float64(len(strs)) >= 0.8 {
		return max_str
	} else {
		return ""
	}
}
func isOk(unprotectStrs []string, protectStr string) bool {
	if len(protectStr) == 0 {
		return false
	}
	mm := make(map[string]int)
	for _, strs := range unprotectStrs {
		mm[strs]++
	}
	//fmt.Println("mm = ", mm[protectStr])
	if value, ok := mm[protectStr]; ok {
		if float64(value)/float64(len(unprotectStrs)) >= 0.5 {
			return true
		} else {
			return false
		}
	} else {
		return false
	}
}
func getParaFirst(inst ssa.Instruction) string {
	fn := inst.Parent()
	paras := fn.Params
	if len(paras) == 0 {
		return ""
	} else {
		return paras[0].Type().String()
	}
}
func isConcurrent(lca map[*ssa.Function][]*path.EdgeChain, tarNode *callgraph.Node, err error) bool {
	if err != nil && err.Error() == "node in callgraph for target function is nil" {
		return true
	}
	if lca == nil {
		return false
	}
	if len(tarNode.In) == 0 {
		return false
	}
	//	fmt.Println("LCA", lca)
	for _, chains := range lca {
		for _, chain := range chains {
			for _, ch := range chain.Chain {
				if isGOFunc(ch.Site) {
					return true
				}

			}
		}
	}
	return false
}
func checkField(usage DebugUsage) bool {

	insts := make([]string, 0)
	fileName := usage.FieldName
	for inst := range usage.Usage {
		insts = append(insts, inst)
	}

	for _, inst := range insts {
		if strings.Contains(inst, fileName+".") {
			return false
		}
	}
	return true
}

// isGOFunc judge instruction with GO?
func isGOFunc(inst ssa.CallInstruction) bool {

	instGo, ok := inst.(*ssa.Go)
	if ok {
		callee := instGo.Call.Value
		switch callee.(type) {
		case *ssa.Function:
			//fmt.Println("concrete name ", concrete.Name())
			return true
		}
	}
	return false
}

//change for importData
