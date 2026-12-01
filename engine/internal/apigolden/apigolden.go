// Package apigolden prints a Go package's exported surface as text, so that a
// test can diff it against a golden file and fail on an unintended change of
// the API.
//
// This is a module-local copy of the root product's dumper. The engine cannot
// require the root module (owner ruling A13), and its golden test must run with
// GOWORK=off, so the copy keeps the test self-contained. Keep the two in step.
package apigolden

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Dump parses every non-test .go file in dir and returns the exported surface
// of the package in it as Go source text.
//
// The first line is "// api of " and the package name from the package clause.
// Then come the exported const, var, type and func declarations and the
// exported methods of exported types, sorted by name and then by receiver
// type, one blank line apart, in gofmt's layout. Doc comments and bodies are
// gone. A struct lists only its exported fields. An interface lists its
// exported methods, the types it embeds under an exported or a predeclared name
// such as error or comparable, and the terms of its type set, which are part of
// the type itself. A const or var that names exported and unexported identifiers
// together is cut down to its exported names, each with its own value. A
// declaration keeps the line breaks of the source but none of its blank lines:
// the printer leaves a blank line for every two lines of gap in the source, and
// how long a doc comment was or where an unexported field sat is not part of
// the API. A struct type inside a value, such as the type of a var's
// initializer, is left whole, because its fields carry the value.
//
// Not listed are methods promoted from an unexported embedded type, which
// syntax alone cannot see.
//
// Dump returns an error when dir cannot be read, a file does not parse, a const
// or var mixes exported and unexported names without giving a value to each (so
// that it cannot be cut), or the non-test files do not form exactly one
// package. It never returns a surface it has seen only in part.
func Dump(dir string) (string, error) {
	// Comments are not parsed, so no doc comment and no trailing note can
	// reach the printer.
	fset := token.NewFileSet()
	files, err := parseDir(fset, dir)
	if err != nil {
		return "", fmt.Errorf("apigolden: parse %s: %w", dir, err)
	}
	packages := map[string]bool{}
	for _, file := range files {
		packages[file.Name.Name] = true
	}
	if len(packages) != 1 {
		return "", fmt.Errorf("apigolden: %s holds %d non-test packages, want exactly one", dir, len(packages))
	}

	var text strings.Builder
	fmt.Fprintf(&text, "// api of %s\n", files[0].Name.Name)
	decls, err := exportedDecls(fset, files)
	if err != nil {
		return "", err
	}
	for _, decl := range decls {
		var printed bytes.Buffer
		if err := printer.Fprint(&printed, fset, decl.node); err != nil {
			return "", fmt.Errorf("apigolden: print %s in %s: %w", decl.name, dir, err)
		}
		text.WriteString("\n\n")
		text.Write(dropBlankLines(printed.Bytes()))
	}
	if len(decls) > 0 {
		// format.Source ends its result the way its input ends, and a
		// source file ends with a newline.
		text.WriteByte('\n')
	}
	src, err := format.Source([]byte(text.String()))
	if err != nil {
		return "", fmt.Errorf("apigolden: format %s: %w", dir, err)
	}
	return string(src), nil
}

// parseDir parses the Go files of dir that are not tests, in name order, which
// is the order os.ReadDir lists them. It is what the deprecated parser.ParseDir
// did. Build tags are not consulted on purpose: an API snapshot wants every
// file, whatever platform it is read on. A _test.go file is left out because
// its helpers are not there for a caller of the package.
func parseDir(fset *token.FileSet, dir string) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// declaration is one entry of the dump: the node to print, the name it is
// sorted by and, for a method, the name of its receiver's base type. A const
// or var block is sorted by the first name it still declares.
type declaration struct {
	node ast.Decl
	name string
	recv string
	pos  token.Pos
}

