package project

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/secrets"
	"gopkg.in/yaml.v3"
)

const (
	evidenceFile           = "evidence.yaml"
	contextFile            = "context.md"
	checkoutCollectionMode = "from-checkouts"
)

type EvidenceSnapshot struct {
	Version        int                  `yaml:"version"`
	ProjectID      string               `yaml:"project_id"`
	ManifestHash   string               `yaml:"manifest_hash"`
	Repositories   []RepositoryEvidence `yaml:"repositories"`
	Owners         []OwnerEvidence      `yaml:"owners,omitempty"`
	CollectionMode string               `yaml:"collection_mode,omitempty" json:",omitempty"`
	Digest         string               `yaml:"snapshot_hash"`
}

type RepositoryEvidence struct {
	ID        string         `yaml:"id"`
	Revision  string         `yaml:"revision"`
	IndexHash string         `yaml:"index_hash"`
	Files     []FileEvidence `yaml:"files,omitempty"`
}

type FileEvidence struct {
	Path    string           `yaml:"path"`
	Hash    string           `yaml:"sha256"`
	Lines   int              `yaml:"lines"`
	Ranges  []LineRange      `yaml:"ranges"`
	Symbols []SymbolEvidence `yaml:"symbols,omitempty"`
}

type LineRange struct {
	Start int `yaml:"start"`
	End   int `yaml:"end"`
}

type SymbolEvidence struct {
	Name  string `yaml:"name"`
	Start int    `yaml:"start"`
	End   int    `yaml:"end"`
}

type OwnerEvidence struct {
	Heading string `yaml:"heading"`
	Hash    string `yaml:"sha256"`
}

// EvidenceBundle contains the approved inputs needed to generate a review without
// reading source checkouts or sending raw indexes to a harness.
type EvidenceBundle struct {
	Manifest Manifest
	Snapshot EvidenceSnapshot
	Owners   []OwnerStatement
	Review   string
}

type projectInputs struct {
	manifest Manifest
	review   string
	owners   map[string][]ownerSection
}

type selection map[string]map[string][]LineRange

