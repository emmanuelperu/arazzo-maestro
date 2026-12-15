package mdgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// hostileToken marks the text a hostile value tries to promote into
// Markdown structure; the checks below look for it right after a block
// marker, inside a link label, in raw HTML, and so on.
const hostileToken = "PWNED"

type hostileProbe struct {
	name  string
	value string
}

var hostileProbes = []hostileProbe{
	{"newline", "lead\nPWNED plain line"},
	{"carriage return", "lead\rPWNED plain line"},
	{"crlf list item", "lead\r\n- PWNED item"},
	{"newline heading", "lead\n# PWNED heading"},
	{"heading", "# PWNED heading"},
	{"closed heading", "## PWNED ##"},
	{"dash list item", "- PWNED item"},
	{"star list item", "* PWNED item"},
	{"plus list item", "+ PWNED item"},
	{"ordered list item", "1. PWNED item"},
	{"paren ordered list item", "1) PWNED item"},
	{"blockquote", "> PWNED quote"},
	{"table cell", "a | PWNED | b"},
	{"newline table", "lead\n| PWNED | x |\n| --- | --- |"},
	{"link", "[PWNED](https://evil.example/)"},
	{"image", "![PWNED](https://evil.example/x.png)"},
	{"stray brackets around link", "x] [PWNED](https://evil.example/) ["},
	{"link reference definition", "[PWNED]: https://evil.example/"},
	{"script", "<script>alert('PWNED')</script>"},
	{"img", "<img src=x onerror=PWNED>"},
	{"newline html block", "lead\n<script>PWNED</script>"},
	{"code span breakout", "a`<script>PWNED</script>`b"},
	{"double backtick breakout", "a``<script>PWNED</script>``b"},
	{"triple backtick breakout", "a```<script>PWNED</script>```b"},
	{"fence open", "```PWNED"},
	{"tilde fence open", "~~~PWNED"},
	{"fence close", "lead\n```\n# PWNED heading"},
	{"tilde fence close", "lead\n~~~\n# PWNED heading"},
	{"long fence close", "lead\n``````\n# PWNED heading"},
	{"non-ascii and template", "Café ✓ {{PWNED}} #hash \"quoted\" 'single'"},
}

// emphasisProbe only applies to the CommonMark-capable prose fields:
// the maintainer decided author Markdown must show literally.
var emphasisProbe = hostileProbe{"emphasis", "*PWNED* and _PWNED_ and **PWNED**"}

// hostileBase returns a workflow that exercises every section of the
// output, so a hostile value set on any field has somewhere to land.
func hostileBase() model.Workflow {
	cond := func(c string) []model.SuccessCriterion { return []model.SuccessCriterion{{Condition: c}} }
	return model.Workflow{
		WorkflowID:  "wf",
		Summary:     "summary",
		Description: "description",
		Inputs:      []model.InputProperty{{Name: "itemName", Type: "string", Required: true}},
		Steps: []model.Step{
			{
				StepID:          "create",
				Description:     "create step",
				OperationID:     "createItem",
				Parameters:      []model.Parameter{{Name: "X-Trace", In: "header", Value: "$inputs.itemName"}},
				RequestBody:     &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"name": "$inputs.itemName"}, Replacements: []model.Replacement{{Target: "/name", Value: "$inputs.itemName"}}},
				SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 201", Context: "$response.body", Type: "simple"}},
				Outputs:         []model.OutputEntry{{Name: "itemId", Expression: "$response.body#/id"}},
				OnSuccess:       []model.SuccessAction{{Type: "goto", StepID: "read", Criteria: cond("$statusCode == 201")}},
				OnFailure:       []model.FailureAction{{Type: "goto", WorkflowID: "recover", Criteria: cond("$statusCode == 500")}},
			},
			{StepID: "read", OperationPath: "{$sourceDescriptions.items.url}#/paths/~1items/get"},
			{StepID: "sub", WorkflowID: "child"},
		},
		Outputs: []model.OutputEntry{{Name: "finalId", Expression: "$steps.create.outputs.itemId"}},
	}
}

type hostileField struct {
	name string
	set  func(wf *model.Workflow, v string)
}

func runHostile(t *testing.T, fields []hostileField, probes []hostileProbe) {
	t.Helper()
	for _, f := range fields {
		for _, p := range probes {
			t.Run(f.name+"/"+p.name, func(t *testing.T) {
				wf := hostileBase()
				f.set(&wf, p.value)
				out := Generate(wf, nil)
				if !strings.Contains(out, hostileToken) {
					t.Fatalf("the %s value is not rendered at all\n---\n%s", f.name, out)
				}
				if strings.HasPrefix(p.name, "non-ascii") && !strings.Contains(out, "Café ✓") {
					t.Errorf("non-ASCII text must survive unchanged\n---\n%s", out)
				}
				for _, problem := range forgedMarkdown(out) {
					t.Errorf("%s value %q: %s\n---\n%s", f.name, p.value, problem, out)
				}
			})
		}
	}
}

