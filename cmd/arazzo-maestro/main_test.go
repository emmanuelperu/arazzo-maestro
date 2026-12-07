// CLI integration tests. They drive the Cobra commands the same way
// the binary does, but capture stdout/stderr into buffers to assert on
// the output. No subprocess spawning, keeps tests fast and stable.

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runCmd executes the root command with the given args and returns
// stdout, stderr, and the error returned by Execute.
func runCmd(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runCmdContext(t, context.Background(), args...)
}

func runCmdContext(t *testing.T, ctx context.Context, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := newRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.ExecuteContext(ctx)
	return out.String(), errOut.String(), err
}

func examplesDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestLintShopExampleCleansUp(t *testing.T) {
	path := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	out, _, err := runCmd(t, "lint", path)
	if err != nil {
		t.Fatalf("lint should pass on shop.arazzo.yaml, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "no issues found") {
		t.Errorf("expected success message, got %q", out)
	}
}

func TestLintExitsNonZeroOnError(t *testing.T) {
	tmp := t.TempDir()
	bad := filepath.Join(tmp, "broken.yaml")
	if err := os.WriteFile(bad, []byte(`arazzo: "2.0.0"`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := runCmd(t, "lint", bad)
	if err == nil {
		t.Fatal("expected non-zero exit on broken file")
	}
}

func TestLintSeveralFilesPrefixesFindingsAndFails(t *testing.T) {
	good := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	bad := filepath.Join(t.TempDir(), "broken.yaml")
	if err := os.WriteFile(bad, []byte(`arazzo: "2.0.0"`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCmd(t, "lint", good, bad)
	if err == nil {
		t.Fatal("expected non-zero exit when one of the files is broken")
	}
	if !strings.Contains(out, "OK: "+good) {
		t.Errorf("expected the clean file to be reported OK, got %q", out)
	}
	if !strings.Contains(out, bad+": [error]") {
		t.Errorf("expected findings prefixed with their file, got %q", out)
	}
	if single, _, _ := runCmd(t, "lint", bad); strings.Contains(single, bad+": [error]") {
		t.Errorf("a single file must keep the unprefixed output, got %q", single)
	}
}

func TestLintReportsMissingFile(t *testing.T) {
	_, _, err := runCmd(t, "lint", "/no/such/file.yaml")
	if err == nil {
		t.Fatal("expected an error for missing input file")
	}
	if !strings.Contains(err.Error(), "failed to read") {
		t.Errorf("expected read-error context, got %v", err)
	}
}

func TestViewRendersWorkflows(t *testing.T) {
	tmp := t.TempDir()
	out, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp)
	if err != nil {
		t.Fatalf("view failed: %v\n%s", err, out)
	}
	for _, name := range []string{"happy-path-checkout.html", "payment-refused-path.html", "index.html"} {
		if _, statErr := os.Stat(filepath.Join(tmp, name)); statErr != nil {
			t.Errorf("expected %s to be generated: %v", name, statErr)
		}
	}
}

func TestViewWithDarkTheme(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--theme", "dark"); err != nil {
		t.Fatalf("view --theme dark failed: %v", err)
	}
	html, err := os.ReadFile(filepath.Join(tmp, "happy-path-checkout.html"))
	if err != nil {
		t.Fatal(err)
	}
	// Dark theme `bg` colour from builtin.yml (Blueprint dark palette).
	if !strings.Contains(string(html), "--bg: #0a0a0f") {
		t.Errorf("expected dark theme background in output")
	}
}

func TestViewWithUnknownThemeFails(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--theme", "ghost", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for unknown theme")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected 'not found' in error, got %v", err)
	}
}

func TestViewWithWorkflowFilter(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--workflow", "happy-path-checkout"); err != nil {
		t.Fatalf("view --workflow failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "happy-path-checkout.html")); err != nil {
		t.Errorf("expected the selected workflow to be generated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "payment-refused-path.html")); !os.IsNotExist(err) {
		t.Errorf("expected the non-selected workflow to be absent, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "index.html")); !os.IsNotExist(err) {
		t.Errorf("expected no index when --workflow is set, stat err = %v", err)
	}
}

func TestViewUnknownWorkflowFails(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--workflow", "ghost", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for unknown workflow")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected 'not found' in error, got %v", err)
	}
}

func TestViewLandscapeLayoutAddsClass(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--layout", "landscape"); err != nil {
		t.Fatalf("view --layout landscape failed: %v", err)
	}
	html, err := os.ReadFile(filepath.Join(tmp, "happy-path-checkout.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "layout-landscape") {
		t.Errorf("expected landscape layout class in output")
	}
}

func TestViewPortraitIsTheDefault(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp); err != nil {
		t.Fatalf("view failed: %v", err)
	}
	html, err := os.ReadFile(filepath.Join(tmp, "happy-path-checkout.html"))
	if err != nil {
		t.Fatal(err)
	}
	// The landscape CSS rules are always present; only the body class is
	// conditional, so assert on the class token rather than the substring.
	if strings.Contains(string(html), "min-h-screen layout-landscape") {
		t.Errorf("default output must stay portrait, found landscape body class")
	}
}

func TestViewInvalidLayoutFails(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--layout", "diagonal", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for invalid layout")
	}
	if !strings.Contains(err.Error(), "invalid --layout") {
		t.Errorf("expected 'invalid --layout' in error, got %v", err)
	}
}

