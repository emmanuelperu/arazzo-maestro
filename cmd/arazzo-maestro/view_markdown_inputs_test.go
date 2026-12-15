package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderInputsSection writes an Arazzo document whose single workflow
// declares inputsBlock (raw YAML lines under the workflow, or "" for no
// `inputs` key), renders it with --format markdown and returns the text
// between the "## Inputs" and "## Steps" headings.
func renderInputsSection(t *testing.T, inputsBlock string) string {
	t.Helper()
	dir := t.TempDir()
	oas, err := os.ReadFile(filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), oas, 0o600); err != nil {
		t.Fatal(err)
	}
	doc := `arazzo: "1.0.1"
info:
  title: Inputs
  version: "1.0.0"
sourceDescriptions:
  - name: shop-api
    url: ./shop-openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
` + inputsBlock + `    steps:
      - stepId: list
        operationId: listProducts
        successCriteria:
          - condition: $statusCode == 200
components:
  inputs:
    creds:
      type: object
      properties:
        username:
          type: string
`
	src := filepath.Join(dir, "doc.arazzo.yaml")
	if err := os.WriteFile(src, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if _, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "markdown"); err != nil {
		t.Fatalf("view --format markdown failed: %v\n%s", err, stderr)
	}
	md := readMarkdown(t, out, "wf")
	start := strings.Index(md, "## Inputs\n")
	end := strings.Index(md, "## Steps\n")
	if start < 0 || end < start {
		t.Fatalf("Inputs section not found before Steps:\n%s", md)
	}
	return md[start+len("## Inputs\n") : end]
}

// claimsNoInputs reports wording that tells the reader there is nothing
// to provide.
func claimsNoInputs(section string) bool {
	lower := strings.ToLower(section)
	for _, phrase := range []string{"none declared", "no inputs", "no input", "none"} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func TestViewMarkdownInputsDeclaredBySchemaAreNotReportedAsNone(t *testing.T) {
	cases := []struct {
		name   string
		inputs string
		want   []string
	}{
		{
			name: "reference to a reusable inputs schema",
			inputs: `    inputs:
      $ref: '#/components/inputs/creds'
`,
			want: []string{"`#/components/inputs/creds`"},
		},
		{
			name: "hostile reference with a backtick",
			inputs: `    inputs:
      $ref: '#/components/inputs/a` + "`" + `b'
`,
			want: []string{"``#/components/inputs/a`b``"},
		},
		{
			name: "schema without top-level properties",
			inputs: `    inputs:
      type: object
      additionalProperties:
        type: string
`,
		},
		{
			name: "schema with an empty properties map",
			inputs: `    inputs:
      type: object
      properties: {}
`,
		},
		{
			name: "schema combining sub-schemas",
			inputs: `    inputs:
      oneOf:
        - type: object
          properties:
            token:
              type: string
        - type: object
          properties:
            apiKey:
              type: string
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			section := renderInputsSection(t, tc.inputs)
			if claimsNoInputs(section) {
				t.Errorf("inputs are declared, the section must not claim there are none:\n%s", section)
			}
			if !strings.Contains(strings.ToLower(section), "schema") {
				t.Errorf("the section must state that inputs are declared by a schema this tool does not expand:\n%s", section)
			}
			for _, w := range tc.want {
				if !strings.Contains(section, w) {
					t.Errorf("the section must show %s:\n%s", w, section)
				}
			}
		})
	}
}

func TestViewMarkdownInputsNoneDeclaredOnlyWithoutInputsKey(t *testing.T) {
	section := renderInputsSection(t, "")
	if !strings.Contains(section, "None declared.") {
		t.Errorf("a workflow without an inputs key must say None declared.:\n%s", section)
	}
}

func TestViewMarkdownInputsWithPropertiesAreListedUnchanged(t *testing.T) {
	section := renderInputsSection(t, `    inputs:
      type: object
      required: [username]
      properties:
        username:
          type: string
        limit:
          type: integer
          default: 10
`)
	want := "\n- `username` (type `string`, required)\n- `limit` (type `integer`, optional, default `10`)\n\n"
	if section != want {
		t.Errorf("listed properties changed\n got: %q\nwant: %q", section, want)
	}
}
