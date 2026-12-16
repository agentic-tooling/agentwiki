package verify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/markup"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/secrets"
)

type Options struct {
	Root   string
	Config config.Config
}

type Report struct {
	Command   string     `json:"command"`
	WikiDir   string     `json:"wiki_dir"`
	Pages     int        `json:"pages"`
	Citations []Citation `json:"citations"`
	Errors    []Finding  `json:"errors"`
	Warnings  []Finding  `json:"warnings"`
	OK        bool       `json:"ok"`
	IndexHash string     `json:"index_hash,omitempty"`
}

type Citation struct {
	Page                string `json:"page"`
	Line                int    `json:"line"`
	Raw                 string `json:"raw"`
	File                string `json:"file"`
	StartLine           int    `json:"start_line,omitempty"`
	EndLine             int    `json:"end_line,omitempty"`
	Symbol              string `json:"symbol,omitempty"`
	MismatchedRangeFile string `json:"mismatched_range_file,omitempty"`
	Span                [2]int `json:"-"` // Ranged code span within the unwrapped Markdown.
}

type Finding struct {
	Page     string `json:"page"`
	Line     int    `json:"line"`
	File     string `json:"file"`
	Symbol   string `json:"symbol,omitempty"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// symbolCitationRE captures the leading file, symbol name, and trailing
// backtick span. Only that trailing span can be merged into the symbol citation.
var symbolCitationRE = regexp.MustCompile("`([^`]+)`\\s+—\\s+`([^`]+)`.*?\\((`[^`]+:\\d+-\\d+`)\\)")

// indexPage mirrors update.IndexPage, which verify cannot import.
const indexPage = "index.md"

// Run verifies that every citation in the wiki markdown resolves against the
// index snapshot. It is a pure function of two inputs: the loaded index
// (for example, .agentwiki/index/*) and the generated wiki Markdown pages.
// It never reads a repository SOURCE file — "real source" here means the
// snapshot the index captured at scan time, so citations are verified against
// the index, not the live working tree. To detect that the working tree has
// drifted from the index, run `scan` first (which re-derives the index from
// current source); verify then confirms the wiki still matches that index.
// This also makes the secrets-never-read invariant structural: verify has no
// code path that opens a source file, secret_like or otherwise.
func Run(opts Options) (Report, error) {
	cfg := opts.Config
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	wikiDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir), "wiki")
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir))
	idx, err := index.Load(baseDir)
	if err != nil {
		return Report{}, err
	}

	pages, err := wikiArtifacts(wikiDir)
	if err != nil {
		return Report{}, err
	}
	contents := make(map[string][]byte, len(pages))
	for _, page := range pages {
		if !strings.EqualFold(path.Ext(page), ".md") && !diagram.IsPath(page) {
			contents[page] = nil // Image verification checks presence, not bytes.
			continue
		}
		pagePath := filepath.Join(wikiDir, filepath.FromSlash(page))
		info, err := os.Lstat(pagePath)
		if err != nil {
			return Report{}, fmt.Errorf("read wiki page %s: %w", page, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return Report{}, fmt.Errorf("read wiki page %s: expected a real regular file", page)
		}
		content, err := os.ReadFile(pagePath)
		if err != nil {
			return Report{}, fmt.Errorf("read wiki page %s: %w", page, err)
		}
		contents[page] = content
	}
	report := VerifyPages(path.Join(cfg.WikiDir, "wiki"), idx, contents)
	selection := modules.Select(idx.Snapshot(), modules.OptionsForConfig(cfg))
	report.CheckModuleCitations(selection)
	report.CheckDiagrams(diagram.Build(selection, idx.Imports, cfg.ResolvedDiagrams()), contents)
	return report, nil
}

