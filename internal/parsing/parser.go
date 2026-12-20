package parsing

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sastrys/defog/internal/core"
	"github.com/sastrys/defog/internal/discovery"
)

type Result struct {
	File    core.FileRecord
	Targets []core.Target
	Edges   []core.Edge
}

func Parse(root, relPath string) (Result, error) {
	relPath = core.NormalizePath(relPath)
	abs := filepath.Join(root, filepath.FromSlash(relPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		return Result{}, fmt.Errorf("read %s: %w", relPath, err)
	}
	lines := splitLines(string(data))
	hash := contentHash(data)
	lang := discovery.LanguageFor(relPath)
	file := core.FileRecord{Path: relPath, Language: lang, ContentHash: hash, LineCount: len(lines)}
	fileTarget := core.Target{
		Ref: relPath, Kind: "file", Name: filepath.Base(relPath), QualifiedName: filepath.Base(relPath),
		Path: relPath, Language: lang, StartLine: 1, EndLine: max(1, len(lines)), ContentHash: hash,
		IsTest: isTestPath(relPath), Imports: nil, Preview: firstNonEmpty(lines),
	}
	var targets []core.Target
	var edges []core.Edge
	targets = append(targets, fileTarget)
	switch lang {
	case "go":
		targets, edges = parseGo(relPath, data, lines, hash, targets, edges)
	case "python":
		targets, edges = parsePython(relPath, lines, hash, targets, edges)
	case "cpp":
		targets, edges = parseCPP(relPath, lines, hash, targets, edges)
	}
	resolveCallEdges(&edges, targets)
	core.SortTargets(targets)
	core.SortEdges(edges)
	return Result{File: file, Targets: targets, Edges: edges}, nil
}

func parseGo(path string, data []byte, lines []string, hash string, targets []core.Target, edges []core.Edge) ([]core.Target, []core.Edge) {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, path, data, goparser.ParseComments)
	if err != nil {
		return targets, edges
	}
	pkgRef := core.TargetRef(path, "package "+f.Name.Name, 1, 1)
	targets = append(targets, core.Target{
		Ref: pkgRef, Kind: "package", Name: f.Name.Name, QualifiedName: "package " + f.Name.Name,
		Path: path, Language: "go", StartLine: 1, EndLine: 1, ParentRef: path, ContentHash: hash,
	})
	edges = append(edges, core.Edge{SourceRef: path, TargetRef: pkgRef, Kind: "contains", Confidence: 1.0})
	for _, imp := range f.Imports {
		label := strings.Trim(imp.Path.Value, `"`)
		edges = append(edges, core.Edge{SourceRef: path, Kind: "imports", Label: label, Confidence: 0.8})
		targets[0].Imports = append(targets[0].Imports, label)
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				kind := ""
				switch ts.Type.(type) {
				case *ast.StructType:
					kind = "struct"
				case *ast.InterfaceType:
					kind = "interface"
				default:
					continue
				}
				start, end := span(fset, d.Pos(), d.End())
				t := core.Target{
					Ref: core.TargetRef(path, ts.Name.Name, start, end), Kind: kind, Name: ts.Name.Name, QualifiedName: ts.Name.Name,
					Path: path, Language: "go", StartLine: start, EndLine: end, Signature: typeLine(lines, start),
					ParentRef: path, ContentHash: hash, IsTest: isTestPath(path), Preview: typeLine(lines, start),
				}
				targets = append(targets, t)
				edges = append(edges, core.Edge{SourceRef: path, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			}
		case *ast.FuncDecl:
			start, end := span(fset, d.Pos(), d.End())
			name := d.Name.Name
			qualified := name
			kind := "function"
			if d.Recv != nil && len(d.Recv.List) > 0 {
				recv := receiverName(d.Recv.List[0].Type)
				if recv != "" {
					qualified = recv + "." + name
				}
				kind = "method"
			}
			isTest := isTestPath(path) || strings.HasPrefix(name, "Test")
			if isTest && kind == "function" {
				kind = "test"
			}
			calls := removeCall(callsInLines(lines, start, end), name)
			t := core.Target{
				Ref: core.TargetRef(path, qualified, start, end), Kind: kind, Name: name, QualifiedName: qualified,
				Path: path, Language: "go", StartLine: start, EndLine: end, Signature: signatureLine(lines, start),
				ParentRef: path, ContentHash: hash, IsTest: isTest, Calls: calls, Preview: signatureLine(lines, start),
			}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: path, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			for _, c := range calls {
				edges = append(edges, core.Edge{SourceRef: t.Ref, Kind: "calls", Label: c, Confidence: 0.6})
			}
		}
	}
	return targets, edges
}

