package mdgen

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func indexDoc() *model.ArazzoDocument {
	return &model.ArazzoDocument{
		Arazzo:      "1.1.0",
		Title:       "Shop workflows",
		Summary:     "Doc summary",
		Description: "Doc description",
		Version:     "1.0.0",
		Workflows: []model.Workflow{
			{WorkflowID: "zeta-flow", Summary: "Zeta summary"},
			{WorkflowID: "alpha-flow", Summary: "Alpha summary"},
			{WorkflowID: "mid-flow"},
		},
	}
}

func generateIndex(t *testing.T, doc *model.ArazzoDocument) string {
	t.Helper()
	out, err := GenerateIndex(doc)
	if err != nil {
		t.Fatalf("GenerateIndex: %v", err)
	}
	return out
}

var (
	indexLineRe   = regexp.MustCompile(`\r\n|\r|\n`)
	atxHeadingRe  = regexp.MustCompile(containerPrefix + `(#{1,6})(?:[ \t]|$)`)
	setextLineRe  = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)
	quoteLineRe   = regexp.MustCompile(`^ {0,3}>`)
	listItemRe    = regexp.MustCompile(`^(?:[ \t]*>[ \t]?)*[ \t]{0,3}(?:[-*+]|\d{1,9}[.)])(?:[ \t]|$)`)
	nestedFenceRe = regexp.MustCompile("^(?:[ \t]*>[ \t]?)*[ \t]{0,3}(`{3,}|~{3,})(.*)$")
)

// indexLink is one "- [label](dest)rest" entry of the file list.
type indexLink struct {
	label, dest, rest string
}

func isASCIIPunct(c byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0
}

func unescapeMarkdown(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// visibleText approximates what a reader sees of an inline Markdown
// fragment: backslash escapes resolved, code span delimiters dropped.
func visibleText(s string) string {
	return strings.ReplaceAll(unescapeMarkdown(s), "`", "")
}

// parseListLink reads a CommonMark list item made of an inline link,
// following the link destination rules (angle-bracket form, or bare
// form with balanced parentheses and no spaces).
func parseListLink(line string) (indexLink, error) {
	s := strings.TrimLeft(line, " ")
	if len(s) < 2 || strings.IndexByte("-*+", s[0]) < 0 || s[1] != ' ' {
		return indexLink{}, fmt.Errorf("not a bullet list item")
	}
	s = strings.TrimLeft(s[2:], " ")
	if !strings.HasPrefix(s, "[") {
		return indexLink{}, fmt.Errorf("list item does not start with a link")
	}
	i, depth := 1, 0
	labelEnd := -1
	for i < len(s) && labelEnd < 0 {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			i += 2
			continue
		case c == '`':
			n := 0
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			if j := strings.Index(s[i+n:], strings.Repeat("`", n)); j >= 0 {
				i += n + j + n
			} else {
				i += n
			}
			continue
		case c == '[':
			depth++
		case c == ']':
			if depth == 0 {
				labelEnd = i
				continue
			}
			depth--
		}
		i++
	}
	if labelEnd < 0 || labelEnd+1 >= len(s) || s[labelEnd+1] != '(' {
		return indexLink{}, fmt.Errorf("link label not followed by (")
	}
	label := s[1:labelEnd]
	j := labelEnd + 2
	var dest strings.Builder
	if j < len(s) && s[j] == '<' {
		j++
		for ; j < len(s) && s[j] != '>'; j++ {
			if s[j] == '<' {
				return indexLink{}, fmt.Errorf("unescaped < in angle-bracket destination")
			}
			if s[j] == '\\' && j+1 < len(s) && isASCIIPunct(s[j+1]) {
				j++
			}
			dest.WriteByte(s[j])
		}
		if j >= len(s) {
			return indexLink{}, fmt.Errorf("unterminated angle-bracket destination")
		}
		j++
	} else {
		parens := 0
	bare:
		for ; j < len(s); j++ {
			c := s[j]
			switch {
			case c == '\\' && j+1 < len(s) && isASCIIPunct(s[j+1]):
				j++
			case c <= ' ' || c == 0x7f:
				break bare
			case c == '(':
				parens++
			case c == ')':
				if parens == 0 {
					break bare
				}
				parens--
			}
			dest.WriteByte(s[j])
		}
	}
	if j >= len(s) || s[j] != ')' {
		return indexLink{}, fmt.Errorf("link destination not closed by )")
	}
	return indexLink{label: label, dest: dest.String(), rest: s[j+1:]}, nil
}