// CheckModuleCitations enforces each selected module's page evidence boundary.
func (report *Report) CheckModuleCitations(selection modules.Selection) {
	owners := make(map[string]map[string]bool, len(selection.Modules))
	for _, module := range selection.Modules {
		files := make(map[string]bool, len(module.Files))
		for _, file := range module.Files {
			files[file.Path] = true
		}
		owners[module.Page] = files
	}
	for _, citation := range report.Citations {
		if files, selected := owners[citation.Page]; selected && !files[citation.File] {
			report.Errors = append(report.Errors, Finding{
				Page: citation.Page, Line: citation.Line, File: citation.File, Severity: "error",
				Code: "citation_outside_module", Message: "citation references a file outside the module",
			})
		}
	}
	report.OK = len(report.Errors) == 0
}

// VerifyPages checks an in-memory wiki against an index snapshot. Callers use
// it to validate staged replacements together with unchanged current pages.
func VerifyPages(wikiDir string, idx index.Loaded, contents map[string][]byte) Report {
	pages := make([]string, 0, len(contents))
	for page := range contents {
		if strings.EqualFold(path.Ext(page), ".md") {
			pages = append(pages, page)
		}
	}
	sort.Strings(pages)
	report := Report{
		Command:   "verify",
		WikiDir:   wikiDir,
		Pages:     len(pages),
		OK:        true,
		IndexHash: idx.State.IndexHash,
	}

	files := fileRecords(idx.Files)
	symbols := symbolRecords(idx.Symbols)
	known := make(map[string]struct{}, len(pages))
	for page := range contents {
		known[page] = struct{}{}
	}
	for _, page := range pages {
		content := contents[page]
		citations := ParseMarkdown(page, content)
		report.Citations = append(report.Citations, citations...)
		for _, citation := range citations {
			report.checkCitation(citation, files, symbols)
		}
		report.checkLinks(page, content, known)
		report.checkImages(page, content, known)
	}
	report.checkModuleIndex(pages, contents)
	report.OK = len(report.Errors) == 0
	return report
}

// ValidatePageLinks checks links and images in a proposed fragment against the
// wiki paths that will exist once the caller commits its candidates.
func ValidatePageLinks(page string, content []byte, known map[string]struct{}) error {
	var report Report
	report.checkLinks(page, content, known)
	if len(report.Errors) > 0 {
		first := report.Errors[0]
		return fmt.Errorf("%s links to %s: %s", page, first.File, first.Message)
	}
	return ValidatePageImages(page, content, known)
}

// ValidatePageImages checks image references before prose is accepted.
func ValidatePageImages(page string, content []byte, known map[string]struct{}) error {
	var report Report
	report.checkImages(page, content, known)
	if len(report.Errors) > 0 {
		first := report.Errors[0]
		return fmt.Errorf("%s references image %s: %s", page, first.File, first.Message)
	}
	return nil
}

// ModuleLinkTargets returns the module paths referenced by a wiki page.
func ModuleLinkTargets(page string, content []byte) []string {
	var targets []string
	for _, link := range markup.WikiLinks(page, string(content)) {
		if strings.HasPrefix(link.Target, "modules/") {
			targets = append(targets, link.Target)
		}
	}
	return targets
}

// checkLinks reports wiki-internal Markdown links that do not resolve to a
// generated page. Targets are resolved against the linking page's directory.
// Only targets the generator could own are checked: a page embeds README prose
// verbatim, and those links point at repo files verify knows nothing about.
func (report *Report) checkLinks(page string, content []byte, known map[string]struct{}) {
	for i, line := range bytes.Split(content, []byte("\n")) {
		for _, link := range markup.WikiLinks(page, string(line)) {
			if _, ok := known[link.Target]; ok {
				continue
			}
			report.Errors = append(report.Errors, Finding{
				Page: page, Line: i + 1, File: link.Target, Severity: "error", Code: "link_unresolved",
				Message: "wiki-internal link does not resolve to a generated page",
			})
		}
	}
}

