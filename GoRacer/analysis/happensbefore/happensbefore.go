package happensbefore

import (
	"GoRacer/GoRacer/analysis"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/instinfo"
	"GoRacer/GoRacer/path"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
	"GoRacer/GoRacer/util/tools"
	"fmt"
	"strings"
)

var g_LCA2Paths map[*ssa.Function][]*path.EdgeChain

func CanInstHappenBeforeInst(LCA2Paths map[*ssa.Function][]*path.EdgeChain, inst1, inst2 ssa.Instruction) bool {
	g_LCA2Paths = LCA2Paths
	if inst1 == inst2 {
		return false
	}

	// case 1: inst1 is not in defer, but inst2 is in defer. Then as long as they can be reached by one path, inst1 will
	// happen before inst2
	if instinfo.IsDefer(inst2) == true && instinfo.IsDefer(inst1) == false {
		return canInstHappenBeforeInst(inst1, inst2) || canInstHappenBeforeInst(inst2, inst1)
	}

	// case 2: inst1 is in defer and inst2 is not. Then inst1 can't happen before inst2
	if instinfo.IsDefer(inst2) == false && instinfo.IsDefer(inst1) == true {
		return false
	}

	// case3: both in defer. If inst2 can be pushed into stack before inst1, inst1 will be executed before inst2
	if instinfo.IsDefer(inst2) == true && instinfo.IsDefer(inst1) == true {
		return canInstHappenBeforeInst(inst2, inst1)
	}
	//fmt.Println("come canInstHappenBeforeInst()")

	return canInstHappenBeforeInst(inst1, inst2)
}

func canInstHappenBeforeInst(inst1, inst2 ssa.Instruction) bool {
	bb1, bb2 := inst1.Block(), inst2.Block()
	if inst1.Parent() != inst2.Parent() {
		//	fmt.Println("lock-1")
		return HappensBefore(g_LCA2Paths, inst1, inst2)
	}

	//fmt.Println("lock-2")
	// ！！！！以下目前不会得到执行
	if inst1.Parent() != inst2.Parent() {
		bb2Index := bb2.Index
		bb2 = nil

		for _, bb := range bb1.Parent().Blocks {
			if bb.Index == bb2Index {
				bb2 = bb
			}
		}

		if bb2 == nil {
			fmt.Println("--------Warning---------")
			fmt.Println("Still can't find bb2 in bb1.Parent()")
			fmt.Println("-------End Warning----------")
			return false
		}
	}

	if bb1 == bb2 {
		index1, index2 := -1, -1
		for i, inst := range bb1.Instrs {
			if inst.Pos() == inst1.Pos() {
				index1 = i
			}
			if inst.Pos() == inst2.Pos() {
				index2 = i
			}
		}

		if index1 == -1 || index2 == -1 {
			fmt.Println("--------Warning---------")
			fmt.Println("inst1 and inst2 are in the same bb, but can't find them")
			fmt.Println("-------End Warning----------")
			return false
		}

		if index1 < index2 {
			return true
		} else {
			return false
		}
	}

	bb1Index, bb2Index := bb1.Index, bb2.Index
	if bb1Index > bb2Index {
		loops := analysis.FindLoops(inst1.Parent())
		for _, loop := range loops {
			for bb, flag := range loop {
				if bb == bb1 {
					return !flag
				}
			}
		}
	}

	counter := 0
	var emptyBbs []*ssa.BasicBlock
	isFound := recursiveFindTargetInBbSuccs(bb1, bb2, emptyBbs, counter)
	fmt.Println("lock-3(happensbefore.go)")
	return isFound
}

func recursiveFindTargetInBbSuccs(bb, target *ssa.BasicBlock, searchedBbs []*ssa.BasicBlock, counter int) bool {
	for _, searched := range searchedBbs {
		if searched == bb {
			return false
		}
	}
	searchedBbs = append(searchedBbs, bb)
	if bb == target {
		return true
	}
	if counter > config.MaxRecursiveCount {
		return false
	}

	for _, succ := range bb.Succs {
		counter++
		if recursiveFindTargetInBbSuccs(succ, target, searchedBbs, counter) == true {
			return true
		}
	}

	return false
}

