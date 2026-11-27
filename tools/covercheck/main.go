// SPDX-License-Identifier: GPL-2.0-or-later

// Command covercheck fails when a Go cover profile has an uncovered statement.
//
// Usage: covercheck PROFILE
//
// The only exclusions are the body of `func main` in cmd/usb-sentinel/main.go,
// tools/probe/main.go, tools/qtdtop/main.go and this command, and every file
// under internal/testbus/ (test infrastructure). Each uncovered block is
// printed as file:line.
package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
)

const modulePath = "usbsentinel"

// mainFiles are the files whose `func main` is excluded from the gate.
var mainFiles = map[string]bool{
	"cmd/usb-sentinel/main.go": true,
	"tools/covercheck/main.go": true,
	"tools/probe/main.go":      true,
	"tools/qtdtop/main.go":     true,
}

// excludedDirs are path prefixes of files that are not gated at all.
var excludedDirs = []string{"internal/testbus/"}

func main() {
	os.Exit(run(os.Args[1:], os.DirFS("."), os.Stdout, os.Stderr))
}

// pos is a line and column in a source file.
type pos struct{ line, col int }

func (p pos) before(q pos) bool {
	return p.line < q.line || p.line == q.line && p.col < q.col
}

// block is one line of a cover profile.
type block struct {
	file       string
	start, end pos
	stmts      int
	count      int
}

func run(args []string, fsys fs.FS, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		sayf(stderr, "usage: covercheck PROFILE\n")

		return 2
	}

	data, err := fs.ReadFile(fsys, args[0])
	if err != nil {
		sayf(stderr, "covercheck: %v\n", err)

		return 2
	}

	blocks, err := parseProfile(string(data))
	if err != nil {
		sayf(stderr, "covercheck: %v\n", err)

		return 2
	}

	missed, total, err := uncovered(blocks, fsys)
	if err != nil {
		sayf(stderr, "covercheck: %v\n", err)

		return 2
	}

	if len(missed) > 0 {
		for _, b := range missed {
			sayf(stderr, "%s:%d: %d uncovered statement(s)\n", b.file, b.start.line, b.stmts)
		}

		sayf(stderr, "covercheck: FAIL, %d of %d statements uncovered\n", countStmts(missed), total)

		return 1
	}

	sayf(stdout, "covercheck: ok, %d statements, all covered\n", total)

	return 0
}

// sayf writes a message to a diagnostic stream; a failed write cannot be
// reported anywhere else, so it is dropped.
func sayf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func countStmts(bs []block) int {
	n := 0
	for _, b := range bs {
		n += b.stmts
	}

	return n
}

// parseProfile reads the text form written by `go test -coverprofile`.
func parseProfile(text string) ([]block, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "mode: ") {
		return nil, errors.New("not a cover profile (missing mode line)")
	}

	blocks := make([]block, 0, len(lines)-1)

	for i, line := range lines[1:] {
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			return nil, fmt.Errorf("profile line %d: no file name", i+2)
		}

		b := block{file: line[:colon]}

		_, err := fmt.Sscanf(line[colon+1:], "%d.%d,%d.%d %d %d",
			&b.start.line, &b.start.col, &b.end.line, &b.end.col, &b.stmts, &b.count)
		if err != nil {
			return nil, fmt.Errorf("profile line %d: %w", i+2, err)
		}

		blocks = append(blocks, b)
	}

	return blocks, nil
}

// relPath maps a profile file name (module path + file) to a repository path.
func relPath(name string) string {
	return strings.TrimPrefix(name, modulePath+"/")
}

func isExcludedFile(rel string) bool {
	for _, d := range excludedDirs {
		if strings.HasPrefix(rel, d) {
			return true
		}
	}

	return false
}

// merge sums the counts of identical blocks. `go test -coverpkg` over several
// packages writes one entry per test binary for every block, so a block is
// covered when any binary ran it.
func merge(blocks []block) []block {
	type key struct {
		file       string
		start, end pos
	}

	index := map[key]int{}
	merged := make([]block, 0, len(blocks))

	for _, b := range blocks {
		k := key{b.file, b.start, b.end}

		if i, seen := index[k]; seen {
			merged[i].count += b.count

			continue
		}

		index[k] = len(merged)
		merged = append(merged, b)
	}

	return merged
}

// uncovered returns the gated blocks that have statements but were never run,
// sorted by file and line, and the number of gated statements.
func uncovered(blocks []block, fsys fs.FS) ([]block, int, error) {
	spans := map[string][2]pos{}

	var missed []block

	total := 0

	for _, b := range merge(blocks) {
		rel := relPath(b.file)
		if isExcludedFile(rel) {
			continue
		}

		if mainFiles[rel] {
			span, seen := spans[rel]
			if !seen {
				var err error

				if span, err = mainSpan(fsys, rel); err != nil {
					return nil, 0, err
				}

				spans[rel] = span
			}

			if !b.start.before(span[0]) && !span[1].before(b.end) {
				continue
			}
		}

		total += b.stmts

		if b.count == 0 && b.stmts > 0 {
			b.file = rel
			missed = append(missed, b)
		}
	}

	sort.Slice(missed, func(i, j int) bool {
		if missed[i].file != missed[j].file {
			return missed[i].file < missed[j].file
		}

		return missed[i].start.before(missed[j].start)
	})

	return missed, total, nil
}

// mainSpan returns the start and end of `func main` in the file rel.
func mainSpan(fsys fs.FS, rel string) ([2]pos, error) {
	src, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return [2]pos{}, err
	}

	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return [2]pos{}, err
	}

	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "main" {
			continue
		}

		s, e := fset.Position(fn.Pos()), fset.Position(fn.End())

		return [2]pos{{s.Line, s.Column}, {e.Line, e.Column}}, nil
	}

	return [2]pos{}, fmt.Errorf("%s: no func main", rel)
}
