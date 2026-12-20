package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sastrys/defog/internal/core"
	"github.com/sastrys/defog/internal/discovery"
	"github.com/sastrys/defog/internal/gitutil"
	"github.com/sastrys/defog/internal/indexing"
	"github.com/sastrys/defog/internal/parsing"
)

const version = "0.1.0"

type context struct {
	root string
	out  io.Writer
	err  io.Writer
}

type opts struct {
	kind      string
	quiet     bool
	jsonl     bool
	verbose   bool
	changed   bool
	staged    bool
	unstaged  bool
	untracked bool
	base      string
	output    string
	open      bool
	force     bool
	depth     string
}

func Run(args []string, stdout, stderr io.Writer) int {
	ctx := context{root: ".", out: stdout, err: stderr}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		printHelp(stdout)
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(stdout, "defog", version)
		return 0
	}
	var err error
	switch args[0] {
	case "update":
		err = cmdUpdate(ctx, args[1:])
	case "status":
		err = cmdStatus(ctx, args[1:])
	case "changed":
		err = cmdChanged(ctx, args[1:])
	case "ls":
		err = cmdLS(ctx, args[1:])
	case "find":
		err = cmdFind(ctx, args[1:])
	case "show":
		err = cmdShow(ctx, args[1:])
	case "graph":
		err = cmdGraph(ctx, args[1:])
	case "inspect":
		err = cmdInspect(ctx, args[1:])
	case "report":
		err = cmdReport(ctx, args[1:])
	default:
		err = fmt.Errorf("unknown command %q", args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func printHelp(w io.Writer) {
	fmt.Fprintln(w, `Defog - human-first code comprehension

Usage:
  defog update
  defog status
  defog changed [--kind KIND] [-q|--jsonl]
  defog ls [SCOPE] [--kind KIND] [-q|--jsonl]
  defog find QUERY [--kind KIND] [-q|--jsonl]
  defog show [TARGET...] [-v]
  defog graph <contain|deps|calls|flow> [TARGET...] [-o FILE]
  defog inspect TARGET
  defog report [TARGET...] [--changed] [--open] [-o DIR]`)
}

func parseOpts(args []string) (opts, []string, error) {
	var o opts
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-q":
			o.quiet = true
		case "--jsonl":
			o.jsonl = true
		case "-v":
			o.verbose = true
		case "--changed":
			o.changed = true
		case "--staged":
			o.staged = true
		case "--unstaged":
			o.unstaged = true
		case "--untracked":
			o.untracked = true
		case "--open":
			o.open = true
		case "--force":
			o.force = true
		case "--kind", "--base", "-o", "--out-dir", "-d":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires a value", a)
			}
			i++
			switch a {
			case "--kind":
				o.kind = args[i]
			case "--base":
				o.base = args[i]
			case "-o", "--out-dir":
				o.output = args[i]
			case "-d":
				o.depth = args[i]
			}
		default:
			rest = append(rest, a)
		}
	}
	return o, rest, nil
}

