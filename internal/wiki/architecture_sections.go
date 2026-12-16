package wiki

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/secrets"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

const (
	architecturePromptBytes = 24_000
	architectureFileLimit   = 24
	architectureRepairSpace = 1024
	architectureNoEvidence  = "No conclusions from the selected index evidence."
)

type architectureSection struct {
	name string
	task string
}

var architectureSections = [...]architectureSection{
	{"Summary", "Summarize the repository's purpose, main entry points, and relevant configuration."},
	{"Key Components", "Identify major components and their responsibilities from the listed files and symbols."},
	{"Data Flow", "Describe observed routes and dependency direction. Do not infer runtime calls from imports alone."},
	{"Gaps", "Identify important architecture questions the selected index does not answer."},
}

type architectureFile struct {
	record          index.FileRecord
	exportedSymbols []string
	symbols         []string
	imports         []string
	routes          []string
	configs         []string
}

type architecturePrompt struct {
	section   string
	text      string
	files     map[string]index.FileRecord
	truncated bool
}

func indexedArchitectureFiles(idx index.Snapshot) []*architectureFile {
	files := make(map[string]*architectureFile)
	for _, file := range idx.Files {
		if file.Lines <= 0 || file.SecretLike || file.Kind == index.FileKindSecretLike ||
			file.Kind == index.FileKindVendor || file.Kind == index.FileKindGenerated || secrets.IsSecretLike(file.Path) {
			continue
		}
		spans := verify.ParseMarkdown(ArchitecturePage, []byte("`"+file.Path+":1-1`"))
		if len(spans) != 1 || spans[0].File != file.Path {
			continue
		}
		files[file.Path] = &architectureFile{record: file}
	}
	for _, symbol := range idx.Symbols {
		if file := files[symbol.File]; file != nil && symbol.StartLine > 0 && symbol.EndLine >= symbol.StartLine && symbol.EndLine <= file.record.Lines {
			row := fmt.Sprintf("%s %q at lines %d-%d", symbol.Kind, symbol.Name, symbol.StartLine, symbol.EndLine)
			if symbol.Exported {
				file.exportedSymbols = append(file.exportedSymbols, row)
			} else {
				file.symbols = append(file.symbols, row)
			}
		}
	}
	for _, item := range idx.Imports {
		if file := files[item.File]; file != nil {
			file.imports = append(file.imports, fmt.Sprintf("Import %q (%s)", item.Target, item.Kind))
		}
	}
	for _, route := range idx.Routes {
		if file := files[route.File]; file != nil && route.StartLine > 0 && route.StartLine <= file.record.Lines {
			file.routes = append(file.routes, fmt.Sprintf("Route %s %q handled by %q at line %d", route.Method, route.Path, route.Handler, route.StartLine))
		}
	}
	for _, item := range idx.Configs {
		if file := files[item.Path]; file != nil {
			file.configs = append(file.configs, fmt.Sprintf("Configuration kind %q", item.Kind))
		}
	}
	result := make([]*architectureFile, 0, len(files))
	for _, file := range files {
		slices.Sort(file.exportedSymbols)
		slices.Sort(file.symbols)
		file.symbols = append(file.exportedSymbols, file.symbols...)
		slices.Sort(file.imports)
		slices.Sort(file.routes)
		slices.Sort(file.configs)
		result = append(result, file)
	}
	return result
}

func (section architectureSection) rank(file *architectureFile) int {
	switch section.name {
	case "Summary":
		base := strings.ToLower(path.Base(file.record.Path))
		switch {
		case strings.HasPrefix(base, "main."), strings.HasPrefix(base, "index."), len(file.configs) > 0:
			return 0
		case !strings.Contains(file.record.Path, "/"), file.record.Kind == index.FileKindDocs:
			return 1
		}
	case "Key Components":
		if file.record.Kind == index.FileKindSource && len(file.symbols) > 0 {
			return 0
		}
		if len(file.symbols) > 0 {
			return 1
		}
	case "Data Flow":
		if len(file.routes) > 0 {
			return 0
		}
		if len(file.imports) > 0 {
			return 1
		}
	case "Gaps":
		if len(file.configs) > 0 || file.record.Kind == index.FileKindConfig || file.record.Kind == index.FileKindInfra {
			return 0
		}
		if file.record.Kind == index.FileKindTest || file.record.Kind == index.FileKindDocs {
			return 1
		}
	}
	return 2
}

