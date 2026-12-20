package parsing

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sastrys/defog/internal/core"
)

func TestParseGoFixture(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "loader.go", `package data

import "context"

type Loader struct {
    root string
}

func NewLoader(root string) *Loader {
    return &Loader{root: root}
}

func (l *Loader) Load(ctx context.Context, index int) int {
    return index
}
`)
	res, err := Parse(root, "loader.go")
	if err != nil {
		t.Fatal(err)
	}
	assertTarget(t, res.Targets, "package", "package data")
	assertTarget(t, res.Targets, "struct", "Loader")
	assertTarget(t, res.Targets, "function", "NewLoader")
	assertTarget(t, res.Targets, "method", "Loader.Load")
}

func TestParsePythonFixture(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "dataset.py", `import os

class Dataset:
    def __init__(self, root):
        self.root = root

    def load(self, index):
        return index

def build_transforms(split, image_size, augment):
    return None
`)
	res, err := Parse(root, "dataset.py")
	if err != nil {
		t.Fatal(err)
	}
	assertTarget(t, res.Targets, "class", "Dataset")
	assertTarget(t, res.Targets, "method", "Dataset.__init__")
	assertTarget(t, res.Targets, "method", "Dataset.load")
	assertTarget(t, res.Targets, "function", "build_transforms")
}

func TestParseCPPFixture(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "loader.cpp", `#include <string>

namespace defog {

class Loader {
 public:
  explicit Loader(std::string root);
  int Load(int index) const;
};

int BuildTransforms(int split) {
  return split;
}

}  // namespace defog
`)
	res, err := Parse(root, "loader.cpp")
	if err != nil {
		t.Fatal(err)
	}
	assertTarget(t, res.Targets, "namespace", "defog")
	assertTarget(t, res.Targets, "class", "defog::Loader")
	assertTarget(t, res.Targets, "constructor", "defog::Loader::Loader")
	assertTarget(t, res.Targets, "method", "defog::Loader::Load")
	assertTarget(t, res.Targets, "function", "defog::BuildTransforms")
}

func assertTarget(t *testing.T, targets []core.Target, kind, qualified string) {
	t.Helper()
	for _, target := range targets {
		if target.Kind == kind && target.QualifiedName == qualified {
			return
		}
	}
	t.Fatalf("missing target kind=%s qualified=%s in %#v", kind, qualified, targets)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