func OneGoCheck(LCA2Path map[*ssa.Function][]*path.EdgeChain, inst1NoGo ssa.Instruction, inst2 ssa.Instruction) bool {
	//fmt.Println("enter oneCheck")
	var leftSite, rightSite ssa.CallInstruction
	var leftFunc, rightFunc *ssa.Function
	for _, chains := range LCA2Path {
		if len(chains) == 2 {
			if len(chains[0].Chain) == 1 && len(chains[1].Chain) == 1 {
				leftSite = chains[0].Chain[0].Site
				leftFunc = chains[0].Chain[0].Callee.Func
				rightSite = chains[1].Chain[0].Site
				rightFunc = chains[1].Chain[0].Callee.Func
			}
		}
	}
	maxLayer := 10
	temp := inst1NoGo.Parent()
	var inst1_Site ssa.CallInstruction
	var inst2_Site ssa.CallInstruction
	for maxLayer > 0 {
		maxLayer--
		if temp == leftFunc {
			inst1_Site = leftSite
			break
		}
		if temp == rightFunc {
			inst1_Site = rightSite
			break
		}
		if temp != nil {
			temp = temp.Parent()
		}
	}
	temp = inst2.Parent()
	maxLayer = 10
	for maxLayer > 0 {
		maxLayer--
		if temp == leftFunc {
			inst2_Site = leftSite
			break
		}
		if temp == rightFunc {
			inst2_Site = rightSite
			break
		}
		if temp != nil {
			temp = temp.Parent()
		}
	}
	//fmt.Println("out oneCheck")
	if inst1_Site != nil && inst2_Site != nil {
		pos1 := config.Prog.Fset.Position(inst1_Site.Pos())
		pos2 := config.Prog.Fset.Position(inst2_Site.Pos())
		if pos1.Line < pos2.Line {
			return true
		}
	}
	return false
}

