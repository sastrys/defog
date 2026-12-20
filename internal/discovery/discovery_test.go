package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverSupportedFilesAndIgnores(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", "")
	write(t, root, "b.py", "")
	write(t, root, "c.cpp", "")
	write(t, root, ".defog/skip.go", "")
	write(t, root, "node_modules/skip.py", "")
	write(t, root, "README.md", "")

	files, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.go", "b.py", "c.cpp"}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Fatalf("files = %v, want %v", files, want)
		}
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
