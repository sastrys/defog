package core

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const (
	StateDir      = ".defog"
	IndexDir      = ".defog/index"
	IndexFile     = ".defog/index/index.json"
	DefaultReport = ".defog/report"
)

type Target struct {
	Ref           string   `json:"ref"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	QualifiedName string   `json:"qualified_name"`
	Path          string   `json:"path"`
	Language      string   `json:"language"`
	StartLine     int      `json:"start_line"`
	EndLine       int      `json:"end_line"`
	Signature     string   `json:"signature"`
	ParentRef     string   `json:"parent_ref,omitempty"`
	ContentHash   string   `json:"content_hash,omitempty"`
	IsTest        bool     `json:"is_test"`
	Imports       []string `json:"imports,omitempty"`
	Calls         []string `json:"calls,omitempty"`
	Preview       string   `json:"preview,omitempty"`
}

type Edge struct {
	SourceRef  string  `json:"source_ref"`
	TargetRef  string  `json:"target_ref,omitempty"`
	Kind       string  `json:"kind"`
	Confidence float64 `json:"confidence"`
	Label      string  `json:"label,omitempty"`
}

type FileRecord struct {
	Path        string `json:"path"`
	Language    string `json:"language"`
	ContentHash string `json:"content_hash"`
	LineCount   int    `json:"line_count"`
}

type Index struct {
	Version   int          `json:"version"`
	Root      string       `json:"root"`
	UpdatedAt string       `json:"updated_at"`
	Files     []FileRecord `json:"files"`
	Targets   []Target     `json:"targets"`
	Edges     []Edge       `json:"edges"`
}

type ChangedTarget struct {
	Status string `json:"status"`
	Target
}

func NormalizePath(path string) string {
	path = filepath.ToSlash(filepath.Clean(path))
	if path == "." {
		return ""
	}
	return strings.TrimPrefix(path, "./")
}

func TargetRef(path, qualified string, start, end int) string {
	path = NormalizePath(path)
	if qualified == "" {
		return path
	}
	return fmt.Sprintf("%s::%s@%d-%d", path, qualified, start, end)
}

func SortTargets(targets []Target) {
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
}

func SortEdges(edges []Edge) {
	sort.SliceStable(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.SourceRef != b.SourceRef {
			return a.SourceRef < b.SourceRef
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.TargetRef != b.TargetRef {
			return a.TargetRef < b.TargetRef
		}
		return a.Label < b.Label
	})
}

func MatchesKind(t Target, kind string) bool {
	if kind == "" {
		return true
	}
	if kind == "class" {
		return t.Kind == "class" || t.Kind == "struct" || t.Kind == "interface"
	}
	if kind == "function" {
		return t.Kind == "function" || t.Kind == "method"
	}
	if kind == "test" {
		return t.Kind == "test" || t.IsTest
	}
	return t.Kind == kind
}
