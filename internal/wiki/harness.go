package wiki

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/harness"
	"github.com/agentic-tooling/personalwiki/internal/index"
	"github.com/agentic-tooling/personalwiki/internal/render"
)

const ArchitecturePage = "architecture.md"

var rangedCitationRE = regexp.MustCompile("`([^`]+):(\\d+)-(\\d+)`")

type HarnessOptions struct {
	Root    string
	Config  config.Config
	DryRun  bool
	Harness harness.Harness
	Timeout time.Duration
}

func GenerateHarness(ctx context.Context, opts HarnessOptions) (GenerateResult, error) {
	if opts.Harness == nil {
		return GenerateResult{}, errors.New("harness is required")
	}
	cfg := opts.Config
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir))
	idx, err := index.Load(baseDir)
	if err != nil {
		return GenerateResult{}, err
	}

	pages := []string{"quickstart.md", "source-map.md", ArchitecturePage}
	if opts.DryRun {
		return GenerateResult{Pages: pages}, nil
	}
	if _, err := GenerateNone(ctx, GenerateOptions{Root: opts.Root, Config: cfg}); err != nil {
		return GenerateResult{}, err
	}

	prompt := ArchitecturePrompt(idx)
	req := harness.RunRequest{
		RepoRoot: opts.Root,
		WorkDir:  baseDir,
		IndexDir: filepath.Join(baseDir, "index"),
		Page:     ArchitecturePage,
		Prompt:   prompt,
		Timeout:  harness.DefaultTimeout(opts.Timeout),
	}
	started := time.Now().UTC()
	result, runErr := opts.Harness.Generate(ctx, req)
	if result.Harness == "" {
		result.Harness = opts.Harness.Name()
	}
	if result.Page == "" {
		result.Page = ArchitecturePage
	}
	if runErr != nil {
		if _, err := harness.WriteRun(baseDir, req, result, runErr, started); err != nil {
			return GenerateResult{}, err
		}
		return GenerateResult{}, fmt.Errorf("%s harness: %w", opts.Harness.Name(), runErr)
	}
	if err := validateHarnessMarkdown(ArchitecturePage, result.Markdown, idx); err != nil {
		if _, writeErr := harness.WriteRun(baseDir, req, result, err, started); writeErr != nil {
			return GenerateResult{}, writeErr
		}
		return GenerateResult{}, err
	}
	if _, err := harness.WriteRun(baseDir, req, result, nil, started); err != nil {
		return GenerateResult{}, err
	}

	wikiDir := filepath.Join(baseDir, "wiki")
	if err := writeWikiPage(wikiDir, ArchitecturePage, result.Markdown); err != nil {
		return GenerateResult{}, err
	}
	return GenerateResult{Pages: pages}, nil
}

func ArchitecturePrompt(idx index.Loaded) string {
	var b strings.Builder
	b.WriteString("You are generating one PersonalWiki page for this repository.\n\n")
	b.WriteString("Hard contract:\n")
	b.WriteString("- Use only the index excerpt in this prompt as your source of truth.\n")
	b.WriteString("- Do NOT read secrets. Do NOT document secret values.\n")
	b.WriteString("- Cite every material claim as `path/to/file.ext:START-END`.\n")
	b.WriteString("- Return ONLY the Markdown for the requested page. No preamble. No code fence.\n")
	b.WriteString("- Include these sections in order: # Architecture, ## Summary, ## Key Components, ## Data Flow, ## Gaps, ## Evidence.\n")
	b.WriteString("- If the index does not prove something, put it under ## Gaps instead of guessing.\n\n")
	b.WriteString("Requested page: architecture.md\n\n")
	b.WriteString("Repository summary:\n")
	if summary := strings.TrimSpace(idx.Repo.ReadmeSummary); summary != "" {
		b.WriteString(summary)
	} else {
		b.WriteString("(none)")
	}
	b.WriteString("\n\nLanguages:\n")
	for _, item := range sortedLanguageLines(idx.Languages) {
		b.WriteString("- ")
		b.WriteString(item)
		b.WriteString("\n")
	}
	b.WriteString("\nFiles:\n")
	for _, file := range idx.Files {
		if file.SecretLike {
			continue
		}
		fmt.Fprintf(&b, "- %s\t%s\t%s\t%d lines\n", file.Path, file.Kind, file.Language, file.Lines)
	}
	b.WriteString("\nSymbols TSV:\n")
	b.WriteString(render.SymbolTSV(idx))
	b.WriteString("\nImports:\n")
	for _, item := range idx.Imports {
		fmt.Fprintf(&b, "- %s imports %s\n", item.File, item.Target)
	}
	b.WriteString("\nRoutes:\n")
	for _, route := range idx.Routes {
		method := route.Method
		if method == "" {
			method = "ANY"
		}
		fmt.Fprintf(&b, "- %s %s handled in %s:%d\n", method, route.Path, route.File, route.StartLine)
	}
	b.WriteString("\nReturn markdown now.\n")
	return b.String()
}

func sortedLanguageLines(languages map[string]int) []string {
	if len(languages) == 0 {
		return []string{"none recorded"}
	}
	keys := make([]string, 0, len(languages))
	for key := range languages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, fmt.Sprintf("%s: %d files", key, languages[key]))
	}
	return lines
}

func validateHarnessMarkdown(page, markdown string, idx index.Loaded) error {
	trimmed := strings.TrimSpace(markdown)
	if trimmed == "" {
		return errors.New("harness returned empty markdown")
	}
	if strings.HasPrefix(trimmed, "```") {
		return errors.New("harness returned fenced markdown instead of raw page markdown")
	}
	matches := rangedCitationRE.FindAllStringSubmatch(trimmed, -1)
	if len(matches) == 0 {
		return errors.New("harness markdown contains no verifiable citations")
	}
	files := make(map[string]index.FileRecord, len(idx.Files))
	for _, file := range idx.Files {
		files[file.Path] = file
	}
	for _, match := range matches {
		file := match[1]
		start, end := atoi(match[2]), atoi(match[3])
		record, ok := files[file]
		if !ok {
			return fmt.Errorf("%s cites %s, which is not in the index", page, file)
		}
		if record.SecretLike {
			return fmt.Errorf("%s cites secret-like file %s", page, file)
		}
		if record.Lines > 0 && (start < 1 || start > end || end > record.Lines) {
			return fmt.Errorf("%s cites %s:%d-%d outside indexed line bounds 1-%d", page, file, start, end, record.Lines)
		}
	}
	return nil
}

func atoi(value string) int {
	n := 0
	for _, ch := range value {
		n = n*10 + int(ch-'0')
	}
	return n
}