func cmdUpdate(ctx context, args []string) error {
	_, _, err := parseOpts(args)
	if err != nil {
		return err
	}
	start := time.Now()
	files, err := discovery.Discover(ctx.root)
	if err != nil {
		return err
	}
	idx := core.Index{Version: 1, Root: absRoot(ctx.root), UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, path := range files {
		res, err := parsing.Parse(ctx.root, path)
		if err != nil {
			fmt.Fprintf(ctx.err, "warning: %v\n", err)
			continue
		}
		idx.Files = append(idx.Files, res.File)
		idx.Targets = append(idx.Targets, res.Targets...)
		idx.Edges = append(idx.Edges, res.Edges...)
	}
	if err := indexing.NewStore(ctx.root).Save(idx); err != nil {
		return err
	}
	functions, classes, tests := 0, 0, 0
	for _, t := range idx.Targets {
		if t.Kind == "function" || t.Kind == "method" {
			functions++
		}
		if t.Kind == "class" || t.Kind == "struct" || t.Kind == "interface" {
			classes++
		}
		if t.IsTest || t.Kind == "test" {
			tests++
		}
	}
	fmt.Fprintln(ctx.out, "Defog index updated")
	fmt.Fprintln(ctx.out)
	fmt.Fprintf(ctx.out, "Files scanned: %d\n", len(files))
	fmt.Fprintf(ctx.out, "Files indexed: %d\n", len(idx.Files))
	fmt.Fprintf(ctx.out, "Targets found: %d\n", len(idx.Targets))
	fmt.Fprintf(ctx.out, "Functions: %d\n", functions)
	fmt.Fprintf(ctx.out, "Classes/structs: %d\n", classes)
	fmt.Fprintf(ctx.out, "Tests: %d\n", tests)
	fmt.Fprintf(ctx.out, "Elapsed: %.1fs\n", time.Since(start).Seconds())
	return nil
}

func cmdStatus(ctx context, args []string) error {
	store := indexing.NewStore(ctx.root)
	lines, _ := gitutil.StatusPorcelain(ctx.root)
	unstaged, staged, untracked := gitutil.Summary(lines)
	fmt.Fprintln(ctx.out, "Defog status")
	fmt.Fprintln(ctx.out)
	fmt.Fprintln(ctx.out, "Index:")
	if store.Exists() {
		fmt.Fprintln(ctx.out, "  present")
	} else {
		fmt.Fprintln(ctx.out, "  missing")
	}
	fmt.Fprintln(ctx.out)
	fmt.Fprintln(ctx.out, "Git:")
	fmt.Fprintf(ctx.out, "  unstaged modified files: %d\n", unstaged)
	fmt.Fprintf(ctx.out, "  staged files: %d\n", staged)
	fmt.Fprintf(ctx.out, "  untracked files: %d\n", untracked)
	if store.Exists() {
		idx, _ := store.Load()
		changed, _ := changedTargets(ctx, idx, opts{})
		files, funcs, tests := changedSummary(changed)
		fmt.Fprintln(ctx.out)
		fmt.Fprintln(ctx.out, "Changed targets since HEAD:")
		fmt.Fprintf(ctx.out, "  changed files: %d\n", files)
		fmt.Fprintf(ctx.out, "  changed functions: %d\n", funcs)
		fmt.Fprintf(ctx.out, "  changed tests: %d\n", tests)
	}
	fmt.Fprintln(ctx.out)
	fmt.Fprintln(ctx.out, "Try:")
	fmt.Fprintln(ctx.out, "  defog changed")
	fmt.Fprintln(ctx.out, "  defog changed --kind function")
	fmt.Fprintln(ctx.out, "  defog report --changed --open")
	return nil
}

func cmdChanged(ctx context, args []string) error {
	o, _, err := parseOpts(args)
	if err != nil {
		return err
	}
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	changed, err := changedTargets(ctx, idx, o)
	if err != nil {
		return err
	}
	return printChanged(ctx.out, changed, o)
}

func cmdLS(ctx context, args []string) error {
	o, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	scope := ""
	if len(rest) > 0 {
		scope = core.NormalizePath(rest[0])
	}
	targets := idx.Targets
	if o.changed {
		changed, err := changedTargets(ctx, idx, o)
		if err != nil {
			return err
		}
		targets = nil
		for _, c := range changed {
			targets = append(targets, c.Target)
		}
	}
	var filtered []core.Target
	for _, t := range targets {
		if scope != "" && !strings.HasPrefix(t.Path, scope) {
			continue
		}
		if !core.MatchesKind(t, o.kind) {
			continue
		}
		filtered = append(filtered, t)
	}
	return printTargets(ctx.out, filtered, o, "")
}

func cmdFind(ctx context, args []string) error {
	o, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return fmt.Errorf("find requires a query")
	}
	query := strings.ToLower(strings.Join(rest, " "))
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	targets := idx.Targets
	if o.changed {
		changed, err := changedTargets(ctx, idx, o)
		if err != nil {
			return err
		}
		targets = nil
		for _, c := range changed {
			targets = append(targets, c.Target)
		}
	}
	var matches []core.Target
	for _, t := range targets {
		hay := strings.ToLower(strings.Join([]string{t.Ref, t.Name, t.QualifiedName, t.Signature, t.Preview, strings.Join(t.Imports, " "), strings.Join(t.Calls, " ")}, " "))
		if core.MatchesKind(t, o.kind) && strings.Contains(hay, query) {
			matches = append(matches, t)
		}
	}
	header := fmt.Sprintf("Matches for %q", strings.Join(rest, " "))
	return printTargets(ctx.out, matches, o, header)
}

