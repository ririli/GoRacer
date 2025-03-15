// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package httpresponse_test

import (
	"GTrack/GTrack/tools/go/analysis/analysistest"
	"GTrack/GTrack/tools/go/analysis/passes/httpresponse"
	"GTrack/GTrack/tools/internal/typeparams"
	"testing"
)

func Test(t *testing.T) {
	testdata := analysistest.TestData()
	tests := []string{"a"}
	if typeparams.Enabled {
		tests = append(tests, "typeparams")
	}
	analysistest.Run(t, testdata, httpresponse.Analyzer, tests...)
}
