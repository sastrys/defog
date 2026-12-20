package indexing

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sastrys/defog/internal/core"
)

type Store struct {
	root string
	path string
}

func NewStore(root string) Store {
	return Store{root: root, path: filepath.Join(root, core.IndexFile)}
}

func (s Store) Exists() bool {
	_, err := os.Stat(s.path)
	return err == nil
}

func (s Store) Load() (core.Index, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return core.Index{}, err
	}
	var idx core.Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return core.Index{}, fmt.Errorf("decode index: %w", err)
	}
	return idx, nil
}

func (s Store) Save(idx core.Index) error {
	if err := os.MkdirAll(filepath.Join(s.root, core.IndexDir), 0o755); err != nil {
		return fmt.Errorf("create index dir: %w", err)
	}
	core.SortTargets(idx.Targets)
	core.SortEdges(idx.Edges)
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("encode index: %w", err)
	}
	data = append(data, '\n')
	return os.WriteFile(s.path, data, 0o644)
}

func Resolve(idx core.Index, input string) ([]core.Target, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, errors.New("empty target")
	}
	var matches []core.Target
	for _, t := range idx.Targets {
		if t.Ref == input || t.Path == input {
			return []core.Target{t}, nil
		}
	}
	if path, line, ok := parsePathLine(input); ok {
		for _, t := range idx.Targets {
			if t.Path == path && t.StartLine <= line && line <= t.EndLine {
				matches = append(matches, t)
			}
		}
		core.SortTargets(matches)
		return matches, nil
	}
	if strings.Contains(input, "::") {
		parts := strings.SplitN(input, "::", 2)
		path, symbol := parts[0], strings.TrimSpace(strings.Split(parts[1], "@")[0])
		for _, t := range idx.Targets {
			if t.Path == path && (t.QualifiedName == symbol || t.Name == symbol) {
				matches = append(matches, t)
			}
		}
		core.SortTargets(matches)
		return matches, nil
	}
	for _, t := range idx.Targets {
		if t.QualifiedName == input || t.Name == input {
			matches = append(matches, t)
		}
	}
	if len(matches) == 0 {
		lower := strings.ToLower(input)
		for _, t := range idx.Targets {
			if strings.Contains(strings.ToLower(t.Ref), lower) || strings.Contains(strings.ToLower(t.Signature), lower) {
				matches = append(matches, t)
			}
		}
	}
	core.SortTargets(matches)
	return matches, nil
}

func parsePathLine(input string) (string, int, bool) {
	colon := strings.LastIndex(input, ":")
	if colon <= 0 || colon == len(input)-1 {
		return "", 0, false
	}
	path := input[:colon]
	var line int
	_, err := fmt.Sscanf(input[colon+1:], "%d", &line)
	if err != nil || line <= 0 {
		return "", 0, false
	}
	return core.NormalizePath(path), line, true
}
