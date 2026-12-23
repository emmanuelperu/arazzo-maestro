package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/emmanuelperu/arazzo-maestro/internal/hurlgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/k6gen"
	"github.com/emmanuelperu/arazzo-maestro/internal/linter"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

func newTestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Generate executable tests from Arazzo workflows",
		Long: `Generate executable test artifacts from an Arazzo workflow file.

Two kinds of generation are available:

  e2e   end-to-end functional tests        (formats: hurl)
  perf  load and performance tests         (formats: k6)

Each kind is a subcommand of 'test gen'; the output technology is
picked through '--format'. Kind-specific options (e.g. virtual users
and duration for perf) live under the relevant subcommand so the
help text stays scoped to what is actually useful for that kind.

'test gen' writes the test files to disk; 'test run' generates them on
the fly and executes them against a live endpoint, optionally emitting
an HTML report.`,
	}
	cmd.AddCommand(newTestGenCmd(), newTestRunCmd())
	return cmd
}

func newTestGenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gen",
		Short: "Generate test files from an Arazzo file",
	}
	cmd.AddCommand(newTestGenE2ECmd(), newTestGenPerfCmd())
	return cmd
}

type testGenE2EOptions struct {
	output     string
	workflowID string
	format     string
	remote     remoteFlags
}

func newTestGenE2ECmd() *cobra.Command {
	opts := &testGenE2EOptions{}
	cmd := &cobra.Command{
		Use:   "e2e <file>",
		Short: "Generate end-to-end API test files from an Arazzo workflow",
		Long: `Generate end-to-end API test files from an Arazzo workflow file.

Each workflow becomes one test file under the output directory:

  <-o>/e2e/<format>/<arazzo-name>/<workflowId>.<ext>

The 'e2e/<format>/<arazzo-name>/' prefix is added automatically so a
single output directory can hold artifacts for several Arazzo files
and several kinds (e2e, perf, ...) without collisions, and so the
on-disk layout mirrors the subcommand grammar.

Supported formats:

  hurl    declarative .hurl files; runs via the single 'hurl' binary

Operation resolution uses the OpenAPI documents declared under
'sourceDescriptions' in the Arazzo file. Local files are loaded as is;
HTTPS URLs are fetched only with --allow-remote (plain HTTP is always
refused).

The document is linted first, with the same three passes as 'lint'.
Findings are printed to stderr: warnings do not block, an error anywhere
in the document (even outside --workflow) refuses generation and exits
non-zero without writing any file.

Arazzo runtime expressions are translated to Hurl templates where
possible: $inputs.foo becomes {{foo}}, $steps.s.outputs.o becomes
{{s_o}}, $response.body#/x becomes a jsonpath capture. Unknown forms
pass through unchanged with a comment.

Examples:

  arazzo-maestro test gen e2e shop.arazzo.yaml -o dist/
  arazzo-maestro test gen e2e shop.arazzo.yaml -o dist/ --workflow=happy-path
  arazzo-maestro test gen e2e shop.arazzo.yaml -o dist/ --format=hurl`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTestGenE2E(cmd, args[0], opts)
		},
	}
	cmd.Flags().StringVarP(&opts.output, "output", "o", "dist", "Output directory")
	cmd.Flags().StringVar(&opts.workflowID, "workflow", "", "Only generate this workflow (default: all)")
	cmd.Flags().StringVar(&opts.format, "format", "hurl", "Output format (currently only 'hurl')")
	addRemoteFlags(cmd, &opts.remote)
	return cmd
}

type testGenPerfOptions struct {
	output     string
	workflowID string
	format     string
	vus        int
	duration   string
	thresholds []string
	remote     remoteFlags
}

