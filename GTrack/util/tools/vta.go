package tools

import (
	"GTrack/GTrack/config"
	"GTrack/GTrack/tools/go/callgraph"
	"GTrack/GTrack/tools/go/callgraph/cha"
	"GTrack/GTrack/tools/go/callgraph/vta"
	"GTrack/GTrack/tools/go/ssa/ssautil"
)

func BuildCallGraphBeta() *callgraph.Graph {
	return vta.CallGraph(ssautil.AllFunctions(config.Prog), cha.CallGraph(config.Prog))
}
