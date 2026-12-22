package oasresolver

import (
	"io"
	"os"
	"strings"
	"testing"
)

// captureProcessOutput returns what fn writes to the process stdout and
// stderr: libopenapi logs there directly, not through a writer we pass.
func captureProcessOutput(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	fn()
	_ = w.Close()
	return <-done
}

const missingFileRefSpec = `
openapi: "3.1.0"
info: { title: Tiny, version: "1.0.0" }
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200":
          $ref: "./missing.yaml#/components/responses/Ok"
`

func TestLoadKeepsLibraryLogsOffStdoutAndStderr(t *testing.T) {
	path := writeSpec(t, missingFileRefSpec)
	var loadErr error
	logged := captureProcessOutput(t, func() { _, loadErr = Load(path) })
	if loadErr == nil || !strings.Contains(loadErr.Error(), "cannot be resolved") {
		t.Errorf("Load should still report the unresolvable $ref, got %v", loadErr)
	}
	if logged != "" {
		t.Errorf("Load printed library log lines on stdout/stderr:\n%s", logged)
	}
}
