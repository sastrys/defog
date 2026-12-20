package discovery

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sastrys/defog/internal/core"
)

var supported = map[string]bool{
	".go": true, ".py": true, ".cc": true, ".cpp": true, ".cxx": true, ".h": true, ".hpp": true,
}

var ignoredDirs = map[string]bool{
	".git": true, ".defog": true, "build": true, "node_modules": true, ".venv": true,
	"venv": true, "__pycache__": true, "dist": true, "third_party": true, "external": true,
}

func Discover(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if ignoredDirs[name] || strings.HasPrefix(name, "bazel-") || strings.HasPrefix(name, "cmake-build-") {
				return filepath.SkipDir
			}
			return nil
		}
		if !supported[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, core.NormalizePath(rel))
		return nil
	})
	sort.Strings(files)
	return files, err
}

func LanguageFor(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".cc", ".cpp", ".cxx", ".h", ".hpp":
		return "cpp"
	default:
		return ""
	}
}
