package gitutil

import (
	"bufio"
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sastrys/defog/internal/core"
)

type FileChange struct {
	Path   string
	Status string
	Hunks  []Hunk
}

type Hunk struct {
	Start int
	End   int
}

func IsRepo(root string) bool {
	return run(root, "git", "rev-parse", "--is-inside-work-tree") == nil
}

func StatusPorcelain(root string) ([]string, error) {
	out, err := output(root, "git", "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		if scanner.Text() != "" {
			lines = append(lines, scanner.Text())
		}
	}
	return lines, scanner.Err()
}

func Changed(root string, mode, base string) ([]FileChange, error) {
	if !IsRepo(root) {
		return nil, nil
	}
	changes := map[string]*FileChange{}
	add := func(path, status string, hunks []Hunk) {
		path = core.NormalizePath(path)
		if path == "" {
			return
		}
		cur, ok := changes[path]
		if !ok {
			changes[path] = &FileChange{Path: path, Status: status, Hunks: hunks}
			return
		}
		if cur.Status != "added" {
			cur.Status = status
		}
		cur.Hunks = append(cur.Hunks, hunks...)
	}
	if base != "" {
		files, err := nameStatus(root, "diff", "--name-status", base)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			add(f.Path, f.Status, []Hunk{{Start: 1, End: maxInt}})
		}
	} else {
		if mode == "" || mode == "unstaged" {
			files, err := diffChanges(root, "modified", "diff", "--unified=0")
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				add(f.Path, f.Status, f.Hunks)
			}
		}
		if mode == "" || mode == "staged" {
			files, err := diffChanges(root, "modified", "diff", "--cached", "--unified=0")
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				add(f.Path, f.Status, f.Hunks)
			}
		}
	}
	if mode == "" || mode == "untracked" {
		out, err := output(root, "git", "ls-files", "--others", "--exclude-standard")
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(strings.NewReader(out))
		for scanner.Scan() {
			add(scanner.Text(), "added", []Hunk{{Start: 1, End: maxInt}})
		}
	}
	var out []FileChange
	for _, c := range changes {
		sort.Slice(c.Hunks, func(i, j int) bool { return c.Hunks[i].Start < c.Hunks[j].Start })
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

type statusFile struct {
	Path   string
	Status string
}

func nameStatus(root string, args ...string) ([]statusFile, error) {
	out, err := output(root, "git", args...)
	if err != nil {
		return nil, err
	}
	var files []statusFile
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		parts := strings.Split(scanner.Text(), "\t")
		if len(parts) < 2 {
			continue
		}
		status := "modified"
		switch parts[0][0] {
		case 'A':
			status = "added"
		case 'D':
			status = "deleted"
		}
		files = append(files, statusFile{Path: parts[len(parts)-1], Status: status})
	}
	return files, scanner.Err()
}

func diffChanges(root, defaultStatus string, args ...string) ([]FileChange, error) {
	out, err := output(root, "git", args...)
	if err != nil {
		return nil, err
	}
	nameFiles, _ := nameStatus(root, append([]string{args[0], "--name-status"}, args[1:]...)...)
	statusByPath := map[string]string{}
	for _, f := range nameFiles {
		statusByPath[f.Path] = f.Status
	}
	hunks := parseDiffHunks(out)
	var changes []FileChange
	for path, hs := range hunks {
		status := statusByPath[path]
		if status == "" {
			status = defaultStatus
		}
		changes = append(changes, FileChange{Path: path, Status: status, Hunks: hs})
	}
	for path, status := range statusByPath {
		if _, ok := hunks[path]; !ok {
			changes = append(changes, FileChange{Path: path, Status: status, Hunks: []Hunk{{Start: 1, End: maxInt}}})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, nil
}

var hunkRe = regexp.MustCompile(`^\@\@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? \@\@`)

func parseDiffHunks(diff string) map[string][]Hunk {
	out := map[string][]Hunk{}
	var path string
	scanner := bufio.NewScanner(strings.NewReader(diff))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "+++ b/") {
			path = core.NormalizePath(strings.TrimPrefix(line, "+++ b/"))
			continue
		}
		if path == "" {
			continue
		}
		m := hunkRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		count := 1
		if m[2] != "" {
			count, _ = strconv.Atoi(m[2])
		}
		if count == 0 {
			count = 1
		}
		out[path] = append(out[path], Hunk{Start: start, End: start + count - 1})
	}
	return out
}

func Summary(lines []string) (unstaged, staged, untracked int) {
	for _, line := range lines {
		if strings.HasPrefix(line, "??") {
			untracked++
			continue
		}
		if len(line) >= 2 {
			if line[0] != ' ' {
				staged++
			}
			if line[1] != ' ' {
				unstaged++
			}
		}
	}
	return
}

func output(root, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func run(root, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	return cmd.Run()
}

const maxInt = int(^uint(0) >> 1)