func newTestGenPerfCmd() *cobra.Command {
	opts := &testGenPerfOptions{}
	cmd := &cobra.Command{
		Use:   "perf <file>",
		Short: "Generate load/performance test files from an Arazzo workflow",
		Long: `Generate load/performance test files from an Arazzo workflow file.

Each workflow becomes one test file under the output directory:

  <-o>/perf/<format>/<arazzo-name>/<workflowId>.k6.js

Supported formats:

  k6      a k6 script (.k6.js); runs via the single 'k6' binary

The load profile and thresholds are not part of Arazzo, so they are
supplied here and written into the script's exported 'options':

  --vus        concurrent virtual users
  --duration   how long to run (e.g. 30s, 5m)
  --threshold  a k6 threshold as 'metric=expression' (repeatable);
               a bare 'expression' defaults the metric to
               http_req_duration

The generated script reads its target from the BASE_URL environment
variable (default: the OpenAPI servers URL), and each workflow input
from a same-named variable, so the same script runs against any
environment:

  k6 run -e BASE_URL=https://staging.example.com -e productId=p-001 out.k6.js

Operation resolution uses the OpenAPI documents declared under
'sourceDescriptions': local files, or HTTPS URLs with --allow-remote.

The document is linted first, with the same three passes as 'lint'.
Findings are printed to stderr: warnings do not block, an error anywhere
in the document (even outside --workflow) refuses generation and exits
non-zero without writing any file.

Examples:

  arazzo-maestro test gen perf shop.arazzo.yaml -o dist/ --vus=10 --duration=30s
  arazzo-maestro test gen perf shop.arazzo.yaml -o dist/ \
    --threshold='http_req_duration=p(95)<500' --threshold='http_req_failed=rate<0.01'`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTestGenPerf(cmd, args[0], opts)
		},
	}
	cmd.Flags().StringVarP(&opts.output, "output", "o", "dist", "Output directory")
	cmd.Flags().StringVar(&opts.workflowID, "workflow", "", "Only generate this workflow (default: all)")
	cmd.Flags().StringVar(&opts.format, "format", "k6", "Output format (currently only 'k6')")
	cmd.Flags().IntVar(&opts.vus, "vus", 1, "Concurrent virtual users")
	cmd.Flags().StringVar(&opts.duration, "duration", "30s", "Test duration (e.g. 30s, 5m)")
	cmd.Flags().StringArrayVar(&opts.thresholds, "threshold", nil, "k6 threshold as 'metric=expression' (repeatable)")
	addRemoteFlags(cmd, &opts.remote)
	return cmd
}

func runTestGenPerf(cmd *cobra.Command, path string, opts *testGenPerfOptions) error {
	remote, err := opts.remote.options(cmd)
	if err != nil {
		return err
	}
	files, err := generatePerfFiles(cmd.Context(), cmd.ErrOrStderr(), opts, remote, path)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: no workflows found in %s\n", path)
		return nil
	}
	for _, f := range files {
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", f)
	}
	return nil
}

// generatePerfFiles lints the Arazzo file, parses it, resolves its OpenAPI
// sources, and writes one k6 script per selected workflow under
// <output>/perf/<format>/<arazzo-name>/.
func generatePerfFiles(ctx context.Context, findings io.Writer, opts *testGenPerfOptions, remote oasresolver.RemoteOptions, path string) ([]string, error) {
	if opts.format != "k6" {
		return nil, fmt.Errorf("unsupported format %q (supported: k6)", opts.format)
	}
	if opts.vus <= 0 {
		return nil, fmt.Errorf("invalid --vus %d: must be at least 1", opts.vus)
	}
	if d, err := parseK6Duration(opts.duration); err != nil || d <= 0 {
		return nil, fmt.Errorf("invalid --duration %q: want a positive duration such as 30s, 5m or 1h30m", opts.duration)
	}
	thresholds, err := parseThresholds(opts.thresholds)
	if err != nil {
		return nil, err
	}
	if err := lintBeforeGen(ctx, findings, path, remote); err != nil {
		return nil, err
	}
	doc, err := parser.ParseFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	sources, err := loadArazzoSources(ctx, doc, filepath.Dir(path), remote)
	if err != nil {
		return nil, err
	}
	workflows, err := selectWorkflows(doc, opts.workflowID)
	if err != nil {
		return nil, err
	}
	if len(workflows) == 0 {
		return nil, nil
	}
	outDir := filepath.Join(opts.output, "perf", opts.format, arazzoBaseName(path))
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return nil, fmt.Errorf("failed to create %s: %w", outDir, err)
	}
	genOpts := k6gen.Options{VUs: opts.vus, Duration: opts.duration, Thresholds: thresholds}
	var files []string
	for _, wf := range workflows {
		body, err := k6gen.Generate(wf, sources, genOpts)
		if err != nil {
			return nil, fmt.Errorf("failed to generate workflow %q: %w", wf.WorkflowID, err)
		}
		name, err := wf.FileName(".k6.js")
		if err != nil {
			return nil, err
		}
		outPath := filepath.Join(outDir, name)
		if err := os.WriteFile(outPath, []byte(body), 0o644); err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", outPath, err)
		}
		files = append(files, outPath)
	}
	warnUntestedSteps(findings, workflows)
	return files, nil
}

