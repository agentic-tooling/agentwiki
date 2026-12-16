package project

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"gopkg.in/yaml.v3"
)

const maxReviewResponseBytes = 64 * 1024

type ReviewOptions struct {
	Draft       string
	Preview     bool
	Harness     harness.Harness
	Model       string
	Timeout     time.Duration
	PromptBytes int
}

type ReviewResult struct {
	Path    string
	Prompt  string
	Omitted int
}

type reviewRun struct {
	Generator    string `json:"generator"`
	Model        string `json:"model,omitempty"`
	SnapshotHash string `json:"snapshot_hash"`
	BaseReview   string `json:"base_review_sha256"`
	PromptHash   string `json:"prompt_sha256,omitempty"`
	Omitted      int    `json:"omitted_entries,omitempty"`
}

// GenerateReview proposes a new draft from portable evidence. Preview never
// invokes a harness, and no mode reads source checkouts or modifies approved docs.
func (w *Workspace) GenerateReview(ctx context.Context, id string, options ReviewOptions) (ReviewResult, error) {
	bundle, err := w.LoadEvidence(id, options.Draft)
	if err != nil {
		return ReviewResult{}, err
	}
	baseReview := bundle.Review
	content := offlineReview(bundle)
	run := reviewRun{Generator: "outline", SnapshotHash: bundle.Snapshot.Digest, BaseReview: digestText(baseReview)}
	if options.Harness == nil && options.Preview {
		return ReviewResult{}, errors.New("select a harness explicitly to preview its prompt")
	}
	if options.Harness != nil {
		limit := options.PromptBytes
		if limit == 0 {
			limit = DefaultReviewPromptBytes
		}
		packet, err := makeReviewPacket(bundle, limit)
		if err != nil {
			return ReviewResult{}, err
		}
		if options.Preview {
			return ReviewResult{Prompt: packet.prompt, Omitted: packet.omitted}, nil
		}
		// Reject invalid region structure before creating a process or a draft.
		if _, err := mergeReview(id, bundle.Manifest.Project, baseReview, ""); err != nil {
			return ReviewResult{}, err
		}
		result, err := runReviewHarness(ctx, options, packet.prompt)
		if err != nil {
			return ReviewResult{}, err
		}
		content, err = validateReviewResponse(result.Markdown, packet)
		if err != nil {
			return ReviewResult{}, err
		}
		run.Generator, run.Model = options.Harness.Name(), result.EffectiveModel
		if run.Model == "" {
			run.Model = options.Model
		}
		run.PromptHash, run.Omitted = digestText(packet.prompt), packet.omitted
	}
	bundle.Review, err = mergeReview(id, bundle.Manifest.Project, baseReview, renderReviewBody(bundle, content))
	if err != nil {
		return ReviewResult{}, err
	}
	if _, issues := verifyReferences(bundle); len(issues) != 0 {
		return ReviewResult{}, fmt.Errorf("draft citation in %s: %s", issues[0].Section, issues[0].Message)
	}
	if err := ctx.Err(); err != nil {
		return ReviewResult{}, err
	}
	path, err := w.stageReview(id, bundle, run)
	return ReviewResult{Path: path, Omitted: run.Omitted}, err
}

func runReviewHarness(ctx context.Context, options ReviewOptions, prompt string) (_ harness.RunResult, err error) {
	dir, err := os.MkdirTemp("", "agentwiki-project-review-*")
	if err != nil {
		return harness.RunResult{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	timeout := harness.DefaultTimeout(options.Timeout)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := options.Harness.Generate(runCtx, harness.RunRequest{
		Page: reviewFile, WorkDir: dir, Prompt: prompt, Model: options.Model, Timeout: timeout, Purpose: harness.ProjectReviewPurpose,
	})
	if contextErr := runCtx.Err(); contextErr != nil {
		return harness.RunResult{}, fmt.Errorf("review harness: %w", contextErr)
	}
	if err != nil || result.ExitCode != 0 {
		return harness.RunResult{}, fmt.Errorf("%s could not draft the review. Check the harness configuration and authentication", options.Harness.Name())
	}
	return result, nil
}

func validateReviewResponse(response string, packet reviewPacket) (reviewContent, error) {
	if len(response) > maxReviewResponseBytes {
		return reviewContent{}, errors.New("review harness response exceeds the size limit")
	}
	var content reviewContent
	decoder := json.NewDecoder(strings.NewReader(response))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&content); err != nil || strings.TrimSpace(response) == "null" || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return reviewContent{}, errors.New("review harness must return one review JSON object")
	}
	for _, section := range content.sections() {
		for _, claim := range section.claims {
			if strings.TrimSpace(claim.Text) == "" || !packetText(claim.Text) || len(claim.Evidence) == 0 {
				return reviewContent{}, fmt.Errorf("review harness returned an invalid or uncited paragraph in %s", section.heading)
			}
			ownerBacked := false
			for _, citation := range claim.Evidence {
				if !packet.allowed[citation] {
					return reviewContent{}, fmt.Errorf("review harness used a citation outside the approved prompt in %s", section.heading)
				}
				owner, ok := strings.CutPrefix(citation, "owner:")
				ownerBacked = ownerBacked || (ok && deploymentHeading(owner))
			}
			if section.heading == "Deployment and releases" && !ownerBacked {
				return reviewContent{}, errors.New("deployment or release claims require an attributed deployment owner citation")
			}
		}
	}
	for _, question := range content.Questions {
		if !strings.HasSuffix(strings.TrimSpace(question), "?") || !packetText(question) {
			return reviewContent{}, errors.New("review harness returned an invalid open question")
		}
	}
	return content, nil
}

func (w *Workspace) stageReview(id string, bundle EvidenceBundle, run reviewRun) (_ string, err error) {
	snapshot, err := yaml.Marshal(bundle.Snapshot)
	if err != nil {
		return "", err
	}
	record, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return "", err
	}
	for _, dir := range []string{localDir, filepath.Join(localDir, id)} {
		if err := ensureDirectory(w.root, dir, 0o700); err != nil {
			return "", err
		}
	}
	local, err := w.openLocal(id)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, local.Close()) }()
	if err := ensureDirectory(local, "drafts", 0o700); err != nil {
		return "", err
	}
	draft := filepath.Join("drafts", "run-"+strings.ToLower(rand.Text()))
	if err := local.Mkdir(draft, 0o700); err != nil {
		return "", err
	}
	for _, artifact := range []struct{ name, data string }{
		{reviewFile, bundle.Review},
		{evidenceFile, string(snapshot)},
		{"generation.json", string(record) + "\n"},
	} {
		if err := createText(local, filepath.Join(draft, artifact.name), artifact.data, 0o600); err != nil {
			return "", errors.Join(err, local.RemoveAll(draft))
		}
	}
	return filepath.ToSlash(filepath.Join(localDir, id, draft, reviewFile)), nil
}
