package wiki

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/buildinfo"
	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

const IndexPage = update.IndexPage

// ModuleOptions resolves the modules.* config block, treating an unset
// (zero) threshold as "use the default" so older config files keep working.
func ModuleOptions(cfg config.Config) modules.Options {
	defaults := config.Default().Modules
	resolved := cfg.Modules
	if resolved.MinSymbols == 0 {
		resolved.MinSymbols = defaults.MinSymbols
	}
	if resolved.MaxDepth == 0 {
		resolved.MaxDepth = defaults.MaxDepth
	}
	if resolved.MaxPages == 0 {
		resolved.MaxPages = defaults.MaxPages
	}
	return modules.Options{
		MinSymbols:        resolved.MinSymbols,
		MaxDepth:          resolved.MaxDepth,
		MaxPages:          resolved.MaxPages,
		IncludeUnexported: resolved.IncludeUnexported,
	}
}

func pageOptions(cfg config.Config, version string, hasArchitecture bool) render.PageOptions {
	if version == "" {
		version = buildinfo.Resolve().Version
	}
	return render.PageOptions{
		IncludeUnexported: cfg.Modules.IncludeUnexported,
		HasArchitecture:   hasArchitecture,
		Version:           version,
	}
}

// buildModulePages renders index.md plus one page per module, with the matching
// dependency records.
func buildModulePages(idx index.Loaded, selection modules.Selection, opts render.PageOptions) (map[string]string, []update.PageDependency, error) {
	pages := map[string]string{IndexPage: render.IndexMarkdown(idx, selection, opts)}
	indexDependency, err := buildPageDependency(idx, IndexPage, update.KindIndex, indexGenerator, "", "", "", pages[IndexPage], indexInputs, nil, true)
	if err != nil {
		return nil, nil, err
	}
	dependencies := []update.PageDependency{indexDependency}
	for _, module := range selection.Modules {
		markdown := render.ModuleMarkdown(idx, module, selection, opts)
		pages[module.Page] = markdown
		dependency, err := buildModuleDependency(idx, module, markdown)
		if err != nil {
			return nil, nil, err
		}
		dependencies = append(dependencies, dependency)
	}
	return pages, dependencies, nil
}

// buildModuleDependency narrows the generic page dependency to the module's own
// records, which is what gives update its per-module cost.
func buildModuleDependency(idx index.Loaded, module modules.Module, markdown string) (update.PageDependency, error) {
	dependency, err := buildPageDependency(idx, module.Page, update.KindModule, moduleGenerator, "", "", "", markdown, moduleInputs, module, true)
	if err != nil {
		return update.PageDependency{}, err
	}
	dependency.Files = module.FilePaths()
	dependency.Symbols = make([]update.SymbolDependency, 0, len(module.Symbols))
	for _, symbol := range module.Symbols {
		dependency.Symbols = append(dependency.Symbols, update.SymbolDependency{File: symbol.File, Name: symbol.Name})
	}
	return dependency, nil
}

// orphanModulePages lists module pages present in the wiki that the current
// selection no longer produces. Leaving them would break the index.md and
// modules/ agreement that verify --strict enforces.
func orphanModulePages(present []string, selection modules.Selection) []string {
	expected := make(map[string]struct{}, len(selection.Modules))
	for _, page := range selection.Pages() {
		expected[page] = struct{}{}
	}
	var orphans []string
	for _, page := range present {
		if !strings.HasPrefix(page, "modules/") {
			continue
		}
		if _, ok := expected[page]; !ok {
			orphans = append(orphans, page)
		}
	}
	sort.Strings(orphans)
	return orphans
}

// existingWikiPages lists the Markdown pages already on disk, relative to the
// wiki directory.
func existingWikiPages(wikiDir string) ([]string, error) {
	var pages []string
	err := filepath.WalkDir(wikiDir, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(wikiDir, file)
		if err != nil {
			return err
		}
		pages = append(pages, filepath.ToSlash(rel))
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sort.Strings(pages)
	return pages, nil
}

func architectureExists(baseDir string) bool {
	info, err := os.Lstat(filepath.Join(baseDir, "wiki", ArchitecturePage))
	return err == nil && info.Mode().IsRegular()
}

func isModulePage(page string) bool {
	return path.Dir(page) == "modules" && strings.HasSuffix(page, ".md")
}

// removeStrings returns values without any member of drop, preserving order.
func removeStrings(values, drop []string) []string {
	if len(drop) == 0 {
		return values
	}
	excluded := make(map[string]struct{}, len(drop))
	for _, value := range drop {
		excluded[value] = struct{}{}
	}
	kept := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := excluded[value]; ok {
			continue
		}
		kept = append(kept, value)
	}
	return kept
}
