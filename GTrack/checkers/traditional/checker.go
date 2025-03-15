package traditional

import (
	"GTrack/GTrack/config"
	"GTrack/GTrack/tools/go/ssa"
	"fmt"
	"io"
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
		if ratio >= StructRatio && ratio < 1 {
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
		if ratio >= StructRatio && ratio < 1 {
			refinedBuggyFields = append(refinedBuggyFields, buggyField)
		}
	}
	for _, refinedBuggyField := range refinedBuggyFields {
		for inst, mutexs := range refinedBuggyField.Usage {
			instPosition := (config.Prog.Fset).Position(inst.Pos())
			str := instPosition.Filename + ":" + strconv.Itoa(instPosition.Line)
			refinedBuggyField.DebugUsage[str] = mutexs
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