func cmdShow(ctx context, args []string) error {
	o, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	refs := refsOrStdin(rest)
	if len(refs) == 0 {
		return fmt.Errorf("show requires target refs or stdin")
	}
	for i, ref := range refs {
		if i > 0 {
			fmt.Fprintln(ctx.out)
		}
		targets, err := indexing.Resolve(idx, ref)
		if err != nil {
			return err
		}
		if len(targets) == 0 {
			fmt.Fprintf(ctx.out, "No target found for %q\n", ref)
			continue
		}
		if len(targets) > 1 {
			printAmbiguous(ctx.out, ref, targets)
			continue
		}
		printShow(ctx.out, idx, targets[0], o.verbose)
	}
	return nil
}

func cmdInspect(ctx context, args []string) error {
	_, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return fmt.Errorf("inspect requires exactly one target")
	}
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	targets, err := indexing.Resolve(idx, rest[0])
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no target found for %q", rest[0])
	}
	t := mostSpecific(targets)
	fmt.Fprintln(ctx.out, "Location:")
	if t.StartLine == t.EndLine {
		fmt.Fprintf(ctx.out, "  %s:%d\n", t.Path, t.StartLine)
	} else {
		fmt.Fprintf(ctx.out, "  %s:%d-%d\n", t.Path, t.StartLine, t.EndLine)
	}
	fmt.Fprintln(ctx.out)
	fmt.Fprintln(ctx.out, "Containing target:")
	fmt.Fprintf(ctx.out, "  %s\n", t.Ref)
	fmt.Fprintln(ctx.out)
	fmt.Fprintln(ctx.out, "Source:")
	for _, line := range readSourceSpan(ctx.root, t.Path, t.StartLine, min(t.EndLine, t.StartLine+8)) {
		fmt.Fprintf(ctx.out, "  %s\n", line)
	}
	return nil
}

func cmdGraph(ctx context, args []string) error {
	o, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return fmt.Errorf("graph requires a kind")
	}
	kind := rest[0]
	refs := refsOrStdin(rest[1:])
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	selected := idx.Targets
	if len(refs) > 0 {
		selected = nil
		for _, ref := range refs {
			targets, _ := indexing.Resolve(idx, ref)
			selected = append(selected, targets...)
		}
	}
	dot := buildDOT(kind, selected, idx.Edges)
	outPath := o.output
	if outPath == "" {
		if err := os.MkdirAll(filepath.Join(ctx.root, ".defog", "graphs"), 0o755); err != nil {
			return err
		}
		outPath = filepath.Join(".defog", "graphs", kind+".dot")
	}
	if strings.HasSuffix(outPath, ".svg") {
		if err := renderSVG(ctx.root, dot, outPath); err != nil {
			fallback := strings.TrimSuffix(outPath, ".svg") + ".dot"
			if writeFile(ctx.root, fallback, dot) == nil {
				fmt.Fprintf(ctx.out, "Graphviz 'dot' not found or failed.\nWrote DOT instead:\n  %s\n", fallback)
				return nil
			}
			return err
		}
	} else if err := writeFile(ctx.root, outPath, dot); err != nil {
		return err
	}
	fmt.Fprintf(ctx.out, "Wrote %s\n", outPath)
	return nil
}

