package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/hurlgen"
)

func TestGenE2EAgainstShopExample(t *testing.T) {
	out := t.TempDir()
	stdout, _, err := runCmd(t, "test", "gen", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out)
	if err != nil {
		t.Fatalf("test gen e2e failed: %v\n%s", err, stdout)
	}
	shopDir := filepath.Join(out, "e2e", "hurl", "shop")
	for _, name := range []string{"happy-path-checkout.hurl", "payment-refused-path.hurl"} {
		path := filepath.Join(shopDir, name)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected file %s to exist: %v", path, err)
		}
		if !strings.Contains(stdout, name) {
			t.Errorf("stdout should mention written file %q, got %q", name, stdout)
		}
	}
	body, err := os.ReadFile(filepath.Join(shopDir, "happy-path-checkout.hurl"))
	if err != nil {
		t.Fatalf("read generated hurl: %v", err)
	}
	got := string(body)
	for _, want := range []string{
		"# Workflow: happy-path-checkout",
		"GET {{baseUrl}}/products",
		"# Base URL (required)",
		"[QueryStringParams]",
		"[Captures]",
		`jsonpath "`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated hurl missing %q\n--- output ---\n%s", want, got)
		}
	}
	if strings.Contains(got, "__unresolved__") {
		t.Errorf("operation resolution failed on a valid example:\n%s", got)
	}
}

