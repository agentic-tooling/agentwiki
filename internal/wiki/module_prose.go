package wiki

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

type ProseDiscard struct {
	Page   string `json:"page"`
	Reason string `json:"reason"`
}

var (
	moduleHeading = regexp.MustCompile(`^(#{1,2})([ \t]|$)`)
	setextHeading = regexp.MustCompile(`^(=+|-+)$`)
	htmlHeading   = regexp.MustCompile(`(?i)<h[12](?:[\s>/])`)
	listMarker    = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)])[ \t]+`)
)

const moduleContract = "Write a brief AgentWiki module overview as a Markdown fragment. Use only the evidence below. Cite every material claim as `file.ext:START-END`. Never cite files outside the module or invent facts. Return only the fragment, without a wrapping code fence or level 1 or 2 headings.\n"

func modulePrompt(idx index.Loaded, module modules.Module, limit int) (string, bool, error) {
	// Keep room for compact verifier feedback on the same capped prompt.
	budget := limit - min(512, limit/4)
	summary, _, _ := strings.Cut(strings.TrimSpace(idx.Repo.ReadmeSummary), "\n")
	prefix := moduleContract + "\nRequested page: " + module.Page + "\nRepository summary: "
	headings := []string{"\n\nFiles:\n", "\n\nImports:\n", "\n\nRoutes:\n", "\n\nSymbols TSV:\nname\tkind\tfile\tstart\tend\n"}
	free := budget - len(prefix) - len(strings.Join(headings, ""))
	if free <= 0 {
		return "", false, fmt.Errorf("modules.max_prompt_bytes is too small for %s's evidence prompt", module.Page)
	}
	var files, imports, routes []string
	owned := make(map[string]bool, len(module.Files))
	for _, file := range module.Files {
		if file.SecretLike || file.Kind == index.FileKindSecretLike || index.KnownEmptyFile(file) {
			continue
		}
		owned[file.Path] = true
		files = append(files, fmt.Sprintf("- %s\t%s\t%s\t%d lines\n", file.Path, file.Kind, file.Language, file.Lines))
	}
	for _, item := range idx.Imports {
		if owned[item.File] {
			imports = append(imports, fmt.Sprintf("- %s imports %s\n", item.File, item.Target))
		}
	}
	for _, route := range module.Routes {
		if owned[route.File] {
			routes = append(routes, fmt.Sprintf("- %s %s handled in %s:%d\n", route.Method, route.Path, route.File, route.StartLine))
		}
	}
	var symbols, exported []index.SymbolRecord
	for _, symbol := range module.Symbols {
		if owned[symbol.File] {
			symbols = append(symbols, symbol)
			if symbol.Exported {
				exported = append(exported, symbol)
			}
		}
	}
	symbolRows := func(records []index.SymbolRecord) []string {
		_, rows, _ := strings.Cut(render.SymbolTSV(index.Loaded{Symbols: records}), "\n")
		lines := strings.SplitAfter(rows, "\n")
		return lines[:len(lines)-1]
	}
	rows := symbolRows(symbols)
	trimmedSummary := clipUTF8(summary, free/4)
	free -= len(trimmedSummary)
	truncated := trimmedSummary != summary
	if len(strings.Join(files, ""))+len(strings.Join(imports, ""))+len(strings.Join(routes, ""))+len(strings.Join(rows, "")) > free {
		rows = symbolRows(exported)
		truncated = true
	}
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString(trimmedSummary)
	for i, section := range [][]string{files, imports, routes, rows} {
		b.WriteString(headings[i])
		for _, row := range section {
			if len(row) > free {
				truncated = true
				break
			}
			b.WriteString(row)
			free -= len(row)
		}
	}
	return b.String(), truncated, nil
}

func clipUTF8(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func validateModuleFragment(markdown string, module modules.Module, idx index.Loaded, knownPages map[string]struct{}) error {
	owned := make(map[string]bool, len(module.Files))
	for _, file := range module.Files {
		owned[file.Path] = true
	}
	for _, citation := range verify.ParseMarkdown(module.Page, []byte(markdown)) {
		if !owned[citation.File] {
			return errors.New("module overview cites a file outside its module")
		}
	}
	if err := validateHarnessMarkdown(module.Page, markdown, idx); err != nil {
		return err
	}
	previous := ""
	for _, line := range strings.Split(markdown, "\n") {
		line = stripMarkdownContainerMarkers(line)
		if moduleHeading.MatchString(line) || htmlHeading.MatchString(line) || (previous != "" && setextHeading.MatchString(line)) {
			return errors.New("module overview contains a level 1 or 2 heading")
		}
		previous = line
	}
	return verify.ValidatePageLinks(module.Page, []byte(markdown), knownPages)
}

func stripMarkdownContainerMarkers(line string) string {
	line = strings.TrimSpace(line)
	for {
		if stripped, ok := strings.CutPrefix(line, ">"); ok {
			line = strings.TrimSpace(stripped)
		} else if marker := listMarker.FindString(line); marker != "" {
			line = line[len(marker):]
		} else {
			return line
		}
	}
}

func generateModuleProse(ctx context.Context, opts candidateOptions, module modules.Module, inputHash string) (*update.ModuleProse, *harnessAudit, error) {
	limit := min(opts.Config.ResolvedModules().MaxPromptBytes, harness.MaxPromptArgBytes)
	prompt, truncated, err := modulePrompt(opts.Index, module, limit)
	if err != nil {
		return nil, nil, err
	}
	request := harness.RunRequest{
		RepoRoot: opts.Root, WorkDir: opts.BaseDir, IndexDir: opts.IndexDir, Page: module.Page,
		Prompt: prompt, PromptTruncated: truncated, Model: opts.Model, Timeout: harness.DefaultTimeout(opts.Timeout),
	}
	result, audit, err := runHarnessWithRepair(ctx, opts.Harness, request, func(markdown string) error {
		return validateModuleFragment(markdown, module, opts.Index, opts.KnownPages)
	}, limit)
	prose := &update.ModuleProse{InputHash: inputHash, Harness: opts.Harness.Name(), Model: opts.Model, EffectiveModel: result.EffectiveModel}
	if err == nil {
		prose.Markdown = strings.TrimSpace(result.Markdown)
		return prose, audit, nil
	}
	var invalid *invalidHarnessMarkdown
	if !errors.As(err, &invalid) {
		return nil, audit, fmt.Errorf("%s: %w", module.Page, err)
	}
	prose.Discarded = invalid.Error()
	audit.attempts[len(audit.attempts)-1].request.ProseDiscarded = true
	return prose, audit, nil
}