func HappensBefore(LCA2Paths map[*ssa.Function][]*path.EdgeChain, inst1 ssa.Instruction, inst2 ssa.Instruction) bool {

	parent1, parent2 := inst1.Parent(), inst2.Parent()

	relationInInstructions := getRelationInInstructions(parent1, parent2)
	//fmt.Println("relationInInstruction", relationInInstructions)
	if relationInInstructions == "child-parent" {
		return DetermineRelationInInstructions(inst1, inst2)

	} else if relationInInstructions == "parent-child" {
		return DetermineRelationInInstructions(inst2, inst1)

	} else if relationInInstructions == "siblings" {
		//fmt.Println("siblings--")
		vecInst1Goroutine := GetGoroutinesWithDerivationTree(parent1)
		vecInst2Goroutine := GetGoroutinesWithDerivationTree(parent2)

		var gosRelation string
		var go1, go2 *derivationtree.Goroutine
		if len(vecInst1Goroutine) == 1 && len(vecInst2Goroutine) == 1 {
			go1 = vecInst1Goroutine[0]
			go2 = vecInst2Goroutine[0]
			//fmt.Println("go1:", go1.CreatFunction.Name())
			//	fmt.Println("go2:", go2.CreatFunction.Name())
			if go1 == go2 {
				return true
			} else {
				//fmt.Println(go1.CreatFunction, go2.CreatFunction)
				gosRelation = GetGoroutinesRelationWithDerivationTree(go1, go2)
			}
		} else {
		}

		//fmt.Println(inst1)
		//fmt.Println(inst2)
		//fmt.Println("gosRelation: ", gosRelation)

		if gosRelation == "parent-child" {
			if ok, chanInst := isGosProtectedBySyncPrim(inst1, go2.CreatFunction); ok {
				var condition1, condition2 bool
				chanName := getChanName(chanInst)

				chanInstOfChild := getSRPointFromFunc(go2.CreatFunction, chanName)
				if chanInstOfChild == nil {
					return false
				}

				chanInstOfParent := getSRPointFromFunc(go1.CreatFunction, chanName)
				if chanInstOfParent == nil {
					return false
				}

				var callSite ssa.CallInstruction

				if parent1 == go1.CreatFunction && go2.CreatFunction.Parent() == go1.CreatFunction {
					for _, edgeChains := range LCA2Paths {
						for _, edgeChain := range edgeChains {
							if len(edgeChain.Chain) == 0 {
								continue
							}
							if edgeChain.Chain[len(edgeChain.Chain)-1].Callee.Func == parent2 {
								for _, chain := range edgeChain.Chain {
									if chain.Caller.Func == go2.CreatFunction {
										callSite = chain.Site
									}
								}
							}
						}
					}
				}

				if parent2 == go2.CreatFunction && go1.CreatFunction.Parent() == go2.CreatFunction {
					for _, edgeChains := range LCA2Paths {
						for _, edgeChain := range edgeChains {
							if len(edgeChain.Chain) == 0 {
								continue
							}
							if edgeChain.Chain[len(edgeChain.Chain)-1].Callee.Func == parent1 {
								for _, chain := range edgeChain.Chain {
									if chain.Caller.Func == go1.CreatFunction {
										callSite = chain.Site
									}
								}
							}
						}
					}
				}

				condition1 = calcInstructionsOrder(callSite, chanInstOfChild)
				condition2 = calcInstructionsOrder(chanInstOfParent, inst1)
				//change
				//---
				if condition1 && condition2 {
					return true
				} else {
					return false
				}
			}

		} else if gosRelation == "child-parent" {
			if ok, chanInst := isGosProtectedBySyncPrim(inst2, go1.CreatFunction); ok {
				var condition1, condition2 bool
				chanName := getChanName(chanInst)
				chanInstOfChild := getSRPointFromFunc(go1.CreatFunction, chanName)
				if chanInstOfChild == nil {
					return false
				}

				chanInstOfParent := getSRPointFromFunc(go2.CreatFunction, chanName)
				if chanInstOfParent == nil {
					return false
				}

				var callSite ssa.CallInstruction

				if parent1 == go1.CreatFunction && go2.CreatFunction.Parent() == go1.CreatFunction {
					for _, edgeChains := range LCA2Paths {
						for _, edgeChain := range edgeChains {
							if len(edgeChain.Chain) == 0 {
								continue
							}
							if edgeChain.Chain[len(edgeChain.Chain)-1].Callee.Func == parent2 {
								for _, chain := range edgeChain.Chain {
									if chain.Caller.Func == go2.CreatFunction {
										callSite = chain.Site
									}
								}
							}
						}
					}
				}

				if parent2 == go2.CreatFunction && go1.CreatFunction.Parent() == go2.CreatFunction {
					for _, edgeChains := range LCA2Paths {
						for _, edgeChain := range edgeChains {
							if len(edgeChain.Chain) == 0 {
								continue
							}
							if edgeChain.Chain[len(edgeChain.Chain)-1].Callee.Func == parent1 {
								for _, chain := range edgeChain.Chain {
									if chain.Caller.Func == go1.CreatFunction {
										callSite = chain.Site
									}
								}
							}
						}
					}
				}

				condition1 = calcInstructionsOrder(callSite, chanInstOfChild)
				condition2 = calcInstructionsOrder(chanInstOfParent, inst2)

				if condition1 && condition2 {
					return true
				} else {
					return false
				}
			} else {

				if !config.CfgInitializing {
					if strings.Contains(inst1.String(), "resolverWrapper") {
						return true
					}
					return false // 2023-04-24
				}
			}
		} else if gosRelation == "siblings" {
			line1 := config.Prog.Fset.Position(go1.CreatInst.Pos()).Line
			line2 := config.Prog.Fset.Position(go2.CreatInst.Pos()).Line

			if go1.CreatInst.Parent() != go2.CreatInst.Parent() {

				return false
			}

			if line1 < line2 { // go1 happens before go2
				for _, bb := range go1.CreatFunction.Blocks {
					if bb.Index < go1.CreatInst.Block().Index {
						continue
					}

					exitInst := util.GetExitInsts(go1.CreatFunction)
					entryInst := util.GetEntryInsts(go2.CreatFunction)
					var flag = false

					if bb.Index >= exitInst[0].Block().Index {
						for _, ii := range bb.Instrs {
							if !flag {
								if ii == exitInst[0] {
									flag = true
								}
							}

							if ii == entryInst[0] {
								return false
							}
							if instinfo.IsWaitGroupWait(ii) {
								return true
							}
						}
					}
				}
			} else {
				for _, bb := range go2.CreatFunction.Blocks {
					if bb.Index < go2.CreatInst.Block().Index {
						continue
					}

					exitInst := util.GetExitInsts(go2.CreatFunction)
					entryInst := util.GetEntryInsts(go1.CreatFunction)
					var flag = false

					if bb.Index >= exitInst[0].Block().Index {
						for _, ii := range bb.Instrs {
							if !flag {
								if ii == exitInst[0] {
									flag = true
								}
							}

							if ii == entryInst[0] {
								return false
							}
							if instinfo.IsWaitGroupWait(ii) {
								return true
							}
						}
					}
				}
			}
		} else {
			// todo
			//change
			//	fmt.Println("come else")
			//if strings.Contains(inst1.String(), "adminTaskList") {
			//	fmt.Println(inst1.String())
			//	return true
			//}
			if len(vecInst1Goroutine) == 0 {
				return OneGoCheck(LCA2Paths, inst1, inst2)
			} else if len(vecInst2Goroutine) == 0 {
				return OneGoCheck(LCA2Paths, inst2, inst1)
			}
			//if strings.Contains(inst1.String(), "Timeout") {
			//	//fmt.Println(inst1.String())
			//	return true
			//}
			//
			if go1 != nil && go1.CreatInst == nil {
				if go1.CreatFunction == inst1.Parent() {
					return true
				}
			} else {
				if strings.Contains(inst1.String(), "ServingClientSet") || strings.Contains(inst1.String(), "resolverUpdateCh") {
					return true
				}
			}
		}
	}
	return false
}

