package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// lintErrorFixture is a copy of the shop example broken so that lint
// reports exactly one error, along with the text of that finding.
type lintErrorFixture struct {
	name    string
	path    string
	finding string
}

// The semantic, cross-file and hostile errors sit in happy-path-checkout,
// so selecting payment-refused-path still loads a document lint rejects.
func lintErrorFixtures(t *testing.T) []lintErrorFixture {
	t.Helper()
	shop := readFile(t, filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	spec := readFile(t, filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	cases := []struct {
		name, old, replacement, finding string
	}{
		{"schema", "  version: \"1.0.0\"\n", "", "info: missing required field 'version'"},
		{"semantic", "totalSpent: $steps.add-to-cart.outputs.cartTotal", "totalSpent: $steps.ghost-step.outputs.cartTotal", `step "ghost-step" does not exist`},
		{"cross-file", "operationId: listProducts", "operationId: noSuchOperation", `operation "noSuchOperation" not found in source "shop-api"`},
		{"hostile step id", "stepId: list-catalog", `stepId: "list-catalog\nDELETE http://evil.example/all"`, `step "list-catalog" does not exist`},
	}
	var fixtures []lintErrorFixture
	for _, c := range cases {
		if strings.Count(shop, c.old) != 1 {
			t.Fatalf("%s: shop.arazzo.yaml no longer contains %q exactly once", c.name, c.old)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), []byte(spec), 0o600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "shop.arazzo.yaml")
		if err := os.WriteFile(path, []byte(strings.Replace(shop, c.old, c.replacement, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, lintErrorFixture{name: c.name, path: path, finding: c.finding})
	}
	return fixtures
}

func assertNoFileWritten(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			t.Errorf("file written despite lint errors: %s", path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// stubHurl puts a fake hurl first and alone on PATH. It records each call
// in the returned marker file instead of sending any request.
func stubHurl(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hurl stub is a shell script")
	}
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "hurl-invoked")
	script := "#!/bin/sh\necho \"$@\" >> '" + marker + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "hurl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return marker
}

func hurlWasInvoked(t *testing.T, marker string) bool {
	t.Helper()
	_, err := os.Stat(marker)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func assertGenRefused(t *testing.T, fixture lintErrorFixture, args ...string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	stdout, stderr, err := runCmd(t, append(args, fixture.path, "-o", out)...)
	if err == nil {
		t.Errorf("want a non-nil error on a document with a lint error, stdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, fixture.finding) {
		t.Errorf("stderr should carry the lint finding %q, got %q", fixture.finding, stderr)
	}
	if strings.Contains(stdout, "wrote ") {
		t.Errorf("stdout should report no written file, got %q", stdout)
	}
	assertNoFileWritten(t, out)
}

func TestGenE2ERefusesADocumentWithLintErrors(t *testing.T) {
	for _, fixture := range lintErrorFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			assertGenRefused(t, fixture, "test", "gen", "e2e")
		})
	}
}

func TestGenPerfRefusesADocumentWithLintErrors(t *testing.T) {
	for _, fixture := range lintErrorFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			assertGenRefused(t, fixture, "test", "gen", "perf")
		})
	}
}

func TestRunE2ERefusesADocumentWithLintErrorsWithoutRunningHurl(t *testing.T) {
	marker := stubHurl(t)
	for _, fixture := range lintErrorFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			stdout, stderr, err := runCmd(t, "test", "run", "e2e", fixture.path, "--base-url", "http://127.0.0.1:1")
			if err == nil {
				t.Errorf("want a non-nil error on a document with a lint error, stdout:\n%s", stdout)
			}
			if !strings.Contains(stderr, fixture.finding) {
				t.Errorf("stderr should carry the lint finding %q, got %q", fixture.finding, stderr)
			}
			if hurlWasInvoked(t, marker) {
				t.Errorf("hurl must not run on a document with a lint error, it was called with %q", readFile(t, marker))
				_ = os.Remove(marker)
			}
		})
	}
}

