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
