package engine

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// closurePackages lists the packages go list pulls into engine and enginetest,
// with the directory of each. Test-only imports are not part of the closure.
func closurePackages(t *testing.T) map[string]string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if .Dir}}{{.ImportPath}} {{.Dir}}{{end}}", ".", "./enginetest")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	pkgs := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			pkgs[fields[0]] = fields[1]
		}
	}
	return pkgs
}

func TestEngineImportClosure(t *testing.T) {
	forbidden := []string{
		"github.com/ProjAnvil/kbcli/internal/config",
		"github.com/ProjAnvil/kbcli/internal/settings",
		"github.com/ProjAnvil/kbcli/internal/rerankmodel",
		"github.com/ProjAnvil/kbcli/internal/tui",
		"github.com/ProjAnvil/kbcli/internal/i18n",
		"gopkg.in/yaml.v3",
	}
	pkgs := closurePackages(t)
	for _, path := range forbidden {
		if _, ok := pkgs[path]; ok {
			t.Errorf("the engine closure imports %s", path)
		}
	}
	if _, ok := pkgs["github.com/ProjAnvil/kbcli"]; ok {
		t.Error("the engine module imports the root module")
	}
}

func TestEnginePackageDoesNotImportI18n(t *testing.T) {
	pkgs := closurePackages(t)
	if _, ok := pkgs["github.com/ProjAnvil/kbcli/internal/i18n"]; ok {
		t.Fatal("the engine imports the root product's i18n package")
	}
}

func TestClosureHasNoForbiddenCall(t *testing.T) {
	pkgs := closurePackages(t)
	for importPath, dir := range pkgs {
		if !strings.HasPrefix(importPath, "github.com/ProjAnvil/kbcli") {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			for _, imp := range file.Imports {
				// Network access is allowed in the retrieval layer's remote
				// cross-encoder, in the model downloader component, and in
				// the remote embedder that a host descriptor authorizes.
				if strings.Trim(imp.Path.Value, `"`) != "net/http" {
					continue
				}
				if importPath != "github.com/ProjAnvil/kbcli/engine/retrieval" &&
					importPath != "github.com/ProjAnvil/kbcli/engine/model" &&
					importPath != "github.com/ProjAnvil/kbcli/engine/embed" {
					t.Errorf("%s imports net/http outside retrieval, model and embed", path)
				}
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					// A network request is allowed in the host-passed
					// cross-encoder reranker, in the model downloader, and in
					// the remote embedder's shared POST helper. Every other
					// call site stays forbidden.
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						allowed := fn.Name.Name == "crossEncoderRerank" ||
							importPath == "github.com/ProjAnvil/kbcli/engine/model" ||
							(importPath == "github.com/ProjAnvil/kbcli/engine/embed" &&
								(fn.Name.Name == "EmbedBatchContext" || fn.Name.Name == "postEmbeddings"))
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "http" && sel.Sel.Name == "NewRequestWithContext" && !allowed {
							t.Errorf("%s: http.NewRequestWithContext in %s", path, fn.Name.Name)
						}
					}
					if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
						t.Errorf("%s: %s in %s", path, id.Name, fn.Name.Name)
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						id, ok := sel.X.(*ast.Ident)
						if !ok {
							return true
						}
						if id.Name == "os" && slices.Contains([]string{"Setenv", "Unsetenv", "Exit", "Executable"}, sel.Sel.Name) {
							t.Errorf("%s: os.%s in %s", path, sel.Sel.Name, fn.Name.Name)
						}
						if id.Name == "log" && (strings.HasPrefix(sel.Sel.Name, "Print") || strings.HasPrefix(sel.Sel.Name, "Fatal") || strings.HasPrefix(sel.Sel.Name, "Panic")) {
							t.Errorf("%s: log.%s in %s", path, sel.Sel.Name, fn.Name.Name)
						}
					}
					return true
				})
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok || (sel.Sel.Name != "Stdout" && sel.Sel.Name != "Stderr") {
						return true
					}
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" {
						t.Errorf("%s: os.%s in %s", path, sel.Sel.Name, fn.Name.Name)
					}
					return true
				})
			}
		}
	}
}

// engineSourceFiles walks every non-test Go file under the engine module,
// including subpackages. The former scan read only the package root, so a
// host-path read added under engine/* could pass unnoticed.
func engineSourceFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(".", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" || info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk engine sources: %v", err)
	}
	return out
}

func TestExportedTypesCarryNoHostState(t *testing.T) {
	for _, name := range engineSourceFiles(t) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || !ts.Name.IsExported() {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, field := range st.Fields.List {
						for _, fieldName := range field.Names {
							if slices.Contains([]string{"Home", "HomeDir", "Env"}, fieldName.Name) {
								t.Errorf("%s: exported field %s carries host state", name, fieldName.Name)
							}
						}
						if field.Tag != nil && strings.Contains(field.Tag.Value, "yaml:") {
							t.Errorf("%s: exported type %s has a yaml tag", name, ts.Name.Name)
						}
					}
				}
				// String constants are checked only in the engine package root.
				// Subpackages legitimately name ".kbcli.kbvec" (a legacy index
				// file) and a benchmark env var; neither is host state.
				if d.Tok == token.CONST && filepath.Dir(name) == "." {
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for _, value := range vs.Values {
							lit, ok := value.(*ast.BasicLit)
							if !ok || lit.Kind != token.STRING {
								continue
							}
							if strings.Contains(lit.Value, ".kbcli") || strings.Contains(lit.Value, "KBCLI_") {
								t.Errorf("%s: string constant %s carries host state", name, lit.Value)
							}
						}
					}
				}
			}
		}
	}
}

func TestAbsentModelWithoutDownloadIsProfileUnsupported(t *testing.T) {
	t.Setenv("REMBED_CACHE", t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	e, err := Open(Options{AllowDownload: false})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	_, err = e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{Profile: ProfilePro}, nil)
	var got *Error
	if !errors.As(err, &got) || got.Code != CodeProfileUnsupported {
		t.Fatalf("Index with an absent model = %v, want PROFILE_UNSUPPORTED", err)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		t.Fatalf("a forbidden download opened a socket: %v", opErr)
	}
}
