package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeShopWithRetryAfter copies the shop example with its only
// retryAfter set to value, next to its OpenAPI contract.
func writeShopWithRetryAfter(t *testing.T, value string) string {
	t.Helper()
	shop := readFile(t, filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	const old = "retryAfter: 2\n"
	if strings.Count(shop, old) != 1 {
		t.Fatalf("shop.arazzo.yaml no longer contains %q exactly once", old)
	}
	dir := t.TempDir()
	spec := readFile(t, filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shop.arazzo.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(shop, old, "retryAfter: "+value+"\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runCmdNoPanic is runCmd with a panic turned into an error, so the
// main binary's crash (exit 2) shows up as a failed assertion.
func runCmdNoPanic(t *testing.T, args ...string) (stdout, stderr string, panicked bool, err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			err, panicked = fmt.Errorf("panic: %v", r), true
		}
	}()
	stdout, stderr, err = runCmd(t, args...)
	return stdout, stderr, false, err
}

var nonFiniteRetryAfters = []string{".inf", "-.inf", "+.Inf", ".nan", ".NaN"}

func TestLintFailsWithAFindingOnNonFiniteNumbers(t *testing.T) {
	for _, v := range nonFiniteRetryAfters {
		t.Run(v, func(t *testing.T) {
			stdout, stderr, panicked, err := runCmdNoPanic(t, "lint", writeShopWithRetryAfter(t, v))
			if panicked {
				t.Fatalf("lint must not panic: %v", err)
			}
			if err == nil {
				t.Errorf("lint must fail (exit 1) on retryAfter: %s, stdout:\n%s", v, stdout)
			}
			if !strings.Contains(stdout, "[error]") || !strings.Contains(stdout, "retryAfter") {
				t.Errorf("want an [error] finding on retryAfter, stdout %q, stderr %q", stdout, stderr)
			}
		})
	}
}

func TestGenRefusesNonFiniteNumbersThroughTheLintGate(t *testing.T) {
	for _, kind := range []string{"e2e", "perf"} {
		for _, v := range nonFiniteRetryAfters {
			t.Run(kind+" "+v, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out")
				stdout, stderr, panicked, err := runCmdNoPanic(t, "test", "gen", kind, writeShopWithRetryAfter(t, v), "-o", out)
				if panicked {
					t.Fatalf("test gen %s must not panic: %v", kind, err)
				}
				if err == nil {
					t.Errorf("test gen %s must be refused on retryAfter: %s, stdout:\n%s", kind, v, stdout)
				}
				if !strings.Contains(stderr, "retryAfter") {
					t.Errorf("stderr should carry the retryAfter finding, got %q", stderr)
				}
				assertNoFileWritten(t, out)
			})
		}
	}
}
