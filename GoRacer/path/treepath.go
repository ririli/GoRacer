package path

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/derivationtree"
	"fmt"
	"strconv"
)

type TreeChain struct {
	Chain []*derivationtree.Edge
	Start *derivationtree.Node
}

func FindLowestCommonAncestorGoroutine(vecTargetFn []*derivationtree.Goroutine, boolGiveUpWhenCallGraphIsInaccurate bool, boolGiveUpWhenMaxLayerIsReached bool, intMaxLayer int) (map[*derivationtree.Goroutine][]*TreeChain, error) {

	// A map from each node to the number of chains according to the last map. If only have chains A-B-C and B-C-D-E, then B:2, E:1
	mapNode2NumChain := make(map[*derivationtree.Node]int)

	// A map from chain's hash to chain
	mapEncode2Chain := make(map[string]*TreeChain)

	type workspace struct {
		mapChain2Ancestors map[string][]*derivationtree.Node // a map from active chains to ancestor nodes of it. Chain A-B-C-D: A,B,C,D
	}

	// A map from each target to workspace. Used to detect circles
	mapTargetFn2workspace := make(map[*derivationtree.Goroutine]*workspace)

	// initialize workspace for each target
	for _, fn := range vecTargetFn {
		newWorkspace := &workspace{
			mapChain2Ancestors: make(map[string][]*derivationtree.Node),
		}
		mapTargetFn2workspace[fn] = newWorkspace

		node := config.DerivationTree.Nodes[fn]
		if node == nil || fn == nil {
			return nil, LcaErrNilNode
		}

		initChain := &TreeChain{
			Chain: nil,
			Start: node,
		}
		encode := encodeTreeChain(initChain, mapEncode2Chain) // initial encode: the function/method is from the vecTargetFn
		newWorkspace.mapChain2Ancestors[encode] = []*derivationtree.Node{node}
		mapNode2NumChain[node] = 1
	}

	countDepth := 0 // store the depth of search

	// The main loop. A breadth first search
	for {
		// Unused variable 'mapTarget2OldChains' in the next code
		mapTarget2OldChains := make(map[*derivationtree.Goroutine][]*TreeChain)
		for target, workspace := range mapTargetFn2workspace {
			for encode := range workspace.mapChain2Ancestors {
				chain := mapEncode2Chain[encode]
				mapTarget2OldChains[target] = append(mapTarget2OldChains[target], chain)
			}
		}

		// See if we can find the lowest common ancestor
		intActiveChains := 0
		for _, workspace := range mapTargetFn2workspace {
			intActiveChains += len(workspace.mapChain2Ancestors)
		}

		for node, intNumChains := range mapNode2NumChain {
			if intNumChains == intActiveChains {
				// Now we find one LCA that can cover every target
				oneLca := node.Gor
				//fmt.Println("oneLca: ", oneLca)
				result := make(map[*derivationtree.Goroutine][]*TreeChain)
				var vecEdgePaths []*TreeChain

				for _, workspace := range mapTargetFn2workspace {
					for encode := range workspace.mapChain2Ancestors {
						chain := mapEncode2Chain[encode]
						chain = cutTreeChain(chain, oneLca)
						reversedChain := reverseTreeChain(chain)

						if boolTreeChainInSlice(reversedChain, vecEdgePaths) == false {
							vecEdgePaths = append(vecEdgePaths, reversedChain)
						}
					}
				}

				result[oneLca] = vecEdgePaths
				// MY CODE: avoid some false answer
				if checkTreeLCA2Paths(result) == false || len(vecEdgePaths) == 0 {
					delete(result, oneLca)
					continue
				}

				return result, nil
			}
		}

		// See if recursive number is reached
		if countDepth > intMaxLayer && boolGiveUpWhenMaxLayerIsReached == true {
			// recursive number is reached. Now we return a map with multiple LCAs, each LCA can cover different vecTargetFn
			result := make(map[*derivationtree.Goroutine][]*TreeChain)

			// A big map of all mapChain2Ancestors
			mapOfMapChain2ancestors := make(map[string][]*derivationtree.Node)
			chain2target := make(map[string]*derivationtree.Goroutine)
			for target, workspace := range mapTargetFn2workspace {
				for encode, chain := range workspace.mapChain2Ancestors {
					mapOfMapChain2ancestors[encode] = chain
					chain2target[encode] = target
				}
			}

			for len(mapOfMapChain2ancestors) > 0 {

				// find a node that can cover the max number of chains
				// first, list all nodes that can cover the max number of chains
				var champions []*derivationtree.Node
				var intGreatestNumOfChains int
				for node, intNumOfChains := range mapNode2NumChain {
					if intNumOfChains > intGreatestNumOfChains {
						champions = []*derivationtree.Node{node}
						intGreatestNumOfChains = intNumOfChains
					} else if intNumOfChains == intGreatestNumOfChains {
						champions = append(champions, node)
						intGreatestNumOfChains = intNumOfChains
					}
				}

				var currentChampion *derivationtree.Node
				for _, this := range champions {
					var callees []*derivationtree.Node
					for _, out := range this.Out {
						callees = append(callees, out.Callee) // callees may have duplicated nodes, and even this itself
					}

					// if this has a callee in champions, remove this
					boolHasCallee := false
				otherLoop:
					for _, other := range champions {
						if other == this {
							continue
						}
						for _, callee := range callees {
							if callee == other {
								boolHasCallee = true
								break otherLoop
							}
						}
					}
					if boolHasCallee == false {
						currentChampion = this
						break
					}
				}
				if currentChampion == nil {
					currentChampion = champions[0] // if nil, choose the first one
				}

				// list all chains that has currentChampion as an ancestor
				var vecCoveredEdgeChains []*TreeChain
				for encode, ancestors := range mapOfMapChain2ancestors {
					boolHasChampion := false
					for _, ancestor := range ancestors {
						if ancestor == currentChampion {
							boolHasChampion = true
							break
						}
					}
					if boolHasChampion {
						// num--
						for _, ancestor := range ancestors {
							if mapNode2NumChain[ancestor] == 0 {
								fmt.Print()
							}
							mapNode2NumChain[ancestor] -= 1
						}
						// add to slice
						chain := mapEncode2Chain[encode]
						reversedChain := reverseTreeChain(chain) // chain is from callee to caller. reverse it

						var coveredEdgeChain *TreeChain
						// case 1: reversedChain.Chain is nil, and Start is champion
						if len(reversedChain.Chain) == 0 && reversedChain.Start == currentChampion {
							coveredEdgeChain = &TreeChain{
								Chain: nil,
								Start: currentChampion,
							}
						} else {
							// case 2: reversedChain.Chain has champion as caller or callee
							indexChampionAsCaller := -1
							indexChampionAsCallee := -1
							for i, edge := range reversedChain.Chain {
								if edge.Caller == currentChampion {
									indexChampionAsCaller = i
								}
								if edge.Callee == currentChampion {
									indexChampionAsCallee = i
								}
							}

							if indexChampionAsCaller > -1 { // case 2.1: as caller
								var coveredPath []*derivationtree.Edge
								for i, edge := range reversedChain.Chain {
									if i < indexChampionAsCaller {
										continue
									} else {
										coveredPath = append(coveredPath, edge)
									}
								}
								coveredEdgeChain = &TreeChain{
									Chain: coveredPath,
									Start: currentChampion,
								}
							} else if indexChampionAsCallee > -1 { // case 2.2: as callee, meaning champion is the last function
								coveredEdgeChain = &TreeChain{
									Chain: nil,
									Start: currentChampion,
								}
							} else {
								fmt.Println("Fatal in FindLowestCommonAncestor: champion is not in reversedChain")
								panic(1)
							}
						}
						if boolTreeChainInSlice(coveredEdgeChain, vecCoveredEdgeChains) == false {
							vecCoveredEdgeChains = append(vecCoveredEdgeChains, coveredEdgeChain)
						}

						// delete this chain from big map
						delete(mapOfMapChain2ancestors, encode)
					}
				}

				if mapNode2NumChain[currentChampion] != 0 {
					err := fmt.Errorf("warning in FindLowestCommonAncestor: a node's number of chains is not 0 after we find all chains containing it")
					return nil, err
				}

				result[currentChampion.Gor] = vecCoveredEdgeChains
			}

			return result, LcaErrReachedMax
		}

		countDepth++

		// For each workspace
		for _, workspace := range mapTargetFn2workspace {
			// Update all active chains
			// We can't directly use a "for range workspace.mapChain2Ancestors", because we want a breadth-first search, but
			// the new values added to map in one search may be visited before other values in the same depth
			var vecChainEncode []string
			var vecVecAncestor [][]*derivationtree.Node
			for encode, ancestors := range workspace.mapChain2Ancestors {
				vecChainEncode = append(vecChainEncode, encode)
				vecVecAncestor = append(vecVecAncestor, ancestors)
			}

			for i := 0; i < len(vecChainEncode); i++ {
				encode := vecChainEncode[i]
				ancestors := vecVecAncestor[i]

				chain := mapEncode2Chain[encode]
				var lastNode *derivationtree.Node // This is actually callee
				if len(chain.Chain) == 0 {
					lastNode = chain.Start
				} else {
					lastNode = chain.Chain[len(chain.Chain)-1].Caller
				}

				if lastNode.In == nil { // skip if the lastNode has no caller
					continue
				}

				if lastNode.In != nil && boolGiveUpWhenCallGraphIsInaccurate {
					return nil, ErrInaccurateCallGraph
				}

				// delete the current chain
				delete(workspace.mapChain2Ancestors, encode)
				for _, ancestor := range ancestors {
					mapNode2NumChain[ancestor] -= 1
				}

				// for each caller, create a new chain for it
				in := lastNode.In

				boolInExist := false
				for _, existingEdge := range chain.Chain {
					if existingEdge == in {
						boolInExist = true
						break
					}
				}
				if boolInExist { // Avoid loop in call graph
					continue
				}

				newChain := &TreeChain{
					Chain: append(CopyTreeEdgeSlice(chain.Chain), in),
					Start: chain.Start,
				}
				newEncode := encodeTreeChain(newChain, mapEncode2Chain)
				newAncestors := append(CopyTreeNodeSlice(ancestors), in.Caller)
				workspace.mapChain2Ancestors[newEncode] = newAncestors
				for _, ancestor := range newAncestors {
					mapNode2NumChain[ancestor] += 1
				}
			}

			// check if the map from encode to ancestors is correct
			correct := true
			printWarning := func() {
				correct = false
				//fmt.Println("Warning in FindLowestCommonAncestor: mapChain2Ancestors is not correct")
			}

			for encode, ancestors := range workspace.mapChain2Ancestors {
				path := mapEncode2Chain[encode]
				if len(path.Chain) == 0 {
					if len(ancestors) != 1 || ancestors[0] != path.Start {
						printWarning()
					}
				} else {
					if len(path.Chain)+1 != len(ancestors) {
						printWarning()
					}
					for i, edge := range path.Chain {
						if edge.Callee != ancestors[i] {
							printWarning()
						}
						if i == len(path.Chain)-1 {
							if edge.Caller != ancestors[i+1] {
								printWarning()
							}
						}
					}
				}
			}
			if correct == false {
				return nil, fmt.Errorf("mapChain2Ancestors is not correct")
			}
		}
	}
}

