package main

import (
	"GoRacer/GoRacer/checkers/anonfunc"
	"GoRacer/GoRacer/checkers/fatal"
	"GoRacer/GoRacer/checkers/global"
	"GoRacer/GoRacer/checkers/specific"
	"GoRacer/GoRacer/checkers/structfield"
	"GoRacer/GoRacer/checkers/traditional"
	"GoRacer/GoRacer/config"
	"GoRacer/GoRacer/ssabuild"
	"GoRacer/GoRacer/util"
	"GoRacer/GoRacer/util/tools"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

// legacyMain retains the previous driver for source-level comparison. The
// executable uses run in modern.go; none of these heuristics run by default.
func legacyMain() {
	fmt.Println("============================enter main======================================")
	mainStart := time.Now()
	defer func() {
		mainDur := time.Since(mainStart)
		fmt.Printf("\n\nFinally, we detect %d bugs.\n", config.BugIndex)
		fmt.Println("\n\nTime of main(): seconds", mainDur.Seconds())
	}()
	//goBench
	target := "nonblocking"

	pProjectPath := flag.String("path", "/home/lichang/Desktop/goProjects/src/GoRacer/GoRacer/testdata/"+target, "Full path of the target project")
	pRelativePath := flag.String("include", "GoRacer/GoRacer/testdata/"+target, "Relative path (what's after /src/) of the target project")
	pInitializing := flag.Bool("config-init", true, "If check the real-world program, please set the flag true")

	//Real-world projects
	//targetReal := "etcd"
	//pProjectPath := flag.String("path", "/home/lc/Desktop/goProjects/src/GoRacer/GoRacer/testdata/"+targetReal, "Full path of the target project")
	//pRelativePath := flag.String("include", "GoRacer/GoRacer/testdata/"+targetReal, "Relative path (what's after /src/) of the target project")
	//pInitializing := flag.Bool("config-init", true, "If check the real-world program, please set the flag true")
	config.FResultName = "GoRacerResult"
	targetProject := "moby-20.10.27"
	config.ResultTxtName = util.GenerateSafeFileName(targetProject)
	util.CreateDesktopTxtFile(config.FResultName, targetProject, config.ResultTxtName)
	util.InitReportFile(config.ResultTxtName, targetProject)
	//go mod
	//targetMod := "myTest/p1"
	//targetMod := "nonblocking"
	targetMod := "real-Projects/github.com/moby-20.10.27/daemon/logger/loggerutils"
	pPrintMod := flag.String("print-mod", "", "Print information like the number of channels, divided by \":\"")
	pGoMod := flag.Bool("mod", true, "Beta functionality: Use this flag to indicate GoRacer to build a program (and only it) by go.mod")
	pGoModulePath := flag.String("mod-module-path", "/home/lichang/Desktop/goProjects/src/GoRacer/GoRacer/testdata/"+targetMod, "Beta functionality: The module path of the program you want to check, like google.golang.org/grpc")
	pGoModAbsPath := flag.String("mod-abs-path", "/home/lichang/Desktop/goProjects/src/GoRacer/GoRacer/testdata/"+targetMod, "Beta functionality: The absolute path of the program you want to check, which contains go.mod")

	pSkipPkg := flag.Int("skip", -1, "Skip the first N packages")
	pExitPkg := flag.Int("exit", 9999, "Exit when meet the Nth packages")

	// Checker name. You can choose one or more checkers in the {structfield:anonfunc:fatal:global:specific}
	checkerName := "structfield:anonfunc:fatal:global:specific"
	_ = checkerName
	pCheckerName := flag.String("checker", checkerName, "the checker to be used, divided by \":\"")
	pExcludePath := flag.String("exclude", "vendor", "Name of directories that you want to ignore, divided by \":\"")
	pShowCompileError := flag.Bool("compile-error", true, "If fail to compile a package, show the errors of compilation")
	pBuildCallGraphModel := flag.String("call-graph", "pointer", "Select the method to build the call graph of the Go program")

	flag.Parse()

	intSkipPkg := *pSkipPkg
	intExitPkg := *pExitPkg
	strProjectPath := *pProjectPath
	strRelativePath := *pRelativePath
	boolShowCompileError := *pShowCompileError
	buildCallGraphModel := *pBuildCallGraphModel
	mapCheckerName := util.SplitStr2Map(*pCheckerName, ":")
	config.RootDir = "/home/lichang/Desktop/goProjects/src/"
	config.CfgInitializing = *pInitializing
	config.SpecificProject = util.DetermineSpecificProject(strRelativePath)

	go func() {
		time.Sleep(time.Duration(config.MaxDeadlineSecond) * time.Second)
		os.Exit(1)
	}()

	var errMsg string
	var boolBuildSuc bool

	// building the program by GOPATH
	numIndex := strings.LastIndex(strProjectPath, "/src/")
	if numIndex < 0 {
		fmt.Println("The target project is not in a GOPATH, because its path doesn't contain \"/src/\"")
		os.Exit(2)
	}

	config.StrEntrancePath = strProjectPath[numIndex+5:]
	config.StrGOPATH = os.Getenv("GOPATH")
	config.MapExcludePaths = util.SplitStr2Map(*pExcludePath, ":")
	config.StrRelativePath = strRelativePath
	config.StrAbsolutePath = strProjectPath[:numIndex+5]
	config.StrAbsolutePath = strings.ReplaceAll(config.StrAbsolutePath, "//", "/")
	config.CallGraphModel = buildCallGraphModel

	config.MapHashOfCheckedCh = make(map[string]struct{})
	config.MapHashOfCheckedWg = make(map[string]struct{})
	config.MapHashOfCheckedField = make(map[string]struct{})
	config.MapHashOfCheckedLocal = make(map[string]struct{})
	config.MapHashOfCheckedGlobal = make(map[string]struct{})
	config.MapHashOfCheckedTraditionalField = make(map[string]struct{})

	config.BoolCheckChanNil = true
	config.InitConfig(config.CfgInitializing)

	config.BoolGoMod = *pGoMod
	var MainStrModAbsPath string
	if config.BoolGoMod {
		// A beta functionality: using go.mod to build a program
		config.StrModAbsPath = *pGoModAbsPath
		config.StrModulePath = *pGoModulePath
		tempSlice := strings.Split(config.StrModAbsPath, "/")
		MainStrModAbsPath = tempSlice[len(tempSlice)-1]
		if config.StrModAbsPath == "" || config.StrModulePath == "" {
			fmt.Println("mod-module-path or mod-abs-path is empty\nPlease use -help to see what they are and provide valid values")
			return
		}
		config.CurrPath = config.StrModulePath
		config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod(config.StrModAbsPath, false, boolShowCompileError, config.StrModAbsPath)
		//config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod("k8s.io/kubernetes", false, boolShowCompileError, config.StrModAbsPath) // Create SSA packages for the whole program including the dependencies.
		// What about all the other global variables we defined in traditional way and may use later? Let's go through them one by one
		// (0) config.StrEntrancePath: not used later
		// (1) config.StrGOPATH: not used later
		// (2) config.MapExcludePaths: used in IsPathIncluded in config/path.go, should be fine to just use the same code
		//								used in ListAllPkgPaths in config/path.go, let's avoid using it by disabling the -r flag later
		config.MapExcludePaths = util.SplitStr2Map(*pExcludePath, ":")
		// (3) config.StrRelativePath: used in PrintCallGraph in output/callgraph.go; it is not called anyway
		//								used in IsPathIncluded in config/path.go, need to edit this function to use StrModulePath
		//								used in ListAllPkgPaths in config/path.go like (2), let's disable the -r flag later
		// (4) config.StrAbsolutePath: used in multiple functions in config/path.go, but all can be avoided by disabling the -r flag
		//
		// (5) config.BoolDisableFnPointer: should be fine to just use the legacy code
		//config.BoolDisableFnPointer = !boolFnPointerAlias
		// (6) config.MapPrintMod:			should be fine to just use the legacy code
		config.MapPrintMod = util.SplitStr2Map(*pPrintMod, ":")
		// (7) config.MapHashOfCheckedCh:			should be fine to just use the legacy code
		config.MapHashOfCheckedCh = make(map[string]struct{})
	} else {
		if strings.Contains(config.StrGOPATH, strProjectPath[:numIndex]) == false {
			fmt.Println("The input path doesn't match GOPATH. GOPATH of target project:", strProjectPath[:numIndex], "\tGOPATH:", os.Getenv("GOPATH"))
			os.Exit(3)
		}
		config.CurrPath = config.StrEntrancePath
		config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgram(config.StrEntrancePath, false, boolShowCompileError) // Create SSA packages for the whole program including the dependencies.
	}

	if boolBuildSuc && len(config.Prog.AllPackages()) > 0 {
		// Step 2.1, Case 1: built SSA successfully, run the checkers in process
		fmt.Println("Successfully built whole program. Waiting for building the call graph and goroutine derivation tree.")
		if config.BoolGoMod {
			tempSlice := strings.Split(config.StrModAbsPath, "/")
			config.StrRelativePath = tempSlice[len(tempSlice)-1]
		}
		detect(mapCheckerName)
	} else {
		// Step 2.1, Case 2: building SSA failed
		fmt.Println("Failed to build the whole program. The entrance package or its dependencies have error.", errMsg)
	}

	fmt.Println("\nNow trying to build unchecked packages separately...")

	// Step 2.2: List paths of packages that contain "Lock" or "<-" in source code, and rank the paths with the number of "Lock" or "<-"
	wPaths := config.ListWorthyPaths()
	fmt.Println(len(wPaths))
	//fmt.Println(wPaths)
	var mainDur time.Duration
	//var oldTime time.Duration
	//ff := false
	for index, wPath := range wPaths {

		//fmt.Println(wPath)
		//continue
		//if !strings.Contains(wPath.StrPath, "server/web") {
		//	continue
		//}
		//
		//continue
		if index < intSkipPkg || index >= intExitPkg || strings.Contains(wPath.StrPath, "kubernetes/cmd") || strings.Contains(wPath.StrPath, "/vendor/") {
			continue
		}
		//if strings.Contains(wPath.StrPath, "staging/src/k8s.io/legacy-cloud-providers/azure") {
		//	ff = true
		//}
		//if ff == false {
		//	continue
		//}
		if config.BoolGoMod == false {
			fmt.Println("wPath = ", wPath.StrPath)
			config.CurrPath = wPath.StrPath
			config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgram(wPath.StrPath, false, boolShowCompileError)
		} else {

			absStr := config.RootDir + wPath.StrPath
			fmt.Println("absStr = ", absStr)
			//config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod("k8s.io/kubernetes", false, boolShowCompileError, absStr)
			config.CurrPath = absStr
			config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod(absStr, false, boolShowCompileError, absStr)
		}
		if boolBuildSuc {
			fmt.Println("Successful. Package NO.", index, ":", wPath.StrPath, "================================================================================================")
			if config.BoolGoMod {
				tempIndex := strings.Index(wPath.StrPath, MainStrModAbsPath)
				tempPath := wPath.StrPath[tempIndex+1+len(MainStrModAbsPath):]
				config.StrRelativePath = tempPath
			}
			//detect(mapCheckerName)
			detectChildPath(wPath, boolShowCompileError, index, MainStrModAbsPath, mapCheckerName)
			mainDur = time.Since(mainStart)
			fmt.Println("\nTime passed for seconds", mainDur.Seconds())
			//oldTime = mainDur
		} else {
			// Step 2.3, Case 2 : building SSA failed; build its children packages
			fmt.Println("Fail. Package NO.", index, ":", wPath.StrPath, " error:", errMsg)
			//	util.WriteToDesktopFile(wPath.StrPath)
			processChildPath(wPath, boolShowCompileError, index, MainStrModAbsPath, mapCheckerName)
		}
	}

}

func processChildPath(wPath config.PkgPath, boolShowCompileError bool, index int, MainStrModAbsPath string, mapCheckerName map[string]bool) {
	var boolBuildSuc bool
	var errMsg string
	for _, child := range wPath.VecChildrenPath {
		if config.BoolGoMod == false {
			fmt.Println("childStr = ", child.StrPath) //change
			config.CurrPath = child.StrPath
			config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgram(child.StrPath, true, boolShowCompileError) // Force the package to build, at least some dependencies of it are being built and checked
		} else {
			absStr := config.RootDir + child.StrPath
			fmt.Println("childStr = ", absStr) //change
			//config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod("k8s.io/kubernetes", true, boolShowCompileError, absStr)
			config.CurrPath = absStr
			config.Prog, config.Pkgs, boolBuildSuc, errMsg = ssabuild.BuildWholeProgramGoMod(absStr, true, boolShowCompileError, absStr)
		}
		if boolBuildSuc {
			fmt.Println("\tSuccessfully built sub-Package NO.", index, ":\t", child.StrPath)
			if config.IsExcludingPath(child.StrPath) {
				continue
			}
			if config.BoolGoMod {
				tempIndex := strings.Index(child.StrPath, MainStrModAbsPath)
				tempPath := wPath.StrPath[tempIndex+len(MainStrModAbsPath)+1:]
				config.StrRelativePath = tempPath
			}
			detect(mapCheckerName)

		} else if errMsg == "load_err" {
			fmt.Println("\tFailed to build sub-Package NO.", index, ":\t", child.StrPath)
			//	util.WriteToDesktopFile(child.StrPath)
		} else if errMsg == "type_err" {
			fmt.Println("\tPartially built sub-Package NO.", index, ":\t", child.StrPath)
			detect(mapCheckerName)
		}
	}
}
func detect(mapCheckerName map[string]bool) {

	boolNeedCallGraph := mapCheckerName["structfield"] || mapCheckerName["anonfunc"] || mapCheckerName["global"] ||
		mapCheckerName["fatal"] || mapCheckerName["specific"]
	if boolNeedCallGraph {
		//config.CallGraph = BuildCallGraph()
		config.CallGraph = tools.BuildCallGraphBeta()
		if config.CallGraph == nil {
			return
		} else {
			if config.IsInterestingProject(config.StrRelativePath) {
				fmt.Println("Interesting Detect")
				traditional.Detect()
			}
			fmt.Println("\tSuccessfully finish traditional checker. Now built Derivation Tree...")
			_, config.DerivationTree = config.BuildGlobalDerivationTree()
			_, config.DerivationTrees = config.BuildGlobalDerivationTrees()

			if config.DerivationTree == nil {
				fmt.Println("\tError: Unsuccessfully built Derivation Tree. Continue to build unchecked packages separately...")
				//change
				//	traditional.Detect()
				return
			} else {
				fmt.Println("\tSuccessfully built call graph and goroutine derivation tree. Now running checkers")
				if config.CfgInitializing {
					traditional.Detect()
				}
			}
		}
	}

	for strCheckerName := range mapCheckerName {
		switch strCheckerName {
		case "structfield":
			structfield.Detect()
		case "global":
			global.Detect()
		case "anonfunc":
			anonfunc.Detect()
		case "fatal":
			fatal.Detect()
		case "specific":
			specific.Detect()
		}
	}
}
func detectChildPath(wPath config.PkgPath, boolShowCompileError bool, index int, MainStrModAbsPath string, mapCheckerName map[string]bool) {

	boolNeedCallGraph := mapCheckerName["structfield"] || mapCheckerName["anonfunc"] || mapCheckerName["global"] ||
		mapCheckerName["fatal"] || mapCheckerName["specific"]
	if boolNeedCallGraph {
		//config.CallGraph = BuildCallGraph()
		config.CallGraph = tools.BuildCallGraphBeta()
		if config.CallGraph == nil {
			return
		} else {
			if config.IsInterestingProject(config.StrRelativePath) {
				fmt.Println("Interesting Detect")
				traditional.Detect()
			}
			fmt.Println("\tSuccessfully finish traditional checker. Now built Derivation Tree...")
			_, config.DerivationTree = config.BuildGlobalDerivationTree()
			if config.DerivationTree == nil {
				fmt.Println("\tError: Unsuccessfully built Derivation Tree. Continue to build unchecked packages separately...")
				if strings.Contains(wPath.StrPath, "staging/src/k8s.io/client-go") {
					processChildPath(wPath, boolShowCompileError, index, MainStrModAbsPath, mapCheckerName)
				}
				return
			} else {
				fmt.Println("\tSuccessfully built call graph and goroutine derivation tree. Now running checkers")
				if config.CfgInitializing {
					traditional.Detect()
				}
			}
		}
	}

	for strCheckerName := range mapCheckerName {
		switch strCheckerName {
		case "structfield":
			structfield.Detect()
		case "global":
			global.Detect()
		case "anonfunc":
			anonfunc.Detect()
		case "fatal":
			fatal.Detect()
		case "specific":
			specific.Detect()
		}
	}

}
