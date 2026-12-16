package update

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

// Page kinds that get module-scoped change detection instead of the generic
// index-section matching.
const (
	KindIndex   = "index"
	KindModule  = "module"
	KindDiagram = "diagram"
	IndexPage   = "index.md"
)

type Change struct {
	Code    string `json:"code"`
	Input   string `json:"input"`
	Section string `json:"section"`
}

type Reason struct {
	Code  string `json:"code"`
	Input string `json:"input"`
}

type PagePlan struct {
	Page            string   `json:"page"`
	Reasons         []Reason `json:"reasons"`
	RegenerateProse bool     `json:"regenerate_prose,omitempty"`
	RelinkOnly      bool     `json:"relink_only,omitempty"`
}

type Plan struct {
	Command         string     `json:"command"`
	Mode            string     `json:"mode"`
	BaseHead        string     `json:"base_head,omitempty"`
	CurrentHead     string     `json:"current_head,omitempty"`
	IndexHashBefore string     `json:"index_hash_before"`
	IndexHashAfter  string     `json:"index_hash_after"`
	ChangedFiles    []string   `json:"changed_files"`
	Changes         []Change   `json:"changes"`
	Pages           []PagePlan `json:"pages"`
	Diagrams        []PagePlan `json:"diagrams,omitempty"`
	AlreadyCurrent  bool       `json:"already_current"`
}

type PlanOptions struct {
	Previous                     index.Loaded
	Current                      index.Snapshot
	Dependencies                 []PageDependency
	FallbackPages                []string
	FallbackReason               string
	CurrentGenerators            map[string]string
	CurrentHarness               string
	CurrentModel                 string
	CurrentPageOutputs           map[string]string
	ArchitectureModuleLinks      []string
	ArchitectureSectionInputHash string
	ModuleOptions                modules.Options
	Links                        config.Links
	DiagramOptions               *config.Diagrams
}

func BuildPlan(opts PlanOptions) (Plan, error) {
	links, err := opts.Links.Resolve()
	if err != nil {
		return Plan{}, err
	}
	before, err := index.SnapshotHash(opts.Previous.Snapshot())
	if err != nil {
		return Plan{}, err
	}
	if before != opts.Previous.State.IndexHash {
		return Plan{}, fmt.Errorf("persisted index hash mismatch: state has %s, records hash to %s", opts.Previous.State.IndexHash, before)
	}
	after, err := index.SnapshotHash(opts.Current)
	if err != nil {
		return Plan{}, err
	}

	changes := diffSnapshots(opts.Previous.Snapshot(), opts.Current, before, after)
	plan := Plan{
		Command:         "update",
		Mode:            "plan",
		BaseHead:        index.Head(opts.Previous.Git),
		CurrentHead:     index.Head(opts.Current.Git),
		IndexHashBefore: before,
		IndexHashAfter:  after,
		ChangedFiles:    []string{},
		Changes:         changes,
		Pages:           []PagePlan{},
	}
	for _, change := range changes {
		if strings.HasPrefix(change.Code, "file_") {
			plan.ChangedFiles = append(plan.ChangedFiles, change.Input)
		}
	}
	plan.ChangedFiles = sortedUnique(plan.ChangedFiles)
	if plan.ChangedFiles == nil {
		plan.ChangedFiles = []string{}
	}

	graph := buildModuleGraph(opts)
	diagramReasons, diagramPlans := planDiagrams(opts, graph)
	plan.Diagrams = diagramPlans
	required := append([]string{IndexPage}, graph.current.Pages()...)
	missingLinks := missingModuleLinks(graph.current, opts.Dependencies, opts.ArchitectureModuleLinks)
	proseNeeded := plannedModuleProse(graph.current, opts.Dependencies, missingLinks, opts.CurrentHarness, opts.CurrentModel)
	if opts.FallbackReason != "" {
		pages := append([]string(nil), opts.FallbackPages...)
		for _, page := range append(required, "quickstart.md", "source-map.md") {
			if _, ok := opts.CurrentGenerators[page]; ok {
				pages = append(pages, page)
			}
		}
		for _, dependency := range opts.Dependencies {
			// Incomplete-update recovery must also reconsider missing or retired
			// managed pages. Those pages may no longer be on disk.
			if _, registered := opts.CurrentGenerators[dependency.Page]; registered || dependency.Kind == KindModule {
				pages = append(pages, dependency.Page)
			}
		}
		for _, page := range sortedUnique(pages) {
			if !diagram.IsArtifactPath(page) {
				plan.Pages = append(plan.Pages, PagePlan{Page: page, Reasons: []Reason{{Code: opts.FallbackReason, Input: page}}})
			}
		}
	} else {
		known := make(map[string]struct{}, len(opts.Dependencies))
		for _, dependency := range opts.Dependencies {
			if dependency.Kind == KindDiagram {
				continue
			}
			known[dependency.Page] = struct{}{}
			reasons := pageReasons(dependency, changes, opts.CurrentGenerators, opts.CurrentHarness, opts.CurrentModel, opts.CurrentPageOutputs, before, index.Head(opts.Previous.Git), graph, proseNeeded[dependency.Page], missingLinks[dependency.Page])
			if dependency.Page == "architecture.md" && opts.ArchitectureSectionInputHash != "" {
				sourceHash := dependency.SourceInputHash
				if sourceHash == "" {
					sourceHash = dependency.InputHash
				}
				if sourceHash != opts.ArchitectureSectionInputHash {
					reasons = append(reasons, Reason{Code: "section_evidence_changed", Input: dependency.Page})
				}
			}
			if dependency.Links != links {
				reasons = append(reasons, Reason{Code: "links_style_changed", Input: links.StyleOrDefault()})
			}
			for _, reason := range diagramReasons[dependency.Page] {
				if !slices.Contains(reasons, reason) {
					reasons = append(reasons, reason)
				}
			}
			sortReasons(reasons)
			if len(reasons) > 0 {
				relinkOnly := dependency.Page == "architecture.md" && len(reasons) == 1 && reasons[0].Code == "links_style_changed"
				plan.Pages = append(plan.Pages, PagePlan{Page: dependency.Page, Reasons: reasons, RelinkOnly: relinkOnly})
			}
		}
		// A module page (or index.md on a wiki generated before module pages
		// existed) has no dependency record yet, so it would otherwise never be
		// planned. Only pages this build can generate are added.
		for _, page := range required {
			if _, ok := known[page]; ok {
				continue
			}
			if _, ok := opts.CurrentGenerators[page]; !ok {
				continue
			}
			plan.Pages = append(plan.Pages, PagePlan{Page: page, Reasons: []Reason{{Code: "module_membership_changed", Input: page}}})
		}
		sort.Slice(plan.Pages, func(i, j int) bool { return plan.Pages[i].Page < plan.Pages[j].Page })
	}
	for i := range plan.Pages {
		plan.Pages[i].RegenerateProse = proseNeeded[plan.Pages[i].Page]
	}
	plan.AlreadyCurrent = len(plan.Pages) == 0 && len(plan.Diagrams) == 0
	return plan, nil
}