var (
	containerPrefix   = `^(?:[ \t]*(?:[-*+>]|\d{1,9}[.)])[ \t]+)*[ \t]*`
	forgedBlockRe     = regexp.MustCompile(containerPrefix + `(?:#{1,6}|[-*+>]|\d{1,9}[.)]|\|)[ \t]*` + hostileToken)
	forgedLinkDefRe   = regexp.MustCompile(containerPrefix + `\[[^\]]*` + hostileToken + `[^\]]*\]:`)
	forgedHTMLBlockRe = regexp.MustCompile(`(?i)` + containerPrefix + `<(?:script|img)`)
	tableCellRe       = regexp.MustCompile(`(?:^|[^\\])\|[ \t]*` + hostileToken)
	fenceOpenRe       = regexp.MustCompile("^[ \t]*(`{3,}|~{3,})(.*)$")
	rawHTMLRe         = regexp.MustCompile(`(?i)<(?:script|img)`)
	linkRe            = regexp.MustCompile(`\[[^\]]*` + hostileToken + `[^\]]*\]\(`)
	emphasisRe        = regexp.MustCompile(`\*` + hostileToken + `\*|_` + hostileToken + `_`)
)

// forgedMarkdown reads out as CommonMark (GFM tables included) closely
// enough to report a hostile value that became structure: a block marker
// before the token, a line started by a document newline, raw HTML or a
// link outside code spans, or a fence opened or closed by the value.
func forgedMarkdown(out string) []string {
	var problems []string
	lines := regexp.MustCompile(`\r\n|\r|\n`).Split(out, -1)

	var fenceChar byte
	fenceLen := 0
	var paragraph []string
	flush := func() {
		if len(paragraph) == 0 {
			return
		}
		visible := stripCodeSpansAndEscapes(strings.Join(paragraph, "\n"))
		if rawHTMLRe.MatchString(visible) {
			problems = append(problems, "raw HTML outside a code span")
		}
		if linkRe.MatchString(visible) {
			problems = append(problems, "forged link")
		}
		if emphasisRe.MatchString(visible) {
			problems = append(problems, "author emphasis interpreted")
		}
		paragraph = nil
	}

	for _, line := range lines {
		if fenceLen > 0 {
			trimmed := strings.TrimSpace(line)
			if len(trimmed) >= fenceLen && strings.Trim(trimmed, string(fenceChar)) == "" {
				fenceLen = 0
			}
			continue
		}
		if m := fenceOpenRe.FindStringSubmatch(line); m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")) {
			flush()
			if strings.Contains(line, hostileToken) {
				problems = append(problems, "fenced block opened by a document value")
			}
			fenceChar, fenceLen = m[1][0], len(m[1])
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), hostileToken) {
			problems = append(problems, "a newline in a document value started a Markdown line")
		}
		if forgedBlockRe.MatchString(line) {
			problems = append(problems, "forged heading, list item, quote or table row")
		}
		if forgedLinkDefRe.MatchString(line) {
			problems = append(problems, "forged link reference definition")
		}
		if forgedHTMLBlockRe.MatchString(line) {
			problems = append(problems, "forged HTML block")
		}
		if strings.HasPrefix(strings.TrimSpace(line), "|") && tableCellRe.MatchString(line) {
			problems = append(problems, "unescaped | forged a table cell")
		}
		paragraph = append(paragraph, line)
	}
	flush()
	if fenceLen > 0 {
		problems = append(problems, "fenced block left open at the end of the file")
	}
	return problems
}

