package config

import (
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/tools/go/callgraph"
	"GoRacer/GoRacer/tools/go/ssa"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
	"github.com/system-pclub/GCatch/GCatch/util"

	"fmt"
	"go/token"
	"strings"
)

var depth int
var outEdge *callgraph.Edge
var index int

var rootNodes []*callgraph.Node
var rootNode *callgraph.Node

var rootCallerNodes []*derivationtree.Node
var rootCallerNode *derivationtree.Node

var visitedEdgess []map[*callgraph.Edge]bool
var visitedEdges map[*callgraph.Edge]bool

var derivationTrees []*derivationtree.DerivationTree
var derivationTree *derivationtree.DerivationTree

var mapNodeAncestorss []map[*ssa.Function][]*derivationtree.Goroutine
var mapNodeAncestors map[*ssa.Function][]*derivationtree.Goroutine

func BuildGlobalDerivationTrees() (map[*ssa.Function][]*ssa.Function, []*derivationtree.DerivationTree) {

	// get the rootNode of the Go program with the CallGraph
	rootNodes = GetRootNodes()
	l := len(rootNodes)
	if l == 0 {
		fmt.Println("\tError: Cannot find the rootNode of the program. Continue to build unchecked packages separately...")
		return nil, nil
	}
	derivationTrees = make([]*derivationtree.DerivationTree, l)
	rootCallerNodes = make([]*derivationtree.Node, l)
	visitedEdgess = make([]map[*callgraph.Edge]bool, l)
	for i := range visitedEdgess {
		visitedEdgess[i] = make(map[*callgraph.Edge]bool)
	}
	mapNodeAncestorss = make([]map[*ssa.Function][]*derivationtree.Goroutine, l)
	for i := range mapNodeAncestorss {
		mapNodeAncestorss[i] = make(map[*ssa.Function][]*derivationtree.Goroutine)
	}
	defer func() {
		visitedEdgess = nil
		mapNodeAncestorss = nil
	}()

	//fmt.Println("rootNode = ", Prog.Fset.Position(rootNode.Func.Pos()))
	for i := 0; i < len(rootNodes); i++ {
		index = i
		rootGoroutine := &derivationtree.Goroutine{
			CreatFunction: rootNodes[i].Func,
			CreatInst:     nil,
			RunTimeFns:    nil,
		}
		mapNodeAncestorss[i][rootNodes[i].Func] = append(mapNodeAncestorss[i][rootNodes[i].Func], rootGoroutine)

		// create a Derivation Tree based on the rootGoroutine
		derivationTrees[i] = derivationtree.New(rootGoroutine)

		// create the callerNode of the Derivation Tree based on the rootGoroutine
		rootCallerNodes[i] = derivationTrees[i].CreatNode(rootGoroutine)

		// update the field of the RunTimeFns
		derivationTrees[i].Nodes[rootGoroutine].Gor.RunTimeFns = append(derivationTrees[i].Nodes[rootGoroutine].Gor.RunTimeFns, rootNodes[i].Func)

		// dfs(rootNode)
		depth = 0
		visitNodeBeta(depth, rootNodes[i], nil)
		//visitNode(depth, root, nil)
	}
	return nil, derivationTrees
}