func TestGenAcceptsADocumentWithLintWarningsOnly(t *testing.T) {
	path := filepath.Join(examplesDir(t), "order-events.arazzo.yaml")
	const warning = `"requestPayment" not checked: lint does not resolve AsyncAPI documents`
	if lintOut, _, err := runCmd(t, "lint", path); err != nil || !strings.Contains(lintOut, "[warning]") || strings.Contains(lintOut, "[error]") {
		t.Fatalf("order-events.arazzo.yaml should lint with warnings only, got %v\n%s", err, lintOut)
	}
	for _, kind := range []string{"e2e", "perf"} {
		t.Run("gen "+kind, func(t *testing.T) {
			out := t.TempDir()
			stdout, stderr, err := runCmd(t, "test", "gen", kind, path, "-o", out)
			if err != nil {
				t.Fatalf("warnings must not block generation: %v\n%s", err, stderr)
			}
			if !strings.Contains(stdout, "wrote ") {
				t.Errorf("expected written files, got %q", stdout)
			}
			if !strings.Contains(stderr, warning) {
				t.Errorf("stderr should carry the lint warning %q, got %q", warning, stderr)
			}
		})
	}
	t.Run("run e2e", func(t *testing.T) {
		marker := stubHurl(t)
		_, stderr, err := runCmd(t, "test", "run", "e2e", path, "--base-url", "http://127.0.0.1:1")
		if err != nil {
			t.Fatalf("warnings must not block the run: %v\n%s", err, stderr)
		}
		if !hurlWasInvoked(t, marker) {
			t.Error("hurl should run on a document with warnings only")
		}
		if !strings.Contains(stderr, warning) {
			t.Errorf("stderr should carry the lint warning %q, got %q", warning, stderr)
		}
	})
}

func TestGenRefusesLintErrorsInAnyWorkflowWhenOneIsSelected(t *testing.T) {
	marker := stubHurl(t)
	for _, fixture := range lintErrorFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			for _, kind := range []string{"e2e", "perf"} {
				t.Run("gen "+kind, func(t *testing.T) {
					assertGenRefused(t, fixture, "test", "gen", kind, "--workflow", "payment-refused-path")
				})
			}
			t.Run("run e2e", func(t *testing.T) {
				_, stderr, err := runCmd(t, "test", "run", "e2e", fixture.path,
					"--base-url", "http://127.0.0.1:1", "--workflow", "payment-refused-path")
				if err == nil {
					t.Error("want a non-nil error on a document with a lint error")
				}
				if !strings.Contains(stderr, fixture.finding) {
					t.Errorf("stderr should carry the lint finding %q, got %q", fixture.finding, stderr)
				}
				if hurlWasInvoked(t, marker) {
					t.Errorf("hurl must not run on a document with a lint error, it was called with %q", readFile(t, marker))
					_ = os.Remove(marker)
				}
			})
		})
	}
}

// controlCharacterStepIDFixture breaks the shop example only by a
// newline in the stepId of get-product, a step nothing references, so
// the control character is the document's sole lint error.
func controlCharacterStepIDFixture(t *testing.T) string {
	t.Helper()
	const old = "stepId: get-product\n"
	shop := readFile(t, filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	if strings.Count(shop, old) != 1 {
		t.Fatalf("shop.arazzo.yaml no longer contains %q exactly once", old)
	}
	dir := t.TempDir()
	spec := readFile(t, filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shop.arazzo.yaml")
	hostile := strings.Replace(shop, old, "stepId: \"get-product\\nDELETE http://evil.example/all\"\n", 1)
	if err := os.WriteFile(path, []byte(hostile), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertNoForgedFindingLine checks the hostile id reached the output only
// in escaped form: a raw newline would start a line of its own.
func assertNoForgedFindingLine(t *testing.T, output string) {
	t.Helper()
	const escaped = `get-product\nDELETE http://evil.example/all`
	if !strings.Contains(output, "[error]") || !strings.Contains(output, escaped) {
		t.Errorf("output should carry an [error] finding with the escaped id %q, got %q", escaped, output)
	}
	for line := range strings.SplitSeq(output, "\n") {
		if strings.HasPrefix(line, "DELETE") {
			t.Errorf("the id's newline forged an output line: %q", line)
		}
	}
}

func TestGenE2ERefusesAStepIDWithAControlCharacter(t *testing.T) {
	path := controlCharacterStepIDFixture(t)
	out := filepath.Join(t.TempDir(), "out")
	stdout, stderr, err := runCmd(t, "test", "gen", "e2e", path, "-o", out)
	if err == nil {
		t.Errorf("want a non-nil error (exit code 1) on a stepId with a newline, stdout:\n%s", stdout)
	}
	if strings.Contains(stdout, "wrote ") {
		t.Errorf("stdout should report no written file, got %q", stdout)
	}
	assertNoFileWritten(t, out)
	assertNoForgedFindingLine(t, stderr)
}

func TestLintPrintsAControlCharacterStepIDEscaped(t *testing.T) {
	path := controlCharacterStepIDFixture(t)
	stdout, _, err := runCmd(t, "lint", path)
	if err == nil {
		t.Errorf("want a non-nil error (exit code 1) on a stepId with a newline, stdout:\n%s", stdout)
	}
	assertNoForgedFindingLine(t, stdout)
}
