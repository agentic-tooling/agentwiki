package project

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/secrets"
)

type VerifyOptions struct {
	Draft  string
	Live   bool
	Source SourceOptions
}

type VerificationReport struct {
	ProjectID      string              `json:"project_id"`
	Draft          string              `json:"draft,omitempty"`
	LiveRequested  bool                `json:"live_requested"`
	ValidCitations int                 `json:"valid_citations"`
	Repositories   []RepositoryStatus  `json:"repositories"`
	Issues         []VerificationIssue `json:"issues"`
	OK             bool                `json:"ok"`
}

type RepositoryStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type VerificationIssue struct {
	Section    string `json:"section"`
	Repository string `json:"repository,omitempty"`
	Message    string `json:"message"`
}

// LoadEvidence opens the selected approved or draft inputs and validates the
// portable evidence, without using source checkouts or invoking Git.
func (w *Workspace) LoadEvidence(id, draft string) (EvidenceBundle, error) {
	bundle, err := w.readEvidence(id, draft)
	if err != nil {
		return EvidenceBundle{}, err
	}
	_, issues := verifyReferences(bundle)
	if len(issues) != 0 {
		return EvidenceBundle{}, fmt.Errorf("%s: %s", issues[0].Section, issues[0].Message)
	}
	return bundle, nil
}

func (w *Workspace) readEvidence(id, draft string) (_ EvidenceBundle, err error) {
	root, err := w.openProject(id)
	if err != nil {
		return EvidenceBundle{}, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	inputs, err := loadProjectInputs(root)
	if err != nil {
		return EvidenceBundle{}, err
	}
	evidenceRoot := root
	review := inputs.review
	if draft != "" {
		evidenceRoot, err = w.openDraft(id, draft)
		if err != nil {
			return EvidenceBundle{}, err
		}
		defer func() { err = errors.Join(err, evidenceRoot.Close()) }()
		draftReview, err := readText(evidenceRoot, reviewFile)
		if err != nil {
			return EvidenceBundle{}, err
		}
		if draftReview.exists {
			review = draftReview.data
		}
	}
	snapshot, err := readYAML[EvidenceSnapshot](evidenceRoot, evidenceFile)
	if err != nil {
		return EvidenceBundle{}, fmt.Errorf("recorded evidence unavailable: %w", err)
	}
	if err := validateSnapshot(id, inputs.manifest, snapshot); err != nil {
		return EvidenceBundle{}, err
	}
	bundle := EvidenceBundle{Manifest: inputs.manifest, Snapshot: snapshot, Review: review}
	for _, owner := range snapshot.Owners {
		statement, err := selectOwner(inputs.owners, owner.Heading)
		if err != nil {
			return EvidenceBundle{}, err
		}
		hash, err := digest(statement)
		if err != nil {
			return EvidenceBundle{}, err
		}
		if hash != owner.Hash {
			return EvidenceBundle{}, fmt.Errorf("%s: cited owner statement changed under %q", contextFile, owner.Heading)
		}
		bundle.Owners = append(bundle.Owners, statement)
	}
	return bundle, nil
}

func (w *Workspace) openDraft(id, draft string) (_ *os.Root, err error) {
	if _, err := projectPath(draft); err != nil {
		return nil, fmt.Errorf("draft: %w", err)
	}
	local, err := w.openLocal(id)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, local.Close()) }()
	if err := checkDirectory(local, "drafts"); err != nil {
		return nil, err
	}
	name := filepath.Join("drafts", draft)
	if err := checkDirectory(local, name); err != nil {
		return nil, err
	}
	return local.OpenRoot(name)
}

func validateSnapshot(id string, manifest Manifest, snapshot EvidenceSnapshot) error {
	if snapshot.Version != 1 || snapshot.ProjectID != id {
		return errors.New("evidence snapshot version or project ID does not match")
	}
	if snapshot.CollectionMode != "" && snapshot.CollectionMode != checkoutCollectionMode {
		return errors.New("evidence snapshot has an unsupported collection mode")
	}
	hash, err := snapshotHash(snapshot)
	if err != nil {
		return err
	}
	if snapshot.Digest != hash {
		return errors.New("evidence snapshot digest mismatch")
	}
	manifestHash, err := digest(manifest)
	if err != nil {
		return err
	}
	if manifestHash != snapshot.ManifestHash {
		return errors.New("project.yaml changed since evidence collection")
	}
	if len(manifest.Repositories) != len(snapshot.Repositories) {
		return errors.New("evidence snapshot repository set does not match project.yaml")
	}
	for i, repo := range snapshot.Repositories {
		spec := manifest.Repositories[i]
		if repo.ID != spec.ID || repo.Revision != spec.Revision() || !sha256Digest.MatchString(repo.IndexHash) {
			return fmt.Errorf("evidence snapshot has an invalid identity for repository %s", spec.ID)
		}
		files := make(map[string]bool)
		for _, file := range repo.Files {
			if err := sourcePath(file.Path); err != nil || files[file.Path] || !sha256Digest.MatchString(file.Hash) || file.Lines < 0 || len(file.Ranges) == 0 {
				return fmt.Errorf("evidence snapshot has invalid file metadata for repository %s", repo.ID)
			}
			files[file.Path] = true
			for _, span := range file.Ranges {
				if !validRange(span, file.Lines) {
					return fmt.Errorf("evidence snapshot has an invalid range in %s:%s", repo.ID, file.Path)
				}
			}
			if len(file.Symbols) > 16 {
				return fmt.Errorf("evidence snapshot has too many symbol records in %s:%s", repo.ID, file.Path)
			}
			for _, symbol := range file.Symbols {
				if !symbolName.MatchString(symbol.Name) || secrets.IsSecretLike(strings.ToLower(symbol.Name)) || symbol.Start < 1 || !file.covers(LineRange{Start: symbol.Start, End: symbol.End}) {
					return fmt.Errorf("evidence snapshot has invalid symbol metadata in %s:%s", repo.ID, file.Path)
				}
			}
		}
	}
	owners := make(map[string]bool)
	for _, owner := range snapshot.Owners {
		if owner.Heading == "" || owners[owner.Heading] || !sha256Digest.MatchString(owner.Hash) {
			return errors.New("evidence snapshot has invalid owner evidence")
		}
		owners[owner.Heading] = true
	}
	return nil
}

