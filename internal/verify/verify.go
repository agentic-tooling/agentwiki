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

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/index"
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
	Page      string `json:"page"`
	Line      int    `json:"line"`
	Raw       string `json:"raw"`
	File      string `json:"file"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	Symbol    string `json:"symbol,omitempty"`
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

var symbolCitationRE = regexp.MustCompile("`([^`]+)`\\s+—\\s+`([^`]+)`")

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

	pages, err := markdownPages(wikiDir)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		Command:   "verify",
		WikiDir:   path.Join(cfg.WikiDir, "wiki"),
		Pages:     len(pages),
		OK:        true,
		IndexHash: idx.State.IndexHash,
	}

	files := fileRecords(idx.Files)
	symbols := symbolRecords(idx.Symbols)
	for _, page := range pages {
		content, err := os.ReadFile(filepath.Join(wikiDir, filepath.FromSlash(page)))
		if err != nil {
			return Report{}, fmt.Errorf("read wiki page %s: %w", page, err)
		}
		citations := ParseMarkdown(page, content)
		report.Citations = append(report.Citations, citations...)
		for _, citation := range citations {
			report.checkCitation(opts.Root, citation, files, symbols)
		}
	}
	report.OK = len(report.Errors) == 0
	return report, nil
}

func ParseMarkdown(page string, content []byte) []Citation {
	var citations []Citation
	lines := bytes.Split(content, []byte("\n"))
	for i, line := range lines {
		lineNo := i + 1
		covered := make([][2]int, 0)
		for _, match := range symbolCitationRE.FindAllSubmatchIndex(line, -1) {
			fileRaw := string(line[match[2]:match[3]])
			symbol := string(line[match[4]:match[5]])
			if citation, ok := parseFileCode(page, lineNo, fileRaw); ok && symbol != "" {
				citation.Symbol = symbol
				citation.Raw = string(line[match[0]:match[1]])
				citations = append(citations, citation)
				covered = append(covered, [2]int{match[0], match[1]})
			}
		}
		for _, span := range codeSpans(line) {
			if inCovered(span, covered) {
				continue
			}
			raw := string(line[span[0]:span[1]])
			if citation, ok := parseFileCode(page, lineNo, raw[1:len(raw)-1]); ok {
				citation.Raw = raw
				citations = append(citations, citation)
			}
		}
	}
	return citations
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
	if raw == "" || strings.ContainsAny(raw, " \t\r\n*?[]{}") || strings.HasPrefix(raw, "/") {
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
	if file == "" || strings.HasPrefix(file, "../") || strings.Contains(file, "/../") || strings.HasSuffix(file, "/..") {
		return "", 0, 0, false
	}
	if strings.Contains(file, "://") || !hasCitationFileName(file) {
		return "", 0, 0, false
	}
	cleaned := path.Clean(strings.TrimPrefix(file, "./"))
	if cleaned == "." || strings.HasPrefix(cleaned, "../") {
		return "", 0, 0, false
	}
	return cleaned, start, end, true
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

func (report *Report) checkCitation(root string, citation Citation, files map[string]index.FileRecord, symbols map[string][]index.SymbolRecord) {
	absPath := filepath.Join(root, filepath.FromSlash(citation.File))
	lineCount, err := countLines(absPath)
	if err != nil {
		report.addError(citation, "file_missing", "file does not exist")
	} else if citation.StartLine != 0 && !rangeInBounds(citation.StartLine, citation.EndLine, lineCount) {
		report.addError(citation, "range_out_of_bounds", fmt.Sprintf("line range %d-%d is outside 1-%d", citation.StartLine, citation.EndLine, lineCount))
	}

	if record, ok := files[citation.File]; ok && (record.Kind == index.FileKindGenerated || record.Kind == index.FileKindVendor) {
		report.addWarning(citation, "unsupported_file_kind", fmt.Sprintf("citation points to %s file", record.Kind))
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

func countLines(absPath string) (int, error) {
	content, err := os.ReadFile(absPath)
	if err != nil {
		return 0, err
	}
	if len(content) == 0 {
		return 0, nil
	}
	count := bytes.Count(content, []byte("\n"))
	if !bytes.HasSuffix(content, []byte("\n")) {
		count++
	}
	return count, nil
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

func markdownPages(wikiDir string) ([]string, error) {
	var pages []string
	err := filepath.WalkDir(wikiDir, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if strings.ToLower(filepath.Ext(entry.Name())) != ".md" {
			return nil
		}
		rel, err := filepath.Rel(wikiDir, absPath)
		if err != nil {
			return err
		}
		pages = append(pages, filepath.ToSlash(rel))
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
