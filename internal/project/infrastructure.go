package project

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const infrastructureSection = "infrastructure"
const infrastructureStem = "diagrams/infrastructure"

type InfrastructureOptions struct {
	Draft           string
	Local           bool
	Renderer        string
	PuppeteerConfig string
	AsOf            time.Time
}

type InfrastructureResult struct {
	Path        string
	Unavailable string
	RenderError error
}

// Infrastructure stages a separate owner-managed section. It never consults
// cloud services, source checkouts, or private inventory files.
func (w *Workspace) Infrastructure(ctx context.Context, id string, options InfrastructureOptions) (InfrastructureResult, error) {
	input, err := w.loadInfrastructureInput(id, options)
	if err != nil {
		return InfrastructureResult{}, err
	}
	if options.Renderer == "" && options.PuppeteerConfig != "" {
		return InfrastructureResult{}, errors.New("a Chromium configuration requires a local renderer")
	}
	result := InfrastructureResult{}
	var review, source, section string
	var files []draftArtifact
	if input == nil {
		result.Unavailable = "No reviewed infrastructure attestation is available."
		review, files, err = w.infrastructureDraftBase(id, options.Draft)
		if err != nil {
			return InfrastructureResult{}, err
		}
		section = missingInfrastructure(result.Unavailable)
	} else {
		if err := validateInfrastructure(*input); err != nil {
			return InfrastructureResult{}, err
		}
		bundle, err := w.readEvidence(id, options.Draft)
		if err != nil {
			return InfrastructureResult{}, err
		}
		now := options.AsOf
		if now.IsZero() {
			now = time.Now()
		}
		result.Unavailable = infrastructureFreshness(*input, bundle.Snapshot, now)
		if result.Unavailable == "" {
			if err := validateInfrastructureCitations(*input, bundle); err != nil {
				return InfrastructureResult{}, err
			}
			source, section, err = infrastructureContent(*input, bundle)
			if err != nil {
				return InfrastructureResult{}, err
			}
			portable, err := yaml.Marshal(input)
			if err != nil {
				return InfrastructureResult{}, err
			}
			files = append(files, draftArtifact{infrastructureInput, string(portable)})
		} else {
			section = missingInfrastructure(result.Unavailable)
		}
		bundle.Review, err = mergeManagedSection(bundle.Review, infrastructureSection, section)
		if err != nil {
			return InfrastructureResult{}, err
		}
		if _, issues := verifyReferences(bundle); len(issues) != 0 {
			return InfrastructureResult{}, fmt.Errorf("infrastructure review citation in %s: %s", issues[0].Section, issues[0].Message)
		}
		review = bundle.Review
		snapshot, err := yaml.Marshal(bundle.Snapshot)
		if err != nil {
			return InfrastructureResult{}, err
		}
		files = append(files, draftArtifact{evidenceFile, string(snapshot)})
	}
	if input == nil {
		review, err = mergeManagedSection(review, infrastructureSection, section)
		if err != nil {
			return InfrastructureResult{}, err
		}
	}
	files = append(files, draftArtifact{reviewFile, review})
	if options.Draft != "" {
		peerFiles, err := w.readDraftDiagram(id, options.Draft, dataFlowSection)
		if err != nil {
			return InfrastructureResult{}, err
		}
		files = append(files, peerFiles...)
	}
	if source != "" {
		files = append(files, draftArtifact{infrastructureStem + ".mmd", source})
		if options.Renderer != "" {
			var assets []draftArtifact
			assets, result.RenderError = diagramAssets(ctx, options.Renderer, options.PuppeteerConfig, infrastructureStem, source, "Reviewed infrastructure")
			if result.RenderError == nil {
				files = append(files, assets...)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return InfrastructureResult{}, err
	}
	draft, err := w.stageProjectDraft(id, files)
	if err != nil {
		return InfrastructureResult{}, err
	}
	result.Path = filepath.ToSlash(filepath.Join(draft, reviewFile))
	return result, nil
}

func (w *Workspace) loadInfrastructureInput(id string, options InfrastructureOptions) (*infrastructureAttestation, error) {
	if options.Local {
		input, err := readInfrastructureAt(w.openLocal(id))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return input, err
	}
	if options.Draft != "" {
		input, err := readInfrastructureAt(w.openDraft(id, options.Draft))
		if err != nil || input != nil {
			return input, err
		}
	}
	return readInfrastructureAt(w.openProject(id))
}

func readInfrastructureAt(root *os.Root, openErr error) (*infrastructureAttestation, error) {
	if openErr != nil {
		return nil, openErr
	}
	input, err := readInfrastructure(root)
	return input, errors.Join(err, root.Close())
}

// Missing infrastructure can be documented before a project has collected
// application evidence. Copy any existing peer evidence without reauthoring it.
func (w *Workspace) infrastructureDraftBase(id, draft string) (_ string, _ []draftArtifact, err error) {
	approved, err := w.openProject(id)
	if err != nil {
		return "", nil, err
	}
	defer func() { err = errors.Join(err, approved.Close()) }()
	review, err := requiredText(approved, reviewFile)
	if err != nil {
		return "", nil, err
	}
	root := approved
	if draft != "" {
		root, err = w.openDraft(id, draft)
		if err != nil {
			return "", nil, err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		selected, err := readText(root, reviewFile)
		if err != nil {
			return "", nil, err
		}
		if selected.exists {
			review = selected.data
		}
	}
	evidence, err := readText(root, evidenceFile)
	if err != nil || !evidence.exists {
		return review, nil, err
	}
	return review, []draftArtifact{{evidenceFile, evidence.data}}, nil
}

func missingInfrastructure(reason string) string {
	return "## Infrastructure\n\n" + reason + "\n\n### Open infrastructure questions\n\n" +
		"- Which deployments, compute, network, storage, and managed services can the infrastructure owner attest for each environment?\n"
}

func infrastructureContent(input infrastructureAttestation, bundle EvidenceBundle) (string, string, error) {
	environments := slices.Clone(input.Environments)
	slices.SortFunc(environments, func(a, b infrastructureEnvironment) int { return strings.Compare(a.ID, b.ID) })
	var diagram, body strings.Builder
	diagram.WriteString("flowchart LR\n")
	owners := make(map[string]string)
	for _, statement := range bundle.Owners {
		owners[statement.Heading] = statement.Owner
	}
	wroteNodes := false
	for i, env := range environments {
		nodes := slices.Clone(env.Nodes)
		slices.SortFunc(nodes, func(a, b infrastructureNode) int { return strings.Compare(a.ID, b.ID) })
		prefix := fmt.Sprintf("e%d", i+1)
		labels, graphIDs := make(map[string]string), make(map[string]string)
		envLabel := env.Label + " [" + env.ID + "]"
		fmt.Fprintf(&body, "### %s\n\n", flowText(envLabel))
		if len(nodes) != 0 {
			wroteNodes = true
			fmt.Fprintf(&diagram, "  subgraph %s[\"%s\"]\n", prefix, mermaidLabel(envLabel))
			for j, node := range nodes {
				labels[node.ID] = node.Label + " (" + node.Kind + ") [" + node.ID + "]"
				graphIDs[node.ID] = fmt.Sprintf("%sn%d", prefix, j+1)
				fmt.Fprintf(&diagram, "    %s[\"%s\"]\n", graphIDs[node.ID], mermaidLabel(labels[node.ID]))
			}
		}
		if err := writeInfrastructureAssociations(&diagram, &body, env, labels, graphIDs, owners, input.Owner); err != nil {
			return "", "", err
		}
		if len(nodes) != 0 {
			diagram.WriteString("  end\n")
		}
	}
	var section strings.Builder
	fmt.Fprintf(&section, "## Infrastructure\n\nOwner: %s · Reviewed %s · Review by %s\n\nScope: %s\n\nReviewed revisions:\n\n", flowText(input.Owner), input.ReviewedOn, input.ReviewBy, flowText(input.Scope))
	for _, repo := range sortedMapKeys(input.Revisions) {
		fmt.Fprintf(&section, "- `%s` at `%s`\n", repo, input.Revisions[repo])
	}
	section.WriteByte('\n')
	source := ""
	if wroteNodes {
		source = diagram.String()
		fmt.Fprintf(&section, "```mermaid\n%s```\n\n", source)
	}
	section.WriteString(body.String())
	return source, section.String(), nil
}

func writeInfrastructureAssociations(diagram, body *strings.Builder, env infrastructureEnvironment, labels, graphIDs, owners map[string]string, attestedBy string) error {
	associations := slices.Clone(env.Associations)
	for i := range associations {
		associations[i].Evidence = sortedStrings(associations[i].Evidence)
	}
	slices.SortFunc(associations, func(a, b infrastructureAssociation) int {
		return slices.Compare([]string{a.From, a.To, a.Relation, strings.Join(a.Evidence, "\x00")}, []string{b.From, b.To, b.Relation, strings.Join(b.Evidence, "\x00")})
	})
	statements := make(map[string]string)
	for _, statement := range env.Statements {
		statements[statement.ID] = statement.Text
	}
	if len(associations) == 0 {
		body.WriteString("No reviewed infrastructure associations have been recorded for this environment.\n")
	} else {
		body.WriteString("| From | To | Association | Evidence or attestation |\n")
		// Pandoc uses separator lengths as relative widths. Reserve room for attestations.
		body.WriteString("| ---------------------- | ---------------------- | ----------------- | --------------------------------------- |\n")
	}
	connected := make(map[string]bool)
	for _, association := range associations {
		connected[association.From], connected[association.To] = true, true
		fmt.Fprintf(diagram, "    %s -->|\"%s\"| %s\n", graphIDs[association.From], mermaidLabel(association.Relation), graphIDs[association.To])
		var descriptions []string
		for _, evidence := range association.Evidence {
			if id, ok := strings.CutPrefix(evidence, "attestation:"); ok {
				descriptions = append(descriptions, flowText(attestedBy+" attests ["+id+"]: "+statements[id]))
				continue
			}
			if heading, ok := strings.CutPrefix(evidence, "owner:"); ok && owners[heading] != "" && !infrastructureText(owners[heading]) {
				return errors.New("infrastructure citation has restricted owner attribution")
			}
			citation, err := dataFlowEvidence([]string{evidence}, owners)
			if err != nil {
				return err
			}
			descriptions = append(descriptions, citation)
		}
		fmt.Fprintf(body, "| %s | %s | %s | %s |\n", flowText(labels[association.From]), flowText(labels[association.To]), flowText(association.Relation), strings.Join(descriptions, "; "))
	}
	var unconnected []string
	for _, id := range sortedMapKeys(labels) {
		if !connected[id] {
			unconnected = append(unconnected, flowText(labels[id]))
		}
	}
	if len(unconnected) != 0 {
		fmt.Fprintf(body, "\nNodes without reviewed associations: %s.\n", strings.Join(unconnected, ", "))
	}
	if len(env.Unknowns) != 0 {
		body.WriteString("\nOpen questions:\n\n")
		for _, question := range sortedStrings(env.Unknowns) {
			fmt.Fprintf(body, "- %s\n", flowText(question))
		}
	}
	body.WriteByte('\n')
	return nil
}