// stripCodeSpansAndEscapes removes CommonMark code spans and
// backslash-escaped punctuation, leaving the text that inline parsing
// would interpret as Markdown or HTML.
func stripCodeSpansAndEscapes(s string) string {
	var b strings.Builder
	runAt := func(i int) int {
		n := 0
		for i+n < len(s) && s[i+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && i+1 < len(s) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", s[i+1]) >= 0 {
			b.WriteByte(0)
			i += 2
			continue
		}
		if c == '`' {
			n := runAt(i)
			closing := -1
			for j := i + n; j < len(s); {
				if s[j] != '`' {
					j++
					continue
				}
				m := runAt(j)
				if m == n {
					closing = j
					break
				}
				j += m
			}
			if closing >= 0 {
				b.WriteByte(1)
				i = closing + n
				continue
			}
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func TestForgedMarkdownDetector(t *testing.T) {
	// Guards the detector itself: each raw (unescaped) snippet must be
	// flagged, each neutralised one must pass.
	forged := []string{
		"# PWNED",
		"- `id`: x\n- PWNED",
		"- # PWNED",
		"text\nPWNED",
		"| a | b |\n| a | PWNED |",
		"[PWNED](https://evil.example/)",
		"`a`<script>PWNED`b`",
		"```json\n\"x\"\n```\n# PWNED\n```",
		"```PWNED",
		"[PWNED]: https://evil.example/",
		"*PWNED*",
	}
	for _, s := range forged {
		if len(forgedMarkdown(s)) == 0 {
			t.Errorf("detector missed %q", s)
		}
	}
	safe := []string{
		"\\# PWNED",
		"- `# PWNED`",
		"text PWNED",
		"| a | b \\| PWNED |",
		"\\[PWNED\\](https://evil.example/)",
		"`` a`<script>PWNED`b ``",
		"````\n```\n# PWNED\n````",
		"&lt;script&gt;PWNED",
		"\\*PWNED\\*",
	}
	for _, s := range safe {
		if p := forgedMarkdown(s); len(p) != 0 {
			t.Errorf("detector flagged safe %q: %v", s, p)
		}
	}
}

func TestGenerateEscapesHostileIDs(t *testing.T) {
	runHostile(t, []hostileField{
		{"workflowId", func(wf *model.Workflow, v string) { wf.WorkflowID = v }},
		{"stepId", func(wf *model.Workflow, v string) { wf.Steps[0].StepID = v }},
		{"operationId", func(wf *model.Workflow, v string) { wf.Steps[0].OperationID = v }},
		{"operationPath", func(wf *model.Workflow, v string) { wf.Steps[1].OperationPath = v }},
		{"step workflowId", func(wf *model.Workflow, v string) { wf.Steps[2].WorkflowID = v }},
		{"onSuccess stepId", func(wf *model.Workflow, v string) { wf.Steps[0].OnSuccess[0].StepID = v }},
		{"onFailure workflowId", func(wf *model.Workflow, v string) { wf.Steps[0].OnFailure[0].WorkflowID = v }},
	}, hostileProbes)
}

func TestGenerateEscapesHostileProse(t *testing.T) {
	runHostile(t, []hostileField{
		{"workflow summary", func(wf *model.Workflow, v string) { wf.Summary = v }},
		{"workflow description", func(wf *model.Workflow, v string) { wf.Description = v }},
		{"step description", func(wf *model.Workflow, v string) { wf.Steps[0].Description = v }},
	}, append(append([]hostileProbe{}, hostileProbes...), emphasisProbe))
}

func TestGenerateEscapesHostileNames(t *testing.T) {
	runHostile(t, []hostileField{
		{"input name", func(wf *model.Workflow, v string) { wf.Inputs[0].Name = v }},
		{"input type", func(wf *model.Workflow, v string) { wf.Inputs[0].Type = v }},
		{"parameter name", func(wf *model.Workflow, v string) { wf.Steps[0].Parameters[0].Name = v }},
		{"parameter in", func(wf *model.Workflow, v string) { wf.Steps[0].Parameters[0].In = v }},
		{"step output name", func(wf *model.Workflow, v string) { wf.Steps[0].Outputs[0].Name = v }},
		{"workflow output name", func(wf *model.Workflow, v string) { wf.Outputs[0].Name = v }},
	}, hostileProbes)
}

func TestGenerateEscapesHostileExpressions(t *testing.T) {
	runHostile(t, []hostileField{
		{"parameter value", func(wf *model.Workflow, v string) { wf.Steps[0].Parameters[0].Value = v }},
		{"step output expression", func(wf *model.Workflow, v string) { wf.Steps[0].Outputs[0].Expression = v }},
		{"workflow output expression", func(wf *model.Workflow, v string) { wf.Outputs[0].Expression = v }},
		{"content type", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.ContentType = v }},
		{"string payload", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.Payload = v }},
		{"payload value", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.Payload = map[string]any{"name": v} }},
		{"payload key", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.Payload = map[string]any{v: 1} }},
		{"replacement target", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.Replacements[0].Target = v }},
		{"replacement value", func(wf *model.Workflow, v string) { wf.Steps[0].RequestBody.Replacements[0].Value = v }},
	}, hostileProbes)
}

func TestGenerateEscapesHostileCriteria(t *testing.T) {
	runHostile(t, []hostileField{
		{"successCriteria condition", func(wf *model.Workflow, v string) { wf.Steps[0].SuccessCriteria[0].Condition = v }},
		{"successCriteria context", func(wf *model.Workflow, v string) { wf.Steps[0].SuccessCriteria[0].Context = v }},
		{"successCriteria type", func(wf *model.Workflow, v string) { wf.Steps[0].SuccessCriteria[0].Type = v }},
		{"onSuccess criteria", func(wf *model.Workflow, v string) { wf.Steps[0].OnSuccess[0].Criteria[0].Condition = v }},
		{"onFailure criteria", func(wf *model.Workflow, v string) { wf.Steps[0].OnFailure[0].Criteria[0].Condition = v }},
	}, hostileProbes)
}
