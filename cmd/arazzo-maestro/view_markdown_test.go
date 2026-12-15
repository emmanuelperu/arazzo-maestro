package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readMarkdown(t *testing.T, dir, workflowID string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, workflowID+".md"))
	if err != nil {
		t.Fatalf("expected %s.md to be written: %v", workflowID, err)
	}
	return string(b)
}

func TestViewMarkdownFormatWritesOneFilePerWorkflow(t *testing.T) {
	tmp := t.TempDir()
	stdout, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "markdown")
	if err != nil {
		t.Fatalf("view --format markdown failed: %v", err)
	}
	for _, id := range []string{"happy-path-checkout", "payment-refused-path"} {
		if md := readMarkdown(t, tmp, id); !strings.Contains(md, id) {
			t.Errorf("%s.md does not name its workflow:\n%s", id, md)
		}
		if want := "wrote " + filepath.Join(tmp, id+".md") + "\n"; !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q, got %q", want, stdout)
		}
	}
	// One wrote line per workflow, plus llms.txt (#185).
	if n := strings.Count(stdout, "wrote "); n != 3 {
		t.Errorf("want one wrote line per workflow (2) plus llms.txt, got %d:\n%s", n, stdout)
	}

	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// llms.txt is the Markdown index (#185); still no html, no mmd.
	if want := []string{"happy-path-checkout.md", "llms.txt", "payment-refused-path.md"}; !slices.Equal(names, want) {
		t.Errorf("output dir holds %v, want only %v (no index.html, no html, no mmd)", names, want)
	}
}

func TestViewMarkdownWorkflowFilterWritesOnlyThatWorkflow(t *testing.T) {
	tmp := t.TempDir()
	stdout, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "markdown", "--workflow", "payment-refused-path")
	if err != nil {
		t.Fatalf("view --format markdown --workflow failed: %v", err)
	}
	readMarkdown(t, tmp, "payment-refused-path")
	if _, err := os.Stat(filepath.Join(tmp, "happy-path-checkout.md")); !os.IsNotExist(err) {
		t.Errorf("expected the non-selected workflow to be absent, stat err = %v", err)
	}
	if n := strings.Count(stdout, "wrote "); n != 1 {
		t.Errorf("want a single wrote line, got:\n%s", stdout)
	}
}

func TestViewMarkdownResolvesOperationsThroughLocalSource(t *testing.T) {
	tmp := t.TempDir()
	_, stderr, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "markdown")
	if err != nil {
		t.Fatalf("view --format markdown failed: %v", err)
	}
	if stderr != "" {
		t.Errorf("no warning expected when the source loads, got %q", stderr)
	}
	md := readMarkdown(t, tmp, "happy-path-checkout")
	// list-catalog calls listProducts: GET /products on source shop-api.
	for _, want := range []string{"list-catalog", "GET", "/products", "shop-api", "POST", "/orders/{orderId}/payment"} {
		if !strings.Contains(md, want) {
			t.Errorf("happy-path-checkout.md missing %q:\n%s", want, md)
		}
	}
}

func TestViewMarkdownWarnsWhenSourceDoesNotLoad(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// The OpenAPI file it references is deliberately not copied.
	src := filepath.Join(dir, "shop.arazzo.yaml")
	if err := os.WriteFile(src, b, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	_, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "markdown")
	if err != nil {
		t.Fatalf("a source that does not load must not fail the command: %v", err)
	}
	if !strings.Contains(stderr, `warning: source "shop-api" not loaded`) {
		t.Errorf("want a source warning on stderr, got %q", stderr)
	}
	md := readMarkdown(t, out, "happy-path-checkout")
	if !strings.Contains(md, "listProducts") {
		t.Errorf("an unresolved step must show its raw operationId:\n%s", md)
	}
	if strings.Contains(md, "/products") {
		t.Errorf("an unloaded source cannot provide the HTTP path:\n%s", md)
	}
}

func TestViewMarkdownWarnsOnIgnoredFlags(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	_, stderr, err := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "markdown",
		"--theme", "nope", "--themes", "/no/such/themes.yml", "--layout", "bogus", "--no-index")
	if err != nil {
		t.Fatalf("ignored flags must not fail the markdown output: %v", err)
	}
	for _, flag := range []string{"--theme", "--themes", "--layout"} {
		if !strings.Contains(stderr, "warning: "+flag+" is ignored with --format markdown\n") {
			t.Errorf("want a warning for %s, got %q", flag, stderr)
		}
	}
	// --no-index now skips llms.txt (#185), so it is not ignored.
	if strings.Contains(stderr, "--no-index") {
		t.Errorf("--no-index applies to markdown, no warning expected, got %q", stderr)
	}
	if _, stderr, _ := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "markdown"); stderr != "" {
		t.Errorf("no warning expected without those flags, got %q", stderr)
	}
}

func TestViewInvalidFormatNamesEveryFormat(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--format", "svg", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for invalid format")
	}
	for _, want := range []string{"invalid --format", "html", "mermaid", "markdown"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestViewMarkdownIsDeterministic(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if _, _, err := runCmd(t, "view", src, "-o", dir, "--format", "markdown"); err != nil {
			t.Fatalf("view --format markdown failed: %v", err)
		}
	}
	for _, id := range []string{"happy-path-checkout", "payment-refused-path"} {
		a, b := readMarkdown(t, first, id), readMarkdown(t, second, id)
		if a == "" {
			t.Errorf("%s.md is empty", id)
		}
		if a != b {
			t.Errorf("%s.md differs between two runs\n--- first ---\n%s\n--- second ---\n%s", id, a, b)
		}
	}
}

func TestViewMarkdownKeepsDocumentOrder(t *testing.T) {
	tmp := t.TempDir()
	if _, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "markdown"); err != nil {
		t.Fatalf("view --format markdown failed: %v", err)
	}
	md := readMarkdown(t, tmp, "happy-path-checkout")
	last := -1
	// Steps, then step outputs, then workflow outputs, as declared.
	for _, tok := range []string{"list-catalog", "get-product", "add-to-cart", "pay", "transactionId", "totalSpent"} {
		i := strings.Index(md[last+1:], tok)
		if i < 0 {
			t.Fatalf("%q missing or out of document order:\n%s", tok, md)
		}
		last += 1 + i
	}
}
