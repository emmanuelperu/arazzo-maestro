package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oversizedPayloadDoc reuses a 1 MiB string 65 times through an alias:
// a 1 MiB file whose rendered payload alone is past 64 MiB.
func oversizedPayloadDoc() string {
	return "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nx-blob: &blob " + strings.Repeat("a", 1<<20) +
		"\nworkflows:\n  - workflowId: big\n    steps:\n      - stepId: a\n        operationId: op\n        requestBody:\n          payload: [" +
		strings.TrimSuffix(strings.Repeat("*blob, ", 65), ", ") + "]\n"
}

func TestViewRefusesOutputPast64MB(t *testing.T) {
	src := filepath.Join(t.TempDir(), "big.arazzo.yaml")
	if err := os.WriteFile(src, []byte(oversizedPayloadDoc()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ format, file string }{
		{"html", "big.html"},
		{"markdown", "big.md"},
	} {
		t.Run(tt.format, func(t *testing.T) {
			out := t.TempDir()
			_, _, err := runCmd(t, "view", src, "--format", tt.format, "--output", out, "--no-index")
			if err == nil {
				t.Error("err = nil, want an output size error")
			}
			if info, statErr := os.Stat(filepath.Join(out, tt.file)); statErr == nil {
				t.Errorf("%s written (%d bytes), want no file", tt.file, info.Size())
			}
		})
	}
}
