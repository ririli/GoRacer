package fatal

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
	"GoRacer/GoRacer/util"
	"fmt"
	"io"
	"os"
	"strings"
)

var visitedFns []string
var depth int

func cleanup() {
	visitedFns = *new([]string)
	depth = 0
}

func Detect() {
	fmt.Println("--- [Checker]: fatal")
	cleanup()
	loopFnsForFatal() // 检查 "Fatal()"、"Fatalf()"、"FailNow()"、"Skip()"、"Skipf()"、"SkipNow()"
	cleanup()
	loopFnsForLogf() // 检查 “Logf()”
}

func loopFnsForFatal() {
outer:
	for fn := range ssautil.AllFunctions(config.Prog) {
		if fn == nil {
			continue
		}
		if config.IsPathIncluded(fn.String()) == false {
			continue
		}

		fnStr := fn.String()
		for _, doneFn := range visitedFns {
			if doneFn == fnStr {
				continue outer
			}
		}
		visitedFns = append(visitedFns, fn.String())

		insideFuncForFatal(fn)
	}
}

func loopFnsForLogf() {

outer:
	for fn := range ssautil.AllFunctions(config.Prog) {
		if fn == nil {
			continue
		}
		if config.IsPathIncluded(fn.String()) == false {
			continue
		}

		fnStr := fn.String()
		for _, doneFn := range visitedFns {
			if doneFn == fnStr {
				continue outer
			}
		}
		visitedFns = append(visitedFns, fn.String())

		insideFunc(fn)
	}
}

func insideFuncForFatal(fn *ssa.Function) {
	for _, bb := range fn.Blocks {
		for _, inst := range bb.Instrs {
			instGo, ok := inst.(*ssa.Go)
			if !ok {
				continue
			}
			if instGo.Call.IsInvoke() == true {
				continue
			}
			callee := instGo.Call.Value
			var interestingFn *ssa.Function
			switch concrete := callee.(type) {
			case *ssa.Function:
				interestingFn = concrete
			case *ssa.Builtin:
			case *ssa.MakeClosure:
				var ok bool
				interestingFn, ok = concrete.Fn.(*ssa.Function)
				if !ok {
					fmt.Println("Warning: Unknown MakeClosure callee in:", fn.String(), "\tinst:", inst)
				}
			default:
				node, ok := config.CallGraph.Nodes[fn]
				if !ok {
					continue
				}
				for _, out := range node.Out {
					if out.Site == inst {
						if out.Callee.Func != nil {
							if strings.Contains(out.Callee.Func.String(), fn.Name()) { // make sure the callee is created in this function, or there will be a lot of FPs
								findFatalInFn(out.Callee.Func, fn)
							}
						}
					}
				}
			}

			if interestingFn == nil {
				continue
			} else {
				findFatalInFn(interestingFn, fn)
			}
		}
	}
}

func insideFunc(fn *ssa.Function) {
	for _, bb := range fn.Blocks {
		for _, inst := range bb.Instrs {
			if instGo, ok := inst.(*ssa.Go); ok {
				if instGo.Call.IsInvoke() == true {
					continue
				}
				callee := instGo.Call.Value
				//fmt.Println(config.Prog.Fset.Position(instGo.Call.Pos()))
				var interestingFn *ssa.Function
				switch concrete := callee.(type) {
				case *ssa.Function:
					interestingFn = concrete
				case *ssa.Builtin:
					continue
				case *ssa.MakeClosure:
					var ok bool
					interestingFn, ok = concrete.Fn.(*ssa.Function)
					if !ok {
						fmt.Println("Warning: Unknown MakeClosure callee in:", fn.String(), "\tinst:", inst)
					}
				default:
					node, ok := config.CallGraph.Nodes[fn]
					if !ok {
						continue
					}
					for _, out := range node.Out {
						if out.Site == inst {
							if out.Callee.Func != nil {
								if strings.Contains(out.Callee.Func.String(), fn.Name()) { // make sure the callee is created in this function, or there will be a lot of FPs
									findLogfInFn(out.Callee.Func, fn)
								}
							}
						}
					}
				}

				if interestingFn == nil {
					continue
				} else {
					findLogfInFn(interestingFn, fn)
				}
			}
		}
	}
}

