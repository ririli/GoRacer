// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore
// +build ignore

// This file provides an example command for static checkers
// conforming to the GoRacer/GoRacer/tools/go/analysis API.
// It serves as a model for the behavior of the cmd/vet tool in $GOROOT.
// Being based on the unitchecker driver, it must be run by go vet:
//
//   $ go build -o unitchecker main.go
//   $ go vet -vettool=unitchecker my/project/...
//
// For a checker also capable of running standalone, use multichecker.
package main

import (
	"GoRacer/GoRacer/tools/go/analysis/unitchecker"

	"GoRacer/GoRacer/tools/go/analysis/passes/asmdecl"
	"GoRacer/GoRacer/tools/go/analysis/passes/assign"
	"GoRacer/GoRacer/tools/go/analysis/passes/atomic"
	"GoRacer/GoRacer/tools/go/analysis/passes/bools"
	"GoRacer/GoRacer/tools/go/analysis/passes/buildtag"
	"GoRacer/GoRacer/tools/go/analysis/passes/cgocall"
	"GoRacer/GoRacer/tools/go/analysis/passes/composite"
	"GoRacer/GoRacer/tools/go/analysis/passes/copylock"
	"GoRacer/GoRacer/tools/go/analysis/passes/errorsas"
	"GoRacer/GoRacer/tools/go/analysis/passes/httpresponse"
	"GoRacer/GoRacer/tools/go/analysis/passes/loopclosure"
	"GoRacer/GoRacer/tools/go/analysis/passes/lostcancel"
	"GoRacer/GoRacer/tools/go/analysis/passes/nilfunc"
	"GoRacer/GoRacer/tools/go/analysis/passes/printf"
	"GoRacer/GoRacer/tools/go/analysis/passes/shift"
	"GoRacer/GoRacer/tools/go/analysis/passes/stdmethods"
	"GoRacer/GoRacer/tools/go/analysis/passes/structtag"
	"GoRacer/GoRacer/tools/go/analysis/passes/tests"
	"GoRacer/GoRacer/tools/go/analysis/passes/unmarshal"
	"GoRacer/GoRacer/tools/go/analysis/passes/unreachable"
	"GoRacer/GoRacer/tools/go/analysis/passes/unsafeptr"
	"GoRacer/GoRacer/tools/go/analysis/passes/unusedresult"
)

func main() {
	unitchecker.Main(
		asmdecl.Analyzer,
		assign.Analyzer,
		atomic.Analyzer,
		bools.Analyzer,
		buildtag.Analyzer,
		cgocall.Analyzer,
		composite.Analyzer,
		copylock.Analyzer,
		errorsas.Analyzer,
		httpresponse.Analyzer,
		loopclosure.Analyzer,
		lostcancel.Analyzer,
		nilfunc.Analyzer,
		printf.Analyzer,
		shift.Analyzer,
		stdmethods.Analyzer,
		structtag.Analyzer,
		tests.Analyzer,
		unmarshal.Analyzer,
		unreachable.Analyzer,
		unsafeptr.Analyzer,
		unusedresult.Analyzer,
	)
}