func diffSnapshots(previous, current index.Snapshot, beforeHash, afterHash string) []Change {
	previous = index.CanonicalSnapshot(previous)
	current = index.CanonicalSnapshot(current)
	changes := make(map[string]Change)
	add := func(code, input, section string) {
		change := Change{Code: code, Input: input, Section: section}
		changes[code+"\x00"+input+"\x00"+section] = change
	}

	previousFiles := make(map[string]index.FileRecord, len(previous.Files))
	currentFiles := make(map[string]index.FileRecord, len(current.Files))
	for _, file := range previous.Files {
		previousFiles[file.Path] = file
	}
	for _, file := range current.Files {
		currentFiles[file.Path] = file
	}
	for path, old := range previousFiles {
		if currentFile, ok := currentFiles[path]; !ok {
			add("file_deleted", path, "files")
		} else if !reflect.DeepEqual(old, currentFile) {
			add("file_modified", path, "files")
		}
	}
	for path := range currentFiles {
		if _, ok := previousFiles[path]; !ok {
			add("file_added", path, "files")
		}
	}

	diffGroupedRecords(previous.Symbols, current.Symbols,
		func(record index.SymbolRecord) string { return record.File + ":" + record.Name },
		func(input string, oldExists, newExists bool) {
			code := "symbol_changed"
			if !oldExists {
				code = "symbol_added"
			} else if !newExists {
				code = "symbol_removed"
			}
			add(code, input, "symbols")
		})
	diffGroupedRecords(previous.Imports, current.Imports,
		func(record index.ImportRecord) string { return record.File },
		func(input string, _, _ bool) { add("import_changed", input, "imports") })
	diffGroupedRecords(previous.Routes, current.Routes,
		func(record index.RouteRecord) string { return record.File },
		func(input string, _, _ bool) { add("route_changed", input, "routes") })
	diffGroupedRecords(previous.Configs, current.Configs,
		func(record index.ConfigRecord) string { return record.Path },
		func(input string, _, _ bool) { add("config_changed", input, "configs") })

	if !reflect.DeepEqual(previous.Errors, current.Errors) {
		add("index_input_hash_changed", "errors", "errors")
	}
	if !reflect.DeepEqual(previous.Languages, current.Languages) {
		add("index_input_hash_changed", "languages", "languages")
	}
	if !reflect.DeepEqual(previous.Repo, current.Repo) {
		add("index_input_hash_changed", "repo", "repo")
	}
	if !jsonEqual(previous.Git, current.Git) {
		add("index_input_hash_changed", "git", "git")
	}
	if beforeHash != afterHash {
		add("index_input_hash_changed", "state", "state")
	}

	result := make([]Change, 0, len(changes))
	for _, change := range changes {
		result = append(result, change)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Code != result[j].Code {
			return result[i].Code < result[j].Code
		}
		if result[i].Input != result[j].Input {
			return result[i].Input < result[j].Input
		}
		return result[i].Section < result[j].Section
	})
	return result
}

