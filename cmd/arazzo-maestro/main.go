// Command arazzo-maestro is a CLI for inspecting and rendering Arazzo
// workflow specifications.
//
//	arazzo-maestro lint shop.arazzo.yaml
//	arazzo-maestro view shop.arazzo.yaml --output dist/
//	arazzo-maestro view shop.arazzo.yaml --theme dark
//	arazzo-maestro view --list-themes
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/emmanuelperu/arazzo-maestro/internal/linter"
	"github.com/emmanuelperu/arazzo-maestro/internal/mcpgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/mdgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/mermaidgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
	"github.com/emmanuelperu/arazzo-maestro/internal/renderer"
	"github.com/emmanuelperu/arazzo-maestro/internal/theme"
)

// defaultThemesFile is the auto-discovered themes config at the project
// root. Bypass it with --themes <path>.
const defaultThemesFile = "themes.yml"

// version is overridden at build time via -ldflags.
var version = "dev"

// versionString returns the goreleaser-injected version when set,
// otherwise the Go module version recorded by `go install` (and "dev"
// for source checkouts, where build info reports "(devel)").
func versionString() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return version
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	interrupted := make(chan int, 1)
	go func() {
		code := signalExitCode(<-signals)
		interrupted <- code
		// Cancelling lets the command kill hurl and remove its temp dir.
		// The parser and renderers never read ctx and a read can block
		// forever (a FIFO): exit anyway after a grace period or a second
		// signal.
		cancel()
		select {
		case <-signals:
		case <-time.After(time.Second):
		}
		os.Exit(code)
	}()
	err := newRootCmd().ExecuteContext(ctx)
	cancel()
	select {
	case code := <-interrupted:
		os.Exit(code)
	default:
	}
	if err != nil {
		os.Exit(1)
	}
}

// signalExitCode is the shell's 128+signal status.
func signalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 130
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "arazzo-maestro",
		Short:        "Inspect and render Arazzo workflow specifications",
		SilenceUsage: true,
		Version:      versionString(),
	}
	root.AddCommand(newLintCmd(), newViewCmd(), newTestCmd())
	return root
}

