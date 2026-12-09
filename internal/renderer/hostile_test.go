package renderer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
	"github.com/emmanuelperu/arazzo-maestro/internal/theme"
)

// hostileDoc puts markup in every document field the pages show. The
// templates themselves emit no <script>, <img> or <iframe>, so any such
// tag in the output came from the document unescaped.
const hostileDoc = `
arazzo: "1.0.1"
info: { title: "<script>alert('title')</script>", version: "1" }
sourceDescriptions:
  - { name: "api", url: "./api.yaml", type: openapi }
workflows:
  - workflowId: "javascript:alert(1)"
    summary: "<script>alert('summary')</script>"
    description: "\"><img src=x onerror=alert('description')>"
    inputs:
      type: object
      properties:
        "<iframe src=x>": { type: string, description: "</style><script>alert('input')</script>", default: "<script>alert('default')</script>" }
    steps:
      - stepId: "s<img src=x onerror=alert('step')>"
        description: "<script>alert('step description')</script>"
        operationId: "<script>alert('operationId')</script>"
        dependsOn: ["javascript:alert('dep')"]
        parameters:
          - { name: "<img src=x onerror=alert('param')>", in: query, value: "<script>alert('value')</script>" }
          - { name: obj, in: header, value: { "<img src=x>": "</code><script>alert('nested')</script>" } }
        requestBody:
          contentType: "application/json<script>"
          payload: { "<img src=x>": "</pre><script>alert('payload')</script>", expr: "$inputs.x" }
          replacements:
            - { target: "/<img src=x>", value: "<script>alert('replacement')</script>" }
        successCriteria:
          - condition: "$statusCode == 200 <script>alert('criterion')</script>"
        onSuccess:
          - { name: "<img src=x onerror=alert('action')>", type: goto, workflowId: "javascript:alert('goto')" }
        onFailure:
          - { name: retry, type: retry, retryAfter: 1, retryLimit: 1 }
        outputs:
          "<iframe src=x>": "$response.body#/<script>"
    outputs:
      "<script>": "$steps.s.outputs.x"
`

var forbiddenMarkup = []string{"<script", "<img", "<iframe", `href="javascript:`}

func TestRenderEscapesHostileDocument(t *testing.T) {
	doc, err := parser.ParseBytes([]byte(hostileDoc))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"maestro", "light"} {
		th := loadTheme(t, name)
		page, err := RenderWorkflow(doc.Workflows[0], th, LayoutPortrait, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertNoMarkup(t, name+" workflow page", page)
		if !strings.Contains(page, "&lt;script&gt;alert(&#39;summary&#39;)&lt;/script&gt;") {
			t.Errorf("%s: the hostile summary should be rendered escaped", name)
		}
		index, err := RenderIndex(doc, th)
		if err != nil {
			t.Fatal(err)
		}
		assertNoMarkup(t, name+" index page", index)
	}
}

// A user theme lands in a <style> block, so its values must never close it.
func TestMergeFileRejectsCSSBreakout(t *testing.T) {
	const breakout = `;}</style><script>alert(1)</script>`
	tests := []struct{ field, font, bg, wantErr string }{
		{field: "color", font: "sans", bg: "#ffffff" + breakout, wantErr: `color "bg"`},
		{field: "font", font: "sans" + breakout, bg: "#ffffff", wantErr: "font"},
	}
	for _, tc := range tests {
		t.Run(tc.field, func(t *testing.T) {
			var src strings.Builder
			fmt.Fprintf(&src, "themes:\n  - name: evil\n    font: %q\n    shape: rounded\n    colors:\n", tc.font)
			for key, value := range loadTheme(t, "light").Colors {
				if key == "bg" {
					value = tc.bg
				}
				fmt.Fprintf(&src, "      %s: %q\n", key, value)
			}
			path := filepath.Join(t.TempDir(), "themes.yml")
			if err := os.WriteFile(path, []byte(src.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			r, err := theme.LoadBuiltin()
			if err != nil {
				t.Fatal(err)
			}
			err = r.MergeFile(path)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("MergeFile error = %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}

func assertNoMarkup(t *testing.T, what, out string) {
	t.Helper()
	lower := strings.ToLower(out)
	for _, tag := range forbiddenMarkup {
		if i := strings.Index(lower, tag); i >= 0 {
			t.Errorf("%s contains unescaped %q near: %s", what, tag, out[max(0, i-80):min(len(out), i+80)])
		}
	}
}