func diffGroupedRecords[T any](previous, current []T, key func(T) string, changed func(string, bool, bool)) {
	oldGroups := groupRecords(previous, key)
	newGroups := groupRecords(current, key)
	keys := make(map[string]struct{}, len(oldGroups)+len(newGroups))
	for value := range oldGroups {
		keys[value] = struct{}{}
	}
	for value := range newGroups {
		keys[value] = struct{}{}
	}
	for value := range keys {
		old, oldExists := oldGroups[value]
		current, newExists := newGroups[value]
		if oldExists != newExists || !reflect.DeepEqual(old, current) {
			changed(value, oldExists, newExists)
		}
	}
}

func groupRecords[T any](records []T, key func(T) string) map[string][]T {
	groups := make(map[string][]T)
	for _, record := range records {
		value := key(record)
		groups[value] = append(groups[value], record)
	}
	return groups
}

// moduleGraph holds the module selection before and after the proposed index,
// which is what the module_* reasons compare.
type moduleGraph struct {
	previous          modules.Selection
	current           modules.Selection
	before            map[string][]string
	after             map[string][]string
	optionsUnknown    bool
	configChanged     bool
	visibilityChanged bool
}

func buildModuleGraph(opts PlanOptions) moduleGraph {
	previousSnapshot := opts.Previous.Snapshot()
	previousOptions := opts.ModuleOptions
	foundOptions := false
	for _, dependency := range opts.Dependencies {
		if dependency.Kind == KindIndex && dependency.Page == IndexPage && dependency.ModuleOptions != nil {
			previousOptions = *dependency.ModuleOptions
			foundOptions = true
			break
		}
	}
	graph := moduleGraph{
		previous:          modules.Select(previousSnapshot, previousOptions),
		current:           modules.Select(opts.Current, opts.ModuleOptions),
		optionsUnknown:    !foundOptions,
		configChanged:     previousOptions != opts.ModuleOptions,
		visibilityChanged: previousOptions.IncludeUnexported != opts.ModuleOptions.IncludeUnexported,
	}
	graph.before = moduleImportsBySlug(graph.previous, previousSnapshot.Imports)
	graph.after = moduleImportsBySlug(graph.current, opts.Current.Imports)
	return graph
}

// moduleImportsBySlug tracks the imports shown on each module page. Internal
// edges are listed for both endpoints, and external targets for the importer.
func moduleImportsBySlug(selection modules.Selection, imports []index.ImportRecord) map[string][]string {
	edges := map[string][]string{}
	for _, edge := range selection.InternalEdges(imports) {
		label := edge.From + " -> " + edge.To
		edges[edge.From] = append(edges[edge.From], label)
		edges[edge.To] = append(edges[edge.To], label)
	}
	importsByFile := groupRecords(imports, func(record index.ImportRecord) string { return record.File })
	for _, module := range selection.Modules {
		var ownedImports []index.ImportRecord
		for _, file := range module.Files {
			ownedImports = append(ownedImports, importsByFile[file.Path]...)
		}
		for _, target := range selection.ExternalImports(module, ownedImports) {
			edges[module.Slug] = append(edges[module.Slug], "external: "+target)
		}
	}
	return edges
}

// moduleReasons replaces the generic index-section matching for module pages.
// Section matching would replan every module page on any file change, which is
// exactly the per-module cost this page kind exists to avoid.
func moduleReasons(dependency PageDependency, changes []Change, graph moduleGraph, add func(code, input string)) {
	slug := strings.TrimSuffix(strings.TrimPrefix(dependency.Page, "modules/"), ".md")
	files := stringSet(dependency.Files)
	for _, change := range changes {
		if !strings.HasPrefix(change.Code, "file_") {
			continue
		}
		if _, ok := files[change.Input]; ok {
			add("module_files_changed", change.Input)
		}
	}
	module, ok := graph.current.Lookup(slug)
	if !ok {
		add("module_membership_changed", slug)
		return
	}
	if !reflect.DeepEqual(module.FilePaths(), sortedUnique(dependency.Files)) {
		add("module_membership_changed", slug)
	}
	if graph.optionsUnknown {
		add("module_config_changed", "modules")
	} else if graph.visibilityChanged && module.HasMixedExportedSymbols() {
		add("module_config_changed", "modules.include_unexported")
	}
	if !reflect.DeepEqual(sortedUnique(graph.before[slug]), sortedUnique(graph.after[slug])) {
		add("import_edges_changed", slug)
	}
}

