// Package modules derives wiki module pages from a persisted index snapshot.
// Selection lives here rather than in internal/wiki because internal/render
// also needs the result, and render cannot import wiki.
package modules

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
)

// Options mirrors the modules.* config block.
type Options struct {
	MinSymbols        int  `json:"min_symbols"`
	MaxDepth          int  `json:"max_depth"`
	MaxPages          int  `json:"max_pages"`
	IncludeUnexported bool `json:"include_unexported"`
}

func OptionsForConfig(cfg config.Config) Options {
	resolved := cfg.ResolvedModules()
	return Options{
		MinSymbols: resolved.MinSymbols, MaxDepth: resolved.MaxDepth, MaxPages: resolved.MaxPages,
		IncludeUnexported: resolved.IncludeUnexported,
	}
}

// Module is one qualifying directory plus anything folded into it by the page
// cap. Records are index records, already sorted by the index writer.
type Module struct {
	Dir     string
	Slug    string
	Page    string
	Files   []index.FileRecord
	Symbols []index.SymbolRecord
	Routes  []index.RouteRecord
}

// Selection is the full module set for one index snapshot. Other holds
// directories that qualified but lost the page cap with no qualifying ancestor.
type Selection struct {
	Modules []Module
	Other   []string

	byDir    map[string]string
	goModule string
}

// Edge is one internal import edge between two module slugs.
type Edge struct {
	From string
	To   string
}

// Select is a pure function of the snapshot: same records and options give the
// same modules, slugs and ordering.
func Select(snapshot index.Snapshot, opts Options) Selection {
	if opts.MinSymbols <= 0 {
		opts.MinSymbols = 1
	}
	if opts.MaxPages <= 0 {
		opts.MaxPages = 1
	}

	files := map[string][]index.FileRecord{}
	for _, file := range snapshot.Files {
		if file.SecretLike || file.Kind == index.FileKindSecretLike {
			continue
		}
		dir := recordDir(file.Path)
		files[dir] = append(files[dir], file)
	}
	symbolCount := map[string]int{}
	for _, symbol := range snapshot.Symbols {
		symbolCount[recordDir(symbol.File)]++
	}

	candidates := make([]string, 0, len(files))
	for dir := range files {
		if depth(dir) <= opts.MaxDepth && symbolCount[dir] >= opts.MinSymbols {
			candidates = append(candidates, dir)
		}
	}
	sort.Strings(candidates)

	kept, dropped := applyPageCap(candidates, symbolCount, opts.MaxPages)
	owner := make(map[string]string, len(kept)+len(dropped))
	for _, dir := range kept {
		owner[dir] = dir
	}
	var other []string
	for _, dir := range dropped {
		if ancestor, ok := nearestOwner(dir, owner); ok {
			owner[dir] = ancestor
			continue
		}
		other = append(other, dir)
	}
	sort.Strings(other)

	selection := Selection{Other: other, byDir: map[string]string{}, goModule: snapshot.Repo.GoModule}
	slot := make(map[string]int, len(kept))
	for _, dir := range kept {
		slot[dir] = len(selection.Modules)
		selection.Modules = append(selection.Modules, Module{Dir: dir})
	}
	sort.Slice(selection.Modules, func(i, j int) bool { return selection.Modules[i].Dir < selection.Modules[j].Dir })
	for i, module := range selection.Modules {
		slot[module.Dir] = i
	}
	assignSlugs(selection.Modules)

	for _, module := range selection.Modules {
		selection.byDir[module.Dir] = module.Slug
	}
	for dir, target := range owner {
		selection.byDir[dir] = selection.Modules[slot[target]].Slug
	}

	for dir, records := range files {
		target, ok := owner[dir]
		if !ok {
			continue
		}
		position := slot[target]
		selection.Modules[position].Files = append(selection.Modules[position].Files, records...)
	}
	for _, symbol := range snapshot.Symbols {
		if position, ok := moduleOf(slot, owner, symbol.File); ok {
			selection.Modules[position].Symbols = append(selection.Modules[position].Symbols, symbol)
		}
	}
	for _, route := range snapshot.Routes {
		if position, ok := moduleOf(slot, owner, route.File); ok {
			selection.Modules[position].Routes = append(selection.Modules[position].Routes, route)
		}
	}
	for i := range selection.Modules {
		module := &selection.Modules[i]
		sort.Slice(module.Files, func(a, b int) bool { return module.Files[a].Path < module.Files[b].Path })
	}
	return selection
}

// applyPageCap keeps the top MaxPages candidates by symbol count, breaking ties
// by directory so the kept set never depends on map order.
func applyPageCap(candidates []string, symbolCount map[string]int, maxPages int) (kept, dropped []string) {
	if len(candidates) <= maxPages {
		return candidates, nil
	}
	ranked := append([]string(nil), candidates...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if symbolCount[ranked[i]] != symbolCount[ranked[j]] {
			return symbolCount[ranked[i]] > symbolCount[ranked[j]]
		}
		return ranked[i] < ranked[j]
	})
	kept = append([]string(nil), ranked[:maxPages]...)
	dropped = append([]string(nil), ranked[maxPages:]...)
	sort.Strings(kept)
	sort.Strings(dropped)
	return kept, dropped
}