func boolTreeChainInSlice(e *TreeChain, slice []*TreeChain) bool {
	for _, old := range slice {
		if old.Equal(e) {
			return true
		}
	}
	return false
}

func (e *TreeChain) Equal(q *TreeChain) bool {
	if e.Start != q.Start {
		return false
	}
	if len(e.Chain) != len(q.Chain) {
		return false
	}
	for i, oneEdge := range e.Chain {
		if oneEdge != q.Chain[i] {
			return false
		}
	}
	return true
}

// Contains If e.Chain is ABC, q.Chain is A or AB or ABC, return true
func (e *TreeChain) Contains(q *TreeChain) bool {
	if e.Start != q.Start {
		return false
	}
	if len(e.Chain) < len(q.Chain) {
		return false
	}
	for i := 0; i < len(q.Chain); i++ {
		if e.Chain[i] != q.Chain[i] {
			return false
		}
	}
	return true
}

// if chain is A-B-C, and lca is B, then return A-B
func cutTreeChain(chain *TreeChain, lca *derivationtree.Goroutine) (newChain *TreeChain) {
	var newVecEdge []*derivationtree.Edge
	for _, edge := range chain.Chain {
		if edge.Callee.Gor == lca {
			break
		}
		newVecEdge = append(newVecEdge, edge)
	}
	newChain = &TreeChain{
		Chain: newVecEdge,
		Start: chain.Start,
	}
	return
}

