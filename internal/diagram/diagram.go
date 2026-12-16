// Package diagram renders deterministic Mermaid from indexed module imports.
package diagram

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

const (
	ImportsPath = "diagrams/imports.mmd"
	IndexPage   = "index.md"
	Section     = "## Dependency Diagram\n\n<!-- agentwiki:dependency-diagram -->\n\n"
)

type Artifact struct {
	Path      string
	OwnerPage string
	Text      string
	Embed     bool
}

type Set map[string]Artifact

func ModulePath(slug string) string { return "diagrams/modules/" + slug + ".mmd" }

func ImagePath(textPath, format string) string {
	return strings.TrimSuffix(textPath, ".mmd") + "." + format
}

func IsImagePath(name string) bool {
	ext := path.Ext(name)
	return (ext == ".svg" || ext == ".png") && IsPath(TextPath(name))
}

func IsArtifactPath(name string) bool { return IsPath(name) || IsImagePath(name) }

func TextPath(image string) string { return strings.TrimSuffix(image, path.Ext(image)) + ".mmd" }

func OwnerPage(name string) string {
	if name == ImportsPath {
		return IndexPage
	}
	slug := strings.TrimSuffix(strings.TrimPrefix(name, "diagrams/modules/"), ".mmd")
	return "modules/" + slug + ".md"
}

func IsPath(name string) bool {
	if name == ImportsPath {
		return true
	}
	slug, ok := strings.CutPrefix(name, "diagrams/modules/")
	if !ok {
		return false
	}
	slug, ok = strings.CutSuffix(slug, ".mmd")
	return ok && slug == modules.Slug(slug)
}

func (set Set) Paths() []string {
	paths := make([]string, 0, len(set))
	for name := range set {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	return paths
}

func (set Set) EmbedFor(page string) string {
	return set.RenderedEmbedFor(page, "")
}

func (set Set) RenderedEmbedFor(page, image string) string {
	name := ImportsPath
	if page != IndexPage {
		slug, ok := strings.CutPrefix(page, "modules/")
		if !ok {
			return ""
		}
		name = ModulePath(strings.TrimSuffix(slug, ".md"))
	}
	if artifact := set[name]; artifact.Embed {
		text := "```mermaid\n" + artifact.Text + "```\n"
		if image == "" {
			return Section + text
		}
		if page != IndexPage {
			image = "../" + image
		}
		return Section + "![Dependency diagram](" + image + ")\n\n<details>\n<summary>Mermaid source</summary>\n\n" + text + "\n</details>\n"
	}
	return ""
}

func Build(selection modules.Selection, imports []index.ImportRecord, settings config.Diagrams) Set {
	if !settings.Enabled {
		return nil
	}
	cap := max(1, settings.MaxNodes)
	nodes := make(map[string]string, len(selection.Modules))
	incident := make(map[string][]modules.Edge, len(selection.Modules))
	for _, module := range selection.Modules {
		nodes[module.Slug] = module.Dir
	}
	edges := selection.InternalEdges(imports)
	for _, edge := range edges {
		incident[edge.From] = append(incident[edge.From], edge)
		incident[edge.To] = append(incident[edge.To], edge)
	}
	set := Set{ImportsPath: {Path: ImportsPath, OwnerPage: IndexPage, Text: repoGraph(nodes, edges, cap), Embed: true}}
	for _, module := range selection.Modules {
		name := ModulePath(module.Slug)
		nearby := incident[module.Slug]
		set[name] = Artifact{Path: name, OwnerPage: module.Page, Text: neighborhood(module.Slug, nodes, nearby, cap), Embed: len(nearby) != 0}
	}
	return set
}

func repoGraph(nodes map[string]string, edges []modules.Edge, cap int) string {
	var notes []string
	if len(nodes) > cap {
		before := len(nodes)
		nodes, edges = topLevel(nodes, edges)
		notes = append(notes, fmt.Sprintf("Grouped %d modules into %d top-level directories.", before, len(nodes)))
	}
	if len(nodes) > cap {
		degree := make(map[string]int, len(nodes))
		for _, edge := range edges {
			degree[edge.From]++
			degree[edge.To]++
		}
		ranked := sortedKeys(nodes)
		sort.SliceStable(ranked, func(i, j int) bool { return degree[ranked[i]] > degree[ranked[j]] })
		keep := make(map[string]bool, cap-1)
		for _, id := range ranked[:cap-1] {
			keep[id] = true
		}
		notes = append(notes, fmt.Sprintf("Showing %d top-level directories by edge count and grouping %d into other.", len(keep), len(nodes)-len(keep)))
		nodes, edges = groupOmitted(nodes, edges, keep, "other")
	}
	return renderGraph(nodes, edges, "", notes)
}

func topLevel(nodes map[string]string, edges []modules.Edge) (map[string]string, []modules.Edge) {
	groups := make(map[string]string, len(nodes))
	for slug, directory := range nodes {
		name, _, _ := strings.Cut(directory, "/")
		groups[slug] = name
	}
	byName := make(map[string]string)
	labels := make(map[string]string)
	for _, slug := range sortedKeys(groups) {
		name := groups[slug]
		if _, exists := byName[name]; exists {
			continue
		}
		base := modules.Slug(name)
		id := base
		for suffix := 2; ; suffix++ {
			if _, taken := labels[id]; !taken {
				break
			}
			id = base + "-" + strconv.Itoa(suffix)
		}
		byName[name] = id
		labels[id] = name
	}
	projected := remapEdges(edges, func(slug string) string { return byName[groups[slug]] })
	return labels, projected
}

func neighborhood(subject string, all map[string]string, edges []modules.Edge, cap int) string {
	nodes := map[string]string{subject: all[subject]}
	outgoing := make(map[string]bool)
	for _, edge := range edges {
		nodes[edge.From], nodes[edge.To] = all[edge.From], all[edge.To]
		if edge.From == subject {
			outgoing[edge.To] = true
		}
	}
	if len(nodes) <= cap {
		return renderGraph(nodes, edges, subject, nil)
	}
	peers := sortedKeys(nodes)
	sort.SliceStable(peers, func(i, j int) bool { return outgoing[peers[i]] && !outgoing[peers[j]] })
	keep := map[string]bool{subject: true}
	for _, id := range peers {
		if len(keep) >= cap-1 {
			break
		}
		keep[id] = true
	}
	omitted := len(nodes) - len(keep)
	notes := []string{fmt.Sprintf("Omitted %d neighbors, dropping dependents first.", omitted)}
	if cap == 1 {
		return renderGraph(map[string]string{subject: all[subject]}, nil, subject, notes)
	}
	nodes, edges = groupOmitted(nodes, edges, keep, fmt.Sprintf("and %d more", omitted))
	return renderGraph(nodes, edges, subject, notes)
}

// The aggregate key cannot collide with a module or top-level slug.
const aggregate = "+"

func groupOmitted(nodes map[string]string, edges []modules.Edge, keep map[string]bool, label string) (map[string]string, []modules.Edge) {
	grouped := map[string]string{aggregate: label}
	for id := range keep {
		grouped[id] = nodes[id]
	}
	return grouped, remapEdges(edges, func(id string) string {
		if keep[id] {
			return id
		}
		return aggregate
	})
}

func remapEdges(edges []modules.Edge, project func(string) string) []modules.Edge {
	unique := make(map[modules.Edge]struct{}, len(edges))
	for _, edge := range edges {
		mapped := modules.Edge{From: project(edge.From), To: project(edge.To)}
		if mapped.From != mapped.To {
			unique[mapped] = struct{}{}
		}
	}
	result := make([]modules.Edge, 0, len(unique))
	for edge := range unique {
		result = append(result, edge)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].From == result[j].From {
			return result[i].To < result[j].To
		}
		return result[i].From < result[j].From
	})
	return result
}

