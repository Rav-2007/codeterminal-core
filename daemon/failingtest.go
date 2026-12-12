package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// FOLLOW THE FAILING TEST'S CALLS (H7, pre-registered in
// docs/RETRIEVAL_EVAL_TREND.md before this file existed).
//
// The B2 eval (mutation_eval_test.go) found that what `go test` prints when a
// test fails names the TEST, its file and line, and what it expected -- and that
// the line to fix was, in seven of eight misses, one or two calls below what the
// test calls, mostly in the same file. Nothing in the failure resembles that
// code, so similarity cannot find it (semantic ranks 138 to 3,103). The test's
// own source says exactly where it goes, though. So from a reference that lands
// in a _test.go file, this reads the function around that line and follows its
// calls:
//
//   - hop 1: the calls in that function, to declarations in the same package
//     (directory). A function is matched by name; a method only when the
//     package's non-test files declare exactly one method of that name.
//   - a call that lands on a function in a _test.go file (a test helper) is not
//     delivered, but its own calls are followed as hop 1, once.
//   - hop 2: the calls in each hop-1 declaration that land in the same file as it.
//
// Whole declarations from non-test files are delivered, hop 1 in the order the
// calls first appear, then hop 2, without duplicates, at most
// maxFollowedDecls of them and maxFollowedChars in all; one that does not fit
// is skipped. The package is read as it builds here (go/build's file matching),
// so a function with a per-platform file is delivered once.
//
// It reads only files of the referenced test's own directory, inside the
// workspace, each through shouldSkipFile -- the check every direct reference
// already passes (no symlink, not ignored, not too large).

const (
	maxFollowedDecls = 8
	maxFollowedChars = 12000
)

// directSpansFollowingTests is gatherContext's direct spans: the lines the
// question points at, then the declarations its failing tests call.
func directSpansFollowingTests(prompt, workspaceRoot string, logger interface{ Printf(string, ...any) }) []Chunk {
	refs := resolveRefs(prompt, workspaceRoot, logger)
	direct := make([]Chunk, 0, len(refs))
	for _, r := range refs {
		direct = append(direct, r.Span)
	}
	followed := followFailingTests(refs, workspaceRoot)
	if len(followed) > 0 && logger != nil {
		logger.Printf("retrieval: followed the failing test's calls to %d declaration(s)", len(followed))
	}
	return append(direct, followed...)
}

// goDecl is one top-level function or method of a package.
type goDecl struct {
	rel    string // workspace-relative, forward slashes
	test   bool   // declared in a _test.go file
	fn     *ast.FuncDecl
	file   *ast.File
	fset   *token.FileSet
	source []byte
}

// goPackage is a directory's declarations, as the package builds here.
type goPackage struct {
	funcs   map[string][]*goDecl
	methods map[string][]*goDecl // non-test files only
	parsed  map[string]*ast.File
	fsets   map[string]*token.FileSet
	sources map[string][]byte
}

// loadGoPackage parses the .go files of one workspace directory.
func loadGoPackage(realRoot, relDir string, ignore *gitignoreMatcher) *goPackage {
	pkg := &goPackage{funcs: map[string][]*goDecl{}, methods: map[string][]*goDecl{},
		parsed: map[string]*ast.File{}, fsets: map[string]*token.FileSet{}, sources: map[string][]byte{}}
	absDir := filepath.Join(realRoot, filepath.FromSlash(relDir))
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return pkg
	}
	ctx := build.Default
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		rel := path.Join(relDir, name)
		abs := filepath.Join(absDir, name)
		if _, skip, err := shouldSkipFile(abs, rel, ignore); err != nil || skip {
			continue
		}
		if ok, err := ctx.MatchFile(absDir, name); err != nil || !ok {
			continue
		}
		src, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		pkg.parsed[rel], pkg.fsets[rel], pkg.sources[rel] = f, fset, src
		test := strings.HasSuffix(name, "_test.go")
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			decl := &goDecl{rel: rel, test: test, fn: fn, file: f, fset: fset, source: src}
			if fn.Recv == nil {
				pkg.funcs[fn.Name.Name] = append(pkg.funcs[fn.Name.Name], decl)
			} else if !test {
				pkg.methods[fn.Name.Name] = append(pkg.methods[fn.Name.Name], decl)
			}
		}
	}
	return pkg
}