// if all chain.start are equals to lca, return true
func checkTreeLCA2Paths(LCA2Paths map[*derivationtree.Goroutine][]*TreeChain) bool {
	pathCount := 0

	for lca, edgeChains := range LCA2Paths {
		for _, edgeChain := range edgeChains {
			if edgeChain.Start.Gor == lca {
				pathCount++
			}
		}

		if pathCount == len(edgeChains) {
			return true
		}
	}

	return false
}

func encodeTreeChain(chain *TreeChain, encode2chain map[string]*TreeChain) string {
	str := ""
	str += chain.Start.Gor.CreatFunction.String() + " "
	for _, edge := range chain.Chain {
		boolNilSite := edge.Site == nil
		if boolNilSite {
			str += "NilSite" + fmt.Sprintf("%p", edge) + edge.Caller.Gor.CreatFunction.String() + " "
		} else {
			str += strconv.Itoa(int(edge.Site.Pos())) + edge.Caller.Gor.CreatFunction.String() + " "
		}
	}
	encode2chain[str] = chain
	return str
}

func reverseTreeChain(old *TreeChain) *TreeChain {
	var reversedEdgeSlice []*derivationtree.Edge
	for i := len(old.Chain) - 1; i >= 0; i-- {
		reversedEdgeSlice = append(reversedEdgeSlice, old.Chain[i])
	}
	var start *derivationtree.Node
	if len(old.Chain) == 0 {
		start = old.Start
	} else {
		start = reversedEdgeSlice[0].Caller
	}
	return &TreeChain{
		Chain: reversedEdgeSlice,
		Start: start,
	}
}

func CopyTreeEdgeSlice(old []*derivationtree.Edge) []*derivationtree.Edge {
	var result []*derivationtree.Edge
	for _, o := range old {
		result = append(result, o)
	}
	return result
}

func CopyTreeNodeSlice(old []*derivationtree.Node) []*derivationtree.Node {
	var result []*derivationtree.Node
	for _, o := range old {
		result = append(result, o)
	}
	return result
}
