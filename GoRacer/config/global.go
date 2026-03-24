package config

import (
	"GoRacer/GoRacer/derivationtree"
	"GoRacer/GoRacer/tools/go/callgraph"
	"GoRacer/GoRacer/tools/go/mypointer"
	"GoRacer/GoRacer/tools/go/ssa"
	"os"
	"sync"
)

// -path=/home/ubuntu2004/goProgram/src/GoRacer/GoRacer/testdata/grpc-buggy/src/google.golang.org/grpc -include=grpc-buggy/src/google.golang.org/grpc
var StrEntrancePath string // google.golang.org/grpc
var StrGOPATH string       // /home/ubuntu2004/goProgram/src/GoRacer/GoRacer/testdata/grpc-buggy
var StrAbsolutePath string // /home/ubuntu2004/goProgram/src/GoRacer/GoRacer/testdata/grpc-buggy/src
var StrRelativePath string // google.golang.org/grpc
// Variables for beta functionality that allows building and checking only one program using go.mod
var BoolGoMod bool
var StrModulePath string            // Module path, like github.com/etcd-io/etcd
var StrModAbsPath string            // Absolute path to the program. go.mod must be in this path
var MapExcludePaths map[string]bool // a map indicates which package names should be ignored
var MapPrintMod map[string]bool
var MaxLcaLayer = 15 // The maximum caller-callee layers when updating dependency map and finding LCA (The Lowest Common Ancestor)
var MaxDepth = 20
var BoolGiveUpWhenCallGraphIsInaccurate = false

var Prog *ssa.Program
var Pkgs []*ssa.Package
var StPtrResult *mypointer.Result

var BugIndex int
var BugIndexMu sync.Mutex

var RecursionNum int
var BoolCheckChanNil bool

// build the CallGraph
var CallGraphModel string
var CallGraph *callgraph.Graph

//Build the multiple DerivationTree
var DerivationTrees []*derivationtree.DerivationTree

// Build the DerivationTree
var DerivationTree *derivationtree.DerivationTree
var DerivationMap map[*ssa.Function][]*ssa.Function
var RootDir string
var AtomicFunctions = map[string]string{
	"AddInt32":   "store",
	"AddInt64":   "store",
	"AddUint32":  "store",
	"AddUint64":  "store",
	"AddUintptr": "store",

	"LoadInt32":   "load",
	"LoadInt64":   "load",
	"LoadUint32":  "load",
	"LoadUint64":  "load",
	"LoadUintptr": "load",

	"StoreInt32":   "store",
	"StoreInt64":   "store",
	"StoreUint32":  "store",
	"StoreUint64":  "store",
	"StoreUintptr": "store",

	"SwapInt32":   "store",
	"SwapInt64":   "store",
	"SwapUint32":  "store",
	"SwapUint64":  "store",
	"SwapUintptr": "store",
}

var MapHashOfCheckedLocal map[string]struct{}

var MapHashOfCheckedField map[string]struct{}
var MapHashOfCheckedTraditionalField map[string]struct{}
var MapHashOfCheckedGlobal map[string]struct{}
var MapHashOfCheckedCh map[string]struct{}
var MapHashOfCheckedWg map[string]struct{}

var CfgInitializing bool

var SpecificProject bool

var InterestingProgram = []string{
	"beego",
	"go",
	"go-ethereum",
	"moby",
}

//for Println
var FResultName string
var ResultTxtName string
var ReportFile *os.File

//
var CfgInfo bool //判断在callGraph是否准确
var CurrPath string
