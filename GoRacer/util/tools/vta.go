package tools

import (
	"GoRacer/GoRacer/config"
	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/ssa/ssautil"
)

func BuildCallGraphBeta() *callgraph.Graph {
	return vta.CallGraph(ssautil.AllFunctions(config.Prog), cha.CallGraph(config.Prog))
}
