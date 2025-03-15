// Copyright 2020 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stringintconv_test

import (
	"testing"

	"GTrack/GTrack/tools/go/analysis/analysistest"
	"GTrack/GTrack/tools/go/analysis/passes/stringintconv"
	"GTrack/GTrack/tools/internal/typeparams"
)

func Test(t *testing.T) {
	testdata := analysistest.TestData()
	pkgs := []string{"a"}
	if typeparams.Enabled {
		pkgs = append(pkgs, "typeparams")
	}
	analysistest.RunWithSuggestedFixes(t, testdata, stringintconv.Analyzer, pkgs...)
}
