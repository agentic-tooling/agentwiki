package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxFileBytes   = 500000
	DefaultWikiDir        = ".agentwiki"
	LegacyWikiDir         = ".personalwiki"
	DefaultHarnessTimeout = 5 * time.Minute
	MaxHarnessTimeout     = time.Hour
	ArchitectureSingle    = "single"
	ArchitectureSectioned = "sectioned"

	defaultModuleMinSymbols   = 5
	defaultModuleMaxDepth     = 3
	defaultModuleMaxPages     = 40
	DefaultModulePromptBytes  = 60_000
	DefaultHarnessConcurrency = 1
)

// Modules holds the module-page thresholds. Zero values mean "not configured",
// so a config file written before these keys existed keeps the defaults.
type Modules struct {
	MinSymbols        int
	MaxDepth          int
	MaxPages          int
	IncludeUnexported bool
	MaxPromptBytes    int
}

// Config is the project-level AgentWiki configuration.
type Config struct {
	WikiDir              string
	Harness              string
	Model                string
	HarnessTimeout       time.Duration
	HarnessConcurrency   int
	ArchitectureStrategy string
	NoAgentFiles         bool
	MaxFileBytes         int64
	Include              []string
	Exclude              []string
	Modules              Modules
	Links                Links
	Diagrams             *Diagrams
}

// InitOptions controls config initialization.
type InitOptions struct {
	Force bool
}

// Default returns the v0 default configuration.
func Default() Config {
	diagrams := (Diagrams{Enabled: true}).WithDefaults()
	return Config{
		WikiDir:              DefaultWikiDir,
		Harness:              "none",
		HarnessTimeout:       DefaultHarnessTimeout,
		HarnessConcurrency:   DefaultHarnessConcurrency,
		ArchitectureStrategy: ArchitectureSingle,
		NoAgentFiles:         false,
		MaxFileBytes:         defaultMaxFileBytes,
		Include:              []string{"**/*"},
		Exclude:              []string{".git/**", DefaultWikiDir + "/**", LegacyWikiDir + "/**"},
		Modules:              defaultModules(),
		Links:                Links{Style: LinkNone},
		Diagrams:             &diagrams,
	}
}

func defaultModules() Modules {
	return Modules{MinSymbols: defaultModuleMinSymbols, MaxDepth: defaultModuleMaxDepth, MaxPages: defaultModuleMaxPages, MaxPromptBytes: DefaultModulePromptBytes}
}

