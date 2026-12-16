package update

import (
	"fmt"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

// ModuleProseInputHash binds prose to the sorted file paths and content hashes
// that support it. Incoming imports and rendering settings do not affect it.
func ModuleProseInputHash(module modules.Module) string {
	var b strings.Builder
	for _, file := range module.Files {
		fmt.Fprintf(&b, "%q %q\n", file.Path, file.Hash)
	}
	return HashBytes([]byte(b.String()))
}

func missingModuleLinks(selection modules.Selection, deps []PageDependency, architectureLinks []string) map[string][]string {
	current := stringSet(selection.Pages())
	missing := make(map[string][]string)
	check := func(page string, targets []string) {
		for _, target := range targets {
			if _, ok := current[target]; !ok {
				missing[page] = append(missing[page], target)
			}
		}
	}
	check("architecture.md", architectureLinks)
	for _, dependency := range deps {
		if dependency.Prose != nil {
			check(dependency.Page, verify.ModuleLinkTargets(dependency.Page, []byte(dependency.Prose.Markdown)))
		}
	}
	return missing
}

func plannedModuleProse(selection modules.Selection, deps []PageDependency, missingLinks map[string][]string, harnessName, model string) map[string]bool {
	if harnessName == "" || harnessName == "none" {
		return nil
	}
	previous := make(map[string]*ModuleProse, len(deps))
	for _, dependency := range deps {
		previous[dependency.Page] = dependency.Prose
	}
	needsProse := make(map[string]bool, len(selection.Modules))
	for _, module := range selection.Modules {
		prose := previous[module.Page]
		needsProse[module.Page] = prose == nil || prose.Harness != harnessName || prose.Model != model ||
			prose.InputHash != ModuleProseInputHash(module) || len(missingLinks[module.Page]) > 0
	}
	return needsProse
}
