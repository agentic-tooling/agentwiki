package update

import (
	"slices"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
)

func planDiagrams(opts PlanOptions, graph moduleGraph) (map[string][]Reason, []PagePlan) {
	previous := config.Diagrams{}
	known := make(map[string]PageDependency)
	for _, dependency := range opts.Dependencies {
		if dependency.Page == IndexPage && dependency.DiagramOptions != nil {
			previous = *dependency.DiagramOptions
		}
		if dependency.Kind == KindDiagram {
			known[dependency.Page] = dependency
		}
	}
	settings := previous
	if opts.DiagramOptions != nil {
		settings = *opts.DiagramOptions
	} else if _, registered := opts.CurrentGenerators[diagram.ImportsPath]; registered && previous.MaxNodes == 0 {
		settings = (config.Config{}).ResolvedDiagrams()
	}
	before := diagram.Build(graph.previous, opts.Previous.Imports, previous)
	after := diagram.Build(graph.current, opts.Current.Imports, settings)
	configChanged := previous != settings
	membershipChanged := !slices.Equal(graph.previous.Pages(), graph.current.Pages())
	reason := func(owner string) Reason {
		switch {
		case configChanged:
			return Reason{Code: "diagram_config_changed", Input: "diagrams"}
		case membershipChanged:
			return Reason{Code: "module_membership_changed", Input: owner}
		default:
			return Reason{Code: "import_edges_changed", Input: owner}
		}
	}
	pageReasons := make(map[string][]Reason)
	for _, page := range append([]string{IndexPage}, graph.current.Pages()...) {
		if before.EmbedFor(page) != after.EmbedFor(page) || (configChanged && page == IndexPage) {
			pageReasons[page] = []Reason{reason(page)}
		}
	}

	paths := after.Paths()
	for name := range known {
		paths = append(paths, name)
	}
	if opts.FallbackReason != "" {
		for _, name := range opts.FallbackPages {
			if diagram.IsPath(name) {
				paths = append(paths, name)
			}
		}
	}
	var plans []PagePlan
	for _, name := range sortedUnique(paths) {
		if opts.FallbackReason != "" {
			plans = append(plans, PagePlan{Page: name, Reasons: []Reason{{Code: opts.FallbackReason, Input: name}}})
			continue
		}
		artifact, expected := after[name]
		dependency := known[name]
		var reasons []Reason
		if !expected || dependency.OutputHash != HashBytes([]byte(artifact.Text)) {
			reasons = append(reasons, reason(name))
		}
		if version, ok := opts.CurrentGenerators[name]; expected && ok && dependency.Generator != "" && version != dependency.Generator {
			reasons = append(reasons, Reason{Code: "generator_version_changed", Input: version})
		}
		if opts.CurrentPageOutputs != nil && expected && dependency.Page != "" {
			if output, ok := opts.CurrentPageOutputs[name]; !ok {
				reasons = append(reasons, Reason{Code: "page_output_missing", Input: name})
			} else if output != dependency.OutputHash {
				reasons = append(reasons, Reason{Code: "page_output_changed", Input: name})
			}
		}
		if len(reasons) != 0 {
			sortReasons(reasons)
			plans = append(plans, PagePlan{Page: name, Reasons: reasons})
		}
	}
	return pageReasons, plans
}