func BuildGlobalDerivationTree() (map[*ssa.Function][]*ssa.Function, *derivationtree.DerivationTree) {

	visitedEdges = make(map[*callgraph.Edge]bool)
	mapNodeAncestors = make(map[*ssa.Function][]*derivationtree.Goroutine)
	defer func() {
		visitedEdges = nil
		mapNodeAncestors = nil
	}()

	// get the rootNode of the Go program with the CallGraph
	rootNode = GetRootNode()

	if rootNode == nil {
		fmt.Println("\tError: Cannot find the rootNode of the program. Continue to build unchecked packages separately...")
		return nil, nil
	}
	//	fmt.Println("rootNode = ", Prog.Fset.Position(rootNode.Func.Pos()))
	rootGoroutine := &derivationtree.Goroutine{
		CreatFunction: rootNode.Func,
		CreatInst:     nil,
		RunTimeFns:    nil,
	}
	mapNodeAncestors[rootNode.Func] = append(mapNodeAncestors[rootNode.Func], rootGoroutine)

	// create a Derivation Tree based on the rootGoroutine
	derivationTree = derivationtree.New(rootGoroutine)

	// create the callerNode of the Derivation Tree based on the rootGoroutine
	rootCallerNode = derivationTree.CreatNode(rootGoroutine)

	// update the field of the RunTimeFns
	derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns, rootNode.Func)

	// dfs(rootNode)
	depth = 0
	visitNode(depth, rootNode, nil)

	return nil, derivationTree
}
func GetRootNodes() (rootNode []*callgraph.Node) {
	mains := ssautil.MainPackages(Prog.AllPackages())
	todoList := make(map[*callgraph.Node][]*callgraph.Node)
	rootNodes := make([]*callgraph.Node, 0)

	// we cannot find the main pkg
	if len(mains) == 0 {
		return nil
	}
	//fmt.Println("mains = ")
	//for _, main := range mains {
	//	fmt.Println(main.String())
	//}
	// we append the main's all out nodes to the todoList to find the program entrance.
	for _, m := range mains {
		if strings.HasSuffix(m.String(), ".test") {
			for _, node := range CallGraph.Nodes[m.Func("main")].Out {
				todoList[CallGraph.Nodes[m.Func("main")]] = append(todoList[CallGraph.Nodes[m.Func("main")]], node.Callee)
			}
		} else {
			if IsPathIncluded(CallGraph.Nodes[m.Func("main")].Func.Pkg.Pkg.Path()) {
				return []*callgraph.Node{CallGraph.Nodes[m.Func("main")]}
			}
		}
	}

	//for node, nodes := range todoList {
	//	fmt.Println("node", PosFunc(node.Func))
	//	for _, c := range nodes {
	//		fmt.Println(PosFunc(c.Func))
	//	}
	//}

	for {
		if len(todoList) == 0 {
			return nil
		}
		// 通过添加和删除node来找到程序入口
		for root, todoNodes := range todoList {
			//	fmt.Println("1")
			for _, todoNode := range todoNodes {
				//fmt.Println("2")
				for _, node := range CallGraph.Nodes[todoNode.Func].Out {
					//	fmt.Println("3")
					if node.Callee.Func.Pkg == nil {
						continue
					}
					if IsPathIncluded(node.Callee.Func.Pkg.Pkg.Path()) {
						f := node.Callee.Func
						fPos := Prog.Fset.Position(f.Pos())
						str, _ := util.ReadFileLine(fPos.Filename, fPos.Line)
						if strings.Contains(str, "func(t *testing.T)") || strings.HasPrefix(f.Name(), "Test") {
							rootNodes = append(rootNodes, node.Callee)
						} else {
							return rootNodes
						}
					}
					todoList[todoNode] = append(todoList[todoNode], node.Callee)
				}
			}
			delete(todoList, root)
		}
	}
}
func GetRootNode() (rootNode *callgraph.Node) {
	mains := ssautil.MainPackages(Prog.AllPackages())
	todoList := make(map[*callgraph.Node][]*callgraph.Node)

	// we cannot find the main pkg
	if len(mains) == 0 {
		return nil
	}
	//	fmt.Println("mains = ")

	// we append the main's all out nodes to the todoList to find the program entrance.
	for _, m := range mains {
		if strings.HasSuffix(m.String(), ".test") {
			for _, node := range CallGraph.Nodes[m.Func("main")].Out {
				todoList[CallGraph.Nodes[m.Func("main")]] = append(todoList[CallGraph.Nodes[m.Func("main")]], node.Callee)
			}
		} else {
			if IsPathIncluded(CallGraph.Nodes[m.Func("main")].Func.Pkg.Pkg.Path()) {
				return CallGraph.Nodes[m.Func("main")]
			}
		}
	}

	//for node, nodes := range todoList {
	//	fmt.Println("node", PosFunc(node.Func))
	//	for _, c := range nodes {
	//		fmt.Println(PosFunc(c.Func))
	//	}
	//}

	for {
		if len(todoList) == 0 {
			return nil
		}
		// 通过添加和删除node来找到程序入口
		for root, todoNodes := range todoList {
			//	fmt.Println("1")
			for _, todoNode := range todoNodes {
				//fmt.Println("2")
				for _, node := range CallGraph.Nodes[todoNode.Func].Out {
					//	fmt.Println("3")
					if node.Callee.Func.Pkg == nil {
						continue
					}
					if IsPathIncluded(node.Callee.Func.Pkg.Pkg.Path()) {
						//pos := Prog.Fset.Position(node.Callee.Func.Pos())
						//fmt.Println(Pos(node.Callee.Func.Pos()))
						//line := pos.Line
						//if line == 111 && strings.Contains(pos.Filename, "logs/log_test.go") {
						return node.Callee
						//	}
					}
					todoList[todoNode] = append(todoList[todoNode], node.Callee)
				}
			}
			delete(todoList, root)
		}
	}
}
func visitNodeBeta(depth int, targetNode *callgraph.Node, stackAncestor *derivationtree.Node) {
	if targetNode.Out == nil {
		return
	}
	// depth为30不可动！！
	if depth > 30 {
		return
	}

	if targetNode == rootNodes[index] {
		stackAncestor = rootCallerNodes[index]
	}

outer:
	for _, outEdge = range CallGraph.Nodes[targetNode.Func].Out {
		visitedEdgess[index][outEdge] = true
		switch outEdge.Site.(type) {
		case *ssa.Go:
			calleeGoroutine := &derivationtree.Goroutine{
				CreatFunction: outEdge.Callee.Func,
				CreatInst:     outEdge.Site.(*ssa.Go),
				RunTimeFns:    nil,
			}

			for gor := range derivationTrees[index].Nodes {
				if gor.CreatInst == calleeGoroutine.CreatInst {
					continue outer
				}
			}

			callerNode := derivationTrees[index].Nodes[stackAncestor.Gor]
			calleeNode := derivationTrees[index].CreatNode(calleeGoroutine)
			derivationtree.AddEdge(callerNode, outEdge.Site, calleeNode)
			if !IsFuncInSlice(outEdge.Callee.Func, derivationTrees[index].Nodes[calleeGoroutine].Gor.RunTimeFns) {
				derivationTrees[index].Nodes[calleeGoroutine].Gor.RunTimeFns = append(derivationTrees[index].Nodes[calleeGoroutine].Gor.RunTimeFns, outEdge.Callee.Func)
			}

			visitNodeBeta(depth, outEdge.Callee, calleeNode)

		default:

			if !IsFuncInSlice(outEdge.Callee.Func, derivationTrees[index].Nodes[stackAncestor.Gor].Gor.RunTimeFns) {
				derivationTrees[index].Nodes[stackAncestor.Gor].Gor.RunTimeFns = append(derivationTrees[index].Nodes[stackAncestor.Gor].Gor.RunTimeFns, outEdge.Callee.Func)
			}
			//fmt.Println("default:")
			depth++
			visitNodeBeta(depth, outEdge.Callee, stackAncestor)
		}
	}

	for _, outEdge = range CallGraph.Nodes[targetNode.Func].Out {
		visitedEdgess[index][outEdge] = false
	}
}
func visitNode(depth int, targetNode *callgraph.Node, stackAncestor *derivationtree.Node) {
	if targetNode.Out == nil {
		return
	}
	// depth为30不可动！！
	if depth > 30 {
		return
	}

	if targetNode == rootNode {
		stackAncestor = rootCallerNode
	}

outer:
	for _, outEdge = range CallGraph.Nodes[targetNode.Func].Out {
		visitedEdges[outEdge] = true
		switch outEdge.Site.(type) {
		case *ssa.Go:
			calleeGoroutine := &derivationtree.Goroutine{
				CreatFunction: outEdge.Callee.Func,
				CreatInst:     outEdge.Site.(*ssa.Go),
				RunTimeFns:    nil,
			}

			for gor := range derivationTree.Nodes {
				if gor.CreatInst == calleeGoroutine.CreatInst {
					continue outer
				}
			}

			callerNode := derivationTree.Nodes[stackAncestor.Gor]
			calleeNode := derivationTree.CreatNode(calleeGoroutine)
			derivationtree.AddEdge(callerNode, outEdge.Site, calleeNode)
			if !IsFuncInSlice(outEdge.Callee.Func, derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns) {
				derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns, outEdge.Callee.Func)
			}

			visitNode(depth, outEdge.Callee, calleeNode)

		default:

			if !IsFuncInSlice(outEdge.Callee.Func, derivationTree.Nodes[stackAncestor.Gor].Gor.RunTimeFns) {
				derivationTree.Nodes[stackAncestor.Gor].Gor.RunTimeFns = append(derivationTree.Nodes[stackAncestor.Gor].Gor.RunTimeFns, outEdge.Callee.Func)
			}
			//fmt.Println("default:")
			depth++
			visitNode(depth, outEdge.Callee, stackAncestor)
		}
	}

	for _, outEdge = range CallGraph.Nodes[targetNode.Func].Out {
		visitedEdges[outEdge] = false
	}
}