// checkModuleIndex proves modules/ and index.md agree. The other direction — a
// module listed in index.md with no page — is already reported as
// link_unresolved.
func (report *Report) checkModuleIndex(pages []string, contents map[string][]byte) {
	var modulePages []string
	for _, page := range pages {
		if strings.HasPrefix(page, "modules/") {
			modulePages = append(modulePages, page)
		}
	}
	if len(modulePages) == 0 {
		return
	}
	indexContent, ok := contents[indexPage]
	if !ok {
		report.Errors = append(report.Errors, Finding{
			Page: modulePages[0], Line: 1, File: indexPage, Severity: "error", Code: "module_index_mismatch",
			Message: "module pages exist but index.md is missing",
		})
		return
	}
	listed := make(map[string]struct{})
	for _, link := range markup.WikiLinks(indexPage, string(indexContent)) {
		listed[link.Target] = struct{}{}
	}
	for _, page := range modulePages {
		if _, ok := listed[page]; ok {
			continue
		}
		report.Errors = append(report.Errors, Finding{
			Page: page, Line: 1, File: page, Severity: "error", Code: "module_index_mismatch",
			Message: "module page is not listed in index.md",
		})
	}
}

// ParseMarkdown extracts citations from a wiki page. Two forms are recognized:
//
//   - The symbol-citation line the renderer emits verbatim:
//     `file` — `Name` kind (`file:start-end`). This is parsed as ONE citation
//     capturing File + Symbol + StartLine + EndLine when the files match. If
//     they differ, the symbol and trailing range are checked separately. Other
//     ranged spans on the same line are always checked independently.
//   - A generic backtick code-span, which is a citation ONLY when it carries a
//     `:start-end` line range (e.g. `file.go:10-20`). Bare spans with no range
//     — import targets, entrypoint/manifest paths, commands, hashes, decorative
//     identifiers — are deliberately NOT citations.
func ParseMarkdown(page string, content []byte) []Citation {
	var citations []Citation
	content = []byte(markup.UnwrapCitations(string(content)))
	lines := bytes.Split(content, []byte("\n"))
	offset := 0
	for i, line := range lines {
		lineNo := i + 1
		covered := make([][2]int, 0)
		for _, match := range symbolCitationRE.FindAllSubmatchIndex(line, -1) {
			fileRaw := string(line[match[2]:match[3]])
			symbol := string(line[match[4]:match[5]])
			rangeRaw := string(line[match[6]+1 : match[7]-1])
			citation, independentRange := parseSymbolCitation(page, lineNo, fileRaw, symbol, rangeRaw)
			citation.Raw = string(line[match[0]:match[1]])
			span := [2]int{offset + match[6], offset + match[7]}
			if citation.MismatchedRangeFile == "" {
				citation.Span = span
			}
			citations = append(citations, citation)
			if independentRange.File != "" {
				independentRange.Span = span
				citations = append(citations, independentRange)
			}
			covered = append(covered, [2]int{match[6], match[7]})
		}
		for _, span := range codeSpans(line) {
			if inCovered(span, covered) {
				continue
			}
			raw := string(line[span[0]:span[1]])
			citation, ok := parseFileCode(page, lineNo, raw[1:len(raw)-1])
			if !ok || citation.StartLine == 0 {
				// Only ranged spans are citations; bare backtick spans are not.
				continue
			}
			citation.Raw = raw
			citation.Span = [2]int{offset + span[0], offset + span[1]}
			citations = append(citations, citation)
		}
		offset += len(line) + 1
	}
	return citations
}

func parseSymbolCitation(page string, line int, fileRaw, symbol, rangeRaw string) (Citation, Citation) {
	// This explicit citation form names literal paths, including spaces and
	// brackets that the generic code-span parser excludes as ambiguous.
	file, validFile := normalizeCitationFile(fileRaw)
	if !validFile {
		file = fileRaw
	}
	citation := Citation{Page: page, Line: line, File: file, Symbol: symbol}
	separator := strings.LastIndexByte(rangeRaw, ':')
	rangePath := rangeRaw[:separator]
	rangeFile, validRangeFile := normalizeCitationFile(rangePath)
	start, end, validRange := parseRange(rangeRaw[separator+1:])
	if validFile && validRangeFile && validRange && file == rangeFile {
		citation.StartLine = start
		citation.EndLine = end
		return citation, Citation{}
	}
	if !validRangeFile || !validRange {
		citation.MismatchedRangeFile = rangePath
		return citation, Citation{}
	}
	citation.MismatchedRangeFile = rangeFile
	return citation, Citation{Page: page, Line: line, Raw: "`" + rangeRaw + "`", File: rangeFile, StartLine: start, EndLine: end}
}