var thresholdMetricRe = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*(?:\{[^}]*\})?)\s*=(.*)$`)

// parseThresholds turns the repeatable --threshold flag into a k6
// thresholds map. Each entry is 'metric=expression'; a bare 'expression'
// defaults the metric to http_req_duration. Multiple entries for the
// same metric accumulate. The '=' only separates a metric when the left
// side is a metric name, so 'p(95)<=500' stays a bare expression.
func parseThresholds(raw []string) (map[string][]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string][]string)
	for _, t := range raw {
		metric, expr := "http_req_duration", strings.TrimSpace(t)
		if m := thresholdMetricRe.FindStringSubmatch(t); m != nil && !strings.HasPrefix(m[2], "=") {
			metric, expr = m[1], strings.TrimSpace(m[2])
		}
		if expr == "" || strings.HasPrefix(expr, "=") {
			return nil, fmt.Errorf("invalid --threshold %q (expected 'metric=expression')", t)
		}
		out[metric] = append(out[metric], expr)
	}
	return out, nil
}

func newTestRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Generate tests and run them against a live endpoint",
	}
	cmd.AddCommand(newTestRunE2ECmd())
	return cmd
}

type testRunE2EOptions struct {
	baseURLs   []string
	reportHTML string
	workflowID string
	format     string
	variables  []string
	remote     remoteFlags
}

func newTestRunE2ECmd() *cobra.Command {
	opts := &testRunE2EOptions{}
	cmd := &cobra.Command{
		Use:   "e2e <file>",
		Short: "Generate and execute end-to-end API tests against an endpoint",
		Long: `Generate end-to-end tests from an Arazzo workflow and run them
immediately against a live endpoint.

The document is linted first, as by 'test gen e2e': an error refuses
the run before any test is generated or hurl is started. The tests are
then generated to a temporary directory and executed with the
'hurl' binary (` + hurlgen.MinVersion + ` or later, on PATH). The target environment is chosen
at run time with --base-url, so the same workflow runs unchanged against
staging, pre-production or a local mock:

  arazzo-maestro test run e2e shop.arazzo.yaml --base-url https://staging.example.com/api/v1

Pass --report-html to also write Hurl's HTML report:

  arazzo-maestro test run e2e shop.arazzo.yaml \
    --base-url https://staging.example.com/api/v1 \
    --report-html dist/hurl-report

Workflow inputs are supplied as Hurl variables with --variable (the flag
is repeatable); the generated file header lists the inputs each workflow
expects:

  arazzo-maestro test run e2e shop.arazzo.yaml \
    --base-url http://localhost:8080 \
    --variable productId=p-001 --variable orderId=ord-1 \
    --variable acceptLanguage=en

A workflow calling several OpenAPI sources reads one base URL per source.
Name each one after its sourceDescriptions entry; a bare URL serves the
sources left unnamed (one gateway in front of every API):

  arazzo-maestro test run e2e travel.arazzo.yaml \
    --base-url flights=https://flights.staging.example.com \
    --base-url hotels=https://hotels.staging.example.com

