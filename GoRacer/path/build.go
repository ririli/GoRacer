package path

import (
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/util"
)

func BuildPartialDerivationTree(LCA2Paths map[*ssa.Function][]*EdgeChain) (map[*ssa.Function][]*ssa.Function, *derivationtree.DerivationTree) {

	// the DerivationTree related with a variable (all its statements)
	var derivationTree *derivationtree.DerivationTree

	// map[goroutine.createFunctions][]functions(running in the goroutine)
	goroutine2fns := make(map[*ssa.Function][]*ssa.Function)

	// map[currentFunction][]Ancestors
	mapAncestor2Node := make(map[*ssa.Function][]*derivationtree.Goroutine)

	// after the step, we can get all functions can be regarded as the same goroutine
	// we treat the first function name as the goroutine name
	for lca, edgeChains := range LCA2Paths {
		rootGoroutine := &derivationtree.Goroutine{
			CreatFunction: lca,
			CreatInst:     nil,
			RunTimeFns:    nil,
		}

		// create a Derivation Tree based on the rootGoroutine
		derivationTree = derivationtree.New(rootGoroutine)
		//fmt.Println("derivationTree: ", derivationTree)

		goroutine2fns[lca] = append(goroutine2fns[lca], lca)
		mapAncestor2Node[lca] = append(mapAncestor2Node[lca], rootGoroutine)

		// update the field of the RunTimeFns
		derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns, lca)

		//fmt.Println("mapAncestor2Node: ", mapAncestor2Node)

		for _, edgeChain := range edgeChains {
			for _, chain := range edgeChain.Chain {

				switch chain.Site.(type) {

				case *ssa.Go:
					calleeGoroutine := &derivationtree.Goroutine{
						CreatFunction: chain.Callee.Func,
						CreatInst:     chain.Site.(*ssa.Go),
						RunTimeFns:    nil,
					}

					calleeNode := derivationTree.CreatNode(calleeGoroutine)

					mapAncestor2Node[chain.Callee.Func] = append(mapAncestor2Node[chain.Callee.Func], calleeGoroutine)
					derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns, chain.Callee.Func)

					for fn, goroutines := range mapAncestor2Node {
						if fn == chain.Caller.Func {
							for _, goroutine := range goroutines {
								callerNode := derivationTree.Nodes[goroutine]
								// Add Edge to the Derivation Tree
								derivationtree.AddEdge(callerNode, chain.Site, calleeNode)
							}
						}

						// when we meet a key-go, modify the caller to the new goroutine
						goroutine2fns[chain.Callee.Func] = append(goroutine2fns[chain.Callee.Func], chain.Callee.Func)
					}

				default:
					for ancestor, fns := range goroutine2fns {
						if util.IsFuncInVec(chain.Caller.Func, fns) {
							subAncestor := mapAncestor2Node[chain.Caller.Func]
							for _, anr := range subAncestor {
								if !derivationtree.IsGoroutineInSlice(anr, mapAncestor2Node[chain.Callee.Func]) {
									mapAncestor2Node[chain.Callee.Func] = append(mapAncestor2Node[chain.Callee.Func], anr)
									derivationTree.Nodes[anr].Gor.RunTimeFns = append(derivationTree.Nodes[anr].Gor.RunTimeFns, chain.Callee.Func)
								}
							}

							goroutine2fns[ancestor] = append(goroutine2fns[ancestor], chain.Callee.Func)
						}
					}
				}
			}
		}
	}

	return goroutine2fns, derivationTree
}