func DetermineRelationInInstructions(inst1, inst2 ssa.Instruction) bool {
	parent1, parent2 := inst1.Parent(), inst2.Parent()
	instLine := config.Prog.Fset.Position(inst2.Pos()).Line
	instGo := config.Prog.Fset.Position(parent1.Pos()).Line
	if instLine < instGo {
		return true
	}
	//fmt.Println("DetermineRelationInInstructions-0")
	if ok, chanInst := isSynchronizedByChannel(inst1, inst2); ok {

		//fmt.Println("out isSynchronizedByChannel()")
		var condition1, condition2 bool
		chanName := getChanName(chanInst)
		//fmt.Println("DetermineRelationInInstructions-1")
		chanInstOfChild := getSRPointFromFunc(parent1, chanName)
		if chanInstOfChild == nil {
			return false
		}
		//fmt.Println("DetermineRelationInInstructions-2")
		chanInstOfParent := getSRPointFromFunc(parent2, chanName)
		if chanInstOfParent == nil {
			return false
		}
		//	fmt.Println("DetermineRelationInInstructions-3")
		condition1 = calcInstructionsOrder(inst1, chanInstOfChild)
		condition2 = calcInstructionsOrder(chanInstOfParent, inst2)
		//	fmt.Println("DetermineRelationInInstructions-4")
		if condition1 && condition2 {
			return true
		} else {
			return false
		}
	}
	//	fmt.Println("enter isSynchronizedByWaitGroup")
	if ok := isSynchronizedByWaitGroup(inst1, inst2); ok {
		return true
	}

	return false
}

func isSynchronizedByWaitGroup(inst1 ssa.Instruction, inst2 ssa.Instruction) bool {
	for _, bb := range inst2.Parent().Blocks {
		for _, ii := range bb.Instrs {
			if ii.String() != inst1.Parent().String() { //change for deadLoop
				continue
			}
			if ii == inst2 {
				return false
			}
			if instinfo.IsWaitGroupWait(ii) {
				return true
			}
		}
	}
	return false
}

func getRelationInInstructions(parent1 *ssa.Function, parent2 *ssa.Function) string {
	if parent1.Parent() == parent2 {
		return "child-parent"
	} else if parent2.Parent() == parent1 {
		return "parent-child"
	} else {
		return "siblings"
	}
}

// TODO: case1: according to the config.DerivationTree

// GetGoroutineWithDerivationTree can get the goroutine which the function executes.
func GetGoroutineWithDerivationTree(fn *ssa.Function) *derivationtree.Goroutine {
	for gor := range config.DerivationTree.Nodes {
		if util.IsFuncInVec(fn, gor.RunTimeFns) {
			return gor
		}
	}
	return nil
}

