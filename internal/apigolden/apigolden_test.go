package apigolden

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDumpFixture(t *testing.T) {
	got, err := Dump("testdata/fixture")
	if err != nil {
		t.Fatalf("Dump(testdata/fixture): %v", err)
	}
	want := readGolden(t, "testdata/fixture.golden")
	if got != want {
		t.Fatalf("Dump(testdata/fixture) =\n%s\nwant\n%s", got, want)
	}
}

// TestDumpIgnoresDocsAndUnexported checks that only the exported surface
// reaches the dump. quiet holds the same declarations as fixture with other
// doc comments (longer, shorter or absent) and with other names for its
// unexported helper and its unexported struct field.
func TestDumpIgnoresDocsAndUnexported(t *testing.T) {
	got, err := Dump("testdata/quiet")
	if err != nil {
		t.Fatalf("Dump(testdata/quiet): %v", err)
	}
	if want := readGolden(t, "testdata/quiet.golden"); got != want {
		t.Fatalf("Dump(testdata/quiet) =\n%s\nwant\n%s", got, want)
	}

	// The header is the one line that may differ: it names the package.
	fixture := readGolden(t, "testdata/fixture.golden")
	if afterHeader(got) != afterHeader(fixture) {
		t.Fatalf("quiet and fixture differ after the header:\nquiet\n%s\nfixture\n%s", afterHeader(got), afterHeader(fixture))
	}
}

