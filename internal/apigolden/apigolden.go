// Package apigolden prints a Go package's exported surface as text, so that a
// test can diff it against a golden file and fail on an unintended change of
// the API.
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
// gone, a struct lists only its exported fields and an interface only its
// exported methods, and a declaration keeps the line breaks of the source but
// none of its blank lines: the printer leaves a blank line for every two lines
// of gap in the source, and how long a doc comment was or where an unexported
// field sat is not part of the API. A struct type inside a value, such as the
// type of a var's initializer, is left whole, because its fields carry the
// value.
//
// Three things are not listed: methods promoted from an unexported embedded
// type, which syntax alone cannot see; a const or var that names exported and
// unexported identifiers together, which is left out as a whole because its
// values belong to its names positionally; and a type union in an interface.
//
// Dump returns an error when dir cannot be read, a file does not parse, or the
// non-test files do not form exactly one package. It never returns a surface
// it has seen only in part.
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
	decls := exportedDecls(files)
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
func exportedDecls(files []*ast.File) []declaration {
	var decls []declaration
	for _, file := range files {
		for _, d := range file.Decls {
			if decl, ok := exportedDecl(d); ok {
				decls = append(decls, decl)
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
	return decls
}

// exportedDecl returns d prepared for the dump, or false when d is not part of
// the exported surface.
func exportedDecl(d ast.Decl) (declaration, bool) {
	switch d := d.(type) {
	case *ast.FuncDecl:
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

	case *ast.GenDecl:
		// Only const, var and type specs are of the kinds below, so an import
		// falls out on its own.
		var kept []ast.Spec
		first := ""
		for _, spec := range d.Specs {
			name := ""
			switch s := spec.(type) {
			case *ast.ValueSpec:
				if allExported(s.Names) {
					name = s.Names[0].Name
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
			return declaration{}, false
		}
		d.Specs = kept
		return declaration{node: d, name: first, pos: d.Pos()}, true
	}
	return declaration{}, false
}

// stripUnexported removes the unexported fields from every struct type and the
// unexported elements from every interface type in expr, the type of a kept
// type declaration.
func stripUnexported(expr ast.Expr) {
	ast.Inspect(expr, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.StructType:
			t.Fields.List = exportedFields(t.Fields.List)
		case *ast.InterfaceType:
			t.Methods.List = exportedFields(t.Methods.List)
		}
		return true
	})
}

// exportedFields returns the fields of list that a caller can name. A field is
// kept for each of its exported names, and an embedded type, which has no
// name of its own, is kept when its type name is exported.
func exportedFields(list []*ast.Field) []*ast.Field {
	var kept []*ast.Field
	for _, field := range list {
		if len(field.Names) == 0 {
			if id := typeIdent(field.Type); id != nil && ast.IsExported(id.Name) {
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

// typeIdent returns the identifier that names the type at the heart of expr,
// under a pointer, a generic instantiation or a package qualifier. It returns
// nil when expr is not of that shape, for instance for a type union.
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

// allExported reports whether every name is exported. A const or var is kept
// as a whole or not at all, because its values belong to its names positionally.
func allExported(names []*ast.Ident) bool {
	for _, name := range names {
		if !ast.IsExported(name.Name) {
			return false
		}
	}
	return true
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