// checkLinkTarget reports whether dest, read as a URL relative to
// llms.txt, names exactly fileName in the same directory.
func checkLinkTarget(dest, fileName string) error {
	u, err := url.Parse(dest)
	if err != nil {
		return fmt.Errorf("destination %q is not a valid URL: %w", dest, err)
	}
	if u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("destination %q is not a plain relative path (scheme %q, query %q, fragment %q)", dest, u.Scheme, u.RawQuery, u.Fragment)
	}
	const dir = "/served-dir-7f3a/"
	base := &url.URL{Scheme: "https", Host: "docs.invalid", Path: dir + "llms.txt"}
	if got := base.ResolveReference(u).Path; got != dir+fileName {
		return fmt.Errorf("destination %q resolves to %q next to llms.txt, want the written file %q", dest, strings.TrimPrefix(got, dir), fileName)
	}
	return nil
}

// indexStructure is what llms.txt says once read as CommonMark.
type indexStructure struct {
	title    string // visible H1 text
	quote    string // visible blockquote text, "" when absent
	links    []indexLink
	problems []string
}

// readIndex checks the llms.txt layout of the convention: one H1 first,
// an optional blockquote right after it, exactly one H2, one list item
// per workflow and no other heading, quote, list item, fence, raw HTML
// or link anywhere.
func readIndex(out string) indexStructure {
	var st indexStructure
	problemf := func(format string, args ...any) { st.problems = append(st.problems, fmt.Sprintf(format, args...)) }
	lines := indexLineRe.Split(strings.TrimPrefix(out, "\ufeff"), -1)
	if len(lines) == 0 || !regexp.MustCompile(`^ {0,3}#(?:[ \t]|$)`).MatchString(lines[0]) {
		problemf("first line is not an H1: %q", lines[0])
	} else {
		st.title = strings.TrimSpace(visibleText(strings.TrimLeft(strings.TrimSpace(lines[0]), "#")))
	}

	h1, h2, other := 0, 0, 0
	quoteStart, quoteEnd := -1, -1
	var quoteParts []string
	prevParagraph := false
	for i, line := range lines {
		blank := strings.TrimSpace(line) == ""
		if m := atxHeadingRe.FindStringSubmatch(line); m != nil {
			switch len(m[1]) {
			case 1:
				h1++
				if i != 0 {
					problemf("extra H1 on line %d: %q", i+1, line)
				}
			case 2:
				h2++
			default:
				other++
				problemf("unexpected H%d on line %d: %q", len(m[1]), i+1, line)
			}
			prevParagraph = false
			continue
		}
		if prevParagraph && setextLineRe.MatchString(line) {
			problemf("setext heading underline on line %d: %q", i+1, line)
		}
		if quoteLineRe.MatchString(line) {
			if quoteStart < 0 {
				quoteStart = i
			} else if quoteEnd != i-1 {
				problemf("second blockquote on line %d: %q", i+1, line)
			}
			quoteEnd = i
			quoteParts = append(quoteParts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ">")))
		}
		if m := nestedFenceRe.FindStringSubmatch(line); m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")) {
			problemf("fenced code block opened on line %d: %q", i+1, line)
		}
		content := line
		if quoteLineRe.MatchString(line) {
			// The summary's own quote marker is expected; look past it.
			content = strings.TrimPrefix(strings.TrimSpace(line), ">")
		}
		if i > 0 && forgedBlockRe.MatchString(content) {
			problemf("forged block marker on line %d: %q", i+1, line)
		}
		if forgedLinkDefRe.MatchString(line) {
			problemf("forged link reference definition on line %d: %q", i+1, line)
		}
		if forgedHTMLBlockRe.MatchString(line) {
			problemf("forged HTML block on line %d: %q", i+1, line)
		}
		if strings.HasPrefix(strings.TrimSpace(line), hostileToken) {
			problemf("a newline in a document value started line %d: %q", i+1, line)
		}
		if listItemRe.MatchString(line) {
			if h2 == 0 || quoteLineRe.MatchString(line) {
				problemf("list item outside the H2 file list on line %d: %q", i+1, line)
			} else if l, err := parseListLink(line); err != nil {
				problemf("list item on line %d is not a link entry (%v): %q", i+1, err, line)
			} else {
				if strings.Contains(stripCodeSpansAndEscapes(l.label), "](") {
					problemf("link label on line %d holds another link: %q", i+1, line)
				}
				if strings.Contains(stripCodeSpansAndEscapes(l.rest), "](") {
					problemf("notes on line %d hold a link: %q", i+1, line)
				}
				st.links = append(st.links, l)
			}
		} else if i > 0 && !quoteLineRe.MatchString(line) && strings.Contains(stripCodeSpansAndEscapes(line), "](") {
			problemf("link outside the file list on line %d: %q", i+1, line)
		}
		prevParagraph = !blank && !listItemRe.MatchString(line)
	}
	if h1 != 1 {
		problemf("want exactly one H1, got %d", h1)
	}
	if h2 != 1 {
		problemf("want exactly one H2, got %d", h2)
	}
	if quoteStart >= 0 {
		for i := 1; i < quoteStart; i++ {
			if strings.TrimSpace(lines[i]) != "" {
				problemf("the blockquote does not follow the H1 (line %d comes first: %q)", i+1, lines[i])
				break
			}
		}
		st.quote = visibleText(strings.Join(quoteParts, " "))
		for _, part := range quoteParts {
			if quoteLineRe.MatchString(part) || listItemRe.MatchString(part) || atxHeadingRe.MatchString(part) {
				problemf("blockquote line forges structure: %q", part)
			}
		}
	}
	if rawHTMLRe.MatchString(stripCodeSpansAndEscapes(out)) {
		problemf("raw HTML outside a code span")
	}
	return st
}

