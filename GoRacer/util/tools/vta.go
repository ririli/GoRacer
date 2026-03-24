package tools

import (
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/tools/go/callgraph"
	"GoRacer/GoRacer/tools/go/callgraph/cha"
	"GoRacer/GoRacer/tools/go/callgraph/vta"
	"GoRacer/GoRacer/tools/go/ssa/ssautil"
)

func BuildCallGraphBeta() *callgraph.Graph {
	return vta.CallGraph(ssautil.AllFunctions(config.Prog), cha.CallGraph(config.Prog))
}
