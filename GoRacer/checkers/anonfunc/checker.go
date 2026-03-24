package anonfunc

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
	"GoRacer/GoRacer/util"
	"fmt"
	"strconv"
	"strings"
)

func Detect() {

	fmt.Println("--- [Checker]: anonfunc")

	for ssaFn := range ssautil.AllFunctions(config.Prog) {
		if ssaFn.Pkg == nil {
			continue
		}

		if config.IsPathIncluded(ssaFn.Pkg.Pkg.Path()) == false {
			continue
		}

		if OKToCheckLocal(ssaFn) == false {
			continue
		}

		blockReachability := MapReachableBlocks(ssaFn)
		if ok, multiMap := HasAnonFuncRace(ssaFn.AnonFuncs, blockReachability); ok { //why return local variable
			for name, valueMap := range multiMap {
				for inst1, vecInst := range valueMap {
					for _, inst2 := range vecInst {
						//fmt.Println(name)
						if instinfo.IsReadInst(inst1) && instinfo.IsReadInst(inst2) {
							continue
						}
						if strings.Contains(name, "conn") {
							continue
						}

						//change
						if !isSynchronized(inst1, inst2) && doubleCheckSync(inst1, inst2) {
							fmt.Println("here 1")
							if inst1 == nil || inst2 == nil {
								continue
							}

							util.ReportAnonRace(name, inst1, inst2)
						}
					}
				}
			}
		}
	}
}

func OKToCheckLocal(fn *ssa.Function) (boolCheck bool) {
	boolCheck = false

	p := config.Prog.Fset.Position(fn.Pos())
	strChHash := fn.Pkg.Pkg.Path() + fn.String() + fn.Name() + strconv.Itoa(p.Line)
	if _, checked := config.MapHashOfCheckedLocal[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedLocal[strChHash] = struct{}{}
	return
}