func parsePython(path string, lines []string, hash string, targets []core.Target, edges []core.Edge) ([]core.Target, []core.Edge) {
	importRe := regexp.MustCompile(`^\s*(?:from\s+([A-Za-z_][\w.]*)\s+import|import\s+([A-Za-z_][\w.]*))`)
	classRe := regexp.MustCompile(`^(\s*)class\s+([A-Za-z_]\w*)\b(.*)`)
	defRe := regexp.MustCompile(`^(\s*)def\s+([A-Za-z_]\w*)\s*(\(.*)`)
	var classes []scope
	for i, line := range lines {
		ln := i + 1
		if m := importRe.FindStringSubmatch(line); m != nil {
			label := firstNonEmptyString(m[1], m[2])
			targets[0].Imports = append(targets[0].Imports, label)
			edges = append(edges, core.Edge{SourceRef: path, Kind: "imports", Label: label, Confidence: 0.8})
		}
		if m := classRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1])
			end := blockEnd(lines, i, indent)
			name := m[2]
			t := core.Target{Ref: core.TargetRef(path, name, ln, end), Kind: "class", Name: name, QualifiedName: name, Path: path, Language: "python", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: path, ContentHash: hash, IsTest: isTestPath(path), Preview: strings.TrimSpace(line)}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: path, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			classes = append(classes, scope{name: name, indent: indent, start: ln, end: end, ref: t.Ref})
			continue
		}
		if m := defRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1])
			name := m[2]
			qualified := name
			parent := path
			kind := "function"
			for _, c := range classes {
				if c.start < ln && ln <= c.end && indent > c.indent {
					qualified = c.name + "." + name
					parent = c.ref
					kind = "method"
					break
				}
			}
			isTest := isTestPath(path) || strings.HasPrefix(name, "test_")
			if isTest && kind == "function" {
				kind = "test"
			}
			end := blockEnd(lines, i, indent)
			calls := removeCall(callsInLines(lines, ln, end), name)
			t := core.Target{Ref: core.TargetRef(path, qualified, ln, end), Kind: kind, Name: name, QualifiedName: qualified, Path: path, Language: "python", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: parent, ContentHash: hash, IsTest: isTest, Calls: calls, Preview: strings.TrimSpace(line)}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: parent, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			for _, c := range calls {
				edges = append(edges, core.Edge{SourceRef: t.Ref, Kind: "calls", Label: c, Confidence: 0.6})
			}
		}
	}
	return targets, edges
}

func parseCPP(path string, lines []string, hash string, targets []core.Target, edges []core.Edge) ([]core.Target, []core.Edge) {
	includeRe := regexp.MustCompile(`^\s*#include\s+[<"]([^>"]+)[>"]`)
	namespaceRe := regexp.MustCompile(`^\s*namespace\s+([A-Za-z_]\w*)\s*\{`)
	classRe := regexp.MustCompile(`^\s*(class|struct)\s+([A-Za-z_]\w*)\b`)
	methodRe := regexp.MustCompile(`^\s*(?:explicit\s+)?(?:[A-Za-z_:~<>\*&]+\s+)?([A-Za-z_~]\w*)\s*\(([^;{}]*)\)\s*(?:const)?\s*[;{]`)
	funcRe := regexp.MustCompile(`^\s*(?:[A-Za-z_:<>\*&]+\s+)+([A-Za-z_]\w*)\s*\(([^;{}]*)\)\s*(?:const)?\s*\{`)
	var namespaces []scope
	var classes []scope
	for i, line := range lines {
		ln := i + 1
		if m := includeRe.FindStringSubmatch(line); m != nil {
			targets[0].Imports = append(targets[0].Imports, m[1])
			edges = append(edges, core.Edge{SourceRef: path, Kind: "imports", Label: m[1], Confidence: 0.8})
		}
		if m := namespaceRe.FindStringSubmatch(line); m != nil {
			end := braceBlockEnd(lines, i)
			name := m[1]
			namespaces = append(namespaces, scope{name: name, start: ln, end: end, ref: core.TargetRef(path, name, ln, end)})
			t := core.Target{Ref: core.TargetRef(path, name, ln, end), Kind: "namespace", Name: name, QualifiedName: name, Path: path, Language: "cpp", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: path, ContentHash: hash, Preview: strings.TrimSpace(line)}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: path, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			continue
		}
		if m := classRe.FindStringSubmatch(line); m != nil {
			end := braceBlockEnd(lines, i)
			name := m[2]
			parentName, parentRef := namespaceAt(namespaces, ln)
			qualified := joinQual(parentName, name)
			t := core.Target{Ref: core.TargetRef(path, qualified, ln, end), Kind: m[1], Name: name, QualifiedName: qualified, Path: path, Language: "cpp", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: firstNonEmptyString(parentRef, path), ContentHash: hash, IsTest: isTestPath(path), Preview: strings.TrimSpace(line)}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: t.ParentRef, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			classes = append(classes, scope{name: name, start: ln, end: end, ref: t.Ref, qual: qualified})
			continue
		}
		if class := classAt(classes, ln); class != nil {
			if m := methodRe.FindStringSubmatch(line); m != nil && !strings.Contains(line, "return ") {
				name := m[1]
				kind := "method"
				if name == class.name || name == "~"+class.name {
					kind = "constructor"
				}
				qualified := class.qual + "::" + name
				end := ln
				if strings.Contains(line, "{") {
					end = braceBlockEnd(lines, i)
				}
				t := core.Target{Ref: core.TargetRef(path, qualified, ln, end), Kind: kind, Name: name, QualifiedName: qualified, Path: path, Language: "cpp", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: class.ref, ContentHash: hash, IsTest: isTestPath(path), Calls: removeCall(callsInLines(lines, ln, end), name), Preview: strings.TrimSpace(line)}
				targets = append(targets, t)
				edges = append(edges, core.Edge{SourceRef: class.ref, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			}
			continue
		}
		if m := funcRe.FindStringSubmatch(line); m != nil {
			name := m[1]
			ns, nsRef := namespaceAt(namespaces, ln)
			qualified := joinQual(ns, name)
			end := braceBlockEnd(lines, i)
			isTest := isTestPath(path) || strings.HasPrefix(name, "Test")
			kind := "function"
			if isTest {
				kind = "test"
			}
			calls := removeCall(callsInLines(lines, ln, end), name)
			t := core.Target{Ref: core.TargetRef(path, qualified, ln, end), Kind: kind, Name: name, QualifiedName: qualified, Path: path, Language: "cpp", StartLine: ln, EndLine: end, Signature: strings.TrimSpace(line), ParentRef: firstNonEmptyString(nsRef, path), ContentHash: hash, IsTest: isTest, Calls: calls, Preview: strings.TrimSpace(line)}
			targets = append(targets, t)
			edges = append(edges, core.Edge{SourceRef: t.ParentRef, TargetRef: t.Ref, Kind: "contains", Confidence: 1.0})
			for _, c := range calls {
				edges = append(edges, core.Edge{SourceRef: t.Ref, Kind: "calls", Label: c, Confidence: 0.6})
			}
		}
	}
	return targets, edges
}

type scope struct {
	name, qual, ref    string
	indent, start, end int
}

func span(fset *token.FileSet, start, end token.Pos) (int, int) {
	return fset.Position(start).Line, fset.Position(end).Line
}

func receiverName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverName(e.X)
	default:
		return ""
	}
}