func cmdReport(ctx context, args []string) error {
	o, rest, err := parseOpts(args)
	if err != nil {
		return err
	}
	idx, err := requireIndex(ctx)
	if err != nil {
		return err
	}
	refs := refsOrStdin(rest)
	var targets []core.Target
	if o.changed {
		changed, err := changedTargets(ctx, idx, o)
		if err != nil {
			return err
		}
		for _, c := range changed {
			targets = append(targets, c.Target)
		}
	} else if len(refs) > 0 {
		for _, ref := range refs {
			resolved, _ := indexing.Resolve(idx, ref)
			targets = append(targets, resolved...)
		}
	} else {
		targets = idx.Targets
	}
	outDir := o.output
	if outDir == "" {
		outDir = core.DefaultReport
	}
	if err := os.MkdirAll(outputPath(ctx.root, outDir), 0o755); err != nil {
		return err
	}
	htmlDoc := buildReport(ctx, idx, targets)
	path := filepath.Join(outDir, "index.html")
	if err := writeFile(ctx.root, path, htmlDoc); err != nil {
		return err
	}
	fmt.Fprintf(ctx.out, "%s\n", path)
	if o.open {
		_ = exec.Command("open", filepath.Join(ctx.root, path)).Start()
	}
	return nil
}

func requireIndex(ctx context) (core.Index, error) {
	store := indexing.NewStore(ctx.root)
	if !store.Exists() {
		return core.Index{}, fmt.Errorf("No Defog index found. Run:\n  defog update")
	}
	return store.Load()
}

func changedTargets(ctx context, idx core.Index, o opts) ([]core.ChangedTarget, error) {
	mode := ""
	if o.staged {
		mode = "staged"
	}
	if o.unstaged {
		mode = "unstaged"
	}
	if o.untracked {
		mode = "untracked"
	}
	changes, err := gitutil.Changed(ctx.root, mode, o.base)
	if err != nil {
		return nil, err
	}
	targetsByPath := map[string][]core.Target{}
	for _, t := range idx.Targets {
		targetsByPath[t.Path] = append(targetsByPath[t.Path], t)
	}
	var out []core.ChangedTarget
	for _, ch := range changes {
		ts := targetsByPath[ch.Path]
		if len(ts) == 0 && ch.Status == "added" && discovery.LanguageFor(ch.Path) != "" {
			res, err := parsing.Parse(ctx.root, ch.Path)
			if err == nil {
				ts = res.Targets
			}
		}
		for _, t := range ts {
			if !core.MatchesKind(t, o.kind) {
				continue
			}
			if ch.Status == "deleted" && t.Kind != "file" {
				continue
			}
			if t.Kind != "file" && !intersectsAny(t, ch.Hunks) {
				continue
			}
			out = append(out, core.ChangedTarget{Status: ch.Status, Target: t})
		}
		if len(ts) == 0 && (o.kind == "" || o.kind == "file") {
			out = append(out, core.ChangedTarget{Status: ch.Status, Target: core.Target{Ref: ch.Path, Kind: "file", Name: filepath.Base(ch.Path), Path: ch.Path, StartLine: 1, EndLine: 1}})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].StartLine < out[j].StartLine
	})
	return out, nil
}

func intersectsAny(t core.Target, hunks []gitutil.Hunk) bool {
	for _, h := range hunks {
		if t.StartLine <= h.End && h.Start <= t.EndLine {
			return true
		}
	}
	return false
}

