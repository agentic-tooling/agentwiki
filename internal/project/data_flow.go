package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const dataFlowSection = "data-flow"
const dataFlowStem = "diagrams/data-flow"

type DataFlowOptions struct {
	Draft           string
	Renderer        string
	PuppeteerConfig string
}

type DataFlowResult struct {
	Path        string
	RenderError error
}

type flowNode struct {
	id, label, kind, boundary, mermaidID string
}

// DataFlow stages the evidence-backed transfers for a project. A requested
// renderer failure still leaves a reviewable Mermaid draft and evidence table.
func (w *Workspace) DataFlow(ctx context.Context, id string, options DataFlowOptions) (DataFlowResult, error) {
	bundle, err := w.LoadEvidence(id, options.Draft)
	if err != nil {
		return DataFlowResult{}, err
	}
	source, section, err := dataFlowContent(bundle)
	if err != nil {
		return DataFlowResult{}, err
	}
	bundle.Review, err = mergeManagedSection(bundle.Review, dataFlowSection, section)
	if err != nil {
		return DataFlowResult{}, err
	}
	if _, issues := verifyReferences(bundle); len(issues) != 0 {
		return DataFlowResult{}, fmt.Errorf("data-flow review citation in %s: %s", issues[0].Section, issues[0].Message)
	}
	snapshot, err := yaml.Marshal(bundle.Snapshot)
	if err != nil {
		return DataFlowResult{}, err
	}
	files := []draftArtifact{{reviewFile, bundle.Review}, {evidenceFile, string(snapshot)}, {dataFlowStem + ".mmd", source}}
	if options.Draft != "" {
		peerFiles, err := w.readDraftInfrastructure(id, options.Draft, bundle)
		if err != nil {
			return DataFlowResult{}, err
		}
		files = append(files, peerFiles...)
	}
	var renderErr error
	if options.Renderer != "" {
		var assets []draftArtifact
		assets, renderErr = diagramAssets(ctx, options.Renderer, options.PuppeteerConfig, dataFlowStem, source, "Project data flow")
		if renderErr == nil {
			files = append(files, assets...)
		}
	} else if options.PuppeteerConfig != "" {
		return DataFlowResult{}, errors.New("a Chromium configuration requires a local renderer")
	}
	if err := ctx.Err(); err != nil {
		return DataFlowResult{}, err
	}
	draft, err := w.stageProjectDraft(id, files)
	if err != nil {
		return DataFlowResult{}, err
	}
	return DataFlowResult{Path: filepath.ToSlash(filepath.Join(draft, reviewFile)), RenderError: renderErr}, nil
}