func sortedKeys(nodes map[string]string) []string {
	keys := make([]string, 0, len(nodes))
	for id := range nodes {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	return keys
}

func nodeID(slug string) string {
	if slug == aggregate {
		return "omitted_modules"
	}
	// Prefix slugs so names like end, class, and 123 are Mermaid-safe IDs.
	return "m_" + slug
}

func renderGraph(nodes map[string]string, edges []modules.Edge, subject string, notes []string) string {
	var b strings.Builder
	b.WriteString("graph LR\n")
	if len(nodes) == 0 {
		b.WriteString("  %% No qualifying modules.\n")
	}
	for _, id := range sortedKeys(nodes) {
		fmt.Fprintf(&b, "  %s[\"%s\"]\n", nodeID(id), escapeLabel(nodes[id]))
	}
	for _, edge := range edges {
		fmt.Fprintf(&b, "  %s --> %s\n", nodeID(edge.From), nodeID(edge.To))
	}
	if subject != "" {
		b.WriteString("  classDef subject stroke-width:3px\n")
		fmt.Fprintf(&b, "  class %s subject\n", nodeID(subject))
	}
	for _, note := range notes {
		fmt.Fprintf(&b, "  %%%% %s\n", note)
	}
	return b.String()
}

func escapeLabel(label string) string {
	var b strings.Builder
	for _, r := range label {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune(" /._-", r) {
			b.WriteRune(r)
		} else if unicode.IsControl(r) {
			b.WriteByte(' ')
		} else {
			// Mermaid's decimal entities keep quotes, tags, and fence characters
			// inside the label rather than exposing them as graph syntax.
			fmt.Fprintf(&b, "#%d;", r)
		}
	}
	return b.String()
}
