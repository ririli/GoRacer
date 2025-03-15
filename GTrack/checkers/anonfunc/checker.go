package anonfunc

import (
	"GTrack/GTrack/config"
	"GTrack/GTrack/instinfo"
	"GTrack/GTrack/tools/go/ssa"
	"GTrack/GTrack/tools/go/ssa/ssautil"
	"GTrack/GTrack/util"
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

		if ok, multiMap := HasAnonFuncRace(ssaFn.AnonFuncs, blockReachability); ok {
			for name, valueMap := range multiMap {
				for inst1, vecInst := range valueMap {
					for _, inst2 := range vecInst {
						if instinfo.IsReadInst(inst1) && instinfo.IsReadInst(inst2) {
							continue
						}
						if strings.Contains(name, "conn") {
							continue
						}

						if !isSynchronized(inst1, inst2) {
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