func dataFlowContent(bundle EvidenceBundle) (string, string, error) {
	manifest := bundle.Manifest
	nodes := make(map[string]flowNode)
	for _, repo := range manifest.Repositories {
		label := repo.Label
		if label == "" {
			label = repo.ID
		}
		nodes[repo.ID] = flowNode{id: repo.ID, label: label, kind: "service", boundary: repo.Boundary}
	}
	for _, resource := range manifest.Resources {
		kind := resource.Kind
		if kind == "" {
			kind = "resource"
		}
		nodes[resource.ID] = flowNode{id: resource.ID, label: resource.Label, kind: kind, boundary: resource.Boundary}
	}
	ids := sortedMapKeys(nodes)
	labelCounts := make(map[string]int)
	for _, node := range nodes {
		labelCounts[flowDisplayLabel(node)]++
	}
	for i, id := range ids {
		node := nodes[id]
		node.mermaidID = fmt.Sprintf("n%d", i+1)
		node.label = flowDisplayLabel(node)
		if labelCounts[node.label] > 1 {
			node.label += " [" + id + "]"
		}
		nodes[id] = node
	}
	boundaries := make(map[string]string)
	for _, boundary := range manifest.TrustBoundaries {
		boundaries[boundary.ID] = boundary.Label
	}
	connections := slices.Clone(manifest.Connections)
	for i := range connections {
		connections[i].Evidence = sortedStrings(connections[i].Evidence)
		connections[i].DataCategories = sortedStrings(connections[i].DataCategories)
	}
	slices.SortFunc(connections, compareTransfers)
	var mermaid, table strings.Builder
	mermaid.WriteString("flowchart LR\n")
	table.WriteString("| From | To | Transfer | Data categories | Trust boundaries | Evidence |\n")
	// Pandoc uses separator lengths as relative widths. Keep the citations column widest.
	table.WriteString("| ------------- | ------------- | -------------- | --------------- | ---------------- | ----------------------------- |\n")
	inside := make(map[string][]flowNode)
	for _, id := range ids {
		node := nodes[id]
		if node.boundary == "" {
			writeFlowNode(&mermaid, node, "  ")
		} else {
			inside[node.boundary] = append(inside[node.boundary], node)
		}
	}
	for i, id := range sortedMapKeys(inside) {
		fmt.Fprintf(&mermaid, "  subgraph b%d[\"%s\"]\n", i+1, mermaidLabel(boundaries[id]))
		for _, node := range inside[id] {
			writeFlowNode(&mermaid, node, "    ")
		}
		mermaid.WriteString("  end\n")
	}
	owners := make(map[string]string)
	for _, owner := range bundle.Owners {
		owners[owner.Heading] = owner.Owner
	}
	connected := make(map[string]bool)
	for _, transfer := range connections {
		from, to := nodes[transfer.From], nodes[transfer.To]
		connected[from.id], connected[to.id] = true, true
		label := transfer.Action
		categories := "Unspecified"
		if len(transfer.DataCategories) != 0 {
			categories = strings.Join(transfer.DataCategories, ", ")
			label += " (" + categories + ")"
		}
		fmt.Fprintf(&mermaid, "  %s -->|\"%s\"| %s\n", from.mermaidID, mermaidLabel(label), to.mermaidID)
		evidence, err := dataFlowEvidence(transfer.Evidence, owners)
		if err != nil {
			return "", "", err
		}
		fmt.Fprintf(&table, "| %s | %s | %s | %s | %s → %s | %s |\n", flowNodeText(from), flowNodeText(to),
			flowText(transfer.Action), flowText(categories), boundaryLabel(boundaries, from), boundaryLabel(boundaries, to), evidence)
	}
	source := mermaid.String()
	var section strings.Builder
	section.WriteString("## Data flow diagram\n\n```mermaid\n")
	section.WriteString(source)
	section.WriteString("```\n\n")
	if len(connections) == 0 {
		section.WriteString("No evidence-backed transfers have been recorded.\n")
	} else {
		section.WriteString(table.String())
	}
	var isolated []string
	for _, id := range ids {
		if !connected[id] {
			isolated = append(isolated, flowNodeText(nodes[id])+" · "+boundaryLabel(boundaries, nodes[id]))
		}
	}
	if len(isolated) != 0 {
		fmt.Fprintf(&section, "\nNodes without recorded transfers: %s.\n", strings.Join(isolated, ", "))
	}
	if len(manifest.DataFlowUnknowns) != 0 {
		section.WriteString("\n### Open data-flow questions\n\n")
		for _, question := range sortedStrings(manifest.DataFlowUnknowns) {
			fmt.Fprintf(&section, "- %s\n", flowText(question))
		}
	}
	return source, section.String(), nil
}

func sortedStrings(values []string) []string {
	result := slices.Clone(values)
	slices.Sort(result)
	return slices.Compact(result)
}

func compareTransfers(a, b Connection) int {
	return slices.Compare([]string{a.From, a.To, a.Action, strings.Join(a.DataCategories, "\x00"), strings.Join(a.Evidence, "\x00")},
		[]string{b.From, b.To, b.Action, strings.Join(b.DataCategories, "\x00"), strings.Join(b.Evidence, "\x00")})
}

func writeFlowNode(out *strings.Builder, node flowNode, indent string) {
	label := mermaidLabel(node.label)
	shape := `["%s"]`
	switch node.kind {
	case "actor":
		shape = `(["%s"])`
	case "store":
		shape = `[("%s")]`
	case "queue":
		shape = `[["%s"]]`
	}
	out.WriteString(indent + node.mermaidID)
	fmt.Fprintf(out, shape, label)
	out.WriteByte('\n')
}

// mermaidLabel uses Mermaid's decimal entities for punctuation so approved
// text cannot terminate a node, introduce a directive, or create another edge.
func mermaidLabel(value string) string {
	var output strings.Builder
	for _, char := range strings.Join(strings.Fields(value), " ") {
		if char == ' ' || char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' {
			output.WriteRune(char)
		} else {
			fmt.Fprintf(&output, "#%d;", char)
		}
	}
	return output.String()
}

func flowNodeText(node flowNode) string {
	return flowText(node.label)
}

func flowDisplayLabel(node flowNode) string {
	return strings.Join(strings.Fields(node.label), " ") + " (" + node.kind + ")"
}

// A Markdown entity displays as a literal backtick without opening a citation
// span in the source checked by the verifier.
func flowText(value string) string {
	return strings.ReplaceAll(reviewText(value), "\\`", "&#96;")
}

func boundaryLabel(boundaries map[string]string, node flowNode) string {
	if node.boundary == "" {
		return "Unspecified"
	}
	return flowText(boundaries[node.boundary])
}

func dataFlowEvidence(references []string, owners map[string]string) (string, error) {
	var entries []string
	for _, reference := range references {
		if strings.ContainsRune(reference, '`') {
			return "", errors.New("data-flow owner headings must be citable without backticks")
		}
		entry := "`" + strings.ReplaceAll(reference, "|", `\|`) + "`"
		if heading, ok := strings.CutPrefix(reference, "owner:"); ok {
			entry += " (" + flowText(owners[heading]) + ")"
		}
		entries = append(entries, entry)
	}
	return strings.Join(entries, ", "), nil
}
