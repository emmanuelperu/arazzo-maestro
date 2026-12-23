package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// asyncAPIWarning is what test gen prints for order-events, the example
// with two message steps.
const asyncAPIWarning = "warning: 2 AsyncAPI step(s) not tested: only HTTP steps are\n"

func TestGenWarnsAboutUntestedAsyncAPISteps(t *testing.T) {
	for _, kind := range []string{"e2e", "perf"} {
		for example, want := range map[string]string{"order-events": asyncAPIWarning, "shop": ""} {
			t.Run(kind+" "+example, func(t *testing.T) {
				path := filepath.Join(examplesDir(t), example+".arazzo.yaml")
				stdout, stderr, err := runCmd(t, "test", "gen", kind, path, "-o", t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				if stderr != want {
					t.Errorf("stderr = %q, want %q", stderr, want)
				}
				if strings.Contains(stdout, "warning") {
					t.Errorf("warning printed on stdout: %q", stdout)
				}
			})
		}
	}
}