func TestViewMermaidFormatWritesMmdFiles(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "mermaid"); err != nil {
		t.Fatalf("view --format mermaid failed: %v", err)
	}
	mmd, err := os.ReadFile(filepath.Join(tmp, "happy-path-checkout.mmd"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(mmd), "flowchart TD") {
		t.Errorf("expected a Mermaid flowchart, got:\n%s", mmd)
	}
	// Mermaid output is per-workflow text: no index, no .html.
	if _, err := os.Stat(filepath.Join(tmp, "index.html")); !os.IsNotExist(err) {
		t.Errorf("expected no index.html for the mermaid format, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "happy-path-checkout.html")); !os.IsNotExist(err) {
		t.Errorf("expected no .html for the mermaid format, stat err = %v", err)
	}
}

func TestViewInvalidFormatFails(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--format", "svg", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for invalid format")
	}
	if !strings.Contains(err.Error(), "invalid --format") {
		t.Errorf("expected 'invalid --format' in error, got %v", err)
	}
}

func TestListThemes(t *testing.T) {
	out, _, err := runCmd(t, "view", "--list-themes")
	if err != nil {
		t.Fatalf("--list-themes failed: %v", err)
	}
	if !strings.Contains(out, "maestro (default)") {
		t.Errorf("expected 'maestro (default)' in output, got %q", out)
	}
	if !strings.Contains(out, "dark") {
		t.Errorf("expected 'dark' in output, got %q", out)
	}
}

func TestVersionStringPrefersInjectedValue(t *testing.T) {
	old := version
	defer func() { version = old }()

	version = "0.3.0"
	if got := versionString(); got != "0.3.0" {
		t.Errorf("versionString() = %q, want the injected 0.3.0", got)
	}

	// In `go test` the build info reports "(devel)", so the dev
	// default must survive the fallback.
	version = "dev"
	if got := versionString(); got != "dev" {
		t.Errorf("versionString() = %q, want dev for source builds", got)
	}
}

func TestLintSeveralFilesKeepsGoingPastUnreadableOne(t *testing.T) {
	good := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	out, stderr, err := runCmd(t, "lint", "/no/such/file.yaml", good)
	if err == nil || !strings.Contains(err.Error(), "1 file(s) could not be read") {
		t.Fatalf("want a read failure summary, got %v", err)
	}
	if !strings.Contains(stderr, "failed to read /no/such/file.yaml") {
		t.Errorf("want the read error on stderr, got %q", stderr)
	}
	if !strings.Contains(out, "OK: "+good) {
		t.Errorf("the readable file must still be linted, got %q", out)
	}
}

func TestLintCountsErrorsAndWarningsSeparately(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(examplesDir(t), "order-events.arazzo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, f := range []string{"order-events-api.yaml", "order-events-asyncapi.yaml"} {
		b, err := os.ReadFile(filepath.Join(examplesDir(t), f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The example lints with two warnings; a duplicate workflowId adds one error.
	broken := string(src) + "  - workflowId: " + firstWorkflowID(t, string(src)) + "\n    steps: []\n"
	path := filepath.Join(dir, "broken.arazzo.yaml")
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = runCmd(t, "lint", path)
	if err == nil || !strings.Contains(err.Error(), "error(s) and 2 warning(s) found") {
		t.Errorf("want errors and warnings counted apart, got %v", err)
	}
}

func firstWorkflowID(t *testing.T, src string) string {
	t.Helper()
	_, rest, ok := strings.Cut(src, "workflowId: ")
	id, _, _ := strings.Cut(rest, "\n")
	if !ok || id == "" {
		t.Fatal("no workflowId in the example")
	}
	return id
}

func TestViewMermaidWarnsOnIgnoredFlags(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	_, stderr, err := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "mermaid", "--layout", "bogus", "--theme", "nope")
	if err != nil {
		t.Fatalf("ignored flags must not fail the mermaid output: %v", err)
	}
	for _, flag := range []string{"--layout", "--theme"} {
		if !strings.Contains(stderr, "warning: "+flag+" is ignored with --format mermaid") {
			t.Errorf("want a warning for %s, got %q", flag, stderr)
		}
	}
	if _, stderr, _ := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "mermaid"); stderr != "" {
		t.Errorf("no warning expected without those flags, got %q", stderr)
	}
}

func TestGenPerfAcceptsK6DayDurations(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	for _, d := range []string{"1d", "1d12h", "90s"} {
		if _, _, err := runCmd(t, "test", "gen", "perf", src, "-o", t.TempDir(), "--duration="+d); err != nil {
			t.Errorf("--duration=%s: %v", d, err)
		}
	}
}

func TestGenPerfRejectsInvalidLoadProfile(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	for _, tt := range []struct{ flag, value, want string }{
		{"--vus", "0", "invalid --vus 0"},
		{"--vus", "-3", "invalid --vus -3"},
		{"--duration", "soon", `invalid --duration "soon"`},
		{"--duration", "0s", `invalid --duration "0s"`},
		{"--duration", "", `invalid --duration ""`},
		{"--duration", "xd", `invalid --duration "xd"`},
		{"--duration", "1d-2h", `invalid --duration "1d-2h"`},
	} {
		_, _, err := runCmd(t, "test", "gen", "perf", src, "-o", t.TempDir(), tt.flag+"="+tt.value)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s=%q: want %q, got %v", tt.flag, tt.value, tt.want, err)
		}
	}
}