func printChanged(w io.Writer, changed []core.ChangedTarget, o opts) error {
	if o.quiet {
		for _, c := range changed {
			fmt.Fprintln(w, c.Ref)
		}
		return nil
	}
	if o.jsonl {
		enc := json.NewEncoder(w)
		for _, c := range changed {
			if err := enc.Encode(c); err != nil {
				return err
			}
		}
		return nil
	}
	fmt.Fprintln(w, "Changed since HEAD")
	fmt.Fprintln(w)
	for _, c := range changed {
		fmt.Fprintf(w, "%-8s %-9s %s\n", c.Status, c.Kind, c.Ref)
	}
	return nil
}

func printTargets(w io.Writer, targets []core.Target, o opts, header string) error {
	if o.quiet {
		for _, t := range targets {
			fmt.Fprintln(w, t.Ref)
		}
		return nil
	}
	if o.jsonl {
		enc := json.NewEncoder(w)
		for _, t := range targets {
			if err := enc.Encode(t); err != nil {
				return err
			}
		}
		return nil
	}
	if header != "" {
		fmt.Fprintln(w, header)
		fmt.Fprintln(w)
	}
	for _, t := range targets {
		fmt.Fprintf(w, "%-10s %s\n", t.Kind, t.Ref)
	}
	return nil
}

func printShow(w io.Writer, idx core.Index, t core.Target, verbose bool) {
	fmt.Fprintln(w, t.Ref)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Kind:")
	fmt.Fprintf(w, "  %s\n", t.Kind)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Location:")
	fmt.Fprintf(w, "  %s:%d-%d\n", t.Path, t.StartLine, t.EndLine)
	if t.Signature != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Signature:")
		fmt.Fprintf(w, "  %s\n", t.Signature)
	}
	if verbose {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Internal structure:")
		if len(t.Calls) > 0 {
			fmt.Fprintf(w, "  calls: %s\n", strings.Join(t.Calls, ", "))
		} else {
			fmt.Fprintln(w, "  structural summary derived from indexed spans")
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Important spans:")
		fmt.Fprintf(w, "  source span: %s:%d-%d\n", t.Path, t.StartLine, t.EndLine)
	}
	calls := relatedEdges(idx.Edges, t.Ref, "calls")
	if len(calls) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Calls:")
		for _, e := range calls {
			label := e.Label
			if e.TargetRef != "" {
				label = e.TargetRef
			}
			fmt.Fprintf(w, "  %s\n", label)
		}
	}
}

func printAmbiguous(w io.Writer, input string, targets []core.Target) {
	fmt.Fprintf(w, "%q matched multiple targets:\n\n", input)
	for _, t := range targets {
		fmt.Fprintf(w, "%-10s %s\n", t.Kind, t.Ref)
	}
}

func relatedEdges(edges []core.Edge, ref, kind string) []core.Edge {
	var out []core.Edge
	for _, e := range edges {
		if e.SourceRef == ref && e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func refsOrStdin(rest []string) []string {
	if len(rest) > 0 {
		return rest
	}
	info, err := os.Stdin.Stat()
	if err != nil || (info.Mode()&os.ModeCharDevice) != 0 {
		return nil
	}
	var refs []string
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			refs = append(refs, line)
		}
	}
	return refs
}

func buildDOT(kind string, targets []core.Target, edges []core.Edge) string {
	var b strings.Builder
	fmt.Fprintf(&b, "digraph %q {\n", kind)
	fmt.Fprintln(&b, "  rankdir=LR;")
	ids := map[string]string{}
	for i, t := range targets {
		id := fmt.Sprintf("n%d", i)
		ids[t.Ref] = id
		fmt.Fprintf(&b, "  %s [label=%q];\n", id, t.Kind+"\\n"+t.Ref)
	}
	for _, e := range edges {
		if kind == "contain" && e.Kind != "contains" {
			continue
		}
		if kind == "deps" && e.Kind != "imports" {
			continue
		}
		if kind == "calls" && e.Kind != "calls" {
			continue
		}
		from, ok := ids[e.SourceRef]
		if !ok {
			continue
		}
		to, ok := ids[e.TargetRef]
		if !ok {
			if e.Label == "" {
				continue
			}
			if existing, ok := ids[e.Label]; ok {
				to = existing
			} else {
				to = fmt.Sprintf("x%d", len(ids))
				ids[e.Label] = to
				fmt.Fprintf(&b, "  %s [label=%q, shape=box];\n", to, e.Label)
			}
		}
		fmt.Fprintf(&b, "  %s -> %s [label=%q];\n", from, to, e.Kind)
	}
	fmt.Fprintln(&b, "}")
	return b.String()
}

