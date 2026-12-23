package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A path key such as "@host/x" would turn the base URL into userinfo and
// send the request, credentials included, to another host.
func TestPathKeyCannotRedirectGeneratedTests(t *testing.T) {
	shop := readFile(t, filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	spec := readFile(t, filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	const key = "  /products:\n"
	if strings.Count(spec, key) != 1 {
		t.Fatalf("shop-openapi.yaml no longer contains %q exactly once", key)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "shop.arazzo.yaml")
	for file, content := range map[string]string{
		path:                                    shop,
		filepath.Join(dir, "shop-openapi.yaml"): strings.Replace(spec, key, "  \"@other.example/products\":\n", 1),
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"lint"}, {"test", "gen", "e2e"}, {"test", "gen", "perf"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out := t.TempDir()
			args = append(args, path)
			if args[0] == "test" {
				args = append(args, "-o", out)
			}
			stdout, stderr, err := runCmd(t, args...)
			if err == nil || !strings.Contains(stdout+stderr, `path key "@other.example/products" must start with '/'`) {
				t.Fatalf("want a path key error, got err=%v\n%s%s", err, stdout, stderr)
			}
			assertNoFileWritten(t, out)
		})
	}
}
