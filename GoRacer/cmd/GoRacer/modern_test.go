package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"GoRacer/GoRacer/analysis/engine"
)

func TestModuleCLI(t *testing.T) {
	for _, tc := range []struct {
		name string
		race bool
	}{{"racy", true}, {"safe", false}} {
		t.Run(tc.name, func(t *testing.T) {
			var out, logs bytes.Buffer
			err := run(context.Background(), []string{"-path", "../../analysis/engine/testdata/" + tc.name, "-tests=false", "-json"}, &out, &logs)
			if err != nil {
				t.Fatalf("%v\n%s", err, logs.String())
			}
			var report engine.Report
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			race := false
			for _, f := range report.Findings {
				race = race || f.Kind == "data-race"
			}
			if race != tc.race {
				t.Fatalf("race=%v want %v\n%s", race, tc.race, out.String())
			}
			if strings.Contains(out.String(), "mypointer") {
				t.Fatal("legacy analysis leaked into report")
			}
		})
	}
}
func TestCLIRejectsRemovedBackend(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-call-graph=pointer"}, &out, &out); err == nil {
		t.Fatal("pointer backend silently accepted")
	}
}
func TestRealTestEntryPoints(t *testing.T) {
	var out, logs bytes.Buffer
	if err := run(context.Background(), []string{"-path", "../../analysis/engine/testdata/testroots", "-json"}, &out, &logs); err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	var report engine.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Stats.Goroutines != 2 {
		t.Fatalf("duplicate base/test package roots: %+v", report.Stats)
	}
	race := false
	for _, f := range report.Findings {
		race = race || f.Kind == "data-race"
	}
	if !race {
		t.Fatalf("parallel test race missing: %s", out.String())
	}
}
