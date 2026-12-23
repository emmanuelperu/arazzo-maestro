package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oversizedPayloadDoc nests 400,000 nulls 110 levels deep: an 800 KB file
// without aliases, so the parser accepts it, whose payload indentation
// alone is past 64 MiB.
func oversizedPayloadDoc() string {
	return "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nworkflows:\n  - workflowId: big\n    steps:\n      - stepId: a\n        operationId: op\n        requestBody:\n          payload: " +
		strings.Repeat("[", 110) + strings.Repeat("~,", 400_000) + strings.Repeat("]", 110) + "\n"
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
			if err == nil || !strings.Contains(err.Error(), "67108864-byte limit") {
				t.Errorf("err = %v, want an output size error naming the 67108864-byte limit", err)
			}
			if info, statErr := os.Stat(filepath.Join(out, tt.file)); statErr == nil {
				t.Errorf("%s written (%d bytes), want no file", tt.file, info.Size())
			}
		})
	}
}
