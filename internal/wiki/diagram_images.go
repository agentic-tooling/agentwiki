package wiki

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

type RenderOptions struct {
	NoRender        bool
	AllowedTemplate string
	Timeout         time.Duration
}

type imageJob struct {
	artifact diagram.Artifact
	path     string
}

type stagedImages struct {
	embeds       map[string]string
	jobs         []imageJob
	argv         []string
	rendererHash string
	removed      []string
	retired      []string
}

func imageNamesForGeneration(diagrams diagram.Set, cfg config.Diagrams, names []string, pattern string, opts RenderOptions) []string {
	selected := make(map[string]bool)
	add := func(name string) {
		if matches, _ := matchesDiagram(pattern, name); matches {
			selected[name] = true
		}
	}
	for _, name := range names {
		if diagram.IsImagePath(name) && (!opts.NoRender || !keepImage(diagrams, cfg, name)) {
			add(name)
		}
	}
	if cfg.RendersImages() && !opts.NoRender {
		for path := range diagrams {
			add(diagram.ImagePath(path, cfg.Format))
		}
	}
	result := make([]string, 0, len(selected))
	for name := range selected {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func keepImage(diagrams diagram.Set, cfg config.Diagrams, name string) bool {
	_, exists := diagrams[diagram.TextPath(name)]
	return cfg.RendersImages() && exists && filepath.Ext(name) == "."+cfg.Format
}

// prepareImages checks cache entries and requires authorization before callers
// begin any harness work. The renderer is invoked after Markdown is staged.
func prepareImages(root, baseDir string, diagrams diagram.Set, cfg config.Diagrams, names []string, previous update.DependencyState, managed map[string]string, contents map[string][]byte, opts RenderOptions) (stagedImages, error) {
	result := stagedImages{embeds: make(map[string]string), rendererHash: update.HashBytes([]byte(cfg.Renderer))}
	known := make(map[string]update.PageDependency)
	for _, dep := range previous.Pages {
		if dep.Kind == update.KindDiagram && diagram.IsImagePath(dep.Page) {
			known[dep.Page] = dep
		}
	}
	if cfg.RendersImages() && !opts.NoRender {
		for _, artifact := range diagrams {
			if artifact.Embed {
				result.embeds[artifact.OwnerPage] = diagram.ImagePath(artifact.Path, cfg.Format)
			}
		}
	}
	var guarded []string
	for _, name := range names {
		_, owned := managed[name]
		if owned || (!opts.NoRender && keepImage(diagrams, cfg, name)) {
			guarded = append(guarded, name)
		}
	}
	if err := checkDiagramPaths(baseDir, guarded); err != nil {
		return stagedImages{}, err
	}
	for _, name := range names {
		if !diagram.IsImagePath(name) {
			return stagedImages{}, fmt.Errorf("invalid diagram image path %s", name)
		}
		content, exists := contents[name]
		previousHash, owned := managed[name]
		if !keepImage(diagrams, cfg, name) {
			if owned {
				result.retired = append(result.retired, name)
				if exists {
					if update.HashBytes(content) != previousHash {
						return stagedImages{}, fmt.Errorf("retired diagram image %s has local edits; move it before retrying", name)
					}
					delete(contents, name)
					result.removed = append(result.removed, name)
				}
			}
			continue
		}
		if opts.NoRender {
			continue
		}
		if exists && !owned {
			return stagedImages{}, fmt.Errorf("unmanaged diagram image %s conflicts with a generated path; move it before retrying", name)
		}
		artifact := diagrams[diagram.TextPath(name)]
		dep := known[name]
		if exists && dep.InputHash == update.HashBytes([]byte(artifact.Text)) && dep.RendererHash == result.rendererHash && dep.OutputHash == update.HashBytes(content) {
			continue
		}
		result.jobs = append(result.jobs, imageJob{artifact: artifact, path: name})
	}
	if len(result.jobs) == 0 {
		return result, nil
	}
	if opts.AllowedTemplate != cfg.Renderer {
		return stagedImages{}, errors.New("diagram renderer requires approval of the configured template via --allow-renderer or AGENTWIKI_ALLOWED_RENDERER")
	}
	argv, err := config.RendererArgs(cfg.Renderer)
	if err != nil {
		return stagedImages{}, fmt.Errorf("diagrams.renderer: %w", err)
	}
	argv[0], err = trustedRenderer(root, argv[0])
	if err != nil {
		return stagedImages{}, err
	}
	result.argv = argv
	return result, nil
}

func trustedRenderer(root, executable string) (string, error) {
	resolved, err := exec.LookPath(executable)
	if err != nil || !filepath.IsAbs(resolved) {
		return "", errors.New("diagram renderer must resolve to an installed executable outside the checkout")
	}
	resolved, err = filepath.EvalSymlinks(resolved)
	if err != nil {
		return "", fmt.Errorf("resolve diagram renderer executable: %w", err)
	}
	checkout, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	for dir := filepath.Dir(resolved); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if os.SameFile(info, checkout) {
			return "", errors.New("diagram renderer executable must be outside the checkout")
		}
		if filepath.Dir(dir) == dir {
			return resolved, nil
		}
	}
}

func (images stagedImages) render(ctx context.Context, root, baseDir string, idx index.Loaded, opts RenderOptions, contents map[string][]byte) ([]PageCandidate, []string, error) {
	if len(images.jobs) == 0 {
		return nil, nil, nil
	}
	workspace, err := os.MkdirTemp(baseDir, ".diagram-render-*")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(workspace) }()
	var candidates []PageCandidate
	var rendered []string
	for _, job := range images.jobs {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		data, err := renderImage(ctx, root, workspace, job, images.argv, opts.Timeout)
		if err != nil {
			return nil, nil, fmt.Errorf("render %s: %w", job.path, err)
		}
		contents[job.path] = data
		candidates = append(candidates, PageCandidate{Name: job.path, Markdown: string(data), Dependency: update.PageDependency{
			Page: job.path, Kind: update.KindDiagram, Generator: imageGenerator, IndexHash: idx.State.IndexHash,
			SourceHead: index.Head(idx.Git), InputHash: update.HashBytes([]byte(job.artifact.Text)), OutputHash: update.HashBytes(data),
			RendererHash: images.rendererHash,
		}})
		rendered = append(rendered, job.path)
	}
	return candidates, rendered, nil
}

func renderImage(ctx context.Context, root, workspace string, job imageJob, argv []string, timeout time.Duration) ([]byte, error) {
	dir, err := os.MkdirTemp(workspace, "job-*")
	if err != nil {
		return nil, err
	}
	input := filepath.Join(dir, filepath.Base(job.artifact.Path))
	output := filepath.Join(dir, filepath.Base(job.path))
	if err := os.WriteFile(input, []byte(job.artifact.Text), 0o600); err != nil {
		return nil, err
	}
	substitute := strings.NewReplacer("{input}", input, "{output}", output)
	args := make([]string, 0, len(argv)-1)
	for _, arg := range argv[1:] {
		args = append(args, substitute.Replace(arg))
	}
	result, err := (harness.ExecRunner{}).Run(ctx, root, argv[0], args, nil, "", harness.DefaultTimeout(timeout))
	if err != nil {
		return nil, fmt.Errorf("diagram renderer failed (exit %d): %w", result.ExitCode, err)
	}
	info, err := os.Lstat(output)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("diagram renderer did not write a nonempty regular output file")
	}
	return os.ReadFile(output)
}