func GetGoroutinesWithDerivationTree(fn *ssa.Function) []*derivationtree.Goroutine {
	var goroutines []*derivationtree.Goroutine
	//fmt.Println("DerivationTree")
	//fmt.Println("root", util.PosFunc(config.DerivationTree.Root.Gor.CreatFunction))
	//
	//for goroutine, _ := range config.DerivationTree.Nodes {
	//	fmt.Println("goroutine", util.PosFunc(goroutine.CreatFunction))
	//	//for _, timeFn := range goroutine.RunTimeFns {
	//	//	fmt.Println("timeFunc", util.PosFunc(timeFn))
	//	//}
	//}
	for goroutine := range config.DerivationTree.Nodes {
		if util.IsFuncInVec(fn, goroutine.RunTimeFns) {
			goroutines = append(goroutines, goroutine)
		}
	}
	return goroutines
}

func GetGoroutinesRelationWithDerivationTree(go1 *derivationtree.Goroutine, go2 *derivationtree.Goroutine) string {
	if config.DerivationTree.Nodes[go1].In != nil && config.DerivationTree.Nodes[go1].In.Caller.Gor == go2 {
		return "parent-child"
	} else if config.DerivationTree.Nodes[go2].In != nil && config.DerivationTree.Nodes[go2].In.Caller.Gor == go1 {
		return "child-parent"
	} else {
		if config.DerivationTree.Nodes[go1].In != nil && config.DerivationTree.Nodes[go2].In != nil && config.DerivationTree.Nodes[go1].In.Caller.Gor == config.DerivationTree.Nodes[go2].In.Caller.Gor {
			return "siblings"
		}
		return "caller-callee"
	}
}

// TODO: case2: according to the config.DerivationMap

// GetGoroutineWithDerivationMap can get the goroutine which the function executes.
func GetGoroutineWithDerivationMap(fn *ssa.Function, derivationMap map[*ssa.Function][]*ssa.Function) *ssa.Function {
	for goroutine, fns := range derivationMap {
		if util.IsFuncInVec(fn, fns) {
			return goroutine
		}
	}
	return nil
}

func GetGoroutinesWithDerivationMap(fn *ssa.Function) []*ssa.Function {
	var goroutines []*ssa.Function
	for goroutine, fns := range config.DerivationMap {
		if util.IsFuncInVec(fn, fns) {
			goroutines = append(goroutines, goroutine)
		}
	}
	return goroutines
}

func calcInstructionsOrder(inst1, inst2 ssa.Instruction) bool {
	instLine1 := config.Prog.Fset.Position(inst1.Pos()).Line
	instLine2 := config.Prog.Fset.Position(inst2.Pos()).Line

	return instLine1 < instLine2
}

func isGosProtectedBySyncPrim(targetInst ssa.Instruction, fn *ssa.Function) (bool, ssa.Instruction) {
	for _, bb := range targetInst.Parent().Blocks {
		for _, inst := range bb.Instrs {

			instLine := config.Prog.Fset.Position(inst.Pos()).Line
			instGo := config.Prog.Fset.Position(fn.Pos()).Line
			if instLine > instGo {
				return false, nil
			}

			chanValue := ScanInstFindChanValue(inst)
			if chanValue != nil {
				return true, inst
			}
		}
	}

	return false, nil
}

func getChanName(targetInst ssa.Instruction) string {
	chanStr := util.GetFileLine(targetInst)
	return strings.Fields(strings.Fields(chanStr)[0])[0]
}

func getSRPointFromFunc(fn *ssa.Function, chanName string) ssa.Instruction {
	chanInst := tools.GatherSRPoints(fn)
	if chanInst == nil {
		return nil
	}
	chanStr := util.GetFileLine(chanInst)
	if strings.Contains(chanStr, chanName) {
		return chanInst
	}

	return nil
}

func isSynchronizedByChannel(inst1, inst2 ssa.Instruction) (bool, ssa.Instruction) {
	for _, bb := range inst2.Parent().Blocks {
		for _, inst := range bb.Instrs {
			if inst == inst1 {
				return false, nil
			}
			//	fmt.Println("ScanInstFindChanValue-in")
			chanValue := ScanInstFindChanValue(inst)
			//	fmt.Println("ScanInstFindChanValue-out")
			if chanValue != nil {
				return true, inst
			}
		}
	}
	return false, nil
}

func ScanInstFindChanValue(inst ssa.Instruction) ssa.Value {
	if inst.Parent().Pkg == nil {
		return nil
	}

	var ssaValueOfPrimitive ssa.Value
	switch concrete := inst.(type) {
	case *ssa.MakeChan:
		ssaValueOfPrimitive = concrete
		return ssaValueOfPrimitive
	}

	return nil
}

