package main

import (
	"os"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/hurlgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/k6gen"
)

func TestCIRunsTheRequiredToolVersions(t *testing.T) {
	want := map[string][]string{
		"../../.github/workflows/ci.yml": {
			"HURL_VERSION: " + hurlgen.MinVersion + "\n",
			"K6_VERSION: " + k6gen.MinVersion + "\n",
		},
		"../../docs/TEST_GENERATION.md": {
			"**Hurl " + hurlgen.MinVersion + "** and **k6 " + k6gen.MinVersion + "**",
		},
		"../../docs/SPEC_COMPLIANCE.md": {
			"Hurl " + hurlgen.MinVersion + " and k6 " + k6gen.MinVersion,
		},
	}
	for file, lines := range want {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			if !strings.Contains(string(content), line) {
				t.Errorf("%s does not state %q", file, line)
			}
		}
	}
}