// Init creates the wiki directory structure and config file.
func Init(ctx context.Context, root string, cfg Config, opts InitOptions) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	if strings.TrimSpace(cfg.WikiDir) == "" {
		return errors.New("wiki directory cannot be empty")
	}

	base := filepath.Join(root, filepath.FromSlash(cfg.WikiDir))
	configPath := filepath.Join(base, "config.yaml")
	if !opts.Force {
		if _, err := os.Stat(configPath); err == nil {
			return fmt.Errorf("%s already exists; use --force to overwrite", filepath.ToSlash(filepath.Join(cfg.WikiDir, "config.yaml")))
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	for _, dir := range []string{base, filepath.Join(base, "index"), filepath.Join(base, "wiki"), filepath.Join(base, "runs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	return Write(configPath, cfg)
}

// Write writes cfg as a small, deterministic YAML document.
func Write(path string, cfg Config) error {
	if _, err := cfg.Links.Resolve(); err != nil {
		return err
	}
	strategy, err := resolveArchitectureStrategy(cfg.ArchitectureStrategy)
	if err != nil {
		return err
	}
	diagrams := cfg.ResolvedDiagrams()
	if err := diagrams.validate(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()

	w := bufio.NewWriter(file)
	fmt.Fprintf(w, "wiki_dir: %s\n", quoteYAMLString(cfg.WikiDir))
	fmt.Fprintf(w, "harness: %s\n", quoteYAMLString(cfg.Harness))
	if cfg.Model != "" {
		fmt.Fprintf(w, "model: %s\n", quoteYAMLString(cfg.Model))
	}
	timeout := cfg.HarnessTimeout
	if timeout == 0 {
		timeout = DefaultHarnessTimeout
	}
	fmt.Fprintf(w, "harness_timeout: %s\n", quoteYAMLString(timeout.String()))
	concurrency := cfg.HarnessConcurrency
	if concurrency == 0 {
		concurrency = DefaultHarnessConcurrency
	}
	fmt.Fprintf(w, "harness_concurrency: %d\n", concurrency)
	if _, err := fmt.Fprintf(w, "architecture_strategy: %s\n", quoteYAMLString(strategy)); err != nil {
		return err
	}
	fmt.Fprintf(w, "no_agent_files: %t\n", cfg.NoAgentFiles)
	fmt.Fprintf(w, "max_file_bytes: %d\n", cfg.MaxFileBytes)
	writeList(w, "include", cfg.Include)
	writeList(w, "exclude", cfg.Exclude)
	modules := cfg.ResolvedModules()
	fmt.Fprintf(w, "modules:\n")
	fmt.Fprintf(w, "  min_symbols: %d\n", modules.MinSymbols)
	fmt.Fprintf(w, "  max_depth: %d\n", modules.MaxDepth)
	fmt.Fprintf(w, "  max_pages: %d\n", modules.MaxPages)
	fmt.Fprintf(w, "  include_unexported: %t\n", modules.IncludeUnexported)
	fmt.Fprintf(w, "  max_prompt_bytes: %d\n", modules.MaxPromptBytes)
	fmt.Fprintf(w, "links:\n  style: %s\n  repo_url: %s\n", quoteYAMLString(cfg.Links.StyleOrDefault()), quoteYAMLString(cfg.Links.RepoURL))
	if _, err := fmt.Fprintf(w, "diagrams:\n  enabled: %t\n  max_nodes: %d\n  renderer: %s\n  format: %s\n", diagrams.Enabled, diagrams.MaxNodes, quoteYAMLString(diagrams.Renderer), quoteYAMLString(diagrams.Format)); err != nil {
		return err
	}
	return w.Flush()
}

func writeList(w *bufio.Writer, key string, values []string) {
	fmt.Fprintf(w, "%s:\n", key)
	for _, value := range values {
		fmt.Fprintf(w, "  - %s\n", quoteYAMLString(value))
	}
}

func quoteYAMLString(value string) string {
	return strconv.Quote(value)
}

// Load reads the small YAML subset written by Write.
func Load(path string) (Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}

	cfg := Default()
	var list *[]string
	block := ""
	scanner := bufio.NewScanner(strings.NewReader(string(content)))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indented := line != trimmed
		if block != "" && indented && !strings.HasPrefix(trimmed, "- ") {
			var err error
			switch block {
			case "modules":
				err = parseModuleKey(&cfg.Modules, trimmed)
			case "links":
				err = parseLinkKey(&cfg.Links, trimmed)
			case "diagrams":
				err = parseDiagramKey(cfg.Diagrams, trimmed)
			}
			if err != nil {
				return Config{}, err
			}
			continue
		}
		if !indented {
			block = ""
		}
		if strings.HasPrefix(trimmed, "- ") {
			if list == nil {
				return Config{}, fmt.Errorf("list item without list key: %q", line)
			}
			value, err := parseYAMLString(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			if err != nil {
				return Config{}, err
			}
			*list = append(*list, value)
			continue
		}
		list = nil
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			return Config{}, fmt.Errorf("invalid config line: %q", line)
		}
		value = strings.TrimSpace(value)
		switch key {
		case "wiki_dir":
			value, err := parseYAMLString(value)
			if err != nil {
				return Config{}, err
			}
			cfg.WikiDir = value
		case "harness":
			value, err := parseYAMLString(value)
			if err != nil {
				return Config{}, err
			}
			cfg.Harness = value
		case "model":
			value, err := parseYAMLString(value)
			if err != nil {
				return Config{}, err
			}
			cfg.Model = value
		case "harness_timeout":
			value, err := parseYAMLString(value)
			if err != nil {
				return Config{}, err
			}
			parsed, err := ParseHarnessTimeout(value)
			if err != nil {
				return Config{}, fmt.Errorf("harness_timeout: %w", err)
			}
			cfg.HarnessTimeout = parsed
		case "harness_concurrency":
			parsed, err := positiveInt(value)
			if err != nil {
				return Config{}, fmt.Errorf("harness_concurrency: %w", err)
			}
			cfg.HarnessConcurrency = parsed
		case "architecture_strategy":
			strategy, err := parseYAMLString(value)
			if err != nil {
				return Config{}, err
			}
			cfg.ArchitectureStrategy, err = resolveArchitectureStrategy(strategy)
			if err != nil {
				return Config{}, err
			}
		case "no_agent_files":
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return Config{}, fmt.Errorf("no_agent_files: %w", err)
			}
			cfg.NoAgentFiles = parsed
		case "max_file_bytes":
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return Config{}, fmt.Errorf("max_file_bytes: %w", err)
			}
			cfg.MaxFileBytes = parsed
		case "include":
			cfg.Include = nil
			list = &cfg.Include
		case "exclude":
			cfg.Exclude = nil
			list = &cfg.Exclude
		case "modules", "links", "diagrams":
			if value != "" {
				return Config{}, fmt.Errorf("%s: expected a nested block, got %q", key, value)
			}
			block = key
			if key == "diagrams" {
				defaults := cfg.ResolvedDiagrams()
				cfg.Diagrams = &defaults
			}
		default:
			return Config{}, fmt.Errorf("unknown config key %q", key)
		}
	}
	if err := scanner.Err(); err != nil {
		return Config{}, err
	}
	if _, err := cfg.Links.Resolve(); err != nil {
		return Config{}, err
	}
	if err := cfg.ResolvedDiagrams().validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func resolveArchitectureStrategy(strategy string) (string, error) {
	switch strategy {
	case "", ArchitectureSingle:
		return ArchitectureSingle, nil
	case ArchitectureSectioned:
		return ArchitectureSectioned, nil
	default:
		return "", errors.New("architecture_strategy must be single or sectioned")
	}
}

// parseModuleKey fills one key of the nested modules block.
func parseModuleKey(modules *Modules, trimmed string) error {
	key, value, ok := strings.Cut(trimmed, ":")
	if !ok {
		return fmt.Errorf("invalid modules config line: %q", trimmed)
	}
	value = strings.TrimSpace(value)
	switch key {
	case "min_symbols", "max_depth", "max_pages", "max_prompt_bytes":
		parsed, err := positiveInt(value)
		if err != nil {
			return fmt.Errorf("modules.%s: %w", key, err)
		}
		switch key {
		case "min_symbols":
			modules.MinSymbols = parsed
		case "max_depth":
			modules.MaxDepth = parsed
		case "max_pages":
			modules.MaxPages = parsed
		case "max_prompt_bytes":
			modules.MaxPromptBytes = parsed
		}
	case "include_unexported":
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("modules.include_unexported: %w", err)
		}
		modules.IncludeUnexported = parsed
	default:
		return fmt.Errorf("unknown modules config key %q", key)
	}
	return nil
}