func buildReport(ctx context, idx core.Index, targets []core.Target) string {
	var b strings.Builder
	fmt.Fprintln(&b, "<!doctype html><html><head><meta charset=\"utf-8\"><title>Defog report</title>")
	fmt.Fprintln(&b, "<style>body{font-family:system-ui,sans-serif;margin:2rem;line-height:1.4}pre{background:#f6f8fa;padding:1rem;overflow:auto}code{font-family:ui-monospace,monospace}.target{border-top:1px solid #ddd;padding:1rem 0}</style>")
	fmt.Fprintln(&b, "</head><body>")
	fmt.Fprintln(&b, "<h1>Defog report</h1>")
	fmt.Fprintf(&b, "<p>Repo: <code>%s</code><br>Generated: %s<br>Targets: %d</p>\n", html.EscapeString(absRoot(ctx.root)), time.Now().Format(time.RFC3339), len(targets))
	fmt.Fprintln(&b, "<h2>Targets</h2>")
	for _, t := range targets {
		fmt.Fprintln(&b, "<section class=\"target\">")
		fmt.Fprintf(&b, "<h3><code>%s</code></h3>\n", html.EscapeString(t.Ref))
		fmt.Fprintf(&b, "<p>Kind: %s<br>Location: %s:%d-%d</p>\n", html.EscapeString(t.Kind), html.EscapeString(t.Path), t.StartLine, t.EndLine)
		if t.Signature != "" {
			fmt.Fprintf(&b, "<p>Signature: <code>%s</code></p>\n", html.EscapeString(t.Signature))
		}
		fmt.Fprintln(&b, "<pre>")
		for _, line := range readSourceSpan(ctx.root, t.Path, t.StartLine, min(t.EndLine, t.StartLine+30)) {
			fmt.Fprintln(&b, html.EscapeString(line))
		}
		fmt.Fprintln(&b, "</pre></section>")
	}
	fmt.Fprintln(&b, "</body></html>")
	return b.String()
}

func writeFile(root, rel, content string) error {
	path := outputPath(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func renderSVG(root, dot, outPath string) error {
	cmd := exec.Command("dot", "-Tsvg", "-o", outputPath(root, outPath))
	cmd.Stdin = strings.NewReader(dot)
	cmd.Dir = root
	return cmd.Run()
}

func outputPath(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, filepath.FromSlash(path))
}

func readSourceSpan(root, rel string, start, end int) []string {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	var out []string
	for i := max(1, start); i <= min(end, len(lines)); i++ {
		out = append(out, fmt.Sprintf("%4d | %s", i, lines[i-1]))
	}
	return out
}

func changedSummary(changed []core.ChangedTarget) (files, funcs, tests int) {
	for _, c := range changed {
		if c.Kind == "file" {
			files++
		}
		if c.Kind == "function" || c.Kind == "method" || c.Kind == "test" {
			funcs++
		}
		if c.IsTest || c.Kind == "test" {
			tests++
		}
	}
	return
}

func mostSpecific(targets []core.Target) core.Target {
	sort.SliceStable(targets, func(i, j int) bool {
		ai := targets[i].EndLine - targets[i].StartLine
		aj := targets[j].EndLine - targets[j].StartLine
		return ai < aj
	})
	return targets[0]
}

func absRoot(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return root
	}
	return abs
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