// exportedDecls returns the exported declarations of files in the order of the
// dump. sort.Slice does not keep the order of equal keys, so the sort has to be
// total. Names are unique in a package; the position only settles a duplicate,
// which Go rejects but the parser accepts, so the text is the same on every run.
// It fails on a const or var that cannot be cut down to what is exported.
func exportedDecls(fset *token.FileSet, files []*ast.File) ([]declaration, error) {
	var decls []declaration
	for _, file := range files {
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if decl, ok := exportedFunc(d); ok {
					decls = append(decls, decl)
				}
			case *ast.GenDecl:
				decl, ok, err := exportedGenDecl(fset, d)
				if err != nil {
					return nil, err
				}
				if ok {
					decls = append(decls, decl)
				}
			}
		}
	}
	sort.Slice(decls, func(i, j int) bool {
		if decls[i].name != decls[j].name {
			return decls[i].name < decls[j].name
		}
		if decls[i].recv != decls[j].recv {
			return decls[i].recv < decls[j].recv
		}
		return decls[i].pos < decls[j].pos
	})
	return decls, nil
}

// exportedFunc returns d prepared for the dump, or false when it is not part of
// the exported surface.
func exportedFunc(d *ast.FuncDecl) (declaration, bool) {
	recv := ""
	if d.Recv != nil {
		// A method is reachable by name only through an exported type. The
		// parser also accepts a method with no receiver at all; that is not
		// one either.
		var id *ast.Ident
		if len(d.Recv.List) > 0 {
			id = typeIdent(d.Recv.List[0].Type)
		}
		if id == nil || !ast.IsExported(id.Name) {
			return declaration{}, false
		}
		recv = id.Name
	}
	if !ast.IsExported(d.Name.Name) {
		return declaration{}, false
	}
	d.Body = nil
	return declaration{node: d, name: d.Name.Name, recv: recv, pos: d.Pos()}, true
}

// exportedGenDecl returns d prepared for the dump, or false when none of its
// specs is part of the exported surface. Only const, var and type specs are of
// the kinds below, so an import falls out on its own.
func exportedGenDecl(fset *token.FileSet, d *ast.GenDecl) (declaration, bool, error) {
	var kept []ast.Spec
	first := ""
	for _, spec := range d.Specs {
		name := ""
		switch s := spec.(type) {
		case *ast.ValueSpec:
			cut, err := exportedSpec(fset, d.Tok, s)
			if err != nil {
				return declaration{}, false, err
			}
			if cut != nil {
				name = cut.Names[0].Name
				spec = cut
			}
		case *ast.TypeSpec:
			if ast.IsExported(s.Name.Name) {
				name = s.Name.Name
				stripUnexported(s.Type)
			}
		}
		if name == "" {
			continue
		}
		if first == "" {
			first = name
		}
		kept = append(kept, spec)
	}
	if len(kept) == 0 {
		return declaration{}, false, nil
	}
	d.Specs = kept
	return declaration{node: d, name: first, pos: d.Pos()}, true, nil
}

// exportedSpec returns spec reduced to its exported names, each with its own
// value, or nil when it has none. The blank identifier is neither a name to
// keep nor one to cut: a spec that mixes it with exported names is printed as
// written. A spec that mixes exported and unexported names without giving a
// value to each, for instance one that inherits the values of the line above,
// cannot be cut. Leaving it out would hide an exported name, so that is an
// error, and the error names the spec.
func exportedSpec(fset *token.FileSet, tok token.Token, spec *ast.ValueSpec) (*ast.ValueSpec, error) {
	exported, unexported := 0, 0
	for _, name := range spec.Names {
		switch {
		case name.Name == "_":
		case ast.IsExported(name.Name):
			exported++
		default:
			unexported++
		}
	}
	if exported == 0 {
		return nil, nil
	}
	if unexported == 0 {
		return spec, nil
	}
	if len(spec.Values) != len(spec.Names) {
		names := make([]string, len(spec.Names))
		for i, name := range spec.Names {
			names[i] = name.Name
		}
		return nil, fmt.Errorf("apigolden: %s: %s %s mixes exported and unexported names and gives no value to each",
			fset.Position(spec.Pos()), tok, strings.Join(names, ", "))
	}
	cut := *spec
	cut.Names, cut.Values = nil, nil
	for i, name := range spec.Names {
		if ast.IsExported(name.Name) {
			cut.Names = append(cut.Names, name)
			cut.Values = append(cut.Values, spec.Values[i])
		}
	}
	return &cut, nil
}

