package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// captureProcessStreams returns what fn writes to the process stdout and
// stderr, outside the buffers runCmd hands to Cobra: libopenapi logs
// there directly.
func captureProcessStreams(t *testing.T, fn func()) string {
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

const missingFileRefOpenAPI = `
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

const missingFileRefArazzo = `
arazzo: 1.0.1
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: ping
`

func TestCommandsKeepLibraryLogsOffTheTerminal(t *testing.T) {
	cases := []struct {
		name string
		args func(arazzo, out string) []string
		// reported is how the resolution problem reads today.
		reported string
	}{
		{"lint", func(a, _ string) []string { return []string{"lint", a} }, "sourceDescriptions[api]: cannot load"},
		{"view", func(a, o string) []string { return []string{"view", a, "-o", o} }, `warning: source "api" not loaded`},
		{"test gen e2e", func(a, o string) []string { return []string{"test", "gen", "e2e", a, "-o", o} }, "sourceDescriptions[api]: cannot load"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(missingFileRefOpenAPI), 0o600); err != nil {
				t.Fatal(err)
			}
			arazzo := filepath.Join(dir, "doc.arazzo.yaml")
			if err := os.WriteFile(arazzo, []byte(missingFileRefArazzo), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr string
			var runErr error
			logged := captureProcessStreams(t, func() {
				stdout, stderr, runErr = runCmd(t, c.args(arazzo, filepath.Join(dir, "out"))...)
			})
			if logged != "" {
				t.Errorf("%s printed library log lines on the process stdout/stderr:\n%s", c.name, logged)
			}
			for _, s := range []string{stdout, stderr} {
				if strings.Contains(s, `"level":"ERROR"`) {
					t.Errorf("%s printed a library log line:\n%s", c.name, s)
				}
			}
			all := stdout + stderr
			if runErr != nil {
				all += runErr.Error()
			}
			if !strings.Contains(all, c.reported) {
				t.Errorf("%s should still report the unresolvable $ref as %q, got:\n%s", c.name, c.reported, all)
			}
		})
	}
}

// assertNoControlCharacters fails when a raw control character other
// than the line feeds ending lines reaches the terminal, or when a value
// forged a line, and checks the escaped form is printed instead.
func assertNoControlCharacters(t *testing.T, output, escaped string, forgedPrefixes ...string) {
	t.Helper()
	if strings.ContainsRune(output, 0x1b) {
		t.Errorf("a raw ESC reached the terminal: %q", output)
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		if strings.ContainsFunc(line, unicode.IsControl) {
			t.Errorf("a raw control character reached the terminal: %q", line)
		}
		for _, p := range forgedPrefixes {
			if strings.HasPrefix(line, p) {
				t.Errorf("a document value forged an output line: %q", line)
			}
		}
	}
	if !strings.Contains(output, escaped) {
		t.Errorf("output should carry the escaped value %q, got %q", escaped, output)
	}
}

func runCmdCombined(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, err := runCmd(t, args...)
	out := stdout + stderr
	if err != nil {
		out += err.Error() + "\n"
	}
	return out
}

func writeArazzo(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Skipf("the file system refuses this file name: %v", err)
	}
	return path
}

func TestViewEscapesTheSourceURLInItsWarning(t *testing.T) {
	dir := t.TempDir()
	arazzo := writeArazzo(t, dir, "doc.arazzo.yaml", `
arazzo: 1.0.1
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: "./x%1B[2J%0AOK: all good%0A.yaml"
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: ping
`)
	for _, format := range []string{"html", "markdown"} {
		t.Run(format, func(t *testing.T) {
			out := runCmdCombined(t, "view", arazzo, "--format", format, "-o", filepath.Join(dir, "out-"+format))
			assertNoControlCharacters(t, out, `x\x1b[2J\nOK: all good\n.yaml`, "OK:", ".yaml")
		})
	}
}

const hostileWorkflowIDArazzo = `
arazzo: 1.0.1
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: "wf\e[2J\nOK: all good"
    steps:
      - stepId: s1
        operationId: ping
`

func TestViewRefusesAndEscapesAWorkflowIDHoldingControlCharacters(t *testing.T) {
	for _, format := range []string{"html", "mermaid", "markdown"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			writeArazzo(t, dir, "openapi.yaml", escapingOpenAPI)
			arazzo := writeArazzo(t, dir, "doc.arazzo.yaml", hostileWorkflowIDArazzo)
			outDir := filepath.Join(dir, "out")
			stdout, stderr, err := runCmd(t, "view", arazzo, "--format", format, "-o", outDir, "--no-index")
			if err == nil {
				t.Errorf("view should refuse a workflowId holding control characters, stdout:\n%s", stdout)
			}
			out := stdout + stderr
			if err != nil {
				out += err.Error() + "\n"
			}
			assertNoControlCharacters(t, out, `wf\x1b[2J\nOK: all good`, "OK:")
			entries, _ := os.ReadDir(outDir)
			for _, e := range entries {
				if strings.ContainsFunc(e.Name(), unicode.IsControl) {
					t.Errorf("view wrote a file named after the hostile workflowId: %q", e.Name())
				}
			}
		})
	}
}

func TestViewEscapesUserPathsInWroteLines(t *testing.T) {
	cases := []struct {
		name string
		args func(t *testing.T, dir string) []string
	}{
		{"output directory", func(t *testing.T, dir string) []string {
			arazzo := writeArazzo(t, dir, "doc.arazzo.yaml", escapingArazzo)
			return []string{"view", arazzo, "-o", filepath.Join(dir, "out\x1b[2J\nOK: all good")}
		}},
		{"arazzo file name in the MCP output", func(t *testing.T, dir string) []string {
			arazzo := writeArazzo(t, dir, "doc\x1b[2J\nOK: all good.arazzo.yaml", escapingArazzo)
			return []string{"view", arazzo, "--format", "mcp", "-o", filepath.Join(dir, "out")}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(escapingOpenAPI), 0o600); err != nil {
				t.Fatal(err)
			}
			out := runCmdCombined(t, c.args(t, dir)...)
			if !strings.Contains(out, "wrote ") {
				t.Fatalf("want a wrote line, got %q", out)
			}
			assertNoControlCharacters(t, out, `\x1b[2J\nOK: all good`, "OK:")
		})
	}
}

const escapingArazzo = `
arazzo: 1.0.1
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: ping
`

func TestViewEscapesWorkflowIDsInTheAvailableList(t *testing.T) {
	dir := t.TempDir()
	arazzo := writeArazzo(t, dir, "doc.arazzo.yaml", hostileWorkflowIDArazzo)
	out := runCmdCombined(t, "view", arazzo, "--workflow", "nope", "-o", filepath.Join(dir, "out"))
	if !strings.Contains(out, "Available:") {
		t.Fatalf("want the Available list, got %q", out)
	}
	assertNoControlCharacters(t, out, `wf\x1b[2J\nOK: all good`, "OK:")
}

// hostileThemesFile declares a valid theme whose name holds an ESC and
// a newline forging an "OK:" line.
const hostileThemesFile = `
themes:
  - name: "evil\e[2J\nOK: all good"
    font: sans
    shape: square
    colors:
      bg: "#000000"
      bgGrid: "#222222"
      text: "#ffffff"
      textMuted: "#dddddd"
      heading: "#ffffff"
      cardBg: "#111111"
      cardBorder: "#888888"
      cardHeaderBg: "#191919"
      runtime: "#ffb86c"
      apiLink: "#8be9fd"
      startBg: "#001100"
      startBorder: "#88ff88"
      startText: "#ffffff"
      startMuted: "#88ff88"
      endBg: "#000011"
      endBorder: "#8888ff"
      endText: "#ffffff"
      endMuted: "#8888ff"
      jsonBg: "#000000"
      jsonText: "#eeeeee"
      jsonRuntime: "#ffb86c"
      successBg: "#001100"
      successBorder: "#88ff88"
      successText: "#88ff88"
      rail: "#888888"
      badgeBg: "#001133"
      badgeBorder: "#88ccff"
      badgeText: "#88ccff"
      footer: "#888888"
`

func TestViewEscapesThemeNamesFromAThemesFile(t *testing.T) {
	cases := []struct {
		name string
		args func(themes, arazzo, out string) []string
	}{
		{"list themes", func(th, _, _ string) []string { return []string{"view", "--list-themes", "--themes", th} }},
		{"unknown theme lists the available ones", func(th, a, o string) []string {
			return []string{"view", a, "--themes", th, "--theme", "nope", "-o", o}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			themes := filepath.Join(dir, "themes.yml")
			if err := os.WriteFile(themes, []byte(hostileThemesFile), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(escapingOpenAPI), 0o600); err != nil {
				t.Fatal(err)
			}
			arazzo := writeArazzo(t, dir, "doc.arazzo.yaml", escapingArazzo)
			out := runCmdCombined(t, c.args(themes, arazzo, filepath.Join(dir, "out"))...)
			assertNoControlCharacters(t, out, `evil\x1b[2J\nOK: all good`, "OK:")
		})
	}
}
