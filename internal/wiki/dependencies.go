package wiki

import (
	"sort"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

const (
	quickstartGenerator            = "quickstart/v2"
	sourceMapGenerator             = "source-map/v1"
	architectureGenerator          = "architecture/v1"
	sectionedArchitectureGenerator = "architecture-sections/v1"
	indexGenerator                 = "index/v3"
	moduleGenerator                = "module/v1"
)

var (
	quickstartInputs   = []string{"files", "git", "languages", "repo", "routes", "state", "symbols"}
	sourceMapInputs    = []string{"configs", "errors", "files", "git", "imports", "languages", "routes", "state", "symbols"}
	architectureInputs = []string{"files", "imports", "languages", "repo", "routes", "symbols"}
	indexInputs        = []string{"files", "git", "imports", "repo", "routes", "state", "symbols"}
	moduleInputs       = []string{"files", "imports", "routes", "symbols"}
)

// GeneratorVersions returns the current generator contract for each managed
// wiki page, including module pages. Callers pass every snapshot whose modules
// matter: the union keeps a newly qualifying directory plannable while a page
// that stopped qualifying stays known long enough to be orphan-deleted.
func GeneratorVersions(snapshots []index.Snapshot, cfg config.Config) map[string]string {
	versions := map[string]string{
		"quickstart.md":     quickstartGenerator,
		"source-map.md":     sourceMapGenerator,
		ArchitecturePage:    architectureGeneratorFor(cfg),
		IndexPage:           indexGenerator,
		diagram.ImportsPath: diagramGenerator,
	}
	for _, snapshot := range snapshots {
		for _, module := range modules.Select(snapshot, ModuleOptions(cfg)).Modules {
			versions[module.Page] = moduleGenerator
			versions[diagram.ModulePath(module.Slug)] = diagramGenerator
		}
	}
	for page := range versions {
		if diagram.IsPath(page) {
			versions[diagram.ImagePath(page, "svg")] = imageGenerator
			versions[diagram.ImagePath(page, "png")] = imageGenerator
		}
	}
	return versions
}

func architectureGeneratorFor(cfg config.Config) string {
	if cfg.ArchitectureStrategy == config.ArchitectureSectioned {
		return sectionedArchitectureGenerator
	}
	return architectureGenerator
}

func buildPageDependency(idx index.Loaded, page, kind, generator, harnessName, model, effectiveModel, markdown string, inputs []string, inputMaterial any, includeSecretFiles bool) (update.PageDependency, error) {
	inputHash, err := hashPageInputs(idx, generator, harnessName, model, inputs, inputMaterial)
	if err != nil {
		return update.PageDependency{}, err
	}
	dependency := update.PageDependency{
		Page:           page,
		Kind:           kind,
		Generator:      generator,
		Harness:        harnessName,
		Model:          model,
		EffectiveModel: effectiveModel,
		IndexHash:      idx.State.IndexHash,
		SourceHead:     index.Head(idx.Git),
		IndexInputs:    append([]string(nil), inputs...),
		Files:          dependencyFiles(idx, inputs, includeSecretFiles),
		Symbols:        dependencySymbols(idx, inputs),
		Citations:      citationDependencies(page, markdown),
		InputHash:      inputHash,
		OutputHash:     update.HashBytes([]byte(markdown)),
	}
	return dependency, nil
}

func hashPageInputs(idx index.Loaded, generator, harnessName, model string, inputs []string, inputMaterial any) (string, error) {
	if inputMaterial != nil {
		return hashPageInputMaterial(generator, harnessName, model, inputMaterial)
	}
	sections := make(map[string]any, len(inputs))
	for _, input := range inputs {
		switch input {
		case "configs":
			sections[input] = idx.Configs
		case "errors":
			sections[input] = idx.Errors
		case "files":
			sections[input] = idx.Files
		case "git":
			sections[input] = idx.Git
		case "imports":
			sections[input] = idx.Imports
		case "languages":
			sections[input] = idx.Languages
		case "repo":
			sections[input] = idx.Repo
		case "routes":
			sections[input] = idx.Routes
		case "state":
			sections[input] = struct {
				IndexHash string `json:"index_hash"`
			}{IndexHash: idx.State.IndexHash}
		case "symbols":
			sections[input] = idx.Symbols
		}
	}
	return update.HashJSON(struct {
		Generator string         `json:"generator"`
		Harness   string         `json:"harness,omitempty"`
		Model     string         `json:"model,omitempty"`
		Sections  map[string]any `json:"sections"`
	}{Generator: generator, Harness: harnessName, Model: model, Sections: sections})
}

func hashPageInputMaterial(generator, harnessName, model string, material any) (string, error) {
	return update.HashJSON(struct {
		Generator string `json:"generator"`
		Harness   string `json:"harness,omitempty"`
		Model     string `json:"model,omitempty"`
		Input     any    `json:"input"`
	}{Generator: generator, Harness: harnessName, Model: model, Input: material})
}

func dependencyFiles(idx index.Loaded, inputs []string, includeSecretFiles bool) []string {
	selected := make(map[string]struct{})
	for _, input := range inputs {
		switch input {
		case "files":
			for _, record := range idx.Files {
				if record.SecretLike && !includeSecretFiles {
					continue
				}
				selected[record.Path] = struct{}{}
			}
		case "symbols":
			for _, record := range idx.Symbols {
				selected[record.File] = struct{}{}
			}
		case "imports":
			for _, record := range idx.Imports {
				selected[record.File] = struct{}{}
			}
		case "routes":
			for _, record := range idx.Routes {
				selected[record.File] = struct{}{}
			}
		case "configs":
			for _, record := range idx.Configs {
				selected[record.Path] = struct{}{}
			}
		case "errors":
			for _, record := range idx.Errors {
				if record.File != "" {
					selected[record.File] = struct{}{}
				}
			}
		}
	}
	files := make([]string, 0, len(selected))
	for file := range selected {
		files = append(files, file)
	}
	sort.Strings(files)
	return files
}

func dependencySymbols(idx index.Loaded, inputs []string) []update.SymbolDependency {
	if !containsString(inputs, "symbols") {
		return nil
	}
	symbols := make([]update.SymbolDependency, 0, len(idx.Symbols))
	for _, symbol := range idx.Symbols {
		symbols = append(symbols, update.SymbolDependency{File: symbol.File, Name: symbol.Name})
	}
	sort.Slice(symbols, func(i, j int) bool {
		if symbols[i].File != symbols[j].File {
			return symbols[i].File < symbols[j].File
		}
		return symbols[i].Name < symbols[j].Name
	})
	return symbols
}

func citationDependencies(page, markdown string) []update.CitationDependency {
	citations := verify.ParseMarkdown(page, []byte(markdown))
	result := make([]update.CitationDependency, 0, len(citations))
	for _, citation := range citations {
		result = append(result, update.CitationDependency{
			File:      citation.File,
			Symbol:    citation.Symbol,
			StartLine: citation.StartLine,
			EndLine:   citation.EndLine,
		})
	}
	return result
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
