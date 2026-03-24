// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build go1.13
// +build go1.13

package errorsas_test

import (
	"testing"

	"GoRacer/GoRacer/tools/go/analysis/analysistest"
	"GoRacer/GoRacer/tools/go/analysis/passes/errorsas"
	"GoRacer/GoRacer/tools/internal/typeparams"
)

func Test(t *testing.T) {
	testdata := analysistest.TestData()
	tests := []string{"a"}
	if typeparams.Enabled {
		tests = append(tests, "typeparams")
	}
	analysistest.Run(t, testdata, errorsas.Analyzer, tests...)
}