// ResolvedModules applies defaults to settings omitted by Go callers.
func (cfg Config) ResolvedModules() Modules {
	resolved := cfg.Modules
	defaults := defaultModules()
	if resolved.MinSymbols == 0 {
		resolved.MinSymbols = defaults.MinSymbols
	}
	if resolved.MaxDepth == 0 {
		resolved.MaxDepth = defaults.MaxDepth
	}
	if resolved.MaxPages == 0 {
		resolved.MaxPages = defaults.MaxPages
	}
	if resolved.MaxPromptBytes == 0 {
		resolved.MaxPromptBytes = defaults.MaxPromptBytes
	}
	return resolved
}

func positiveInt(value string) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, err
	}
	if parsed <= 0 {
		return 0, errors.New("must be greater than 0; omit the key to use the default")
	}
	return parsed, nil
}

func ParseHarnessTimeout(value string) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return 0, errors.New("must not be empty")
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, err
	}
	if err := ValidateHarnessTimeout(parsed); err != nil {
		return 0, err
	}
	return parsed, nil
}

func ValidateHarnessTimeout(timeout time.Duration) error {
	if timeout <= 0 {
		return fmt.Errorf("must be greater than 0")
	}
	if timeout > MaxHarnessTimeout {
		return fmt.Errorf("must be %s or less", MaxHarnessTimeout)
	}
	return nil
}

func parseYAMLString(value string) (string, error) {
	if !strings.HasPrefix(value, `"`) {
		return value, nil
	}
	parsed, err := strconv.Unquote(value)
	if err != nil {
		return "", fmt.Errorf("quoted string %q: %w", value, err)
	}
	return parsed, nil
}