func verifyReferences(bundle EvidenceBundle) (int, []VerificationIssue) {
	return verifyReferenceUses(bundle, useReferences(bundle.Manifest, bundle.Review, reviewFile))
}

func verifyReferenceUses(bundle EvidenceBundle, references []referenceUse) (int, []VerificationIssue) {
	files := make(map[string]map[string]FileEvidence)
	for _, repo := range bundle.Snapshot.Repositories {
		files[repo.ID] = make(map[string]FileEvidence)
		for _, file := range repo.Files {
			files[repo.ID][file.Path] = file
		}
	}
	owners := make(map[string]bool)
	for _, owner := range bundle.Owners {
		owners[owner.Heading] = true
	}
	valid := 0
	var issues []VerificationIssue
	for _, use := range references {
		ref, err := ParseReference(use.raw)
		issue := VerificationIssue{Section: use.section, Repository: ref.Repository}
		switch {
		case err != nil:
			issue.Message = "invalid citation: " + err.Error()
		case ref.Owner != "" && !owners[ref.Owner]:
			issue.Message = fmt.Sprintf("owner heading %q is absent from the recorded evidence", ref.Owner)
		case ref.Owner != "":
		case files[ref.Repository] == nil:
			issue.Message = "unknown repository in citation"
		default:
			file, found := files[ref.Repository][ref.Path]
			if !found || !file.covers(LineRange{Start: ref.Start, End: ref.End}) {
				issue.Message = fmt.Sprintf("file or range for %s is absent from the recorded evidence", ref.Path)
			}
		}
		if issue.Message == "" {
			valid++
		} else {
			issues = append(issues, issue)
		}
	}
	return valid, issues
}

func (w *Workspace) Verify(ctx context.Context, id string, options VerifyOptions) VerificationReport {
	report := VerificationReport{ProjectID: id, Draft: options.Draft, LiveRequested: options.Live}
	bundle, err := w.readEvidence(id, options.Draft)
	if err != nil {
		report.Issues = append(report.Issues, VerificationIssue{Section: evidenceFile, Message: err.Error()})
		return report
	}
	report.ValidCitations, report.Issues = verifyReferences(bundle)
	if options.Live {
		statuses, issues := w.verifyLive(ctx, id, bundle, options.Source)
		report.Repositories = statuses
		report.Issues = append(report.Issues, issues...)
	} else {
		for _, repo := range bundle.Snapshot.Repositories {
			report.Repositories = append(report.Repositories, RepositoryStatus{ID: repo.ID, Status: "live drift not checked"})
		}
	}
	report.OK = len(report.Issues) == 0
	return report
}

func (w *Workspace) verifyLive(ctx context.Context, id string, bundle EvidenceBundle, options SourceOptions) ([]RepositoryStatus, []VerificationIssue) {
	options.FromCheckouts = bundle.Snapshot.CollectionMode == checkoutCollectionMode
	bindings, bindingErr := w.bindings(id, bundle.Manifest)
	var used []sourceBinding
	var statuses []RepositoryStatus
	var issues []VerificationIssue
	for i, repository := range bundle.Manifest.Repositories {
		status := RepositoryStatus{ID: repository.ID, Status: "verified"}
		err := bindingErr
		if err == nil {
			var source sourceBinding
			source, err = w.resolveSource(bindings[repository.ID], used)
			if err == nil {
				used = append(used, source)
				err = compareLive(ctx, source, repository, bundle.Snapshot.Repositories[i], options)
			}
		}
		if err != nil {
			status.Status = "unverified"
			issues = append(issues, VerificationIssue{Section: "live checkout", Repository: repository.ID, Message: err.Error()})
		}
		statuses = append(statuses, status)
	}
	return statuses, issues
}

func compareLive(ctx context.Context, source sourceBinding, repository Repository, expected RepositoryEvidence, options SourceOptions) error {
	selected := make(map[string][]LineRange)
	for _, file := range expected.Files {
		selected[file.Path] = file.Ranges
	}
	loaded, err := readSource(ctx, source, repository, selected, options)
	if err != nil {
		return err
	}
	if loaded.hash != expected.IndexHash {
		return errors.New("source index hash differs from the reviewed snapshot")
	}
	actual, err := recordRepository(repository, loaded, selected)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, actual) {
		return errors.New("selected source evidence differs from the reviewed snapshot")
	}
	return nil
}
