package config

import (
	"fmt"
	"strconv"
	"strings"
)

const DefaultDiagramMaxNodes = 30

type Diagrams struct {
	Enabled  bool `json:"enabled"`
	MaxNodes int  `json:"max_nodes"`
}

func (cfg Config) ResolvedDiagrams() Diagrams {
	if cfg.Diagrams == nil {
		return Diagrams{Enabled: true, MaxNodes: DefaultDiagramMaxNodes}
	}
	settings := *cfg.Diagrams
	if settings.MaxNodes <= 0 {
		settings.MaxNodes = DefaultDiagramMaxNodes
	}
	return settings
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
	default:
		return fmt.Errorf("unknown diagrams config key %q", key)
	}
	return nil
}