// TestDumpDeclarationRules pins rules the fixture does not reach. Every case
// is a small package written to a temporary directory, and every want is
// written by hand.
func TestDumpDeclarationRules(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "test files are not parsed",
			files: map[string]string{
				"a.go":      "package p\n\n// F does the work.\nfunc F() {}\n",
				"a_test.go": "package p\n\n// Helper lives in a test file and must not appear.\nfunc Helper() {}\n",
			},
			want: "// api of p\n\nfunc F()\n",
		},
		{
			name: "an import is not a declaration of the package",
			files: map[string]string{
				"a.go": "package p\n\nimport \"errors\"\n\n// ErrClosed is returned once the store is closed.\nvar ErrClosed = errors.New(\"store closed\")\n",
			},
			want: "// api of p\n\nvar ErrClosed = errors.New(\"store closed\")\n",
		},
		{
			name: "a method of an unexported type is not part of the API",
			files: map[string]string{
				"a.go": "package p\n\n// hidden is not exported, so Close cannot be named from outside.\ntype hidden struct{}\n\nfunc (h *hidden) Close() error { return nil }\n\n// Open starts the store.\nfunc Open() error { return nil }\n",
			},
			want: "// api of p\n\nfunc Open() error\n",
		},
		{
			name: "a method that names no receiver is left out",
			files: map[string]string{
				// The parser accepts an empty receiver; only the type checker
				// rejects it, and Dump must not panic on what parses.
				"a.go": "package p\n\nfunc () M() {}\n\n// F is a plain function.\nfunc F() {}\n",
			},
			want: "// api of p\n\nfunc F()\n",
		},
		{
			name: "generic receivers and embedded fields follow their type name",
			files: map[string]string{
				"a.go": "package p\n\nimport \"io\"\n\n// Box holds one value of one type.\ntype Box[T any] struct {\n\tValue T\n}\n\n// Get returns the value.\nfunc (b Box[T]) Get() T { return b.Value }\n\n// Pair holds a key and a value.\ntype Pair[K comparable, V any] struct {\n\tKey K\n\tVal V\n}\n\n// Swap returns the pair the other way round.\nfunc (p Pair[K, V]) Swap() Pair[V, K] {\n\treturn Pair[V, K]{p.Val, p.Key}\n}\n\ntype Base struct{}\n\ntype hidden struct{}\n\n// Wrapper embeds exported and unexported types, one of them through a pointer.\ntype Wrapper struct {\n\tBase\n\tio.Reader\n\tPair[int, string]\n\thidden\n\t*hidden\n}\n",
			},
			want: "// api of p\n\ntype Base struct{}\n\ntype Box[T any] struct {\n\tValue T\n}\n\nfunc (b Box[T]) Get() T\n\ntype Pair[K comparable, V any] struct {\n\tKey K\n\tVal V\n}\n\nfunc (p Pair[K, V]) Swap() Pair[V, K]\n\ntype Wrapper struct {\n\tBase\n\tio.Reader\n\tPair[int, string]\n}\n",
		},
		{
			name: "the terms of a type set stay, an unexported embedded type goes",
			files: map[string]string{
				// comparable and error are predeclared, not unexported names of
				// the package; every caller has them, so they belong to the type.
				"a.go": "package p\n\nimport \"io\"\n\ntype hidden int\n\n// C compares and carries a key.\ntype C interface{ comparable; Key() string }\n\n// E is an error that can be unwrapped.\ntype E interface{ error; Unwrap() error }\n\n// M embeds io.Reader, admits every int type, and embeds hidden, which is not exported.\ntype M interface{ hidden; io.Reader; ~int }\n\n// N admits every integer or string type.\ntype N interface{ ~int | ~string }\n\n// P says the same with parentheses.\ntype P interface{ (hidden); (int) }\n",
			},
			want: "// api of p\n\ntype C interface {\n\tcomparable\n\tKey() string\n}\n\ntype E interface {\n\terror\n\tUnwrap() error\n}\n\ntype M interface {\n\tio.Reader\n\t~int\n}\n\ntype N interface{ ~int | ~string }\n\ntype P interface{ (int) }\n",
		},
		{
			name: "a const or var with mixed names keeps its exported names and values, so does a field",
			files: map[string]string{
				"a.go": "package p\n\n// Mixed is declared together with an unexported constant.\nconst Mixed, hidden = 1, 2\n\n// Shared is declared together with an unexported variable.\nvar Shared, private = \"a\", \"b\"\n\n// First heads a block whose first spec mixes names too.\nconst (\n\tFirst, second = 1, 2\n\n\tThird = 3\n)\n\n// Record has one field with mixed names.\ntype Record struct {\n\tKey, value string\n\tNote string\n}\n",
			},
			want: "// api of p\n\nconst (\n\tFirst = 1\n\tThird = 3\n)\n\nconst Mixed = 1\n\ntype Record struct {\n\tKey  string\n\tNote string\n}\n\nvar Shared = \"a\"\n",
		},
		{
			name: "a blank is not an unexported name",
			files: map[string]string{
				// Kept takes the first of two values and throws the other away.
				// Nothing can be split off a blank, so the spec is printed as written.
				"a.go": "package p\n\n// Kept takes the first of two values.\nvar Kept, _ = f()\n\n// dropped is not exported.\nvar _, dropped = f()\n",
			},
			want: "// api of p\n\nvar Kept, _ = f()\n",
		},
		{
			name: "a blank line survives only inside a raw string",
			files: map[string]string{
				"a.go": "package p\n\n// Prompt is printed with a paragraph break.\nvar Prompt = `line one\n\nline three\n`\n\n// Stored has documented fields, which print with a gap.\ntype Stored struct {\n\t// A is first.\n\tA int\n\n\t// B is second.\n\tB int\n}\n",
			},
			want: "// api of p\n\nvar Prompt = `line one\n\nline three\n`\n\ntype Stored struct {\n\tA int\n\tB int\n}\n",
		},
		{
			name: "a package with nothing exported still gets its header",
			files: map[string]string{
				"a.go": "package p\n\n// hidden stays inside.\nconst (\n\tsecret = 1\n)\n\nfunc helper() {}\n",
			},
			want: "// api of p\n",
		},
		{
			name: "a name declared twice keeps the order of its files",
			files: map[string]string{
				"a.go": "package p\n\nfunc F() {}\n",
				"b.go": "package p\n\nfunc F(x int) {}\n",
			},
			want: "// api of p\n\nfunc F()\n\nfunc F(x int)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeDir(t, tt.files)
			got, err := Dump(dir)
			if err != nil {
				t.Fatalf("Dump: %v", err)
			}
			if got != tt.want {
				t.Fatalf("Dump =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestDumpRejectsMixedNamesItCannotSplit checks a mixed declaration the dump
// cannot cut: a spec that inherits the values of the line above gives no value
// for each of its names. Dump must then say which declaration it is and return
// no surface at all, rather than leave an exported name out silently.
func TestDumpRejectsMixedNamesItCannotSplit(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"a.go": "package p\n\n// Block opens with two values.\nconst (\n\tFirst, second = 1, 2\n\n\t// Mixed and hidden take the values of the line above.\n\tMixed, hidden\n)\n",
	})
	got, err := Dump(dir)
	if err == nil {
		t.Fatalf("Dump returned no error for a spec it cannot split:\n%s", got)
	}
	if got != "" {
		t.Fatalf("Dump returned text along with its error:\n%s", got)
	}
	if !strings.Contains(err.Error(), "const Mixed, hidden") {
		t.Fatalf("error does not name the declaration: %v", err)
	}
}

// TestDumpIgnoresNonGoFilesAndDirectories checks that only the package's own
// non-test .go files reach the dump. A package directory commonly holds more: a
// file that is not Go, a subdirectory such as testdata with Go files of its
// own, and _test.go files. None of them may change the dump. The non-Go file is
// not valid Go, and the files under testdata and the test file export names of
// their own, so that a regression fails instead of passing by coincidence. One
// subdirectory is named like a Go file, because any other subdirectory is
// already skipped for not ending in .go; it alone tells a directory from a file.
func TestDumpIgnoresNonGoFilesAndDirectories(t *testing.T) {
	const source = "package p\n\n// F does the work.\nfunc F() {}\n"
	plain := writeDir(t, map[string]string{"a.go": source})
	want, err := Dump(plain)
	if err != nil {
		t.Fatalf("Dump(package alone): %v", err)
	}
	if want != "// api of p\n\nfunc F()\n" {
		t.Fatalf("Dump(package alone) = %q, want %q", want, "// api of p\n\nfunc F()\n")
	}

	crowded := writeDir(t, map[string]string{
		"a.go":               source,
		"notes.txt":          "this is not Go source",
		"testdata/helper.go": "package p\n\n// Helper must not appear: it lives in a subdirectory.\nfunc Helper() {}\n",
		"named.go/inside.go": "package p\n\n// Inside must not appear: its directory only looks like a Go file.\nfunc Inside() {}\n",
		"a_test.go":          "package p\n\n// Setup must not appear: it lives in a test file.\nfunc Setup() {}\n",
	})
	got, err := Dump(crowded)
	if err != nil {
		t.Fatalf("Dump(package with other entries): %v", err)
	}
	if got != want {
		t.Fatalf("Dump(package with other entries) = %q, want the dump of the package alone %q", got, want)
	}
}

// TestDumpRejectsBrokenDirectory checks that Dump answers only from a directory
// it could read whole: one package, every non-test file parsed. A partial dump
// would let a golden check pass on a surface that was never looked at.
func TestDumpRejectsBrokenDirectory(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{
			name:  "no non-test Go file",
			files: map[string]string{"a_test.go": "package p\n"},
		},
		{
			name: "two package names",
			files: map[string]string{
				"a.go": "package p\n",
				"b.go": "package q\n",
			},
		},
		{
			name: "a file that does not parse",
			files: map[string]string{
				"a.go": "package p\n\nfunc F() {}\n",
				"b.go": "package p\n\nfunc G( {}\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeDir(t, tt.files)
			got, err := Dump(dir)
			if err == nil {
				t.Fatalf("Dump returned no error for a directory with %s:\n%s", tt.name, got)
			}
			if got != "" {
				t.Fatalf("Dump returned text along with its error:\n%s", got)
			}
		})
	}

	// The same holds for a directory that is not there at all, which is what a
	// wrong relative path produces.
	if got, err := Dump(filepath.Join(t.TempDir(), "missing")); err == nil || got != "" {
		t.Fatalf("Dump(missing) = %q, %v, want an empty string and an error", got, err)
	}
}

// afterHeader returns s without its first line.
func afterHeader(s string) string {
	_, rest, _ := strings.Cut(s, "\n")
	return rest
}

func readGolden(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// writeDir writes files into a fresh temporary directory and returns its path.
// A name may run through a subdirectory, as in testdata/a.go.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("create the directory of %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}