func splitLines(s string) []string {
	scanner := bufio.NewScanner(strings.NewReader(s))
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func blockEnd(lines []string, idx, indent int) int {
	for j := idx + 1; j < len(lines); j++ {
		line := lines[j]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		cur := len(line) - len(strings.TrimLeft(line, " \t"))
		if cur <= indent {
			return j
		}
	}
	return len(lines)
}

func braceBlockEnd(lines []string, idx int) int {
	depth := 0
	seen := false
	for j := idx; j < len(lines); j++ {
		for _, r := range lines[j] {
			if r == '{' {
				depth++
				seen = true
			}
			if r == '}' {
				depth--
				if seen && depth <= 0 {
					return j + 1
				}
			}
		}
		if seen && depth <= 0 {
			return j + 1
		}
	}
	return idx + 1
}

var callRe = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*\(`)

func callsInLines(lines []string, start, end int) []string {
	keywords := map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "func": true, "def": true}
	seen := map[string]bool{}
	for i := max(1, start); i <= min(end, len(lines)); i++ {
		for _, m := range callRe.FindAllStringSubmatch(lines[i-1], -1) {
			if !keywords[m[1]] {
				seen[m[1]] = true
			}
		}
	}
	var out []string
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func removeCall(calls []string, name string) []string {
	var out []string
	for _, call := range calls {
		if call != name {
			out = append(out, call)
		}
	}
	return out
}

func resolveCallEdges(edges *[]core.Edge, targets []core.Target) {
	byName := map[string]string{}
	for _, t := range targets {
		if t.Kind == "function" || t.Kind == "method" || t.Kind == "test" || t.Kind == "constructor" {
			byName[t.Name] = t.Ref
		}
	}
	for i := range *edges {
		e := &(*edges)[i]
		if e.Kind == "calls" && e.TargetRef == "" {
			if ref, ok := byName[e.Label]; ok {
				e.TargetRef = ref
			}
		}
	}
}

func isTestPath(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	return strings.Contains(strings.ToLower(path), "test") || strings.HasSuffix(base, "_test.go")
}

func signatureLine(lines []string, start int) string {
	return typeLine(lines, start)
}

func typeLine(lines []string, start int) string {
	if start <= 0 || start > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[start-1])
}

func firstNonEmpty(lines []string) string {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func namespaceAt(scopes []scope, line int) (string, string) {
	var names []string
	var ref string
	for _, s := range scopes {
		if s.start <= line && line <= s.end {
			names = append(names, s.name)
			ref = s.ref
		}
	}
	return strings.Join(names, "::"), ref
}

func classAt(classes []scope, line int) *scope {
	for i := range classes {
		if classes[i].start < line && line <= classes[i].end {
			return &classes[i]
		}
	}
	return nil
}

func joinQual(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "::")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