func assertIndexStructure(t *testing.T, out string) indexStructure {
	t.Helper()
	st := readIndex(out)
	for _, p := range st.problems {
		t.Errorf("%s", p)
	}
	if t.Failed() {
		t.Logf("---\n%s", out)
	}
	return st
}

func TestGenerateIndexStartsWithTheDocumentTitle(t *testing.T) {
	out := generateIndex(t, indexDoc())
	if !strings.HasPrefix(out, "# Shop workflows\n") {
		t.Errorf("llms.txt must start with an H1 holding the info title\n---\n%s", out)
	}
}

func TestGenerateIndexSummarisesTheDocument(t *testing.T) {
	cases := []struct {
		name, summary, description, want string
	}{
		{"summary preferred", "Doc summary", "Doc description", "Doc summary"},
		{"description fallback", "", "Doc description", "Doc description"},
		{"neither", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := indexDoc()
			doc.Summary, doc.Description = tc.summary, tc.description
			out := generateIndex(t, doc)
			st := assertIndexStructure(t, out)
			if st.quote != tc.want {
				t.Errorf("blockquote = %q, want %q\n---\n%s", st.quote, tc.want, out)
			}
			if tc.summary != "" && strings.Contains(out, tc.description) {
				t.Errorf("the description must not appear when a summary exists\n---\n%s", out)
			}
		})
	}
}

