package wiki

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/secrets"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

const ArchitecturePage = "architecture.md"

var rangedCitationRE = regexp.MustCompile("`([^`]+):(\\d+)-(\\d+)`")

type HarnessOptions struct {
	Root         string
	Config       config.Config
	DryRun       bool
	PagesPattern string
	Harness      harness.Harness
	Model        string
	Timeout      time.Duration
	Render       RenderOptions
	Snapshot     *index.Snapshot
}

func GenerateHarness(ctx context.Context, opts HarnessOptions) (GenerateResult, error) {
	if opts.Harness == nil {
		return GenerateResult{}, errors.New("harness is required")
	}
	return generateWiki(ctx, GenerateOptions{Root: opts.Root, Config: opts.Config, DryRun: opts.DryRun, PagesPattern: opts.PagesPattern, Render: opts.Render, Snapshot: opts.Snapshot}, opts.Harness, opts.Model, opts.Timeout)
}

func ArchitecturePrompt(idx index.Loaded) string {
	var b strings.Builder
	b.WriteString("You are generating one AgentWiki page for this repository.\n\n")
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
		if file.SecretLike || index.KnownEmptyFile(file) {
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

// validateHarnessMarkdown gates a harness page before it is written. It is a
// SUPERSET of what internal/verify checks: it parses the same citation grammar
// (both bare ranged `file:start-end` spans and the renderer's symbol-citation
// form) via verify.ParseMarkdown, then applies verify's error-level checks
// (secret file, file-not-in-index, out-of-bounds range, missing symbol). If this
// passes, verify.Run cannot report an error on the page.
//
// Fail-closed range parsing: verify silently IGNORES a citation whose line
// numbers do not parse (e.g. an overflowing 20-digit number wrapping into range),
// which would let a fabricated span slip past both verify and a naive validator.
// So before delegating to verify's parser this rejects any ranged-citation span
// whose numbers are not valid ints — the page is rejected, not skipped.
func validateHarnessMarkdown(page, markdown string, idx index.Loaded) error {
	trimmed := strings.TrimSpace(markdown)
	if trimmed == "" {
		return errors.New("harness returned empty markdown")
	}
	if strings.HasPrefix(trimmed, "```") {
		return errors.New("harness returned fenced markdown instead of raw page markdown")
	}
	if err := rejectUnparseableRanges(page, trimmed); err != nil {
		return err
	}
	citations := verify.ParseMarkdown(page, []byte(trimmed))
	if len(citations) == 0 {
		return errors.New("harness markdown contains no verifiable citations")
	}
	files := make(map[string]index.FileRecord, len(idx.Files))
	for _, file := range idx.Files {
		files[file.Path] = file
	}
	symbols := make(map[string][]index.SymbolRecord)
	for _, symbol := range idx.Symbols {
		symbols[symbol.File] = append(symbols[symbol.File], symbol)
	}
	for _, citation := range citations {
		if err := validateCitation(page, citation, files, symbols); err != nil {
			return err
		}
	}
	return nil
}

// rejectUnparseableRanges fails closed on any `file:start-end` span whose numbers
// are not valid ints (overflow, garbage), mirroring finding #1: verify would drop
// such a span silently, so the validator must reject the whole page here.
func rejectUnparseableRanges(page, markdown string) error {
	for _, match := range rangedCitationRE.FindAllStringSubmatch(markdown, -1) {
		if _, err := strconv.Atoi(match[2]); err != nil {
			return fmt.Errorf("%s cites %s with unparseable start line %q", page, match[1], match[2])
		}
		if _, err := strconv.Atoi(match[3]); err != nil {
			return fmt.Errorf("%s cites %s with unparseable end line %q", page, match[1], match[3])
		}
	}
	return nil
}

// validateCitation mirrors the ERROR-level checks in verify.checkCitation so the
// validator stays a superset (verify's warnings — generated/vendor kind, unknown
// line count, symbol range mismatch — are intentionally not rejections here).
func validateCitation(page string, citation verify.Citation, files map[string]index.FileRecord, symbols map[string][]index.SymbolRecord) error {
	if citation.MismatchedRangeFile != "" {
		return fmt.Errorf("%s symbol citation and its line range must name the same valid file", page)
	}
	record, inIndex := files[citation.File]
	if secrets.IsSecretLike(citation.File) || (inIndex && (record.Kind == index.FileKindSecretLike || record.SecretLike)) {
		return fmt.Errorf("%s cites secret-like file %s", page, citation.File)
	}
	if !inIndex {
		return fmt.Errorf("%s cites %s, which is not in the index", page, citation.File)
	}
	if citation.StartLine != 0 {
		if index.KnownEmptyFile(record) {
			return fmt.Errorf("%s cites %s:%d-%d, but %s is empty and cannot support ranged citation evidence; replace or omit the unsupported claim", page, citation.File, citation.StartLine, citation.EndLine, citation.File)
		}
		if record.Lines > 0 && (citation.StartLine < 1 || citation.StartLine > citation.EndLine || citation.EndLine > record.Lines) {
			return fmt.Errorf("%s cites %s:%d-%d outside indexed line bounds 1-%d", page, citation.File, citation.StartLine, citation.EndLine, record.Lines)
		}
	}
	if citation.Symbol != "" {
		found := false
		for _, symbol := range symbols[citation.File] {
			if symbol.Name == citation.Symbol {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s cites symbol %q, which is not in the index for %s", page, citation.Symbol, citation.File)
		}
	}
	return nil
}