func pageReasons(dependency PageDependency, changes []Change, generators map[string]string, currentHarness, currentModel string, outputs map[string]string, currentIndexHash, currentSourceHead string, graph moduleGraph, proseNeeded bool, missingLinks []string) []Reason {
	reasons := make(map[string]Reason)
	add := func(code, input string) {
		reason := Reason{Code: code, Input: input}
		reasons[code+"\x00"+input] = reason
	}
	if dependency.Kind == KindIndex {
		if !reflect.DeepEqual(graph.previous.Pages(), graph.current.Pages()) {
			add("module_membership_changed", IndexPage)
		}
		if graph.optionsUnknown || graph.configChanged {
			add("module_config_changed", "modules")
		}
	}
	if dependency.Kind == KindModule {
		moduleReasons(dependency, changes, graph, add)
		if proseNeeded {
			add("module_prose_changed", dependency.Page)
		}
	}
	files := stringSet(dependency.Files)
	citations := make(map[string]struct{}, len(dependency.Citations))
	for _, citation := range dependency.Citations {
		citations[citation.File] = struct{}{}
	}
	architecture := dependency.Page == "architecture.md" && dependency.Kind == "harness"
	for _, target := range missingLinks {
		add("page_link_target_removed", target)
	}
	symbols := make(map[string]struct{}, len(dependency.Symbols))
	for _, symbol := range dependency.Symbols {
		symbols[symbol.File+":"+symbol.Name] = struct{}{}
	}
	inputs := stringSet(dependency.IndexInputs)
	for _, change := range changes {
		// A module page's reasons come entirely from moduleReasons above, which
		// already covers content edits through the module's own file hashes.
		if dependency.Kind == KindModule {
			break
		}
		if architecture && len(citations) > 0 && !architectureEvidenceChanged(change, citations) {
			continue
		}
		if _, ok := inputs[change.Section]; ok {
			add("index_input_hash_changed", change.Section)
		}
		if strings.HasPrefix(change.Code, "file_") {
			if _, ok := citations[change.Input]; ok {
				code := "citation_target_changed"
				if change.Code == "file_deleted" {
					code = "citation_target_deleted"
				}
				add(code, change.Input)
			}
			if _, ok := files[change.Input]; ok {
				add(change.Code, change.Input)
			}
		}
		if strings.HasPrefix(change.Code, "symbol_") {
			if _, ok := symbols[change.Input]; ok {
				add(change.Code, change.Input)
			}
		}
	}
	if current, ok := generators[dependency.Page]; ok && current != dependency.Generator {
		add("generator_version_changed", current)
	}
	if dependency.Kind == "harness" && currentHarness != "" && dependency.Harness != currentHarness {
		add("harness_changed", currentHarness)
	}
	if dependency.Kind == "harness" && dependency.Model != currentModel {
		input := currentModel
		if input == "" {
			input = "(unset)"
		}
		add("model_changed", input)
	}
	if dependency.IndexHash != currentIndexHash {
		add("dependency_index_changed", currentIndexHash)
	}
	if dependency.Links.Style != config.LinkGitHub && dependency.SourceHead != "" && currentSourceHead != "" && dependency.SourceHead != currentSourceHead {
		add("source_head_changed", currentSourceHead)
	}
	if outputs != nil {
		if output, ok := outputs[dependency.Page]; !ok {
			add("page_output_missing", dependency.Page)
		} else if output != dependency.OutputHash {
			add("page_output_changed", dependency.Page)
		}
	}
	result := make([]Reason, 0, len(reasons))
	for _, reason := range reasons {
		result = append(result, reason)
	}
	sortReasons(result)
	return result
}

func sortReasons(result []Reason) {
	sort.Slice(result, func(i, j int) bool {
		if result[i].Code != result[j].Code {
			return result[i].Code < result[j].Code
		}
		return result[i].Input < result[j].Input
	})
}

// Existing architecture prose only relies on source evidence it cites. New
// unrelated source should not turn a local module update into a repo-wide call.
func architectureEvidenceChanged(change Change, cited map[string]struct{}) bool {
	switch change.Section {
	case "files", "imports", "routes":
		_, ok := cited[change.Input]
		return ok
	case "symbols":
		for file := range cited {
			if strings.HasPrefix(change.Input, file+":") {
				return true
			}
		}
		return false
	case "languages":
		return false
	default:
		return true
	}
}

func jsonEqual(left, right any) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && string(leftJSON) == string(rightJSON)
}

func stringSet(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