func TestGenerateIndexListsEveryWorkflowInDocumentOrder(t *testing.T) {
	doc := indexDoc()
	out := generateIndex(t, doc)
	st := assertIndexStructure(t, out)
	if len(st.links) != len(doc.Workflows) {
		t.Fatalf("want one file-list entry per workflow (%d), got %d\n---\n%s", len(doc.Workflows), len(st.links), out)
	}
	for i, wf := range doc.Workflows {
		l := st.links[i]
		if got := visibleText(l.label); got != wf.WorkflowID {
			t.Errorf("entry %d label = %q, want %q", i, got, wf.WorkflowID)
		}
		if err := checkLinkTarget(l.dest, wf.WorkflowID+".md"); err != nil {
			t.Errorf("entry %d: %v", i, err)
		}
		if wf.Summary != "" && !strings.HasPrefix(l.rest, ": ") {
			t.Errorf("entry %d notes must follow \": \", got %q", i, l.rest)
		}
		if wf.Summary != "" && !strings.Contains(visibleText(l.rest), wf.Summary) {
			t.Errorf("entry %d notes %q miss the workflow summary %q", i, l.rest, wf.Summary)
		}
	}
	if t.Failed() {
		t.Logf("---\n%s", out)
	}
}

func TestGenerateIndexReservesH1AndH2(t *testing.T) {
	out := generateIndex(t, indexDoc())
	h1 := regexp.MustCompile(`(?m)^ {0,3}#[ \t]`).FindAllString(out, -1)
	h2 := regexp.MustCompile(`(?m)^ {0,3}##[ \t]`).FindAllString(out, -1)
	if len(h1) != 1 || len(h2) != 1 {
		t.Errorf("want exactly one H1 and one H2, got %d and %d\n---\n%s", len(h1), len(h2), out)
	}
	assertIndexStructure(t, out)
}

func TestGenerateIndexIsDeterministic(t *testing.T) {
	doc := indexDoc()
	first := generateIndex(t, doc)
	if first == "" {
		t.Fatal("empty output")
	}
	for range 20 {
		if got := generateIndex(t, doc); got != first {
			t.Fatalf("two runs differ\n--- first ---\n%s\n--- later ---\n%s", first, got)
		}
	}
}

// indexProbes extends hostileProbes with values that target llms.txt:
// setext underlines, and characters that change what a relative link
// resolves to (scheme, query, fragment, percent escape, parentheses).
var indexProbes = append(append([]hostileProbe{}, hostileProbes...),
	hostileProbe{"setext h1", "PWNED\n==="},
	hostileProbe{"setext h2", "lead PWNED\n---"},
	hostileProbe{"spaces", "  PWNED  spaced  "},
	hostileProbe{"parentheses", "PWNED (v2) )( ("},
	hostileProbe{"brackets", "PWNED ] [ ]] [["},
	hostileProbe{"link breakout", "PWNED](evil.md) [x"},
	hostileProbe{"angle", "PWNED <x> >"},
	hostileProbe{"fragment", "PWNED#frag"},
	hostileProbe{"query", "PWNED?q=1"},
	hostileProbe{"percent", "PWNED%41%zz"},
	hostileProbe{"colon scheme", "PWNED:evil"},
	hostileProbe{"backslash escape", `PWNED\]\(`},
)

