package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const (
	DefaultDiagramMaxNodes = 30
	DefaultDiagramFormat   = "svg"
)

type Diagrams struct {
	Enabled  bool   `json:"enabled"`
	MaxNodes int    `json:"max_nodes"`
	Renderer string `json:"-"`
	Format   string `json:"format,omitempty"`
}

func (cfg Config) ResolvedDiagrams() Diagrams {
	if cfg.Diagrams == nil {
		return (Diagrams{Enabled: true}).WithDefaults()
	}
	return cfg.Diagrams.WithDefaults()
}

func (settings Diagrams) WithDefaults() Diagrams {
	if settings.MaxNodes <= 0 {
		settings.MaxNodes = DefaultDiagramMaxNodes
	}
	if settings.Format == "" {
		settings.Format = DefaultDiagramFormat
	}
	return settings
}

func (settings Diagrams) RendersImages() bool {
	return settings.Enabled && settings.Renderer != ""
}

func (settings Diagrams) validate() error {
	if settings.Format != "svg" && settings.Format != "png" {
		return errors.New("diagrams.format: expected svg or png")
	}
	if settings.Renderer != "" {
		if _, err := RendererArgs(settings.Renderer); err != nil {
			return fmt.Errorf("diagrams.renderer: %w", err)
		}
	}
	return nil
}

func parseDiagramKey(diagrams *Diagrams, line string) error {
	key, value, ok := strings.Cut(line, ":")
	if !ok {
		return fmt.Errorf("invalid diagrams config line: %q", line)
	}
	value = strings.TrimSpace(value)
	switch key {
	case "enabled":
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("diagrams.enabled: %w", err)
		}
		diagrams.Enabled = parsed
	case "max_nodes":
		parsed, err := positiveInt(value)
		if err != nil {
			return fmt.Errorf("diagrams.max_nodes: %w", err)
		}
		diagrams.MaxNodes = parsed
	case "renderer", "format":
		parsed, err := parseYAMLString(value)
		if err != nil {
			return fmt.Errorf("diagrams.%s: %w", key, err)
		}
		if key == "renderer" {
			diagrams.Renderer = parsed
		} else {
			diagrams.Format = parsed
		}
	default:
		return fmt.Errorf("unknown diagrams config key %q", key)
	}
	return nil
}

// RendererArgs tokenizes a command template into literal argv entries. Quotes
// and backslashes group text; shell operators are never evaluated.
func RendererArgs(template string) ([]string, error) {
	var args []string
	var token strings.Builder
	var quote rune
	escaped, started := false, false
	for _, char := range template {
		switch {
		case char == 0:
			return nil, errors.New("command template contains a NUL byte")
		case escaped:
			token.WriteRune(char)
			escaped = false
		case char == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0:
			if char == quote {
				quote = 0
			} else {
				token.WriteRune(char)
			}
		case char == '\'' || char == '"':
			quote, started = char, true
		case unicode.IsSpace(char):
			if started {
				args = append(args, token.String())
				token.Reset()
				started = false
			}
		default:
			token.WriteRune(char)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, errors.New("unterminated quoting or escape")
	}
	if started {
		args = append(args, token.String())
	}
	if len(args) == 0 || args[0] == "" || strings.Contains(args[0], "{input}") || strings.Contains(args[0], "{output}") {
		return nil, errors.New("expected an executable before the placeholders")
	}
	var input, output bool
	for _, arg := range args[1:] {
		input = input || strings.Contains(arg, "{input}")
		output = output || strings.Contains(arg, "{output}")
	}
	if !input || !output {
		return nil, errors.New("both {input} and {output} are required in the arguments")
	}
	return args, nil
}