The process exit status mirrors hurl: non-zero when any test fails. When
--report-html is set the report is written even on failure.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTestRunE2E(cmd, args[0], opts)
		},
	}
	cmd.Flags().StringArrayVar(&opts.baseURLs, "base-url", nil, "Target endpoint, e.g. https://staging.example.com/api/v1 (required); repeat as <source>=<url> to give each OpenAPI source its own host")
	cmd.Flags().StringVar(&opts.reportHTML, "report-html", "", "Also write a Hurl HTML report to this directory")
	cmd.Flags().StringVar(&opts.workflowID, "workflow", "", "Only run this workflow (default: all)")
	cmd.Flags().StringVar(&opts.format, "format", "hurl", "Test format (currently only 'hurl')")
	cmd.Flags().StringArrayVar(&opts.variables, "variable", nil, "Extra Hurl variable as name=value for workflow inputs (repeatable)")
	addRemoteFlags(cmd, &opts.remote)
	_ = cmd.MarkFlagRequired("base-url")
	return cmd
}

func runTestRunE2E(cmd *cobra.Command, path string, opts *testRunE2EOptions) error {
	if opts.format != "hurl" {
		return fmt.Errorf("unsupported format %q (supported: hurl)", opts.format)
	}
	if _, err := hurlBaseURLArgs(opts.baseURLs, nil); err != nil {
		return err
	}
	remote, err := opts.remote.options(cmd)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("hurl"); err != nil {
		return fmt.Errorf("the 'hurl' binary (%s or later) is required to run tests but was not found in PATH; install it from https://hurl.dev (e.g. `brew install hurl`)", hurlgen.MinVersion)
	}

	// The generated .hurl files are an execution detail here, not an
	// artifact the caller asked to keep, so they go to a temp dir that
	// is removed once hurl has run.
	tmp, err := os.MkdirTemp("", "arazzo-e2e-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	files, bases, err := generateE2EFiles(cmd.Context(), cmd.ErrOrStderr(), e2eGenSpec{
		output:     tmp,
		workflowID: opts.workflowID,
		format:     opts.format,
		remote:     remote,
	}, path)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: no workflows found in %s\n", path)
		return nil
	}

	baseArgs, err := hurlBaseURLArgs(opts.baseURLs, bases)
	if err != nil {
		return err
	}
	// Values are bound with '=' and files follow '--', so a value or path
	// starting with '-' is never read as a hurl option.
	hurlArgs := append([]string{"--test"}, baseArgs...)
	for _, v := range opts.variables {
		hurlArgs = append(hurlArgs, "--variable="+v)
	}
	if opts.reportHTML != "" {
		hurlArgs = append(hurlArgs, "--report-html="+opts.reportHTML)
	}
	hurlArgs = append(append(hurlArgs, "--"), files...)

	hurl := exec.CommandContext(cmd.Context(), "hurl", hurlArgs...)
	hurl.Stdout = cmd.OutOrStdout()
	hurl.Stderr = cmd.ErrOrStderr()
	runErr := hurl.Run()
	if opts.reportHTML != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "\nHTML report: %s\n", filepath.Join(opts.reportHTML, "index.html"))
	}
	if runErr != nil {
		return fmt.Errorf("hurl reported test failures: %w", runErr)
	}
	return nil
}

// namedBaseURL matches a --base-url entry of the form <source>=<url>; a
// bare URL cannot match, since its scheme puts a ':' before any '='.
var namedBaseURL = regexp.MustCompile(`^([A-Za-z0-9_-]+)=(.+)$`)