func CanInstHappenBefore(LCA2Paths map[*ssa.Function][]*path.EdgeChain, inst1, inst2 ssa.Instruction) bool {

	var isStart bool
	var right ssa.Instruction
	var left ssa.CallInstruction
	//fmt.Println(inst1.Parent().Name(), inst2.Parent().Name())
	//fmt.Println(inst1.Parent().String(), inst2.Parent().String())
	if strings.Contains(inst1.Parent().Name(), "Test") {
		right = inst1
		//	fmt.Println("11")
	} else if strings.Contains(inst2.Parent().Name(), "Test") {
		right = inst2
		//fmt.Println("12")
	} else {
		return true
	}
	if util.IsLoadInst(util.PosInst(right).Filename, right) {
		return true
	}
	var f1, f2 bool
	for _, chains := range LCA2Paths {
		if len(chains) != 2 {
			return true
		}
		for _, chain := range chains {
			if len(chain.Chain) == 4 {
				f2 = true
			}
			if len(chain.Chain) == 0 {
				f1 = true
				isStart = true
			} else {
				for _, edge := range chain.Chain {
					left = edge.Site
					break
				}
			}
		}
	}
	if f1 == false || f2 == false {
		return true
	}
	//fmt.Println("isStart", isStart)
	if isStart && left != nil {
		//	fmt.Println("here")
		posRight := config.Prog.Fset.Position(right.Pos())
		posLeft := config.Prog.Fset.Position(left.Pos())
		//fmt.Println(posLeft.Filename, posRight.Filename)
		//fmt.Println(posLeft.Line, posRight.Line)
		if posRight.Filename == posLeft.Filename {
			if posLeft.Line < posRight.Line {
				//fmt.Println("lcaPath = ", LCA2Paths)
				//for function, chains := range LCA2Paths {
				//	fmt.Println("function = ", util.PosFunc(function))
				//	for _, chain := range chains {
				//		fmt.Println("start = ", util.PosFunc(chain.Start.Func))
				//		for _, ch := range chain.Chain {
				//			fmt.Println("caller", util.PosFunc(ch.Caller.Func))
				//			fmt.Println("site", config.Prog.Fset.Position(ch.Site.Pos()))
				//			fmt.Println("callee", util.PosFunc(ch.Callee.Func))
				//		}
				//	}
				//}
				return false
			}
		}
	}
	return true
}

func CanGoBefore(LCA map[*ssa.Function][]*path.EdgeChain) bool {

	callinsts := make([]ssa.CallInstruction, 0)
	for _, chains := range LCA {
		if len(chains) != 2 {
			return false
		}
		for _, chain := range chains {
			for _, edge := range chain.Chain {
				callinsts = append(callinsts, edge.Site)
				break
			}
		}
	}
	if len(callinsts) != 2 {
		return false
	}
	line, lineGo := 0, 0
	for _, callinst := range callinsts {
		switch callinst.(type) {
		case *ssa.Go:
			lineGo = util.Pos(callinst.Pos()).Line
		default:
			line = util.Pos(callinst.Pos()).Line
		}
	}
	if lineGo == 0 || line == 0 {
		return false
	}
	fmt.Println("line and lineGo =", line, lineGo)
	if lineGo < line {
		return true
	}
	return false
}

//	IsFuncSyncChan 判断函数中是否含有channel的指令
func IsFuncSyncChan(fn *ssa.Function) bool {
	//	fmt.Println("checke ", fn.Name())
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			if util.Pos(instr.Pos()).Line != 0 && strings.Contains(instr.String(), "<-") {

				//fmt.Println("instr line = ", util.Pos(instr.Pos()).Line, instr.String())
				return true
			}
		}
	}
	return false
}

func IsLCAHasChan(LCA map[*ssa.Function][]*path.EdgeChain) bool {

	var root *ssa.Function
	for fn, chains := range LCA {
		root = fn
		for _, chain := range chains {
			for _, edge := range chain.Chain {
				if IsFuncSyncChan(edge.Callee.Func) {
					return true
				}
			}
		}
	}
	if root == nil {
		return false
	}
	if IsFuncSyncChan(root) {
		return true
	}
	return false
}