// enclosingFunc is the function of file rel whose body holds line.
func (p *goPackage) enclosingFunc(rel string, line int) *goDecl {
	f, fset := p.parsed[rel], p.fsets[rel]
	if f == nil {
		return nil
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if fset.Position(fn.Pos()).Line <= line && line <= fset.Position(fn.End()).Line {
			return &goDecl{rel: rel, test: strings.HasSuffix(rel, "_test.go"), fn: fn, file: f, fset: fset, source: p.sources[rel]}
		}
	}
	return nil
}

// calls is what fn's body calls, in the order each first appears: a
// declaration of this package, or nothing for a call it cannot match.
func (p *goPackage) calls(d *goDecl) []*goDecl {
	imported := map[string]bool{}
	for _, imp := range d.file.Imports {
		name := path.Base(strings.Trim(imp.Path.Value, `"`))
		if imp.Name != nil {
			name = imp.Name.Name
		}
		imported[name] = true
	}
	var out []*goDecl
	seen := map[*ast.FuncDecl]bool{}
	ast.Inspect(d.fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var target *goDecl
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			if decls := p.funcs[fun.Name]; len(decls) > 0 {
				target = decls[0]
			}
		case *ast.SelectorExpr:
			if x, ok := fun.X.(*ast.Ident); ok && imported[x.Name] {
				break // another package's function
			}
			if decls := p.methods[fun.Sel.Name]; len(decls) == 1 {
				target = decls[0]
			}
		}
		if target != nil && !seen[target.fn] {
			seen[target.fn] = true
			out = append(out, target)
		}
		return true
	})
	return out
}

// followFailingTests is the declarations the referenced tests call (see the
// top of this file). Nothing when no reference lands in a _test.go file.
func followFailingTests(refs []resolvedRef, workspaceRoot string) []Chunk {
	if workspaceRoot == "" {
		return nil
	}
	var testRefs []resolvedRef
	for _, r := range refs {
		if strings.HasSuffix(r.RelPath, "_test.go") {
			testRefs = append(testRefs, r)
		}
	}
	if len(testRefs) == 0 {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		return nil
	}
	ignore := newGitignoreMatcher(realRoot)
	packages := map[string]*goPackage{}

	var hop1 []*goDecl
	taken := map[*ast.FuncDecl]bool{}
	add := func(d *goDecl) {
		if !d.test && !taken[d.fn] {
			taken[d.fn] = true
			hop1 = append(hop1, d)
		}
	}
	for _, r := range testRefs {
		dir := path.Dir(r.RelPath)
		pkg := packages[dir]
		if pkg == nil {
			pkg = loadGoPackage(realRoot, dir, ignore)
			packages[dir] = pkg
		}
		test := pkg.enclosingFunc(r.RelPath, r.Line)
		if test == nil {
			continue
		}
		looked := map[*ast.FuncDecl]bool{test.fn: true}
		for _, d := range pkg.calls(test) {
			if !d.test {
				add(d)
				continue
			}
			if looked[d.fn] {
				continue
			}
			looked[d.fn] = true // a test helper: through it once
			for _, inner := range pkg.calls(d) {
				add(inner)
			}
		}
	}

	var hop2 []*goDecl
	for _, d := range hop1 {
		pkg := packages[path.Dir(d.rel)]
		for _, inner := range pkg.calls(d) {
			if !inner.test && inner.rel == d.rel && !taken[inner.fn] {
				taken[inner.fn] = true
				hop2 = append(hop2, inner)
			}
		}
	}

	var out []Chunk
	chars := 0
	for _, d := range append(hop1, hop2...) {
		if len(out) == maxFollowedDecls {
			break
		}
		c := declChunk(d)
		if chars+len(c.Content) > maxFollowedChars {
			continue
		}
		chars += len(c.Content)
		out = append(out, c)
	}
	return out
}

// declChunk is a declaration as a direct span: from `func` to its closing brace.
func declChunk(d *goDecl) Chunk {
	start := d.fset.Position(d.fn.Pos())
	end := d.fset.Position(d.fn.End())
	return Chunk{
		ID:        fmt.Sprintf("%s:%d-%d", d.rel, start.Line, end.Line),
		FilePath:  d.rel,
		StartLine: start.Line,
		EndLine:   end.Line,
		Content:   string(d.source[start.Offset:end.Offset]),
		Class:     classifyFile(d.rel),
		Followed:  true,
	}
}