// hurlBaseURLArgs maps the --base-url entries onto the base-URL variables
// the generated files read, as hurl --variable arguments: a
// <source>=<url> entry serves that source, the bare URL every other one.
// With no variables it only validates the entries.
func hurlBaseURLArgs(entries []string, vars []hurlgen.BaseURLVar) ([]string, error) {
	plain := ""
	named := map[string]string{}
	for _, e := range entries {
		if m := namedBaseURL.FindStringSubmatch(e); m != nil {
			if err := validateBaseURL(m[2]); err != nil {
				return nil, err
			}
			named[m[1]] = m[2]
			continue
		}
		if err := validateBaseURL(e); err != nil {
			return nil, err
		}
		if plain != "" && plain != e {
			return nil, fmt.Errorf("--base-url takes one bare URL; name the others <source>=<url>")
		}
		plain = e
	}
	if vars == nil {
		return nil, nil
	}
	used := map[string]bool{}
	values := map[string]string{}
	var args, missing []string
	for _, v := range vars {
		val, ok := named[v.Source]
		if ok {
			used[v.Source] = true
		} else {
			val = plain
		}
		switch prev, seen := values[v.Name]; {
		case val == "" && v.Source == "":
			missing = append(missing, "<url>")
		case val == "":
			missing = append(missing, v.Source+"=<url>")
		case seen && prev != val:
			return nil, fmt.Errorf("the workflows need different values for %s; run them one at a time with --workflow", v.Name)
		case !seen:
			values[v.Name] = val
			args = append(args, "--variable="+v.Name+"="+val)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing base URL: pass --base-url %s", strings.Join(missing, " --base-url "))
	}
	for _, src := range slices.Sorted(maps.Keys(named)) {
		if !used[src] {
			return nil, fmt.Errorf("--base-url %s=...: the workflows send no request to a source named %q", src, src)
		}
	}
	return args, nil
}

// validateBaseURL rejects an endpoint that is not an absolute http(s)
// URL before we hand it to hurl, so the failure is a clear CLI error
// rather than a wall of hurl connection noise.
func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid --base-url %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("--base-url must be an http(s) URL, got %q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("--base-url must include a host, got %q", raw)
	}
	return nil
}

func runTestGenE2E(cmd *cobra.Command, path string, opts *testGenE2EOptions) error {
	remote, err := opts.remote.options(cmd)
	if err != nil {
		return err
	}
	files, _, err := generateE2EFiles(cmd.Context(), cmd.ErrOrStderr(), e2eGenSpec{
		output:     opts.output,
		workflowID: opts.workflowID,
		format:     opts.format,
		remote:     remote,
	}, path)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: no workflows found in %s\n", path)
		return nil
	}
	for _, f := range files {
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", f)
	}
	return nil
}

// e2eGenSpec is the shared input for generating e2e test files; both the
// 'gen' and 'run' subcommands resolve sources and render workflows the
// same way, differing only in where the output lands and what happens
// next.
type e2eGenSpec struct {
	output     string
	workflowID string
	format     string
	remote     oasresolver.RemoteOptions
}

// generateE2EFiles lints the Arazzo file, parses it, resolves its OpenAPI
// sources, and writes one test file per selected workflow under
// <output>/e2e/<format>/<arazzo-name>/. It returns the paths written, or
// an empty slice when the file declares no (matching) workflow.
func generateE2EFiles(ctx context.Context, findings io.Writer, spec e2eGenSpec, path string) ([]string, []hurlgen.BaseURLVar, error) {
	if spec.format != "hurl" {
		return nil, nil, fmt.Errorf("unsupported format %q (supported: hurl)", spec.format)
	}
	if err := lintBeforeGen(ctx, findings, path, spec.remote); err != nil {
		return nil, nil, err
	}
	doc, err := parser.ParseFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	sources, err := loadArazzoSources(ctx, doc, filepath.Dir(path), spec.remote)
	if err != nil {
		return nil, nil, err
	}
	workflows, err := selectWorkflows(doc, spec.workflowID)
	if err != nil {
		return nil, nil, err
	}
	if len(workflows) == 0 {
		return nil, nil, nil
	}
	outDir := filepath.Join(spec.output, "e2e", spec.format, arazzoBaseName(path))
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return nil, nil, fmt.Errorf("failed to create %s: %w", outDir, err)
	}
	var files []string
	var bases []hurlgen.BaseURLVar
	for _, wf := range workflows {
		vars, err := hurlgen.BaseURLVars(wf, sources)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to generate workflow %q: %w", wf.WorkflowID, err)
		}
		bases = append(bases, vars...)
		body, err := hurlgen.Generate(wf, sources)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to generate workflow %q: %w", wf.WorkflowID, err)
		}
		name, err := wf.FileName(".hurl")
		if err != nil {
			return nil, nil, err
		}
		outPath := filepath.Join(outDir, name)
		if err := os.WriteFile(outPath, []byte(body), 0o644); err != nil {
			return nil, nil, fmt.Errorf("failed to write %s: %w", outPath, err)
		}
		files = append(files, outPath)
	}
	warnUntestedSteps(findings, workflows)
	return files, bases, nil
}