func IsFuncInSlice(fun *ssa.Function, funcs []*ssa.Function) bool {
	for _, fn := range funcs {
		if fn == fun {
			return true
		}
	}

	return false
}

var visited []*ssa.Function

func FindRootNode(functions []*ssa.Function) (root *callgraph.Node) {
	var funcs []*ssa.Function

	if functions == nil || len(functions) == 0 {
		return nil
	}

	for _, fn := range functions {
		for _, out := range CallGraph.Nodes[fn].Out {
			fun := out.Callee.Func
			if IsFuncInSlice(fun, funcs) {
				continue
			}
			funcs = append(funcs, fun)
			if IsFuncInSlice(fun, visited) {
				continue
			}
			visited = append(visited, fun)

			if fun.Pkg != nil {
				if IsPathIncluded(fun.Pkg.Pkg.Path()) {
					return CallGraph.Nodes[fun]
				}
			}
		}
	}
	return FindRootNode(funcs)
}
func PosInst(inst ssa.Instruction) token.Position {
	return Prog.Fset.Position(inst.Pos())
}
func PosFunc(function *ssa.Function) token.Position {
	return Prog.Fset.Position(function.Pos())
}
func Pos(pos token.Pos) token.Position {
	return Prog.Fset.Position(pos)
}

/*
	// BFS
	// can not solve circle

// build DerivatonTree accordign to CallGraph
func BuildGlobalDerivationTree() (map[*ssa.Function][]*ssa.Function, *derivationtree.DerivationTree) {

	// used to implement full traversal of the CallGraph. It's the loop condition.
	// it will return when the todoList is nil;
	todoList := make(map[*callgraph.Node][]*callgraph.Node)

	// map[currentFunction][]Ancestor
	mapNodeAncestors := make(map[*ssa.Function][]*derivationtree.Goroutine)

	// map[goroutine.creatFunction][]functions(running in this creatFunctions)
	goroutine2fns := make(map[*ssa.Function][]*ssa.Function)

	// get the rootNode of the Go program with the CallGraph
	rootNode := GetRootNode()
	if rootNode == nil {
		fmt.Println("We can't find the root outEdge of the program.")
		return nil, nil
	}

	//fmt.Println("rootNode: ", rootNode)

	rootGoroutine := &derivationtree.Goroutine{
		CreatFunction: rootNode.Func,
		CreatInst:     nil,
		RunTimeFns:    nil,
	}
	mapNodeAncestors[rootNode.Func] = append(mapNodeAncestors[rootNode.Func], rootGoroutine)

	// create a Derivation Tree based on the rootGoroutine
	derivationTree := derivationtree.New(rootGoroutine)

	// create the callerNode of the Derivation Tree based on the rootGoroutine
	rootCallerNode := derivationTree.CreatNode(rootGoroutine)

	// update the field of the RunTimeFns
	derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[rootGoroutine].Gor.RunTimeFns, rootNode.Func)

	curNode := rootNode
	newGoroutine := curNode.Func
	goroutine2fns[newGoroutine] = append(goroutine2fns[newGoroutine], curNode.Func)

	// list all outEdge pointed by rootNode
	//outer:
	for _, outEdge := range CallGraph.Nodes[curNode.Func].Out {
		//if outEdge.Callee.Func.Pkg == nil {
		//	continue
		//}
		//if !IsPathIncluded(outEdge.Callee.Func.Pkg.Pkg.Path()) {
		//	continue
		//}

		switch outEdge.Site.(type) {
		// if the function is called by go, the type of the site is *ssa.Go;
		// the outEdge.Callee is the function which called by go, we consider it as a new goroutine.
		case *ssa.Go:

			if !IsFuncInSlice(outEdge.Callee.Func, goroutine2fns[outEdge.Callee.Func]) {

				calleeGoroutine := &derivationtree.Goroutine{
					CreatFunction: outEdge.Callee.Func,
					CreatInst:     outEdge.Site.(*ssa.Go),
					RunTimeFns:    nil,
				}

				mapNodeAncestors[outEdge.Callee.Func] = append(mapNodeAncestors[outEdge.Callee.Func], calleeGoroutine)

				calleeNode := derivationTree.CreatNode(calleeGoroutine)

				// Add Edge to the Derivation Tree.
				derivationtree.AddEdge(rootCallerNode, outEdge.Site, calleeNode)

				derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns, outEdge.Callee.Func)

				newGoroutine = outEdge.Callee.Func
				goroutine2fns[newGoroutine] = append(goroutine2fns[newGoroutine], outEdge.Callee.Func)
			}

		default:
			if !IsFuncInSlice(outEdge.Callee.Func, goroutine2fns[newGoroutine]) {

				ancestor := mapNodeAncestors[rootNode.Func]
				for _, anr := range ancestor {
					if !IsGoroutineInSlice(anr, mapNodeAncestors[outEdge.Callee.Func]) {
						mapNodeAncestors[outEdge.Callee.Func] = append(mapNodeAncestors[outEdge.Callee.Func], anr)
						derivationTree.Nodes[anr].Gor.RunTimeFns = append(derivationTree.Nodes[anr].Gor.RunTimeFns, outEdge.Callee.Func)
					}
				}

				goroutine2fns[newGoroutine] = append(goroutine2fns[newGoroutine], outEdge.Callee.Func)
			}
		}

		if ok := boolAppend(outEdge); ok {
			// if we have visited the Edge of the node, we make the boolExist true;
			mapCallSites, boolExist := Inst2CallSite[outEdge.Site]
			if !boolExist {
				mapCallSites = make(map[*callgraph.Edge]bool)
				Inst2CallSite[outEdge.Site] = mapCallSites
			}
			mapCallSites[outEdge] = true

			// append the out to the todoList
			todoList[curNode] = append(todoList[curNode], outEdge.Callee)
		}
	}

	//fmt.Println("initial todoList: ", todoList)
	//fmt.Println("Inst2CallSite: ", Inst2CallSite)

	// main loop. A breadth search
	for {
		if len(todoList) == 0 {
			return goroutine2fns, derivationTree
		}

		for root, todoNodes := range todoList {
			for _, todoNode := range todoNodes {
				//outerB:
				for _, outEdge := range CallGraph.Nodes[todoNode.Func].Out {
					//if outEdge.Callee.Func.Pkg == nil {
					//	continue
					//}
					//
					//if !IsPathIncluded(outEdge.Callee.Func.Pkg.Pkg.Path()) {
					//	continue
					//}

					switch outEdge.Site.(type) {
					case *ssa.Go:
						if !IsFuncInSlice(outEdge.Callee.Func, goroutine2fns[outEdge.Callee.Func]) {

							calleeGoroutine := &derivationtree.Goroutine{
								CreatFunction: outEdge.Callee.Func,
								CreatInst:     outEdge.Site.(*ssa.Go),
								RunTimeFns:    nil,
							}

							calleeNode := derivationTree.CreatNode(calleeGoroutine)

							mapNodeAncestors[outEdge.Callee.Func] = append(mapNodeAncestors[outEdge.Callee.Func], calleeGoroutine)
							derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns = append(derivationTree.Nodes[calleeGoroutine].Gor.RunTimeFns, outEdge.Callee.Func)

							for fn, goroutines := range mapNodeAncestors {
								if fn == outEdge.Caller.Func {
									for _, goroutine := range goroutines {
										callerNode := derivationTree.Nodes[goroutine]
										// Add Edge to the Derivation Tree
										derivationtree.AddEdge(callerNode, outEdge.Site, calleeNode)
									}
								}
							}

							// when we meet a key-go, modify the caller to the new goroutine
							newGoroutine = outEdge.Callee.Func
							goroutine2fns[newGoroutine] = append(goroutine2fns[newGoroutine], outEdge.Callee.Func)
						}

					default:
						for ancestor, fns := range goroutine2fns {
							if IsFuncInSlice(outEdge.Caller.Func, fns) {
								subAncestor := mapNodeAncestors[outEdge.Caller.Func]
								for _, anr := range subAncestor {
									if !IsGoroutineInSlice(anr, mapNodeAncestors[outEdge.Callee.Func]) {
										mapNodeAncestors[outEdge.Callee.Func] = append(mapNodeAncestors[outEdge.Callee.Func], anr)
										derivationTree.Nodes[anr].Gor.RunTimeFns = append(derivationTree.Nodes[anr].Gor.RunTimeFns, outEdge.Callee.Func)
									}
								}

								goroutine2fns[ancestor] = append(goroutine2fns[ancestor], outEdge.Callee.Func)
							}
						}
					}

					//for _, mapCallSite := range Inst2CallSite {
					//	for out, _ := range mapCallSite {
					//		if out == outEdge {
					//			fmt.Println("out == outEdge: ", outEdge)
					//			// do nothing
					//		} else {
					//			todoList[curNode] = append(todoList[curNode], outEdge.Callee)
					//			continue outerB
					//		}
					//	}
					//}
					todoList[todoNode] = append(todoList[todoNode], outEdge.Callee)
				}
			}

			delete(todoList, root)
		}
	}
}

func boolAppend(outEdge *callgraph.Edge) bool {
	for _, mapCallSite := range Inst2CallSite {
		for out, exist := range mapCallSite {
			if out == outEdge && exist {
				return false
			}
		}
	}
	return true
}

func IsNodeInSlice(targetNode *callgraph.Node, todoNodes []*callgraph.Node) bool {
	for _, node := range todoNodes {
		if node == targetNode {
			return true
		}
	}
	return false
}

func GetRootNode() (rootNode *callgraph.Node) {
	mains := ssautil.MainPackages(Pkgs)
	todoList := make(map[*callgraph.Node][]*callgraph.Node)

	// we can find the main pkg
	if len(mains) < 1 {
		return nil
	}

	// we append the main's all out nodes to the todoList to find the program entrance.
	for _, m := range mains {

		//if IsPathIncluded(CallGraph.Nodes[m.Func("main")].Func.Pkg.Pkg.Path()) {
		//	return CallGraph.Nodes[m.Func("main")]
		//}

		for _, node := range CallGraph.Nodes[m.Func("main")].Out {
			todoList[CallGraph.Nodes[m.Func("main")]] = append(todoList[CallGraph.Nodes[m.Func("main")]], node.Callee)
		}
	}

	//fmt.Println("todoList: ", todoList)

	for {
		if len(todoList) == 0 {
			return nil
		}

		for root, todoNodes := range todoList {
			for _, todoNode := range todoNodes {
				for _, node := range CallGraph.Nodes[todoNode.Func].Out {

					if node.Callee.Func.Pkg == nil {
						continue
					}

					if IsPathIncluded(node.Callee.Func.Pkg.Pkg.Path()) {
						return node.Callee
					}

					todoList[todoNode] = append(todoList[todoNode], node.Callee)
				}
			}

			delete(todoList, root)
		}
	}
}

func IsGoroutineInSlice(fun *derivationtree.Goroutine, goroutines []*derivationtree.Goroutine) bool {
	for _, fn := range goroutines {
		if fn == fun {
			return true
		}
	}

	return false
}

func IsFuncInSlice(fun *ssa.Function, funcs []*ssa.Function) bool {
	for _, fn := range funcs {
		if fn == fun {
			return true
		}
	}

	return false
}
*/