func nearestOwner(dir string, owner map[string]string) (string, bool) {
	for current := parentDir(dir); current != ""; current = parentDir(current) {
		if target, ok := owner[current]; ok {
			return target, true
		}
	}
	return "", false
}

func moduleOf(slot map[string]int, owner map[string]string, file string) (int, bool) {
	target, ok := owner[recordDir(file)]
	if !ok {
		return 0, false
	}
	position, ok := slot[target]
	return position, ok
}

// assignSlugs gives each module its slug, disambiguating the rare case where
// two directories collapse to the same slug so two pages never share a path.
func assignSlugs(modules []Module) {
	used := make(map[string]bool, len(modules))
	for i := range modules {
		base := Slug(modules[i].Dir)
		slug := base
		for suffix := 2; used[slug]; suffix++ {
			slug = base + "-" + strconv.Itoa(suffix)
		}
		used[slug] = true
		modules[i].Slug = slug
		modules[i].Page = "modules/" + slug + ".md"
	}
}

// Slug maps a directory path to a page slug: lowercased, every character
// outside [a-z0-9-] replaced by "-", runs collapsed. Root-level files are "root".
func Slug(dir string) string {
	if dir == "" || dir == "." {
		return "root"
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(dir) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "root"
	}
	return slug
}

// Lookup returns the module for a slug.
func (selection Selection) Lookup(slug string) (Module, bool) {
	for _, module := range selection.Modules {
		if module.Slug == slug {
			return module, true
		}
	}
	return Module{}, false
}

// Pages returns every module page path, sorted.
func (selection Selection) Pages() []string {
	pages := make([]string, 0, len(selection.Modules))
	for _, module := range selection.Modules {
		pages = append(pages, module.Page)
	}
	sort.Strings(pages)
	return pages
}

// Resolve maps one import target to the slug of the module that owns it.
// Relative targets resolve against the importing file. A Go module-qualified
// target must carry the repo's own module path, so a third-party package whose
// path merely ends in a local directory name stays external; without a known
// module path only an exact directory match counts.
func (selection Selection) Resolve(fromFile, target string) (string, bool) {
	if target == "" {
		return "", false
	}
	if strings.HasPrefix(target, ".") {
		resolved := path.Clean(path.Join(path.Dir(fromFile), target))
		if slug, ok := selection.byDir[resolved]; ok {
			return slug, true
		}
		slug, ok := selection.byDir[recordDir(resolved)]
		return slug, ok
	}
	if selection.goModule != "" {
		rest, ok := strings.CutPrefix(target, selection.goModule)
		if !ok || (rest != "" && rest[0] != '/') {
			return "", false
		}
		dir := strings.TrimPrefix(rest, "/")
		if dir == "" {
			dir = "."
		}
		slug, ok := selection.byDir[dir]
		return slug, ok
	}
	if target == "." {
		return "", false
	}
	slug, ok := selection.byDir[target]
	return slug, ok
}

// InternalEdges returns the deduplicated module-to-module import edges, sorted.
func (selection Selection) InternalEdges(imports []index.ImportRecord) []Edge {
	seen := map[Edge]struct{}{}
	for _, record := range imports {
		from, ok := selection.byDir[recordDir(record.File)]
		if !ok {
			continue
		}
		to, ok := selection.Resolve(record.File, record.Target)
		if !ok || to == from {
			continue
		}
		seen[Edge{From: from, To: to}] = struct{}{}
	}
	edges := make([]Edge, 0, len(seen))
	for edge := range seen {
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})
	return edges
}

// ExternalImports returns the import strings from a module's files that do not
// resolve to another module, deduplicated and sorted.
func (selection Selection) ExternalImports(module Module, imports []index.ImportRecord) []string {
	owned := make(map[string]struct{}, len(module.Files))
	for _, file := range module.Files {
		owned[file.Path] = struct{}{}
	}
	seen := map[string]struct{}{}
	for _, record := range imports {
		if _, ok := owned[record.File]; !ok {
			continue
		}
		if _, ok := selection.Resolve(record.File, record.Target); ok {
			continue
		}
		seen[record.Target] = struct{}{}
	}
	targets := make([]string, 0, len(seen))
	for target := range seen {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	return targets
}

// FilePaths returns the module's file paths, sorted.
func (module Module) FilePaths() []string {
	paths := make([]string, 0, len(module.Files))
	for _, file := range module.Files {
		paths = append(paths, file.Path)
	}
	sort.Strings(paths)
	return paths
}

// HasMixedExportedSymbols reports whether visibility config affects the symbol table.
func (module Module) HasMixedExportedSymbols() bool {
	var exported, unexported bool
	for _, symbol := range module.Symbols {
		if symbol.Exported {
			exported = true
		} else {
			unexported = true
		}
		if exported && unexported {
			return true
		}
	}
	return false
}

func recordDir(file string) string {
	dir := path.Dir(file)
	if dir == "" {
		return "."
	}
	return dir
}

func parentDir(dir string) string {
	if dir == "." || dir == "" {
		return ""
	}
	parent := path.Dir(dir)
	if parent == dir {
		return ""
	}
	return parent
}

func depth(dir string) int {
	if dir == "." || dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}