func TestGenerateIndexEscapesHostileValues(t *testing.T) {
	type field struct {
		name string
		set  func(doc *model.ArazzoDocument, v string)
		seen func(st indexStructure) string
	}
	fields := []field{
		{"title", func(doc *model.ArazzoDocument, v string) { doc.Title = v }, func(st indexStructure) string { return st.title }},
		{"summary", func(doc *model.ArazzoDocument, v string) { doc.Summary = v }, func(st indexStructure) string { return st.quote }},
		{"description", func(doc *model.ArazzoDocument, v string) { doc.Summary, doc.Description = "", v }, func(st indexStructure) string { return st.quote }},
		{"workflowId", func(doc *model.ArazzoDocument, v string) { doc.Workflows[1].WorkflowID = v }, func(st indexStructure) string {
			if len(st.links) < 2 {
				return ""
			}
			return visibleText(st.links[1].label)
		}},
		{"workflow summary", func(doc *model.ArazzoDocument, v string) { doc.Workflows[1].Summary = v }, func(st indexStructure) string {
			if len(st.links) < 2 {
				return ""
			}
			return visibleText(st.links[1].rest)
		}},
	}
	for _, f := range fields {
		for _, p := range indexProbes {
			t.Run(f.name+"/"+p.name, func(t *testing.T) {
				doc := indexDoc()
				f.set(doc, p.value)
				out, err := GenerateIndex(doc)
				if f.name == "workflowId" {
					if _, nameErr := doc.Workflows[1].FileName(".md"); nameErr != nil {
						if err == nil {
							t.Errorf("workflowId %q cannot be a file name: want an error, got none\n---\n%s", p.value, out)
						}
						return
					}
				}
				if err != nil {
					t.Fatalf("GenerateIndex: %v", err)
				}
				st := assertIndexStructure(t, out)
				if len(st.links) != len(doc.Workflows) {
					t.Fatalf("want %d file-list entries, got %d\n---\n%s", len(doc.Workflows), len(st.links), out)
				}
				for i, wf := range doc.Workflows {
					name, _ := wf.FileName(".md")
					if err := checkLinkTarget(st.links[i].dest, name); err != nil {
						t.Errorf("entry %d: %v\n---\n%s", i, err, out)
					}
				}
				if seen := f.seen(st); !strings.Contains(seen, hostileToken) {
					t.Errorf("the %s value is not shown where it belongs (got %q)\n---\n%s", f.name, seen, out)
				}
				if strings.HasPrefix(p.name, "non-ascii") && !strings.Contains(out, "Café ✓") {
					t.Errorf("non-ASCII text must survive unchanged\n---\n%s", out)
				}
			})
		}
	}
}

func TestReadIndexDetector(t *testing.T) {
	// Guards the structure reader itself: each forged index must be
	// flagged, the well-formed one must pass.
	good := "# T\n\n> S \\- x\n\n## Workflows\n\n- [a](a.md): s\n- [b \\] c](<b ] c.md>)\n- [d](d%20%28e%29.md)\n"
	if st := readIndex(good); len(st.problems) != 0 || len(st.links) != 3 {
		t.Errorf("detector flagged a well-formed index: %v (links %d)", st.problems, len(st.links))
	}
	forged := []string{
		"# T\n# PWNED\n## W\n- [a](a.md)\n",
		"# T\n## W\n## PWNED\n- [a](a.md)\n",
		"# T\nPWNED\n===\n## W\n- [a](a.md)\n",
		"# T\n> S\n> - PWNED\n## W\n- [a](a.md)\n",
		"# T\n> S\n\n## W\n- [a](a.md): x\n- PWNED\n",
		"# T\n## W\n- [a](a.md): [PWNED](https://evil.example/)\n",
		"# T\n## W\n- [a](a.md): <script>PWNED</script>\n",
		"# T\n## W\n- [a](a.md)\n> PWNED\n",
		"# T\n## W\n- [a b](a b.md)\n",
	}
	for _, s := range forged {
		if st := readIndex(s); len(st.problems) == 0 {
			t.Errorf("detector missed %q", s)
		}
	}
	if err := checkLinkTarget("a%23b.md", "a#b.md"); err != nil {
		t.Errorf("percent-encoded # must resolve: %v", err)
	}
	for _, dest := range []string{"a#b.md", "a?b.md", "x:a.md", "a\nb.md"} {
		if checkLinkTarget(dest, dest) == nil {
			t.Errorf("checkLinkTarget accepted %q as a plain relative file name", dest)
		}
	}
}
