package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintResolvesTheOrderEventsAsyncAPIReferences(t *testing.T) {
	path := filepath.Join(examplesDir(t), "order-events.arazzo.yaml")
	stdout, stderr, err := runCmd(t, "lint", path)
	if err != nil {
		t.Errorf("order-events.arazzo.yaml should lint clean, got %v\n%s", err, stdout)
	}
	if want := "OK: " + path + ", no issues found"; !strings.Contains(stdout, want) {
		t.Errorf("want %q, got %q", want, stdout)
	}
	if strings.Contains(stdout+stderr, "not checked") {
		t.Errorf("the AsyncAPI references must be resolved, got %q", stdout+stderr)
	}
}

// orderEventsWithAsyncAPI2 copies the order-events example into a temp
// directory with its AsyncAPI document relabelled 2.6.0, a version lint
// does not resolve: its two AsyncAPI steps keep a not-checked warning.
func orderEventsWithAsyncAPI2(t *testing.T) (dir string, arazzo []byte) {
	t.Helper()
	dir = t.TempDir()
	asyncapi := strings.Replace(readFile(t, filepath.Join(examplesDir(t), "order-events-asyncapi.yaml")), "asyncapi: 3.0.0", "asyncapi: 2.6.0", 1)
	if !strings.Contains(asyncapi, "asyncapi: 2.6.0") {
		t.Fatal("order-events-asyncapi.yaml no longer declares asyncapi: 3.0.0")
	}
	files := map[string]string{
		"order-events-api.yaml":      readFile(t, filepath.Join(examplesDir(t), "order-events-api.yaml")),
		"order-events-asyncapi.yaml": asyncapi,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, []byte(readFile(t, filepath.Join(examplesDir(t), "order-events.arazzo.yaml")))
}

func writeOrderEventsWithAsyncAPI2(t *testing.T) string {
	t.Helper()
	dir, arazzo := orderEventsWithAsyncAPI2(t)
	path := filepath.Join(dir, "order-events.arazzo.yaml")
	if err := os.WriteFile(path, arazzo, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
