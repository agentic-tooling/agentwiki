package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestWriteAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := Default()
	cfg.Harness = "codex"
	cfg.Model = "gpt-5.6-terra"
	cfg.HarnessTimeout = 90 * time.Second
	cfg.NoAgentFiles = true
	cfg.Include = []string{"cmd/**", "internal/**"}
	cfg.Exclude = []string{".git/**", ".personalwiki/**", "vendor/**"}

	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("Load() = %#v, want %#v", got, cfg)
	}
}

func TestInitDoesNotOverwriteWithoutForce(t *testing.T) {
	root := t.TempDir()
	cfg := Default()
	if err := Init(t.Context(), root, cfg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := Init(t.Context(), root, cfg, InitOptions{}); err == nil {
		t.Fatal("second Init() succeeded without force, want error")
	}
	if err := Init(t.Context(), root, cfg, InitOptions{Force: true}); err != nil {
		t.Fatalf("Init(force) = %v, want nil", err)
	}
}

func TestDefaultConfigIsValidYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := Write(path, Default()); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `  - "**/*"`) {
		t.Fatalf("default include glob was not quoted:\n%s", content)
	}

	var parsed struct {
		WikiDir        string   `yaml:"wiki_dir"`
		Harness        string   `yaml:"harness"`
		Model          string   `yaml:"model"`
		HarnessTimeout string   `yaml:"harness_timeout"`
		NoAgentFiles   bool     `yaml:"no_agent_files"`
		MaxFileBytes   int64    `yaml:"max_file_bytes"`
		Include        []string `yaml:"include"`
		Exclude        []string `yaml:"exclude"`
	}
	if err := yaml.Unmarshal(content, &parsed); err != nil {
		t.Fatalf("yaml.Unmarshal(default config) = %v\n%s", err, content)
	}
	if !reflect.DeepEqual(parsed.Include, []string{"**/*"}) {
		t.Fatalf("parsed.Include = %#v, want %#v", parsed.Include, []string{"**/*"})
	}
	if parsed.HarnessTimeout != DefaultHarnessTimeout.String() {
		t.Fatalf("parsed.HarnessTimeout = %q, want %q", parsed.HarnessTimeout, DefaultHarnessTimeout.String())
	}
}

func TestLoadLegacyConfigMissingModelAndTimeoutUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := strings.Join([]string{
		`wiki_dir: ".agentwiki"`,
		`harness: "codex"`,
		`no_agent_files: false`,
		`max_file_bytes: 500000`,
		`include:`,
		`  - "**/*"`,
		`exclude:`,
		`  - ".git/**"`,
		`  - ".agentwiki/**"`,
		`  - ".personalwiki/**"`,
		``,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "" {
		t.Fatalf("Model = %q, want empty legacy default", cfg.Model)
	}
	if cfg.HarnessTimeout != DefaultHarnessTimeout {
		t.Fatalf("HarnessTimeout = %v, want %v", cfg.HarnessTimeout, DefaultHarnessTimeout)
	}
}

func TestLoadRejectsInvalidHarnessTimeout(t *testing.T) {
	tests := []string{"", "0s", "-1s", "90m", "not-a-duration"}
	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			cfg := Default()
			if err := Write(path, cfg); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			content = []byte(strings.Replace(string(content), `harness_timeout: "5m0s"`, `harness_timeout: "`+value+`"`, 1))
			if err := os.WriteFile(path, content, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("Load accepted invalid harness_timeout")
			}
		})
	}
}

func TestConfigStringsRoundTripYAMLSensitiveValues(t *testing.T) {
	values := []string{
		`C:\xtools`,
		`a\xb`,
		`a"b`,
		`has: colon`,
		"tab\there",
		"line\nbreak",
		"escape\x1bb",
		"héllo",
	}

	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			cfg := Default()
			cfg.WikiDir = value
			cfg.Harness = value
			cfg.Model = value
			cfg.Include = []string{value}
			cfg.Exclude = []string{value}

			if err := Write(path, cfg); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			got, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, cfg) {
				t.Fatalf("Load() = %#v, want %#v\n%s", got, cfg, content)
			}

			var parsed struct {
				WikiDir string   `yaml:"wiki_dir"`
				Harness string   `yaml:"harness"`
				Model   string   `yaml:"model"`
				Include []string `yaml:"include"`
				Exclude []string `yaml:"exclude"`
			}
			if err := yaml.Unmarshal(content, &parsed); err != nil {
				t.Fatalf("yaml.Unmarshal() = %v\n%s", err, content)
			}
			if parsed.WikiDir != value || parsed.Harness != value || parsed.Model != value ||
				!reflect.DeepEqual(parsed.Include, []string{value}) ||
				!reflect.DeepEqual(parsed.Exclude, []string{value}) {
				t.Fatalf("yaml parsed %#v, want all string fields = %q\n%s", parsed, value, content)
			}
		})
	}
}

func TestLoadModulesBlockAndLegacyDefaults(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "configured.yaml")
	content := strings.Join([]string{
		`wiki_dir: ".agentwiki"`,
		`harness: "none"`,
		`harness_concurrency: 3`,
		`modules:`,
		`  min_symbols: 9`,
		`  max_depth: 1`,
		`  max_pages: 7`,
		`  include_unexported: true`,
		`  max_prompt_bytes: 12000`,
		`exclude:`,
		`  - ".git/**"`,
		``,
	}, "\n")
	if err := os.WriteFile(configured, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(configured)
	if err != nil {
		t.Fatal(err)
	}
	want := Modules{MinSymbols: 9, MaxDepth: 1, MaxPages: 7, IncludeUnexported: true, MaxPromptBytes: 12_000}
	if cfg.Modules != want {
		t.Fatalf("Modules = %#v, want %#v", cfg.Modules, want)
	}
	if cfg.HarnessConcurrency != 3 {
		t.Fatalf("HarnessConcurrency = %d, want 3", cfg.HarnessConcurrency)
	}
	if !reflect.DeepEqual(cfg.Exclude, []string{".git/**"}) {
		t.Fatalf("Exclude = %#v, want the list after the modules block", cfg.Exclude)
	}

	legacy := filepath.Join(dir, "legacy.yaml")
	if err := os.WriteFile(legacy, []byte("wiki_dir: \".agentwiki\"\nharness: \"none\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Modules != Default().Modules {
		t.Fatalf("Modules = %#v, want defaults for a config without the keys", cfg.Modules)
	}
}

// An explicit 0 asks for something the selector cannot do, so it is an error
// rather than a silent fall back to the default.
func TestLoadRejectsZeroModuleThresholds(t *testing.T) {
	for _, key := range []string{"min_symbols", "max_depth", "max_pages", "max_prompt_bytes"} {
		t.Run(key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "wiki_dir: \".agentwiki\"\nharness: \"none\"\nmodules:\n  " + key + ": 0\n"
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), "modules."+key+": must be greater than 0") {
				t.Fatalf("Load() err = %v, want a modules.%s rejection", err, key)
			}
		})
	}
}

func TestWrittenConfigRoundTripsModules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := Default()
	cfg.Modules.IncludeUnexported = true
	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Modules != cfg.Modules {
		t.Fatalf("round-tripped Modules = %#v, want %#v", loaded.Modules, cfg.Modules)
	}
}
