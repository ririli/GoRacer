package specific

import (
	"GoRacer/GoRacer/analysis/pointer"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/instinfo"
	"fmt"
	"strconv"
)

var asyncEdgeChainInfos []*EdgeChainInfo // 含有异步调用的调用链
var syncEdgeChainInfos []*EdgeChainInfo  // 不含异步调用的调用链，没有go func(){...}调用
var oldMaps []map[*derivationtree.Goroutine]*derivationtree.Goroutine

func Detect() {
	fmt.Println("--- [Checker]: specific")
	stPtrResult, vecStOpValue := pointer.AnalyzeAllSyncOp() //
	//fmt.Println("analyzeAllSyncOp")
	if stPtrResult == nil || vecStOpValue == nil {
		return
	}

	vecChannel := pointer.WithdrawAllChan(stPtrResult, vecStOpValue)        //
	vecWaitGroup := pointer.WithdrawAllWaitGroup(stPtrResult, vecStOpValue) //
	//fmt.Println("finish vecChannel and vecWaitGroup")
	defer func() {
		vecChannel = nil
		vecWaitGroup = nil
	}()

	//case1: Channel
	for _, ch := range vecChannel {
		if OKToCheckCh(ch) == true {
			//fmt.Println(ch)
			CheckChan(ch)
		}
	}

	// case2: WaitGroup
	for _, wg := range vecWaitGroup {
		if OKToCheckWg(wg) == true {
			//fmt.Println(wg)
			CheckWaitGroup(wg)
		}
	}
}

func OKToCheckCh(ch *instinfo.Channel) (boolCheck bool) {
	boolCheck = false

	if ch.MakeInst == nil {
		return
	}
	pkg := ch.MakeInst.Parent().Pkg
	if pkg == nil {
		return
	}
	pkgOfPkg := pkg.Pkg
	if pkgOfPkg == nil {
		return
	}
	if config.IsPathIncluded(pkgOfPkg.Path()) == false {
		return
	}

	p := config.Prog.Fset.Position(ch.MakeInst.Pos())
	strChHash := ch.MakeInst.Parent().String() + ch.MakeInst.String() + ch.MakeInst.Name() + strconv.Itoa(p.Line)
	if _, checked := config.MapHashOfCheckedCh[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedCh[strChHash] = struct{}{}
	return
}

func OKToCheckWg(wg *instinfo.WaitGroup) (boolCheck bool) {
	boolCheck = false
	if wg.Adds == nil || len(wg.Adds) == 0 {
		return
	}

	p := config.Prog.Fset.Position(wg.Adds[0].Inst.Pos())
	strChHash := wg.Pkg + wg.Name + wg.Adds[0].Inst.String() + strconv.Itoa(p.Line)
	if _, checked := config.MapHashOfCheckedWg[strChHash]; checked {
		return
	}

	boolCheck = true
	config.MapHashOfCheckedWg[strChHash] = struct{}{}
	return
}