var symbolName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]{0,63}$`)

func loadProjectInputs(root *os.Root) (projectInputs, error) {
	manifest, err := loadManifest(root)
	if err != nil {
		return projectInputs{}, err
	}
	review, err := requiredText(root, reviewFile)
	if err != nil {
		return projectInputs{}, err
	}
	context, err := requiredText(root, contextFile)
	if err != nil {
		return projectInputs{}, err
	}
	return projectInputs{manifest: manifest, review: review, owners: ownerStatements(context)}, nil
}

func requiredText(root *os.Root, name string) (string, error) {
	file, err := readText(root, name)
	if err == nil && !file.exists {
		err = fmt.Errorf("%s: %w", name, fs.ErrNotExist)
	}
	return file.data, err
}

// Collect validates every source and stages a single portable snapshot in a new
// local draft. Failed collection leaves approved files and previous drafts intact.
func (w *Workspace) Collect(ctx context.Context, id string, options SourceOptions) (_ string, err error) {
	root, err := w.openProject(id)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	inputs, err := loadProjectInputs(root)
	if err != nil {
		return "", err
	}
	selected, owners, err := selectEvidence(inputs)
	if err != nil {
		return "", err
	}
	bindings, err := w.bindings(id, inputs.manifest)
	if err != nil {
		return "", err
	}
	manifestHash, err := digest(inputs.manifest)
	if err != nil {
		return "", err
	}
	snapshot := EvidenceSnapshot{Version: 1, ProjectID: id, ManifestHash: manifestHash, Owners: owners}
	if options.FromCheckouts {
		snapshot.CollectionMode = checkoutCollectionMode
	}
	var used []sourceBinding
	for _, repository := range inputs.manifest.Repositories {
		checkout, err := w.resolveSource(bindings[repository.ID], used)
		if err != nil {
			return "", fmt.Errorf("repository %s: %w", repository.ID, err)
		}
		used = append(used, checkout)
		loaded, err := readSource(ctx, checkout, repository, selected[repository.ID], options)
		if err != nil {
			return "", fmt.Errorf("repository %s: %w", repository.ID, err)
		}
		recorded, err := recordRepository(repository, loaded, selected[repository.ID])
		if err != nil {
			return "", fmt.Errorf("repository %s: %w", repository.ID, err)
		}
		snapshot.Repositories = append(snapshot.Repositories, recorded)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	snapshot.Digest, err = snapshotHash(snapshot)
	if err != nil {
		return "", err
	}
	return w.stageEvidence(id, snapshot)
}

func selectEvidence(inputs projectInputs) (selection, []OwnerEvidence, error) {
	selected := make(selection)
	for _, repository := range inputs.manifest.Repositories {
		selected[repository.ID] = make(map[string][]LineRange)
	}
	owners := make(map[string]OwnerEvidence)
	for _, use := range useReferences(inputs.manifest, inputs.review, reviewFile) {
		ref, err := ParseReference(use.raw)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: invalid citation: %w", use.section, err)
		}
		if ref.Owner != "" {
			statement, err := selectOwner(inputs.owners, ref.Owner)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", use.section, err)
			}
			hash, err := digest(statement)
			if err != nil {
				return nil, nil, err
			}
			owners[ref.Owner] = OwnerEvidence{Heading: ref.Owner, Hash: hash}
			continue
		}
		files, exists := selected[ref.Repository]
		if !exists {
			return nil, nil, fmt.Errorf("%s: unknown repository %s", use.section, ref.Repository)
		}
		files[ref.Path] = append(files[ref.Path], LineRange{Start: ref.Start, End: ref.End})
	}
	var selectedOwners []OwnerEvidence
	for _, heading := range sortedMapKeys(owners) {
		selectedOwners = append(selectedOwners, owners[heading])
	}
	return selected, selectedOwners, nil
}

func sortedMapKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func recordRepository(repository Repository, loaded sourceIndex, files map[string][]LineRange) (RepositoryEvidence, error) {
	result := RepositoryEvidence{ID: repository.ID, Revision: repository.Revision(), IndexHash: loaded.hash}
	records := make(map[string]index.FileRecord, len(loaded.files))
	for _, file := range loaded.files {
		records[file.Path] = file
	}
	selected := make(map[string][]index.SymbolRecord)
	for _, symbol := range loaded.symbols {
		if _, ok := files[symbol.File]; ok {
			selected[symbol.File] = append(selected[symbol.File], symbol)
		}
	}
	for _, file := range sortedMapKeys(files) {
		record := records[file]
		if record.SecretLike || record.Kind == index.FileKindSecretLike || !sha256Digest.MatchString(record.Hash) || record.Lines < 0 {
			return RepositoryEvidence{}, fmt.Errorf("file %s has no permitted indexed evidence", file)
		}
		entry := FileEvidence{Path: file, Hash: record.Hash, Lines: record.Lines}
		ranges := append([]LineRange(nil), files[file]...)
		sort.Slice(ranges, func(i, j int) bool {
			if ranges[i].Start != ranges[j].Start {
				return ranges[i].Start < ranges[j].Start
			}
			return ranges[i].End < ranges[j].End
		})
		for _, span := range ranges {
			if !validRange(span, record.Lines) {
				return RepositoryEvidence{}, fmt.Errorf("file %s: range %d-%d exceeds indexed lines (1-%d)", file, span.Start, span.End, record.Lines)
			}
			if len(entry.Ranges) == 0 || entry.Ranges[len(entry.Ranges)-1] != span {
				entry.Ranges = append(entry.Ranges, span)
			}
		}
		for _, symbol := range selected[file] {
			span := LineRange{Start: symbol.StartLine, End: symbol.EndLine}
			if span.Start > 0 && entry.covers(span) && symbolName.MatchString(symbol.Name) && !secrets.IsSecretLike(strings.ToLower(symbol.Name)) {
				entry.Symbols = append(entry.Symbols, SymbolEvidence{Name: symbol.Name, Start: span.Start, End: span.End})
				if len(entry.Symbols) == 16 {
					break
				}
			}
		}
		result.Files = append(result.Files, entry)
	}
	return result, nil
}

func validRange(span LineRange, lines int) bool {
	return span == (LineRange{}) || (span.Start >= 1 && span.End >= span.Start && span.End <= lines)
}

func (file FileEvidence) covers(requested LineRange) bool {
	if !validRange(requested, file.Lines) {
		return false
	}
	for _, approved := range file.Ranges {
		if approved == (LineRange{}) || (requested.Start > 0 && approved.Start <= requested.Start && approved.End >= requested.End) {
			return true
		}
	}
	return false
}

func snapshotHash(snapshot EvidenceSnapshot) (string, error) {
	snapshot.Digest = ""
	return digest(snapshot)
}

func (w *Workspace) stageEvidence(id string, snapshot EvidenceSnapshot) (_ string, err error) {
	data, err := yaml.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	local, err := w.openLocal(id)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, local.Close()) }()
	if err := ensureDirectory(local, "drafts", 0o700); err != nil {
		return "", err
	}
	draft := "run-" + strings.ToLower(rand.Text())
	name := filepath.Join("drafts", draft)
	if err := local.Mkdir(name, 0o700); err != nil {
		return "", err
	}
	if err := createText(local, filepath.Join(name, evidenceFile), string(data), 0o600); err != nil {
		return "", errors.Join(err, local.Remove(name))
	}
	return filepath.ToSlash(filepath.Join(localDir, id, name, evidenceFile)), nil
}