func newLintCmd() *cobra.Command {
	remote := &remoteFlags{}
	cmd := &cobra.Command{
		Use:   "lint <file>...",
		Short: "Validate Arazzo YAML files against built-in rules",
		Long: `Validate one or more Arazzo YAML files against the JSON Schema, the
semantic rules and the OpenAPI and AsyncAPI sources they declare.

With several files, every finding is prefixed with its file so the
output stays readable when a pre-commit hook passes all staged files at
once. The exit status is 1 as soon as one file has an error.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLint(cmd, args, remote)
		},
	}
	addRemoteFlags(cmd, remote)
	return cmd
}

func runLint(cmd *cobra.Command, paths []string, remote *remoteFlags) error {
	remoteOpts, err := remote.options(cmd)
	if err != nil {
		return err
	}
	prefix := ""
	errorCount, warningCount := 0, 0
	var readErrs []error
	for _, path := range paths {
		if len(paths) > 1 {
			prefix = path + ": "
		}
		issues, err := linter.LintFile(cmd.Context(), path, remoteOpts)
		if err != nil {
			readErr := fmt.Errorf("failed to read %s: %w", path, err)
			if len(paths) == 1 {
				return readErr
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "error:", readErr)
			readErrs = append(readErrs, readErr)
			continue
		}
		if len(issues) == 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "OK: %s, no issues found\n", path)
			continue
		}
		fileErrors, fileWarnings := printIssues(cmd.OutOrStdout(), prefix, issues)
		errorCount += fileErrors
		warningCount += fileWarnings
	}
	switch {
	case len(readErrs) > 0:
		return fmt.Errorf("%d file(s) could not be read, %d issue(s) found: %w", len(readErrs), errorCount+warningCount, errors.Join(readErrs...))
	case errorCount > 0 && warningCount > 0:
		return fmt.Errorf("%d error(s) and %d warning(s) found", errorCount, warningCount)
	case errorCount > 0:
		return fmt.Errorf("%d issue(s) found", errorCount)
	}
	return nil
}

// printIssues writes one line per finding and counts them by severity.
func printIssues(w io.Writer, prefix string, issues []linter.Issue) (errorCount, warningCount int) {
	for _, issue := range issues {
		fmt.Fprintln(w, prefix+issue.String())
		if issue.Severity == linter.SeverityError {
			errorCount++
		} else {
			warningCount++
		}
	}
	return errorCount, warningCount
}

type viewOptions struct {
	output     string
	workflowID string
	noIndex    bool
	themeName  string
	themesFile string
	listThemes bool
	layout     string
	format     string
}

func newViewCmd() *cobra.Command {
	opts := &viewOptions{}

	cmd := &cobra.Command{
		Use:   "view <file>",
		Short: "Render an Arazzo YAML file as HTML pages, Mermaid flowcharts, Markdown or MCP tool definitions",
		Args: func(cmd *cobra.Command, args []string) error {
			if opts.listThemes {
				return nil
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.listThemes {
				return runListThemes(cmd, opts)
			}
			return runView(cmd, args[0], opts)
		},
	}
	cmd.Flags().StringVarP(&opts.output, "output", "o", "dist", "Output directory")
	cmd.Flags().StringVar(&opts.workflowID, "workflow", "", "Only generate this workflow (default: all)")
	cmd.Flags().BoolVar(&opts.noIndex, "no-index", false, "Skip generating the index (index.html, or llms.txt with --format markdown)")
	cmd.Flags().StringVar(&opts.themeName, "theme", "", "Theme name (default: built-in 'maestro', or 'default:' from ./themes.yml)")
	cmd.Flags().StringVar(&opts.themesFile, "themes", "", "Path to a themes YAML file (bypasses ./themes.yml auto-discovery)")
	cmd.Flags().BoolVar(&opts.listThemes, "list-themes", false, "List available themes and exit")
	cmd.Flags().StringVar(&opts.layout, "layout", "portrait", "Workflow diagram orientation: portrait or landscape")
	cmd.Flags().StringVar(&opts.format, "format", "html", "Output format: html, mermaid, markdown or mcp")
	return cmd
}

func loadThemes(cmd *cobra.Command, opts *viewOptions) (*theme.Registry, error) {
	r, err := theme.LoadBuiltin()
	if err != nil {
		return nil, err
	}
	switch {
	case opts.themesFile != "":
		if err := r.MergeFile(opts.themesFile); err != nil {
			return nil, err
		}
	default:
		if _, statErr := os.Stat(defaultThemesFile); statErr == nil {
			if err := r.MergeFile(defaultThemesFile); err != nil {
				return nil, err
			}
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return nil, statErr
		}
	}
	for _, w := range r.Audit() {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning:", linter.EscapeControl(w.String()))
	}
	return r, nil
}

func runListThemes(cmd *cobra.Command, opts *viewOptions) error {
	r, err := loadThemes(cmd, opts)
	if err != nil {
		return err
	}
	for _, name := range r.List() {
		marker := ""
		if name == r.Default {
			marker = " (default)"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s%s\n", linter.EscapeControl(name), marker)
	}
	return nil
}

// Output formats accepted by `view --format`.
const (
	formatHTML     = "html"
	formatMermaid  = "mermaid"
	formatMarkdown = "markdown"
	formatMCP      = "mcp"
)

func runView(cmd *cobra.Command, path string, opts *viewOptions) error {
	format, err := parseFormat(opts.format)
	if err != nil {
		return err
	}

	doc, err := parser.ParseFile(path)
	if err != nil {
		return fmt.Errorf("failed to parse %s: %w", path, err)
	}

	workflows, err := selectWorkflows(doc, opts.workflowID)
	if err != nil {
		return err
	}
	if len(workflows) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: no workflows found in %s\n", path)
		return nil
	}

	switch format {
	case formatMermaid:
		warnIgnoredFlags(cmd, format, "theme", "themes", "layout", "no-index")
		return writeTextFiles(cmd, workflows, opts.output, ".mmd", mermaidgen.Generate)
	case formatMarkdown:
		warnIgnoredFlags(cmd, format, "theme", "themes", "layout")
		return writeMarkdown(cmd, doc, workflows, opts, viewSources(cmd, doc, filepath.Dir(path)))
	case formatMCP:
		warnIgnoredFlags(cmd, format, "theme", "themes", "layout", "no-index")
		return writeMCPTools(cmd, doc, workflows, path, opts.output)
	}
	return writeHTML(cmd, doc, workflows, opts, viewSources(cmd, doc, filepath.Dir(path)))
}

// viewSources loads the local OpenAPI sources so each page can show its
// steps' HTTP method and path. A source that does not load only costs
// those lines, so it is a warning, never a failure; remote URLs are not
// fetched (view has no --allow-remote).
func viewSources(cmd *cobra.Command, doc *model.ArazzoDocument, basePath string) map[string]*oasresolver.Source {
	sources := make(map[string]*oasresolver.Source, len(doc.SourceDescriptions))
	for _, r := range oasresolver.LoadAll(cmd.Context(), doc.SourceDescriptions, basePath, oasresolver.RemoteOptions{}) {
		if r.Err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: source %q not loaded, its steps render without their HTTP method and path: %s\n", r.Name, linter.EscapeControl(r.Err.Error()))
			continue
		}
		sources[r.Name] = r.Source
	}
	return sources
}

// writeHTML renders the themed Blueprint pages plus the index.
func writeHTML(cmd *cobra.Command, doc *model.ArazzoDocument, workflows []model.Workflow, opts *viewOptions, sources map[string]*oasresolver.Source) error {
	layout, err := parseLayout(opts.layout)
	if err != nil {
		return err
	}
	registry, err := loadThemes(cmd, opts)
	if err != nil {
		return err
	}
	selected, err := registry.Resolve(opts.themeName)
	if err != nil {
		return errors.New(linter.EscapeControl(err.Error()))
	}

	for _, wf := range workflows {
		out, err := renderer.WriteWorkflow(wf, opts.output, selected, layout, sources)
		if err != nil {
			return fmt.Errorf("failed to write workflow %q: %w", wf.WorkflowID, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", linter.EscapeControl(out))
	}

	if !opts.noIndex && opts.workflowID == "" {
		out, err := renderer.WriteIndex(doc, opts.output, selected)
		if err != nil {
			return fmt.Errorf("failed to write index: %w", err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", linter.EscapeControl(out))
	}
	return nil
}

func warnIgnoredFlags(cmd *cobra.Command, format string, names ...string) {
	for _, name := range names {
		if cmd.Flags().Changed(name) {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: --%s is ignored with --format %s\n", name, format)
		}
	}
}

// writeMarkdown writes one Markdown file per workflow plus the llms.txt
// index, which, like index.html, needs the whole document.
func writeMarkdown(cmd *cobra.Command, doc *model.ArazzoDocument, workflows []model.Workflow, opts *viewOptions, sources map[string]*oasresolver.Source) error {
	err := writeTextFiles(cmd, workflows, opts.output, ".md", func(wf model.Workflow) string {
		return mdgen.Generate(wf, sources)
	})
	if err != nil || opts.noIndex || opts.workflowID != "" {
		return err
	}
	index, err := mdgen.GenerateIndex(doc)
	if err != nil {
		return fmt.Errorf("failed to write llms.txt: %w", err)
	}
	out := filepath.Join(opts.output, "llms.txt")
	if err := os.WriteFile(out, []byte(index), 0o644); err != nil {
		return fmt.Errorf("failed to write llms.txt: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", linter.EscapeControl(out))
	return nil
}

// writeMCPTools writes the selected workflows as one MCP tools/list
// file named after the document.
func writeMCPTools(cmd *cobra.Command, doc *model.ArazzoDocument, workflows []model.Workflow, path, outputDir string) error {
	content, warnings, err := mcpgen.Generate(doc, workflows)
	for _, w := range warnings {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning:", w)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outputDir, 0o750); err != nil {
		return err
	}
	out := filepath.Join(outputDir, arazzoBaseName(path)+".mcp-tools.json")
	if err := os.WriteFile(out, content, 0o644); err != nil {
		return fmt.Errorf("failed to write MCP tools: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", linter.EscapeControl(out))
	return nil
}

// writeTextFiles writes one generated file per workflow (Mermaid or
// Markdown). These formats are theme-agnostic, so --theme / --layout do
// not apply.
func writeTextFiles(cmd *cobra.Command, workflows []model.Workflow, outputDir, ext string, generate func(model.Workflow) string) error {
	if err := os.MkdirAll(outputDir, 0o750); err != nil {
		return err
	}
	for _, wf := range workflows {
		name, err := wf.FileName(ext)
		if err != nil {
			return err
		}
		content := generate(wf)
		if len(content) > renderer.MaxOutputBytes {
			return fmt.Errorf("failed to write workflow %q: output is %d bytes, over the %d-byte limit", wf.WorkflowID, len(content), renderer.MaxOutputBytes)
		}
		out := filepath.Join(outputDir, name)
		if err := os.WriteFile(out, []byte(content), 0o644); err != nil {
			return fmt.Errorf("failed to write workflow %q: %w", wf.WorkflowID, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", linter.EscapeControl(out))
	}
	return nil
}

func parseLayout(name string) (renderer.Layout, error) {
	switch name {
	case "", string(renderer.LayoutPortrait):
		return renderer.LayoutPortrait, nil
	case string(renderer.LayoutLandscape):
		return renderer.LayoutLandscape, nil
	default:
		return "", fmt.Errorf("invalid --layout %q: want portrait or landscape", name)
	}
}

func parseFormat(name string) (string, error) {
	switch name {
	case "", formatHTML:
		return formatHTML, nil
	case formatMermaid, formatMarkdown, formatMCP:
		return name, nil
	default:
		return "", fmt.Errorf("invalid --format %q: want html, mermaid, markdown or mcp", name)
	}
}

func availableWorkflows(doc *model.ArazzoDocument) string {
	if doc == nil || len(doc.Workflows) == 0 {
		return "<none>"
	}
	names := make([]string, 0, len(doc.Workflows))
	for _, w := range doc.Workflows {
		names = append(names, linter.EscapeControl(w.WorkflowID))
	}
	return strings.Join(names, ", ")
}
