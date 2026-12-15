package main

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readLlmsTxt(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "llms.txt"))
	if err != nil {
		t.Fatalf("expected llms.txt to be written: %v", err)
	}
	return string(b)
}

// llmsEntry is one "- [label](dest)notes" line of the llms.txt file list.
type llmsEntry struct {
	label, dest, notes string
}

func isPunct(c byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// llmsEntries parses the bullet lines of llms.txt as CommonMark inline
// links: backslash escapes, nested brackets in the label, and either an
// angle-bracket or a bare (balanced parentheses) destination.
func llmsEntries(t *testing.T, content string) []llmsEntry {
	t.Helper()
	var entries []llmsEntry
	for _, line := range regexp.MustCompile(`\r\n|\r|\n`).Split(content, -1) {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		s := line[2:]
		if !strings.HasPrefix(s, "[") {
			t.Fatalf("list item is not a link entry: %q\n---\n%s", line, content)
		}
		i, depth, end := 1, 0, -1
		for ; i < len(s) && end < 0; i++ {
			switch c := s[i]; {
			case c == '\\' && i+1 < len(s) && isPunct(s[i+1]):
				i++
			case c == '[':
				depth++
			case c == ']' && depth == 0:
				end = i
			case c == ']':
				depth--
			}
		}
		if end < 0 || end+1 >= len(s) || s[end+1] != '(' {
			t.Fatalf("link label not followed by a destination: %q", line)
		}
		j := end + 2
		var dest strings.Builder
		if j < len(s) && s[j] == '<' {
			for j++; j < len(s) && s[j] != '>'; j++ {
				if s[j] == '\\' && j+1 < len(s) && isPunct(s[j+1]) {
					j++
				}
				dest.WriteByte(s[j])
			}
			j++
		} else {
			for parens := 0; j < len(s) && s[j] > ' ' && (s[j] != ')' || parens > 0); j++ {
				if s[j] == '\\' && j+1 < len(s) && isPunct(s[j+1]) {
					j++
				}
				switch s[j] {
				case '(':
					parens++
				case ')':
					parens--
				}
				dest.WriteByte(s[j])
			}
		}
		if j >= len(s) || s[j] != ')' {
			t.Fatalf("link destination not closed: %q", line)
		}
		entries = append(entries, llmsEntry{label: s[1:end], dest: dest.String(), notes: s[j+1:]})
	}
	return entries
}

// resolveNextToLlmsTxt returns the file a link destination names when
// llms.txt is served from a directory, or "" when it leaves it or
// carries a scheme, query or fragment.
func resolveNextToLlmsTxt(dest string) string {
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	const dir = "/served-dir-7f3a/"
	base := &url.URL{Scheme: "https", Host: "docs.invalid", Path: dir + "llms.txt"}
	got := base.ResolveReference(u).Path
	if !strings.HasPrefix(got, dir) || strings.Contains(got[len(dir):], "/") {
		return ""
	}
	return got[len(dir):]
}

func TestViewMarkdownWritesLlmsTxtIndex(t *testing.T) {
	tmp := t.TempDir()
	stdout, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "markdown")
	if err != nil {
		t.Fatalf("view --format markdown failed: %v", err)
	}
	if want := "wrote " + filepath.Join(tmp, "llms.txt") + "\n"; !strings.Contains(stdout, want) {
		t.Errorf("stdout missing %q, got %q", want, stdout)
	}
	content := readLlmsTxt(t, tmp)

	if !strings.HasPrefix(content, "# Shop workflows\n") {
		t.Errorf("llms.txt must open with an H1 holding the info title\n---\n%s", content)
	}
	if !strings.Contains(content, "\n> Business workflows orchestrating Shop API operations\n") {
		t.Errorf("llms.txt must quote the info summary in a blockquote\n---\n%s", content)
	}
	if n := len(regexp.MustCompile(`(?m)^#{1,2}[ \t]`).FindAllString(content, -1)); n != 2 {
		t.Errorf("want one H1 and one H2, got %d H1/H2 lines\n---\n%s", n, content)
	}

	entries := llmsEntries(t, content)
	want := []struct{ id, summary string }{
		{"happy-path-checkout", "Browse, add to cart and pay successfully"},
		{"payment-refused-path", "Add to cart then receive a refused card payment"},
	}
	if len(entries) != len(want) {
		t.Fatalf("want %d workflow entries, got %d\n---\n%s", len(want), len(entries), content)
	}
	for i, w := range want {
		e := entries[i]
		if got := strings.ReplaceAll(unescape(e.label), "`", ""); got != w.id {
			t.Errorf("entry %d label = %q, want %q", i, got, w.id)
		}
		if got := resolveNextToLlmsTxt(e.dest); got != w.id+".md" {
			t.Errorf("entry %d link %q resolves to %q, want %q", i, e.dest, got, w.id+".md")
		}
		if !strings.HasPrefix(e.notes, ": ") || !strings.Contains(unescape(e.notes), w.summary) {
			t.Errorf("entry %d notes = %q, want \": \" then the workflow summary %q", i, e.notes, w.summary)
		}
	}
}

