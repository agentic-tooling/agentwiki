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
		if dependency.Kind == KindDiagram && diagram.IsPath(dependency.Page) {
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
	configChanged := previous.Enabled != settings.Enabled || previous.MaxNodes != settings.MaxNodes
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
	imagePlans, embeds := planImages(opts, after, settings)
	for _, dependency := range opts.Dependencies {
		if dependency.Kind != KindIndex && dependency.Kind != KindModule {
			continue
		}
		if dependency.DiagramImage != embeds[dependency.Page] && len(pageReasons[dependency.Page]) == 0 {
			pageReasons[dependency.Page] = []Reason{{Code: "diagram_config_changed", Input: "diagrams.renderer"}}
		}
	}
	return pageReasons, append(plans, imagePlans...)
}

func planImages(opts PlanOptions, diagrams diagram.Set, settings config.Diagrams) ([]PagePlan, map[string]string) {
	known := make(map[string]PageDependency)
	var names []string
	for _, dep := range opts.Dependencies {
		if dep.Kind == KindDiagram && diagram.IsImagePath(dep.Page) {
			known[dep.Page] = dep
			names = append(names, dep.Page)
		}
	}
	expected := make(map[string]string)
	embeds := make(map[string]string)
	if settings.RendersImages() {
		for _, artifact := range diagrams {
			image := diagram.ImagePath(artifact.Path, settings.Format)
			names = append(names, image)
			expected[image] = HashBytes([]byte(artifact.Text))
			if artifact.Embed {
				embeds[artifact.OwnerPage] = image
			}
		}
	}
	if opts.FallbackReason != "" {
		for _, name := range opts.FallbackPages {
			if diagram.IsImagePath(name) {
				names = append(names, name)
			}
		}
	}
	var plans []PagePlan
	for _, name := range sortedUnique(names) {
		dep := known[name]
		var reason string
		switch {
		case opts.FallbackReason != "":
			reason = opts.FallbackReason
		case expected[name] == "" || (dep.Page != "" && dep.RendererHash != HashBytes([]byte(settings.Renderer))):
			reason = "diagram_config_changed"
		case dep.Page == "":
			reason = "diagram_image_missing"
		case dep.InputHash != expected[name]:
			reason = "diagram_input_changed"
		case opts.CurrentPageOutputs != nil:
			if output, ok := opts.CurrentPageOutputs[name]; !ok {
				reason = "diagram_image_missing"
			} else if output != dep.OutputHash {
				reason = "diagram_image_changed"
			}
		}
		if reason != "" {
			plans = append(plans, PagePlan{Page: name, Reasons: []Reason{{Code: reason, Input: name}}})
		}
	}
	return plans, embeds
}