func (section architectureSection) prompt(files []*architectureFile) architecturePrompt {
	ranked := slices.Clone(files)
	slices.SortFunc(ranked, func(a, b *architectureFile) int {
		if diff := section.rank(a) - section.rank(b); diff != 0 {
			return diff
		}
		return strings.Compare(a.record.Path, b.record.Path)
	})
	prompt := architecturePrompt{
		section: section.name, files: make(map[string]index.FileRecord), truncated: len(files) > architectureFileLimit,
	}
	var b strings.Builder
	b.WriteString("Write one section of an AgentWiki architecture page. Return only a Markdown body without headings, preamble, or fenced code blocks.\n")
	b.WriteString("Use only the selected index evidence below. Do not read source files or secrets, and do not guess beyond the evidence.\n")
	b.WriteString("Cite every material claim using a backticked `file:START-END` range within a listed file. Do not use symbol-form citations.\n")
	b.WriteString("If the selected evidence cannot support a conclusion, return exactly: " + architectureNoEvidence + "\n\n")
	b.WriteString("Requested page: architecture.md\nRequested section: " + section.name + "\n\n")
	b.WriteString(section.task + "\n\nSelected index evidence:\n")
	budget := architecturePromptBytes - architectureRepairSpace
	for _, file := range ranked[:min(len(ranked), architectureFileLimit)] {
		row := fmt.Sprintf("- File %q (%s, %s); indexed lines 1-%d\n", file.record.Path, file.record.Kind, file.record.Language, file.record.Lines)
		if b.Len()+len(row) > budget {
			prompt.truncated = true
			continue
		}
		b.WriteString(row)
		prompt.files[file.record.Path] = file.record
		section.writeFacts(file, &b, budget, &prompt.truncated)
	}
	prompt.text = b.String()
	return prompt
}

func (section architectureSection) writeFacts(file *architectureFile, b *strings.Builder, budget int, truncated *bool) {
	write := func(facts []string, count int) {
		if len(facts) > count {
			*truncated = true
		}
		for _, fact := range facts[:min(len(facts), count)] {
			row := "  - " + fact + "\n"
			if b.Len()+len(row) > budget {
				*truncated = true
				continue
			}
			b.WriteString(row)
		}
	}
	switch section.name {
	case "Summary":
		write(file.configs, 3)
		write(file.symbols, 3)
	case "Key Components":
		write(file.symbols, 8)
	case "Data Flow":
		write(file.routes, 6)
		write(file.imports, 8)
	case "Gaps":
		write(file.configs, 4)
	}
}

var architectureHeading = regexp.MustCompile(`(?i)^(?:#{1,6}(?:[ \t]|$))|<h[1-6](?:[\s>/])`)

func architectureSectionPrompts(snapshot index.Snapshot) []architecturePrompt {
	files := indexedArchitectureFiles(snapshot)
	prompts := make([]architecturePrompt, 0, len(architectureSections))
	for _, section := range architectureSections {
		prompts = append(prompts, section.prompt(files))
	}
	return prompts
}

func architecturePromptTexts(prompts []architecturePrompt) []string {
	texts := make([]string, 0, len(prompts))
	for _, prompt := range prompts {
		texts = append(texts, prompt.text)
	}
	return texts
}

// SectionedArchitectureInputHash predicts the same source dependency hash
// generation records for the snapshot, without making a harness request.
func SectionedArchitectureInputHash(snapshot index.Snapshot, harnessName, model string) (string, error) {
	return hashPageInputMaterial(sectionedArchitectureGenerator, harnessName, model, architecturePromptTexts(architectureSectionPrompts(snapshot)))
}