// stripUnexported removes the unexported fields from every struct type and the
// unexported methods and embedded types from every interface type in expr, the
// type of a kept type declaration.
func stripUnexported(expr ast.Expr) {
	ast.Inspect(expr, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.StructType:
			t.Fields.List = exportedFields(t.Fields.List, embeddedStructField)
		case *ast.InterfaceType:
			t.Methods.List = exportedFields(t.Methods.List, interfaceElement)
		}
		return true
	})
}

// exportedFields returns the fields of list that a caller can name. A field is
// kept for each of its exported names. One without names goes by embedded,
// which decides for an embedded type or for an element of an interface.
func exportedFields(list []*ast.Field, embedded func(ast.Expr) bool) []*ast.Field {
	var kept []*ast.Field
	for _, field := range list {
		if len(field.Names) == 0 {
			if embedded(field.Type) {
				kept = append(kept, field)
			}
			continue
		}
		var names []*ast.Ident
		for _, name := range field.Names {
			if ast.IsExported(name.Name) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		field.Names = names
		kept = append(kept, field)
	}
	return kept
}

// embeddedStructField reports whether an embedded struct field is exported. It
// has no name of its own and is named after its type, under a pointer or a
// generic instantiation.
func embeddedStructField(expr ast.Expr) bool {
	id := typeIdent(expr)
	return id != nil && ast.IsExported(id.Name)
}

// interfaceElement reports whether an element of an interface that names no
// method stays. A term of a type set, such as ~int or a union of terms, is not
// a name but part of the type itself, and it stays. So does a predeclared name
// such as error or comparable, which every caller has. An element that embeds
// another type stays when the name of that type is exported.
func interfaceElement(expr ast.Expr) bool {
	id := typeName(expr)
	return id == nil || ast.IsExported(id.Name) || types.Universe.Lookup(id.Name) != nil
}

// typeName returns the identifier expr names when expr is a type name, under
// parentheses, a generic instantiation or a package qualifier. It returns nil
// when expr is not a type name, for instance for a term such as ~int or a
// union.
func typeName(expr ast.Expr) *ast.Ident {
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return typeName(t.X)
	case *ast.IndexExpr:
		return typeName(t.X)
	case *ast.IndexListExpr:
		return typeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel
	case *ast.Ident:
		return t
	}
	return nil
}

// typeIdent returns the identifier that names the type at the heart of expr,
// under a pointer, a generic instantiation or a package qualifier. It returns
// nil when expr is not of that shape.
func typeIdent(expr ast.Expr) *ast.Ident {
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.SelectorExpr:
			return t.Sel
		case *ast.Ident:
			return t
		default:
			return nil
		}
	}
}

// dropBlankLines removes the blank lines from a printed declaration, except
// those inside a literal: a raw string may hold a paragraph of its own.
func dropBlankLines(text []byte) []byte {
	lines := bytes.Split(text, []byte("\n"))
	inside := make([]bool, len(lines))
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(text))
	var s scanner.Scanner
	s.Init(file, text, nil, 0)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		last := pos
		if lit != "" {
			last += token.Pos(len(lit)) - 1
		}
		for line := file.Line(pos) + 1; line <= file.Line(last); line++ {
			inside[line-1] = true
		}
	}
	kept := lines[:0]
	for i, line := range lines {
		if inside[i] || len(bytes.TrimSpace(line)) > 0 {
			kept = append(kept, line)
		}
	}
	return bytes.Join(kept, []byte("\n"))
}