func TestViewMarkdownIndexFlags(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")

	t.Run("no-index skips llms.txt without warning", func(t *testing.T) {
		tmp := t.TempDir()
		stdout, stderr, err := runCmd(t, "view", src, "-o", tmp, "--format", "markdown", "--no-index")
		if err != nil {
			t.Fatalf("view failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(tmp, "llms.txt")); !os.IsNotExist(err) {
			t.Errorf("--no-index must skip llms.txt, stat err = %v", err)
		}
		if strings.Contains(stdout, filepath.Join(tmp, "llms.txt")) {
			t.Errorf("stdout must not announce llms.txt with --no-index: %q", stdout)
		}
		if strings.Contains(stderr, "--no-index") {
			t.Errorf("--no-index applies to markdown now, no warning expected: %q", stderr)
		}
	})

	t.Run("workflow filter skips llms.txt", func(t *testing.T) {
		tmp := t.TempDir()
		stdout, _, err := runCmd(t, "view", src, "-o", tmp, "--format", "markdown", "--workflow", "payment-refused-path")
		if err != nil {
			t.Fatalf("view failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(tmp, "llms.txt")); !os.IsNotExist(err) {
			t.Errorf("--workflow must skip llms.txt, stat err = %v", err)
		}
		if strings.Contains(stdout, filepath.Join(tmp, "llms.txt")) {
			t.Errorf("stdout must not announce llms.txt with --workflow: %q", stdout)
		}
	})

	t.Run("mermaid still warns on no-index", func(t *testing.T) {
		tmp := t.TempDir()
		_, stderr, err := runCmd(t, "view", src, "-o", tmp, "--format", "mermaid", "--no-index")
		if err != nil {
			t.Fatalf("view failed: %v", err)
		}
		if !strings.Contains(stderr, "warning: --no-index is ignored with --format mermaid\n") {
			t.Errorf("want the --no-index warning with mermaid, got %q", stderr)
		}
		if _, err := os.Stat(filepath.Join(tmp, "llms.txt")); !os.IsNotExist(err) {
			t.Errorf("mermaid output must not write llms.txt, stat err = %v", err)
		}
	})
}

func TestViewMarkdownLlmsTxtLinksResolveToWrittenFiles(t *testing.T) {
	dir := t.TempDir()
	oas, err := os.ReadFile(filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), oas, 0o600); err != nil {
		t.Fatal(err)
	}
	ids := []string{"order (v2) #1", "Café [beta] `x`", "a<script>b", "50% off?", "x:y"}
	var doc strings.Builder
	doc.WriteString(`arazzo: "1.0.1"
info:
  title: "Shop\n# PWNED heading"
  summary: "lead\n- PWNED item\n> PWNED quote"
  version: "1.0.0"
sourceDescriptions:
  - name: shop-api
    url: ./shop-openapi.yaml
    type: openapi
workflows:
`)
	for _, id := range ids {
		doc.WriteString("  - workflowId: " + yamlQuote(id) + "\n")
		doc.WriteString("    summary: \"s\\n- PWNED item [x](evil.md)\"\n")
		doc.WriteString("    steps:\n      - stepId: list\n        operationId: listProducts\n")
	}
	src := filepath.Join(dir, "doc.arazzo.yaml")
	if err := os.WriteFile(src, []byte(doc.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if _, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "markdown"); err != nil {
		t.Fatalf("view --format markdown failed: %v\n%s", err, stderr)
	}
	content := readLlmsTxt(t, out)

	if n := len(regexp.MustCompile(`(?m)^[ \t]*#`).FindAllString(content, -1)); n != 2 {
		t.Errorf("want only the H1 and the H2, got %d heading lines\n---\n%s", n, content)
	}
	if regexp.MustCompile(`(?m)^[ \t]*>[ \t]*(?:[-*+#>]|\d+[.)])`).MatchString(content) {
		t.Errorf("the summary blockquote holds a forged block marker\n---\n%s", content)
	}
	if strings.Contains(content, "\n- PWNED") || strings.Contains(content, "\n> PWNED") || strings.Contains(content, "\n# PWNED") {
		t.Errorf("a newline in a document value started a Markdown line\n---\n%s", content)
	}
	entries := llmsEntries(t, content)
	if len(entries) != len(ids) {
		t.Fatalf("want %d entries, got %d\n---\n%s", len(ids), len(entries), content)
	}
	for i, id := range ids {
		name := resolveNextToLlmsTxt(entries[i].dest)
		if name != id+".md" {
			t.Errorf("entry %d link %q resolves to %q, want %q\n---\n%s", i, entries[i].dest, name, id+".md", content)
			continue
		}
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Errorf("entry %d links to %q, which was not written: %v", i, name, err)
		}
	}
}

func TestViewMarkdownLlmsTxtIsDeterministic(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if _, _, err := runCmd(t, "view", src, "-o", dir, "--format", "markdown"); err != nil {
			t.Fatalf("view --format markdown failed: %v", err)
		}
	}
	a, b := readLlmsTxt(t, first), readLlmsTxt(t, second)
	if a == "" {
		t.Error("llms.txt is empty")
	}
	if a != b {
		t.Errorf("llms.txt differs between two runs\n--- first ---\n%s\n--- second ---\n%s", a, b)
	}
}

// yamlQuote renders s as a YAML double-quoted scalar.
func yamlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
