package editapply

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// growSparse makes rel in root size bytes long without writing them: what a
// command can do in a project for no disk at all.
func growSparse(t *testing.T, root, rel string, size int64) {
	t.Helper()
	path := filepath.Join(root, rel)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := f.Truncate(size); err != nil {
		t.Skipf("cannot size a file here: %v", err)
	}
}

// AN EDIT REFUSES A FILE PAST MaxEditFileBytes, AND READS NO MORE OF IT THAN
// THAT (2026-12-09). It read the whole target with os.ReadFile, then searched
// it; a sparse file of any size cost the reader its memory.
//
// Neuter check: put os.ReadFile back in PrepareEdit and both refusals become
// "not found" and "not empty", not ErrFileTooLarge.
func TestAnEditRefusesAFileTooLargeToRead(t *testing.T) {
	root := realTempDir(t)
	growSparse(t, root, "big.txt", MaxEditFileBytes+1)

	_, err := PrepareEdit(root, EditBlock{FilePath: "big.txt", Search: "x", Replace: "y"})
	if !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("an edit of a file past the bound: err = %v, want ErrFileTooLarge", err)
	}
	if err != nil && (!strings.Contains(err.Error(), "big.txt") || strings.Contains(err.Error(), root)) {
		t.Errorf("the refusal must name the file as the edit named it, and never the absolute path: %v", err)
	}
	_, err = PrepareEdit(root, EditBlock{FilePath: "big.txt", Search: "", Replace: "y"})
	if !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("an empty-SEARCH edit of a file past the bound: err = %v, want ErrFileTooLarge", err)
	}
}

// THE BOUND IS THE LAST BYTE ALLOWED, not one short of it.
func TestAnEditReadsAFileExactlyAtTheBound(t *testing.T) {
	root := realTempDir(t)
	growSparse(t, root, "edge.txt", MaxEditFileBytes)
	_, err := PrepareEdit(root, EditBlock{FilePath: "edge.txt", Search: "x", Replace: "y"})
	if err == nil || errors.Is(err, ErrFileTooLarge) {
		t.Errorf("a file of exactly MaxEditFileBytes must be read and searched: err = %v", err)
	}
}

// A FILE THAT GROWS PAST THE BOUND AFTER IT WAS PREPARED is refused at write
// time, without reading it all to find it changed.
func TestAFileGrownPastTheBoundIsStaleNotRead(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, root, "a.txt", "one\n")
	prepared, err := PrepareEdit(root, EditBlock{FilePath: "a.txt", Search: "one", Replace: "two"})
	if err != nil {
		t.Fatal(err)
	}
	growSparse(t, root, "a.txt", MaxEditFileBytes+1)
	if err := VerifyUnchanged(prepared); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("VerifyUnchanged on a file grown past the bound: err = %v, want ErrFileTooLarge", err)
	}
}

// THE .gitignore AN ALLOW REWRITES is read within the bound too.
func TestAGitignorePastTheBoundIsRefused(t *testing.T) {
	root := realTempDir(t)
	growSparse(t, root, ".gitignore", MaxEditFileBytes+1)
	if _, err := AllowSkillsInGitignore(root); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("a .gitignore past the bound: err = %v, want ErrFileTooLarge", err)
	}
}

// NO WHOLE-FILE READ IN THIS PACKAGE GOES AROUND THE BOUND. The class guard,
// over the source, so the next os.ReadFile added here is caught by a test
// rather than by a sparse file: any ReadFile, through any receiver (os's,
// os.Root's, fs's), and io.ReadAll unless its reader is an io.LimitReader.
//
// What it does not cover, stated: listings. pruneBackupSessions lists
// .mochiii/backups with os.ReadDir, names only, and it must see every session
// to prune the oldest; a partial list could prune a recent one.
func TestEveryWholeFileReadHereIsBounded(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	boundedReads := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			recv := ""
			if id, ok := sel.X.(*ast.Ident); ok {
				recv = id.Name
			}
			switch {
			case sel.Sel.Name == "ReadFile":
				t.Errorf("%s: %s.ReadFile reads a file whatever its size; use readFileBounded (boundedread.go)",
					fset.Position(call.Pos()), recv)
			case recv == "io" && sel.Sel.Name == "ReadAll":
				if limited(call) {
					boundedReads++
				} else {
					t.Errorf("%s: io.ReadAll of a reader nothing limits; use readAllBounded (boundedread.go)",
						fset.Position(call.Pos()))
				}
			}
			return true
		})
	}
	// Vacuity floor: the bounded read itself must be seen, or the walk saw nothing.
	if boundedReads == 0 {
		t.Fatal("the walk found no io.ReadAll(io.LimitReader(...)), not even readAllBounded's: it read nothing")
	}
}

// limited reports whether a call's one argument is an io.LimitReader call.
func limited(call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	inner, ok := call.Args[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "LimitReader"
}
