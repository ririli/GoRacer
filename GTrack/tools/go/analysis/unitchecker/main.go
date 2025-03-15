// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore
// +build ignore

// This file provides an example command for static checkers
// conforming to the GTrack/GTrack/tools/go/analysis API.
// It serves as a model for the behavior of the cmd/vet tool in $GOROOT.
// Being based on the unitchecker driver, it must be run by go vet:
//
//   $ go build -o unitchecker main.go
//   $ go vet -vettool=unitchecker my/project/...
//
// For a checker also capable of running standalone, use multichecker.
package main

import (
	"GTrack/GTrack/tools/go/analysis/unitchecker"

	"GTrack/GTrack/tools/go/analysis/passes/asmdecl"
	"GTrack/GTrack/tools/go/analysis/passes/assign"
	"GTrack/GTrack/tools/go/analysis/passes/atomic"
	"GTrack/GTrack/tools/go/analysis/passes/bools"
	"GTrack/GTrack/tools/go/analysis/passes/buildtag"
	"GTrack/GTrack/tools/go/analysis/passes/cgocall"
	"GTrack/GTrack/tools/go/analysis/passes/composite"
	"GTrack/GTrack/tools/go/analysis/passes/copylock"
	"GTrack/GTrack/tools/go/analysis/passes/errorsas"
	"GTrack/GTrack/tools/go/analysis/passes/httpresponse"
	"GTrack/GTrack/tools/go/analysis/passes/loopclosure"
	"GTrack/GTrack/tools/go/analysis/passes/lostcancel"
	"GTrack/GTrack/tools/go/analysis/passes/nilfunc"
	"GTrack/GTrack/tools/go/analysis/passes/printf"
	"GTrack/GTrack/tools/go/analysis/passes/shift"
	"GTrack/GTrack/tools/go/analysis/passes/stdmethods"
	"GTrack/GTrack/tools/go/analysis/passes/structtag"
	"GTrack/GTrack/tools/go/analysis/passes/tests"
	"GTrack/GTrack/tools/go/analysis/passes/unmarshal"
	"GTrack/GTrack/tools/go/analysis/passes/unreachable"
	"GTrack/GTrack/tools/go/analysis/passes/unsafeptr"
	"GTrack/GTrack/tools/go/analysis/passes/unusedresult"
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