var visitedCall []*ssa.Call

func findFatalInFn(target, parent *ssa.Function) {
	for _, bb := range target.Blocks {
		for _, inst := range bb.Instrs {
			instCall, ok := inst.(*ssa.Call)
			if !ok {
				continue
			}

			if instCall.Call.IsInvoke() {
				continue
			}

			calleeFn, ok := instCall.Call.Value.(*ssa.Function)
			if !ok {
				continue
			}

			if calleeFn.Name() == "Fatal" || calleeFn.Name() == "Fatalf" || calleeFn.Name() == "FailNow" ||
				calleeFn.Name() == "Skip" || calleeFn.Name() == "Skipf" || calleeFn.Name() == "SkipNow" {
				if strings.Contains(calleeFn.Pkg.String(), "package testing") == false {
					continue
				}
				fatalReport(inst)
			}
		}
	}

	for _, anon := range target.AnonFuncs {
		findFatalInFn(anon, parent)
	}
}

func findLogfInFn(target, parent *ssa.Function) {
	for _, bb := range target.Blocks {
		for _, inst := range bb.Instrs {
			instCall, ok := inst.(*ssa.Call)
			if !ok {
				continue
			}

			if instCall.Call.IsInvoke() {
				if instCall.Call.Method.Name() == "Logf" {
					if !isVisited(instCall) {
						visitedCall = append(visitedCall, instCall)
						if util.CheckPos(inst) {
							LogfReport(inst)
						}
					}
				} else {
					if depth > config.MaxDepth {
						return
					}
					Out := config.CallGraph.Nodes[target].Out
					if Out != nil && len(Out) != 0 {
						depth++
						findLogfInFn(Out[0].Callee.Func, target)
					}
				}
			}

			calleeFn, ok := instCall.Call.Value.(*ssa.Function)
			if !ok {
				continue
			}

			if config.IsPathIncluded(calleeFn.Pkg.Pkg.Path()) {
				if depth > config.MaxDepth {
					return
				}
				depth++
				findLogfInFn(calleeFn, target)
			}
		}
	}

	for _, anon := range target.AnonFuncs {
		depth++
		findLogfInFn(anon, parent)
	}
}

func isVisited(call *ssa.Call) bool {
	for _, targetCall := range visitedCall {
		if call == targetCall {
			return true
		}
	}
	return false
}

func fatalReport(inst ssa.Instruction) {
	if util.FilterString(config.Prog.Fset.Position(inst.Pos()).Filename) {
		return
	}
	config.BugIndexMu.Lock()
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	config.BugIndex++
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()
	fmt.Fprint(writer, "]----------\n\tType: API-Fatal \tReason: testing.Fatal()/FailNow()/SkipNow()/... can only be used in test goroutine.\n")
	fmt.Fprint(writer, "\tLocation of call: ", config.Prog.Fset.Position(inst.Pos()), "\n")
}

func LogfReport(inst ssa.Instruction) {
	if util.FilterString(config.Prog.Fset.Position(inst.Pos()).Filename) {
		return
	}
	config.BugIndexMu.Lock()
	writer := io.MultiWriter(os.Stdout, config.ReportFile)
	config.BugIndex++
	fmt.Fprint(writer, "----------Bug[")
	fmt.Fprint(writer, config.BugIndex)
	config.BugIndexMu.Unlock()
	fmt.Fprint(writer, "]----------\n\tType: API-Fatal \tReason: Logf() in goroutine after main goroutine has completed.\n")
	fmt.Fprint(writer, "\tLocation of call: ", config.Prog.Fset.Position(inst.Pos()), "\n")
}
