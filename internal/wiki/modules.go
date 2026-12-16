package wiki

import (
	"fmt"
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
func buildModulePages(idx index.Loaded, selection modules.Selection, moduleOpts modules.Options, opts render.PageOptions) (map[string]string, []update.PageDependency, error) {
	pages := map[string]string{IndexPage: render.IndexMarkdown(idx, selection, opts)}
	indexDependency, err := buildIndexDependency(idx, moduleOpts, pages[IndexPage])
	if err != nil {
		return nil, nil, err
	}
	dependencies := []update.PageDependency{indexDependency}
	for _, module := range selection.Modules {
		markdown := render.ModuleMarkdown(idx, module, selection, opts)
		pages[module.Page] = markdown
		dependency, err := buildModuleDependency(idx, module, opts, markdown)
		if err != nil {
			return nil, nil, err
		}
		dependencies = append(dependencies, dependency)
	}
	return pages, dependencies, nil
}

func buildIndexDependency(idx index.Loaded, moduleOpts modules.Options, markdown string) (update.PageDependency, error) {
	dependency, err := buildPageDependency(idx, IndexPage, update.KindIndex, indexGenerator, "", "", "", markdown, indexInputs, nil, true)
	dependency.ModuleOptions = &moduleOpts
	return dependency, err
}

// buildModuleDependency narrows the generic page dependency to the module's own
// records, which is what gives update its per-module cost.
func buildModuleDependency(idx index.Loaded, module modules.Module, opts render.PageOptions, markdown string) (update.PageDependency, error) {
	input := struct {
		Module            modules.Module
		IncludeUnexported bool
	}{Module: module, IncludeUnexported: opts.IncludeUnexported && module.HasMixedExportedSymbols()}
	dependency, err := buildPageDependency(idx, module.Page, update.KindModule, moduleGenerator, "", "", "", markdown, moduleInputs, input, true)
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

func managedModulePageHashes(state update.DependencyState) map[string]string {
	hashes := make(map[string]string)
	for _, dependency := range state.Pages {
		if (dependency.Kind == update.KindIndex && dependency.Page == IndexPage) ||
			(dependency.Kind == update.KindModule && isModulePage(dependency.Page)) {
			hashes[dependency.Page] = dependency.OutputHash
		}
	}
	return hashes
}

// Recover ownership only where on-disk bytes match a previously recorded or
// reproducible output. A filename alone is insufficient evidence.
func recoverModulePageHashes(baseDir, indexHash string, present map[string][]byte, moduleOpts modules.Options, renderOpts render.PageOptions) (map[string]string, error) {
	managed := make(map[string]string)
	match := func(page, hash string) {
		if content, ok := present[page]; ok && update.HashBytes(content) == hash {
			managed[page] = hash
		}
	}
	if successful, err := update.LoadSuccessfulState(baseDir); err == nil {
		for page, hash := range successful.PageOutputs {
			if page == IndexPage || isModulePage(page) {
				match(page, hash)
			}
		}
	}
	previous, err := index.Load(baseDir)
	if err != nil {
		return nil, fmt.Errorf("load previous index for dependency recovery: %w", err)
	}
	if previous.State.IndexHash != indexHash {
		return nil, fmt.Errorf("persisted index changed after planning: %s != %s", previous.State.IndexHash, indexHash)
	}
	selection := modules.Select(previous.Snapshot(), moduleOpts)
	match(IndexPage, update.HashBytes([]byte(render.IndexMarkdown(previous, selection, renderOpts))))
	for _, module := range selection.Modules {
		match(module.Page, update.HashBytes([]byte(render.ModuleMarkdown(previous, module, selection, renderOpts))))
	}
	return managed, nil
}

// modulePageRemovals checks existing files in the generated namespace and
// returns only previously managed pages whose original bytes can be removed.
func modulePageRemovals(present map[string][]byte, selection modules.Selection, managed map[string]string) ([]string, error) {
	expected := make(map[string]bool, len(selection.Modules)+1)
	expected[IndexPage] = true
	for _, module := range selection.Modules {
		expected[module.Page] = true
	}
	var pages, removals []string
	for page := range present {
		if page == IndexPage || strings.HasPrefix(page, "modules/") {
			pages = append(pages, page)
		}
	}
	sort.Strings(pages)
	for _, page := range pages {
		hash, owned := managed[page]
		if !owned {
			return nil, fmt.Errorf("unmanaged wiki page %s conflicts with generated module pages; move it before retrying", page)
		}
		if !expected[page] {
			if update.HashBytes(present[page]) != hash {
				return nil, fmt.Errorf("retired module page %s has local edits; move it before retrying", page)
			}
			removals = append(removals, page)
		}
	}
	return removals, nil
}

func architectureExists(baseDir string) bool {
	info, err := os.Lstat(filepath.Join(baseDir, "wiki", ArchitecturePage))
	return err == nil && info.Mode().IsRegular()
}

func isModulePage(page string) bool {
	return path.Dir(page) == "modules" && strings.HasSuffix(page, ".md")
}