func parseFileCode(page string, line int, raw string) (Citation, bool) {
	file, start, end, ok := parseFileRef(raw)
	if !ok {
		return Citation{}, false
	}
	return Citation{Page: page, Line: line, Raw: "`" + raw + "`", File: file, StartLine: start, EndLine: end}, true
}

func parseFileRef(raw string) (string, int, int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\t\r\n*?{}") || strings.HasPrefix(raw, "/") {
		return "", 0, 0, false
	}
	file := raw
	start, end := 0, 0
	if base, suffix, ok := strings.Cut(raw, ":"); ok {
		parsedStart, parsedEnd, rangeOK := parseRange(suffix)
		if !rangeOK {
			return "", 0, 0, false
		}
		file, start, end = base, parsedStart, parsedEnd
	}
	file, ok := normalizeCitationFile(file)
	return file, start, end, ok
}

func normalizeCitationFile(file string) (string, bool) {
	if file == "" || path.IsAbs(file) || strings.HasPrefix(file, "../") || strings.Contains(file, "/../") || strings.HasSuffix(file, "/..") {
		return "", false
	}
	if strings.Contains(file, "://") || !hasCitationFileName(file) {
		return "", false
	}
	cleaned := path.Clean(strings.TrimPrefix(file, "./"))
	if cleaned == "." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func hasCitationFileName(file string) bool {
	base := path.Base(file)
	if strings.Contains(base, ".") {
		return true
	}
	switch strings.ToLower(base) {
	case "makefile", "justfile", "dockerfile":
		return true
	default:
		return false
	}
}

func parseRange(raw string) (int, int, bool) {
	startRaw, endRaw, ok := strings.Cut(raw, "-")
	if !ok || startRaw == "" || endRaw == "" {
		return 0, 0, false
	}
	start, err := strconv.Atoi(startRaw)
	if err != nil {
		return 0, 0, false
	}
	end, err := strconv.Atoi(endRaw)
	if err != nil {
		return 0, 0, false
	}
	return start, end, true
}

func codeSpans(line []byte) [][2]int {
	var spans [][2]int
	for i := 0; i < len(line); i++ {
		if line[i] != '`' {
			continue
		}
		start := i
		i++
		for i < len(line) && line[i] != '`' {
			i++
		}
		if i < len(line) {
			spans = append(spans, [2]int{start, i + 1})
		}
	}
	return spans
}

func inCovered(span [2]int, covered [][2]int) bool {
	for _, item := range covered {
		if span[0] >= item[0] && span[1] <= item[1] {
			return true
		}
	}
	return false
}

// checkCitation validates a single citation against the index snapshot ONLY.
// It never opens a source file — file existence, line bounds, generated/vendor
// kind, and symbol presence/overlap are all judged against the loaded index
// (files.jsonl / symbols.jsonl). "real source" is therefore the indexed
// snapshot; run `scan` first if you need the index to reflect current source.
//
// Secrets-never-read is enforced structurally (nothing here reads a file) and
// defensively: a citation whose file is a secret_like index record — or whose
// path matches secrets.IsSecretLike even absent from the index — is reported as
// secret_file and no further (line/symbol) information is derived from it.
func (report *Report) checkCitation(citation Citation, files map[string]index.FileRecord, symbols map[string][]index.SymbolRecord) {
	if citation.MismatchedRangeFile != "" {
		report.addError(citation, "symbol_file_mismatch", "the symbol and its line range must name the same valid file")
	}
	record, inIndex := files[citation.File]
	if secrets.IsSecretLike(citation.File) || (inIndex && (record.Kind == index.FileKindSecretLike || record.SecretLike)) {
		report.addError(citation, "secret_file", "citation points to a secret_like file")
		return
	}
	if !inIndex {
		report.addError(citation, "file_missing", "file is not in the index")
		return
	}
	if record.Kind == index.FileKindGenerated || record.Kind == index.FileKindVendor {
		report.addWarning(citation, "unsupported_file_kind", fmt.Sprintf("citation points to %s file", record.Kind))
	}

	if citation.StartLine != 0 {
		switch {
		case index.KnownEmptyFile(record):
			report.addError(citation, "empty_file", "file is empty and cannot support ranged citation evidence")
		case record.Lines == 0:
			report.addWarning(citation, "unknown_line_count", "file line count is unknown in the index; skipping range bounds")
		case !rangeInBounds(citation.StartLine, citation.EndLine, record.Lines):
			report.addError(citation, "range_out_of_bounds", fmt.Sprintf("line range %d-%d is outside 1-%d", citation.StartLine, citation.EndLine, record.Lines))
		}
	}

	if citation.Symbol == "" {
		return
	}
	matching := symbols[citation.File]
	found := false
	overlaps := citation.StartLine == 0
	for _, symbol := range matching {
		if symbol.Name != citation.Symbol {
			continue
		}
		found = true
		if citation.StartLine == 0 || rangesOverlap(citation.StartLine, citation.EndLine, symbol.StartLine, symbol.EndLine) {
			overlaps = true
			break
		}
	}
	if !found {
		report.addError(citation, "symbol_missing", "symbol does not exist in symbols.jsonl for file")
		return
	}
	if !overlaps {
		report.addWarning(citation, "symbol_range_mismatch", "symbol exists but does not overlap cited line range")
	}
}

func rangeInBounds(start, end, lineCount int) bool {
	return start >= 1 && start <= end && end <= lineCount
}

func rangesOverlap(aStart, aEnd, bStart, bEnd int) bool {
	return aStart <= bEnd && bStart <= aEnd
}

func (report *Report) addError(citation Citation, code, message string) {
	report.Errors = append(report.Errors, finding(citation, "error", code, message))
}

func (report *Report) addWarning(citation Citation, code, message string) {
	report.Warnings = append(report.Warnings, finding(citation, "warning", code, message))
}

func finding(citation Citation, severity, code, message string) Finding {
	return Finding{
		Page:     citation.Page,
		Line:     citation.Line,
		File:     citation.File,
		Symbol:   citation.Symbol,
		Severity: severity,
		Code:     code,
		Message:  message,
	}
}

func fileRecords(files []index.FileRecord) map[string]index.FileRecord {
	records := make(map[string]index.FileRecord, len(files))
	for _, file := range files {
		records[file.Path] = file
	}
	return records
}

func symbolRecords(symbols []index.SymbolRecord) map[string][]index.SymbolRecord {
	records := make(map[string][]index.SymbolRecord)
	for _, symbol := range symbols {
		records[symbol.File] = append(records[symbol.File], symbol)
	}
	return records
}

func wikiArtifacts(wikiDir string) ([]string, error) {
	var pages []string
	rootInfo, err := os.Lstat(wikiDir)
	if err != nil {
		return nil, err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return nil, fmt.Errorf("wiki path %s is not a real directory", wikiDir)
	}
	err = filepath.WalkDir(wikiDir, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("wiki path %s is a symlink", absPath)
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(wikiDir, absPath)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			if strings.EqualFold(filepath.Ext(name), ".md") || diagram.IsArtifactPath(name) {
				return fmt.Errorf("wiki path %s is not a regular file", absPath)
			}
			return nil
		}
		pages = append(pages, name)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(pages)
	return pages, nil
}

func (report Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "verify: checked %d citations in %d pages\n", len(report.Citations), report.Pages)
	if len(report.Errors) > 0 {
		b.WriteString("errors:\n")
		for _, finding := range report.Errors {
			fmt.Fprintf(&b, "- %s:%d: %s: %s\n", finding.Page, finding.Line, finding.File, finding.Message)
		}
	}
	if len(report.Warnings) > 0 {
		b.WriteString("warnings:\n")
		for _, finding := range report.Warnings {
			fmt.Fprintf(&b, "- %s:%d: %s: %s\n", finding.Page, finding.Line, finding.File, finding.Message)
		}
	}
	fmt.Fprintf(&b, "verify: %d errors, %d warnings\n", len(report.Errors), len(report.Warnings))
	return b.String()
}

func (report Report) JSON() ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}