func validateArchitectureSection(markdown string, prompt architecturePrompt, known map[string]struct{}) error {
	body := strings.TrimSpace(markdown)
	if body == architectureNoEvidence {
		return nil
	}
	previous := ""
	for _, line := range strings.Split(body, "\n") {
		line = stripMarkdownContainerMarkers(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			return errors.New("return the section body without fenced code blocks")
		}
		if architectureHeading.MatchString(line) || (previous != "" && setextHeading.MatchString(line)) {
			return errors.New("return the section body without headings")
		}
		previous = line
	}
	citations := verify.ParseMarkdown(ArchitecturePage, []byte(body))
	if len(citations) == 0 {
		return errors.New("cite selected evidence or use the exact no-evidence sentence")
	}
	if len(citations) != len(rangedCitationRE.FindAllStringIndex(body, -1)) {
		return errors.New("every citation must use a valid backticked file and line range")
	}
	for _, citation := range citations {
		if citation.Symbol != "" || citation.StartLine <= 0 ||
			validateCitation(ArchitecturePage, citation, prompt.files, nil) != nil {
			return errors.New("use only ranged citations within the selected files and line bounds")
		}
	}
	if err := verify.ValidatePageLinks(ArchitecturePage, []byte(body), known); err != nil {
		return errors.New("every wiki link and image must point to an available wiki artifact")
	}
	return nil
}

func buildSectionedArchitecture(ctx context.Context, opts candidateOptions, request harness.RunRequest) (PageCandidate, *harnessAudit, error) {
	prompts := architectureSectionPrompts(opts.Index.Snapshot())
	audit := &harnessAudit{}
	var document strings.Builder
	document.WriteString("# Architecture\n")
	selectedFiles := make(map[string]struct{})
	models := make(map[string]struct{})
	for _, prompt := range prompts {
		if err := ctx.Err(); err != nil {
			return PageCandidate{}, audit, err
		}
		for name := range prompt.files {
			selectedFiles[name] = struct{}{}
		}
		body := architectureNoEvidence
		if len(prompt.files) > 0 {
			request.Section = prompt.section
			request.Prompt = prompt.text
			request.PromptTruncated = prompt.truncated
			result, sectionAudit, err := runHarnessWithRepair(ctx, opts.Harness, request, func(markdown string) error {
				return validateArchitectureSection(markdown, prompt, opts.KnownPages)
			}, architecturePromptBytes)
			audit.merge(sectionAudit)
			if err != nil {
				return PageCandidate{}, audit, fmt.Errorf("architecture section %s: %w", prompt.section, err)
			}
			body = strings.TrimSpace(result.Markdown)
			models[result.EffectiveModel] = struct{}{}
		}
		document.WriteString("\n## " + prompt.section + "\n\n" + body + "\n")
	}
	document.WriteString("\n## Evidence\n\n")
	var citations []string
	for _, citation := range verify.ParseMarkdown(ArchitecturePage, []byte(document.String())) {
		citations = append(citations, fmt.Sprintf("`%s:%d-%d`", citation.File, citation.StartLine, citation.EndLine))
	}
	if len(citations) == 0 {
		document.WriteString(architectureNoEvidence + "\n")
	} else {
		slices.Sort(citations)
		for _, citation := range slices.Compact(citations) {
			document.WriteString("- " + citation + "\n")
		}
	}
	markdown := document.String()
	if len(citations) > 0 {
		if err := validateHarnessMarkdown(ArchitecturePage, markdown, opts.Index); err != nil {
			return PageCandidate{}, audit, errors.New("assembled architecture has invalid indexed citations")
		}
	}
	if err := verify.ValidatePageLinks(ArchitecturePage, []byte(markdown), opts.KnownPages); err != nil {
		return PageCandidate{}, audit, errors.New("assembled architecture has invalid wiki links or images")
	}
	effectiveModel := ""
	if len(models) == 1 {
		for model := range models {
			effectiveModel = model
		}
	}
	inputs := append(slices.Clone(architectureInputs), "configs")
	dependency, err := buildPageDependency(opts.Index, ArchitecturePage, "harness",
		sectionedArchitectureGenerator, opts.Harness.Name(), opts.Model, effectiveModel, markdown, inputs, architecturePromptTexts(prompts), false)
	if err != nil {
		return PageCandidate{}, audit, err
	}
	dependency.Files = make([]string, 0, len(selectedFiles))
	for name := range selectedFiles {
		dependency.Files = append(dependency.Files, name)
	}
	slices.Sort(dependency.Files)
	dependency.Symbols = nil
	return PageCandidate{Name: ArchitecturePage, Markdown: markdown, Dependency: dependency}, audit, nil
}