func TestGenE2EFiltersByWorkflowID(t *testing.T) {
	out := t.TempDir()
	stdout, _, err := runCmd(t, "test", "gen", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out, "--workflow", "happy-path-checkout")
	if err != nil {
		t.Fatalf("filtered run failed: %v\n%s", err, stdout)
	}
	shopDir := filepath.Join(out, "e2e", "hurl", "shop")
	if _, err := os.Stat(filepath.Join(shopDir, "happy-path-checkout.hurl")); err != nil {
		t.Errorf("happy-path-checkout.hurl should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shopDir, "payment-refused-path.hurl")); !os.IsNotExist(err) {
		t.Errorf("payment-refused-path.hurl should NOT exist when filtering, stat err = %v", err)
	}
}

func TestGenE2EDerivesArazzoBaseName(t *testing.T) {
	// Files named 'foo.arazzo.yaml' should land under
	// '<out>/e2e/<format>/foo/...', i.e. the '.arazzo.yaml' suffix
	// is stripped (not just the last extension).
	out := t.TempDir()
	_, _, err := runCmd(t, "test", "gen", "e2e",
		filepath.Join(examplesDir(t), "checkout-branching.arazzo.yaml"),
		"-o", out)
	if err != nil {
		t.Fatalf("test gen e2e failed: %v", err)
	}
	want := filepath.Join(out, "e2e", "hurl", "checkout-branching", "checkout-with-branching.hurl")
	if _, err := os.Stat(want); err != nil {
		t.Errorf("expected %s, stat err = %v", want, err)
	}
}

func TestGenE2ERejectsUnknownWorkflow(t *testing.T) {
	_, _, err := runCmd(t, "test", "gen", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", t.TempDir(), "--workflow", "nope")
	if err == nil {
		t.Fatal("expected an error for unknown workflow id")
	}
	if !strings.Contains(err.Error(), `"nope" not found`) {
		t.Errorf("error should explain the missing workflow, got %v", err)
	}
}

func TestGenE2ERejectsUnsupportedFormat(t *testing.T) {
	_, _, err := runCmd(t, "test", "gen", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", t.TempDir(), "--format", "k6")
	if err == nil {
		t.Fatal("expected an error for unsupported format on e2e")
	}
	if !strings.Contains(err.Error(), "unsupported format") {
		t.Errorf("error should mention unsupported format, got %v", err)
	}
}

func TestGenE2EFailsOnMissingArazzoFile(t *testing.T) {
	_, _, err := runCmd(t, "test", "gen", "e2e", "/no/such/file.yaml", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected an error for missing arazzo input")
	}
}

func TestGenE2EFailsOnMissingSourceFile(t *testing.T) {
	dir := t.TempDir()
	arazzo := filepath.Join(dir, "wf.arazzo.yaml")
	body := `arazzo: "1.0.1"
info: { title: t, version: "1.0.0", summary: t }
sourceDescriptions:
  - name: api
    url: ./not-here.yaml
    type: openapi
workflows:
  - workflowId: w
    summary: w
    steps:
      - stepId: s
        operationId: ping
`
	if err := os.WriteFile(arazzo, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := runCmd(t, "test", "gen", "e2e", arazzo, "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected an error when sourceDescription points at a missing file")
	}
	if !strings.Contains(err.Error()+stderr, "file not found") {
		t.Errorf("error or stderr should mention file not found, got %v\n%s", err, stderr)
	}
}

func TestGenE2ERejectsHTTPSSource(t *testing.T) {
	dir := t.TempDir()
	arazzo := filepath.Join(dir, "wf.arazzo.yaml")
	body := `arazzo: "1.0.1"
info: { title: t, version: "1.0.0", summary: t }
sourceDescriptions:
  - name: api
    url: https://example.com/openapi.yaml
    type: openapi
workflows:
  - workflowId: w
    summary: w
    steps:
      - stepId: s
        operationId: ping
`
	if err := os.WriteFile(arazzo, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := runCmd(t, "test", "gen", "e2e", arazzo, "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected an error for HTTPS sourceDescription URL")
	}
	if !strings.Contains(err.Error()+stderr, "--allow-remote") {
		t.Errorf("error or stderr should hint --allow-remote, got %v\n%s", err, stderr)
	}
}

func TestGenPerfAgainstShopExample(t *testing.T) {
	out := t.TempDir()
	stdout, _, err := runCmd(t, "test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out, "--vus", "10", "--duration", "30s",
		"--threshold", "http_req_duration=p(95)<500")
	if err != nil {
		t.Fatalf("test gen perf failed: %v\n%s", err, stdout)
	}
	shopDir := filepath.Join(out, "perf", "k6", "shop")
	for _, name := range []string{"happy-path-checkout.k6.js", "payment-refused-path.k6.js"} {
		path := filepath.Join(shopDir, name)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected file %s to exist: %v", path, err)
		}
		if !strings.Contains(stdout, name) {
			t.Errorf("stdout should mention written file %q, got %q", name, stdout)
		}
	}
	body, err := os.ReadFile(filepath.Join(shopDir, "happy-path-checkout.k6.js"))
	if err != nil {
		t.Fatalf("read generated k6 script: %v", err)
	}
	got := string(body)
	for _, want := range []string{
		"// Workflow: happy-path-checkout",
		"import http from 'k6/http';",
		"const BASE_URL = __ENV.BASE_URL",
		"export const options = {",
		"vus: 10,",
		`duration: "30s",`,
		`"http_req_duration": ["p(95)<500"],`,
		"http.request('GET', `${BASE_URL}/products",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated k6 missing %q\n--- output ---\n%s", want, got)
		}
	}
	if strings.Contains(got, "__unresolved__") {
		t.Errorf("operation resolution failed on a valid example:\n%s", got)
	}
}

func TestGenPerfFiltersByWorkflowID(t *testing.T) {
	out := t.TempDir()
	_, _, err := runCmd(t, "test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out, "--workflow", "happy-path-checkout")
	if err != nil {
		t.Fatalf("filtered run failed: %v", err)
	}
	shopDir := filepath.Join(out, "perf", "k6", "shop")
	if _, err := os.Stat(filepath.Join(shopDir, "happy-path-checkout.k6.js")); err != nil {
		t.Errorf("happy-path-checkout.k6.js should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shopDir, "payment-refused-path.k6.js")); !os.IsNotExist(err) {
		t.Errorf("payment-refused-path.k6.js should NOT exist when filtering, stat err = %v", err)
	}
}

func TestGenPerfRejectsUnsupportedFormat(t *testing.T) {
	_, _, err := runCmd(t, "test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", t.TempDir(), "--format", "drill")
	if err == nil {
		t.Fatal("expected an error for unsupported perf format")
	}
	if !strings.Contains(err.Error(), "unsupported format") {
		t.Errorf("error should mention unsupported format, got %v", err)
	}
}

func TestGenPerfRejectsMalformedThreshold(t *testing.T) {
	_, _, err := runCmd(t, "test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", t.TempDir(), "--threshold", "=oops")
	if err == nil {
		t.Fatal("expected an error for a malformed --threshold")
	}
	if !strings.Contains(err.Error(), "invalid --threshold") {
		t.Errorf("error should mention the invalid threshold, got %v", err)
	}
}

func TestGenPerfBareThresholdDefaultsMetric(t *testing.T) {
	out := t.TempDir()
	_, _, err := runCmd(t, "test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out, "--workflow", "happy-path-checkout", "--threshold", "p(95)<500")
	if err != nil {
		t.Fatalf("test gen perf failed: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(out, "perf", "k6", "shop", "happy-path-checkout.k6.js"))
	if err != nil {
		t.Fatalf("read generated k6 script: %v", err)
	}
	if !strings.Contains(string(body), `"http_req_duration": ["p(95)<500"],`) {
		t.Errorf("a bare threshold should default to http_req_duration\n%s", body)
	}
}

func TestParseThresholds(t *testing.T) {
	cases := []struct {
		in   string
		want map[string][]string
	}{
		{"p(95)<500", map[string][]string{"http_req_duration": {"p(95)<500"}}},
		{"p(95)<=500", map[string][]string{"http_req_duration": {"p(95)<=500"}}},
		{"avg>=100", map[string][]string{"http_req_duration": {"avg>=100"}}},
		{"med!=5", map[string][]string{"http_req_duration": {"med!=5"}}},
		{"avg==5", map[string][]string{"http_req_duration": {"avg==5"}}},
		{"http_req_failed=rate<0.01", map[string][]string{"http_req_failed": {"rate<0.01"}}},
		{" checks = rate>=0.99 ", map[string][]string{"checks": {"rate>=0.99"}}},
		{"http_req_duration{status:200}=p(99)<=300", map[string][]string{"http_req_duration{status:200}": {"p(99)<=300"}}},
		{"http_req_duration{url:/a?b=c}=max<1000", map[string][]string{"http_req_duration{url:/a?b=c}": {"max<1000"}}},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := parseThresholds([]string{tc.in})
			if err != nil {
				t.Fatalf("parseThresholds: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	for _, bad := range []string{"=oops", "checks=", "  ", "==5"} {
		if _, err := parseThresholds([]string{bad}); err == nil {
			t.Errorf("parseThresholds(%q): expected an error", bad)
		}
	}
}

func TestGenPerfHelpAdvertisesLoadFlags(t *testing.T) {
	stdout, _, err := runCmd(t, "test", "gen", "perf", "--help")
	if err != nil {
		t.Fatalf("test gen perf --help failed: %v", err)
	}
	for _, want := range []string{"--vus", "--duration", "--threshold", "--format", "k6"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("'test gen perf --help' should mention %q, got:\n%s", want, stdout)
		}
	}
}

func TestRunE2ERequiresBaseURL(t *testing.T) {
	_, _, err := runCmd(t, "test", "run", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	if err == nil {
		t.Fatal("expected an error when --base-url is omitted")
	}
	if !strings.Contains(err.Error(), "base-url") {
		t.Errorf("error should name the required base-url flag, got %v", err)
	}
}

func TestRunE2ERejectsNonHTTPBaseURL(t *testing.T) {
	_, _, err := runCmd(t, "test", "run", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"--base-url", "ftp://nope.example.com")
	if err == nil {
		t.Fatal("expected an error for a non-http(s) base-url")
	}
	if !strings.Contains(err.Error(), "http(s)") {
		t.Errorf("error should explain the http(s) requirement, got %v", err)
	}
}

func TestRunE2ERejectsUnsupportedFormat(t *testing.T) {
	_, _, err := runCmd(t, "test", "run", "e2e",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"--base-url", "https://staging.example.com", "--format", "k6")
	if err == nil {
		t.Fatal("expected an error for an unsupported run format")
	}
	if !strings.Contains(err.Error(), "unsupported format") {
		t.Errorf("error should mention unsupported format, got %v", err)
	}
}

func TestRunE2EHelpAdvertisesEndpointAndReport(t *testing.T) {
	stdout, _, err := runCmd(t, "test", "run", "e2e", "--help")
	if err != nil {
		t.Fatalf("test run e2e --help failed: %v", err)
	}
	for _, want := range []string{"--base-url", "--report-html", "--variable", "--workflow"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("'test run e2e --help' should mention %q, got:\n%s", want, stdout)
		}
	}
}

func TestGenE2EHelpAdvertisesFormatsAndPerf(t *testing.T) {
	// The 'test' parent command help must surface the e2e/perf split
	// even though perf is not implemented yet, so users understand the
	// CLI structure they will use when perf lands.
	stdout, _, err := runCmd(t, "test", "--help")
	if err != nil {
		t.Fatalf("test --help failed: %v", err)
	}
	for _, want := range []string{"e2e", "perf", "hurl", "k6"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("'test --help' should mention %q, got:\n%s", want, stdout)
		}
	}

	// The e2e subcommand help must document the format flag and the
	// supported value(s) so users see at a glance how to invoke it.
	stdout, _, err = runCmd(t, "test", "gen", "e2e", "--help")
	if err != nil {
		t.Fatalf("test gen e2e --help failed: %v", err)
	}
	for _, want := range []string{"--format", "hurl", "--workflow", "--output"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("'test gen e2e --help' should mention %q, got:\n%s", want, stdout)
		}
	}
}

func TestHurlBaseURLArgs(t *testing.T) {
	single := []hurlgen.BaseURLVar{{Name: "baseUrl", Source: "shop"}}
	multi := []hurlgen.BaseURLVar{{Name: "baseUrl_flights", Source: "flights"}, {Name: "baseUrl_hotels", Source: "hotels"}}
	tests := []struct {
		name    string
		entries []string
		vars    []hurlgen.BaseURLVar
		want    []string
		err     string
	}{
		{"bare URL, single source", []string{"https://a.test"}, single, []string{"--variable=baseUrl=https://a.test"}, ""},
		{"named entry, single source", []string{"shop=https://a.test"}, single, []string{"--variable=baseUrl=https://a.test"}, ""},
		{"no source resolves", []string{"https://a.test"}, []hurlgen.BaseURLVar{{Name: "baseUrl"}}, []string{"--variable=baseUrl=https://a.test"}, ""},
		{"one host per source", []string{"flights=https://f.test", "hotels=https://h.test"}, multi,
			[]string{"--variable=baseUrl_flights=https://f.test", "--variable=baseUrl_hotels=https://h.test"}, ""},
		{"bare URL fills the unnamed sources", []string{"hotels=https://h.test", "https://gw.test"}, multi,
			[]string{"--variable=baseUrl_flights=https://gw.test", "--variable=baseUrl_hotels=https://h.test"}, ""},
		{"bare URL with a query is not a named entry", []string{"https://a.test/x?k=v"}, single, []string{"--variable=baseUrl=https://a.test/x?k=v"}, ""},
		{"missing source", []string{"flights=https://f.test"}, multi, nil, "pass --base-url hotels=<url>"},
		{"missing bare URL", nil, []hurlgen.BaseURLVar{{Name: "baseUrl"}}, nil, "pass --base-url <url>"},
		{"unknown source", []string{"https://gw.test", "hotel=https://h.test"}, multi, nil, `no request to a source named "hotel"`},
		{"two bare URLs", []string{"https://a.test", "https://b.test"}, single, nil, "one bare URL"},
		{"invalid named URL", []string{"flights=ftp://f.test"}, multi, nil, "http(s) URL"},
		{"conflicting workflows", []string{"shop=https://a.test", "pay=https://b.test"},
			[]hurlgen.BaseURLVar{{Name: "baseUrl", Source: "shop"}, {Name: "baseUrl", Source: "pay"}}, nil, "--workflow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hurlBaseURLArgs(tt.entries, tt.vars)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("args = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOutputWritersRejectEscapingWorkflowID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "in")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"shop.arazzo.yaml", "shop-openapi.yaml"} {
		b, err := os.ReadFile(filepath.Join(examplesDir(t), f))
		if err != nil {
			t.Fatal(err)
		}
		b = []byte(strings.Replace(string(b), "workflowId: happy-path-checkout", "workflowId: ../../escaped", 1))
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(dir, "shop.arazzo.yaml")
	for _, args := range [][]string{
		{"test", "gen", "e2e", src},
		{"test", "gen", "perf", src},
		{"view", src},
		{"view", src, "--format", "mermaid"},
		{"view", src, "--format", "markdown"},
	} {
		out := filepath.Join(dir, "out", "nested")
		_, _, err := runCmd(t, append(args, "-o", out)...)
		if err == nil || !strings.Contains(err.Error(), "cannot be used as a file name") {
			t.Errorf("%v: err = %v, want the file name refusal", args, err)
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "*", "escaped*"))
		matches2, _ := filepath.Glob(filepath.Join(dir, "escaped*"))
		if len(matches)+len(matches2) > 0 {
			t.Errorf("%v wrote outside -o: %v %v", args, matches, matches2)
		}
	}
}

func TestArazzoBaseNameStaysLocal(t *testing.T) {
	for in, want := range map[string]string{
		"a/shop.arazzo.yaml": "shop",
		"...arazzo.yaml":     "...arazzo",
		"..yaml":             "..yaml",
	} {
		if got := arazzoBaseName(in); got != want {
			t.Errorf("arazzoBaseName(%q) = %q, want %q", in, got, want)
		}
	}
}

func genShopPerf(t *testing.T, extraArgs ...string) string {
	t.Helper()
	out := t.TempDir()
	args := append([]string{"test", "gen", "perf",
		filepath.Join(examplesDir(t), "shop.arazzo.yaml"),
		"-o", out, "--workflow", "happy-path-checkout"}, extraArgs...)
	if _, _, err := runCmd(t, args...); err != nil {
		t.Fatalf("test gen perf failed: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(out, "perf", "k6", "shop", "happy-path-checkout.k6.js"))
	if err != nil {
		t.Fatalf("read generated k6 script: %v", err)
	}
	return string(body)
}

func TestGenPerfDefaultsChecksThresholdToAllPassing(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "no --threshold", want: []string{`"checks": ["rate==1"],`}},
		{name: "other metric kept alongside", args: []string{"--threshold", "http_req_duration=p(95)<500"},
			want: []string{`"checks": ["rate==1"],`, `"http_req_duration": ["p(95)<500"],`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := genShopPerf(t, tt.args...)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("generated k6 missing %q\n--- output ---\n%s", w, got)
				}
			}
		})
	}
}

func TestGenPerfCallerChecksThresholdReplacesDefault(t *testing.T) {
	got := genShopPerf(t, "--threshold", "checks=rate>0.9")
	if !strings.Contains(got, `"checks": ["rate>0.9"],`) {
		t.Errorf("generated k6 missing the caller's checks threshold\n%s", got)
	}
	if strings.Contains(got, "rate==1") {
		t.Errorf("the default checks threshold should give way to the caller's\n%s", got)
	}
}
