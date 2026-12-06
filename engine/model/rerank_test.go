package model

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func setResolveBase(s string) func() {
	old := resolveBase
	resolveBase = s
	return func() { resolveBase = old }
}

func writeSparse(t *testing.T, dir, name string, size int64) string {
	t.Helper()
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func makeCompleteRerankDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range rerankModelFiles {
		writeSparse(t, dir, f.name, f.size)
	}
	return dir
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".kbcli-dl-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func fileSizeFor(name string) int64 {
	for _, f := range rerankModelFiles {
		if f.name == name {
			return f.size
		}
	}
	return 0
}

func rerankSpec(dir string) Spec {
	return Spec{Kind: Reranker, Ref: defaultReranker, Dir: dir}
}

func TestCompleteReranker(t *testing.T) {
	dir := makeCompleteRerankDir(t)
	if !Complete(rerankSpec(dir)) {
		t.Fatal("complete dir reported incomplete")
	}
	writeSparse(t, dir, "config.json", 795)
	if Complete(rerankSpec(dir)) {
		t.Fatal("wrong-sized file reported complete")
	}
	if Complete(rerankSpec(t.TempDir())) {
		t.Fatal("empty dir reported complete")
	}
}

func TestFetchRerankerSkipsNetworkWhenComplete(t *testing.T) {
	dest := makeCompleteRerankDir(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		t.Error("network must not be used for a complete dest")
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	var got []Progress
	if err := Fetch(context.Background(), rerankSpec(dest), func(p Progress) { got = append(got, p) }, WithBaseURL(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("network calls = %d", calls)
	}
	assertNoTemps(t, dest)
	if len(got) == 0 {
		t.Fatal("no progress emitted")
	}
	last := got[len(got)-1]
	if last.Phase != "done" || last.Downloaded != rerankTotalBytes || last.FilesDone != len(rerankModelFiles) {
		t.Fatalf("done progress = %+v", last)
	}
}

func TestFetchRerankerUsesBundle(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "model", defaultReranker)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range rerankModelFiles {
		writeSparse(t, src, f.name, f.size)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("network must not be used for a bundled source")
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	dest := filepath.Join(t.TempDir(), "dest")
	spec := rerankSpec(dest)
	spec.BundleRoot = root
	var got []Progress
	if err := Fetch(context.Background(), spec, func(p Progress) { got = append(got, p) }, WithBaseURL(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if !Complete(rerankSpec(dest)) {
		t.Fatal("dest is not complete after local copy")
	}
	assertNoTemps(t, dest)
	sawCopy := false
	for _, p := range got {
		if p.Phase == "copying" {
			sawCopy = true
		}
	}
	if !sawCopy {
		t.Fatalf("no copying phase in %+v", got)
	}
}

func TestFetchRerankerDownloadsWithCumulativeProgress(t *testing.T) {
	prefix := "/cross-encoder/" + defaultReranker + "/resolve/main/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, prefix) {
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		size := fileSizeFor(name)
		if size == 0 {
			t.Errorf("unknown file %q", name)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = io.CopyN(w, zeroReader{}, size)
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	dest := filepath.Join(t.TempDir(), "dest")
	var got []Progress
	if err := Fetch(context.Background(), rerankSpec(dest), func(p Progress) { got = append(got, p) }, WithBaseURL(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if !Complete(rerankSpec(dest)) {
		t.Fatal("dest is not complete after download")
	}
	assertNoTemps(t, dest)
	var prev int64 = -1
	sawDownload := false
	for _, p := range got {
		if p.Downloaded < prev {
			t.Fatalf("progress went backwards: %+v after %d", p, prev)
		}
		prev = p.Downloaded
		if p.Phase == "downloading" {
			sawDownload = true
			if p.File == "" {
				t.Error("downloading progress has no file")
			}
		}
	}
	if !sawDownload {
		t.Fatal("no downloading phase")
	}
	last := got[len(got)-1]
	if last.Phase != "done" || last.Downloaded != rerankTotalBytes || last.Total != rerankTotalBytes {
		t.Fatalf("last progress = %+v", last)
	}
}

func TestFetchRerankerInterruptedDownloadCleansUp(t *testing.T) {
	var mu sync.Mutex
	attempts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/cross-encoder/" + defaultReranker + "/resolve/main/"
		name := strings.TrimPrefix(r.URL.Path, prefix)
		size := fileSizeFor(name)
		if size == 0 {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		attempts[name]++
		n := attempts[name]
		mu.Unlock()
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		if name == "model.safetensors" && n == 1 {
			_, _ = io.CopyN(w, zeroReader{}, 1024)
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		_, _ = io.CopyN(w, zeroReader{}, size)
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	dest := filepath.Join(t.TempDir(), "dest")
	if err := Fetch(context.Background(), rerankSpec(dest), nil, WithBaseURL(srv.URL)); err == nil {
		t.Fatal("want error on interrupted download")
	}
	assertNoTemps(t, dest)
	if !errorsIsNotExist(os.Stat(filepath.Join(dest, "model.safetensors"))) {
		t.Fatal("partial file was committed")
	}
	if err := Fetch(context.Background(), rerankSpec(dest), nil, WithBaseURL(srv.URL)); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if !Complete(rerankSpec(dest)) {
		t.Fatal("retry incomplete")
	}
}

func errorsIsNotExist(_ os.FileInfo, err error) bool {
	return os.IsNotExist(err)
}

func TestFetchRerankerContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("network must not be used with a canceled context")
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dest := filepath.Join(t.TempDir(), "dest")
	if err := Fetch(ctx, rerankSpec(dest), nil, WithBaseURL(srv.URL)); err == nil {
		t.Fatal("want error for canceled context")
	}
	assertNoTemps(t, dest)
}

func TestFetchRerankerRejectsUnsafeName(t *testing.T) {
	for _, name := range []string{"", "..", "../evil", "a/../../b", "/abs", `a\..\b`, "a//b", "a:b", "cross-encoder/../../evil"} {
		spec := rerankSpec(filepath.Join(t.TempDir(), "dest"))
		spec.Ref = name
		if err := Fetch(context.Background(), spec, nil); err == nil {
			t.Errorf("Fetch(%q) accepted an unsafe name", name)
		}
	}
}

func TestFetchRerankerRejectsWrongLinkedSize(t *testing.T) {
	resolvePath := "/cross-encoder/" + defaultReranker + "/resolve/main/config.json"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == resolvePath {
			w.Header().Set("X-Linked-Size", "123")
			w.Header().Set("Location", "/cdn/config.json")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Length", "794")
		_, _ = io.CopyN(w, zeroReader{}, 794)
	}))
	defer srv.Close()
	defer setResolveBase(srv.URL)()

	dest := filepath.Join(t.TempDir(), "dest")
	if err := Fetch(context.Background(), rerankSpec(dest), nil, WithBaseURL(srv.URL)); err == nil {
		t.Fatal("want error for mismatched X-Linked-Size")
	}
	assertNoTemps(t, dest)
}