// warnUntestedSteps says how many message steps the generated tests leave
// out, so that a passing run is not read as covering them.
func warnUntestedSteps(w io.Writer, workflows []model.Workflow) {
	n := 0
	for _, wf := range workflows {
		for _, s := range wf.Steps {
			if s.IsAsync() {
				n++
			}
		}
	}
	if n > 0 {
		fmt.Fprintf(w, "warning: %d AsyncAPI step(s) not tested: only HTTP steps are\n", n)
	}
}

// lintBeforeGen runs the three linter passes on the whole document and
// writes every finding to findings. Warnings do not block; an error
// anywhere in the document refuses generation, even for one workflow.
func lintBeforeGen(ctx context.Context, findings io.Writer, path string, remote oasresolver.RemoteOptions) error {
	issues, err := linter.LintFile(ctx, path, remote)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", path, err)
	}
	if errorCount, _ := printIssues(findings, "", issues); errorCount > 0 {
		return fmt.Errorf("%s has %d lint error(s), no test generated", path, errorCount)
	}
	return nil
}

// selectWorkflows returns all workflows, or just the one matching
// workflowID. An unknown id is an error listing the available ids.
func selectWorkflows(doc *model.ArazzoDocument, workflowID string) ([]model.Workflow, error) {
	if workflowID == "" {
		return doc.Workflows, nil
	}
	var filtered []model.Workflow
	for _, w := range doc.Workflows {
		if w.WorkflowID == workflowID {
			filtered = append(filtered, w)
		}
	}
	if len(filtered) == 0 {
		return nil, fmt.Errorf("workflow %q not found. Available: %s", workflowID, availableWorkflows(doc))
	}
	return filtered, nil
}

// arazzoBaseName strips the conventional ".arazzo.yaml" / ".arazzo.yml"
// suffix from a file path, falling back to the regular extension strip
// when neither matches. Used to derive a per-source subdirectory under
// the generation output.
func arazzoBaseName(path string) string {
	name := filepath.Base(path)
	for _, ext := range []string{".arazzo.yaml", ".arazzo.yml"} {
		if stem := strings.TrimSuffix(name, ext); stem != name && localDirName(stem) {
			return stem
		}
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if !localDirName(stem) {
		return name
	}
	return stem
}

func localDirName(name string) bool {
	return strings.Trim(name, ".") != "" && filepath.IsLocal(name)
}

func loadArazzoSources(ctx context.Context, doc *model.ArazzoDocument, basePath string, remote oasresolver.RemoteOptions) (map[string]*oasresolver.Source, error) {
	sources := make(map[string]*oasresolver.Source, len(doc.SourceDescriptions))
	for _, r := range oasresolver.LoadAll(ctx, doc.SourceDescriptions, basePath, remote) {
		if r.Err != nil {
			if errors.Is(r.Err, fs.ErrNotExist) {
				return nil, fmt.Errorf("source %q: file not found (resolved to %s)", r.Name, r.Path)
			}
			return nil, fmt.Errorf("source %q: %w", r.Name, r.Err)
		}
		sources[r.Name] = r.Source
	}
	return sources, nil
}

// parseK6Duration accepts Go durations plus the leading day unit k6 also
// understands (1d, 1d12h).
func parseK6Duration(s string) (time.Duration, error) {
	days, rest, found := strings.Cut(s, "d")
	if !found {
		return time.ParseDuration(s)
	}
	n, err := strconv.Atoi(days)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid day count %q", days)
	}
	d := time.Duration(n) * 24 * time.Hour
	if rest == "" {
		return d, nil
	}
	r, err := time.ParseDuration(rest)
	if err != nil || r < 0 {
		return 0, fmt.Errorf("invalid duration after days %q", rest)
	}
	return d + r, nil
}
