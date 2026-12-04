package protocol

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Message types are constants in this package (TypeChat, TypeSystem, ...).
// This test fails while the server or the TUI still spells a message type as a
// string literal, and keeps new ones from coming back. It looks at the places a
// message type goes:
//
//	Type: "chat"                    in a composite literal
//	msg.Type == "chat"              (or !=)
//	msg.Type = "chat"
//	switch msg.Type { case "chat": ...
//	msgType := "chat" ... Type: msgType   (a variable or field used as a Type in the same file)
//
// Test files are skipped. The TUI's own chatEntry.kind values ("join", "topic",
// ...) aren't message types, so they aren't checked.

var checkedDirs = []string{"../server", "../client"}

func TestMessageTypesAreConstants(t *testing.T) {
	var found []string

	for _, dir := range checkedDirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}

			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}

			for _, pos := range typeLiterals(file) {
				p := fset.Position(pos.pos)
				found = append(found, filepathSlash(p.Filename)+":"+strconv.Itoa(p.Line)+": "+pos.value)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	if len(found) > 0 {
		sort.Strings(found)
		t.Errorf("%d message types are still string literals; use the constants in protocol:\n%s",
			len(found), strings.Join(found, "\n"))
	}
}

type literal struct {
	pos   token.Pos
	value string
}

// typeLiterals returns every string literal in the file that is used as a message type.
func typeLiterals(file *ast.File) []literal {
	var found []literal

	add := func(expr ast.Expr) {
		if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			found = append(found, literal{lit.Pos(), lit.Value})
		}
	}

	// Variables and struct fields whose value ends up in a Type field, like
	// msgType or m.auth.choice. Matched by name anywhere in the file.
	typeNames := map[string]bool{}

	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if isIdent(n.Key, "Type") {
				add(n.Value)
				if name := nameOf(n.Value); name != "" {
					typeNames[name] = true
				}
			}

		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				if isTypeField(n.X) {
					add(n.Y)
				}
				if isTypeField(n.Y) {
					add(n.X)
				}
			}

		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if isTypeField(lhs) && i < len(n.Rhs) {
					add(n.Rhs[i])
				}
			}

		case *ast.SwitchStmt:
			if isTypeField(n.Tag) {
				for _, stmt := range n.Body.List {
					for _, expr := range stmt.(*ast.CaseClause).List {
						add(expr)
					}
				}
			}
		}
		return true
	})

	if len(typeNames) == 0 {
		return found
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if typeNames[nameOf(lhs)] && i < len(n.Rhs) {
					add(n.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			for i, name := range n.Names {
				if typeNames[name.Name] && i < len(n.Values) {
					add(n.Values[i])
				}
			}
		}
		return true
	})

	return found
}

// nameOf returns the name of a variable (msgType) or of a field (m.auth.choice
// gives "choice"), or "" for anything else.
func nameOf(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

// isTypeField reports whether expr is something.Type.
func isTypeField(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Type"
}

func isIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func filepathSlash(path string) string {
	return strings.TrimPrefix(filepath.ToSlash(path), "../")
}

// Passes before the change, and must keep passing: the check itself finds every
// kind of literal it is meant to find, and ignores what isn't a message type.
func TestTypeLiteralsFindsEachKind(t *testing.T) {
	src := `package x

func f(msg Message, e entry, m model) {
	_ = Message{Type: "a"}
	_ = msg.Type == "b"
	_ = "c" != msg.Type
	msg.Type = "d"
	switch msg.Type {
	case "e", "f":
	}
	msgType := "g"
	if true {
		msgType = "h"
	}
	_ = Message{Type: msgType}

	m.auth.choice = "i"
	_ = Message{Type: m.auth.choice}

	_ = entry{kind: "join"}
	switch e.kind {
	case "topic":
	}
	other := "not a type"
	_ = other
	_ = Message{Type: TypeChat}
}
`
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, lit := range typeLiterals(file) {
		got = append(got, lit.value)
	}
	sort.Strings(got)

	want := `"a" "b" "c" "d" "e" "f" "g" "h" "i"`
	if strings.Join(got, " ") != want {
		t.Errorf("expected %s, got %s", want, strings.Join(got, " "))
	}
}
