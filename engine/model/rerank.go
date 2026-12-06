package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// resolveBase is the Hub root. Replaceable in tests.
var resolveBase = defaultBaseURL

type rerankFile struct {
	name string
	size int64
}

// rerankModelFiles is the exact set aikit loads, with byte sizes of the pinned
// cross-encoder/ms-marco-MiniLM-L-6-v2 revision.
var rerankModelFiles = []rerankFile{
	{"config.json", 794},
	{"model.safetensors", 90870598},
	{"tokenizer.json", 711396},
	{"tokenizer_config.json", 1330},
	{"vocab.txt", 231508},
}

var rerankTotalBytes = func() int64 {
	var n int64
	for _, f := range rerankModelFiles {
		n += f.size
	}
	return n
}()

// repoFor maps a leaf name to a Hub repo, or passes a name containing "/" as
// is. It rejects absolute paths, "."/".." segments, empty segments and NUL or
// colon characters.
func repoFor(modelName string) (string, error) {
	name := strings.TrimSpace(modelName)
	if name == "" {
		return "", errors.New("model: empty model name")
	}
	if strings.ContainsAny(name, "\x00:") || filepath.IsAbs(name) || strings.HasPrefix(name, `\`) {
		return "", fmt.Errorf("model: unsafe model name %q", modelName)
	}
	for _, seg := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("model: unsafe model name %q", modelName)
		}
	}
	if strings.Contains(name, "/") {
		return name, nil
	}
	return "cross-encoder/" + name, nil
}

func rerankFileComplete(path string, size int64) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == size
}

func completeReranker(dir string) bool {
	for _, f := range rerankModelFiles {
		if !rerankFileComplete(filepath.Join(dir, f.name), f.size) {
			return false
		}
	}
	return true
}

type rerankProgress struct {
	downloaded int64
	filesDone  int
	emit       func(Progress)
}

func (s *rerankProgress) step(phase, file string, n int64) {
	s.downloaded += n
	if s.emit != nil {
		s.emit(Progress{
			Kind: Reranker, Phase: phase, File: file,
			Downloaded: s.downloaded, Total: rerankTotalBytes,
			FilesDone: s.filesDone, FilesTotal: len(rerankModelFiles),
		})
	}
}

func (s *rerankProgress) skip(size int64) {
	s.downloaded += size
	s.filesDone++
}

func (s *rerankProgress) done() {
	if s.emit != nil {
		s.emit(Progress{
			Kind: Reranker, Phase: "done",
			Downloaded: s.downloaded, Total: rerankTotalBytes,
			FilesDone: len(rerankModelFiles), FilesTotal: len(rerankModelFiles),
		})
	}
}

func fetchReranker(ctx context.Context, spec Spec, o *fetchOptions, progress func(Progress)) error {
	repo, err := repoFor(spec.Ref)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("model: canceled: %w", err)
	}
	s := &rerankProgress{emit: progress}
	if s.emit != nil {
		s.emit(Progress{Kind: Reranker, Phase: "checking", Total: rerankTotalBytes, FilesTotal: len(rerankModelFiles)})
	}
	if err := os.MkdirAll(spec.Dir, 0o755); err != nil {
		return fmt.Errorf("model: create %s: %w", spec.Dir, err)
	}
	if completeReranker(spec.Dir) {
		s.downloaded, s.filesDone = rerankTotalBytes, len(rerankModelFiles)
		s.done()
		return nil
	}
	if src := bundleDir(spec); src != "" && completeReranker(src) {
		if err := copyRerankLocal(ctx, src, spec.Dir, s); err != nil {
			return err
		}
		s.done()
		return nil
	}
	if err := downloadRerankAll(ctx, repo, spec.Dir, o, s); err != nil {
		return err
	}
	s.done()
	return nil
}

func bundleDir(spec Spec) string {
	if strings.TrimSpace(spec.BundleRoot) == "" {
		return ""
	}
	if _, err := repoFor(spec.Ref); err != nil {
		return ""
	}
	return filepath.Join(spec.BundleRoot, "model", filepath.FromSlash(strings.TrimSpace(spec.Ref)))
}

func copyRerankLocal(ctx context.Context, src, destDir string, s *rerankProgress) error {
	for _, f := range rerankModelFiles {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("model: canceled: %w", err)
		}
		dst := filepath.Join(destDir, f.name)
		if rerankFileComplete(dst, f.size) {
			s.skip(f.size)
			continue
		}
		in, err := os.Open(filepath.Join(src, f.name))
		if err != nil {
			return fmt.Errorf("model: open bundled %s: %w", f.name, err)
		}
		err = commitRerankStream(ctx, destDir, dst, in, f.size, "copying", f.name, s)
		closeErr := in.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return fmt.Errorf("model: close bundled %s: %w", f.name, closeErr)
		}
		s.filesDone++
	}
	return nil
}

func downloadRerankAll(ctx context.Context, repo, destDir string, o *fetchOptions, s *rerankProgress) error {
	base := strings.TrimRight(resolveBase, "/")
	client := o.client
	if client == nil {
		client = &http.Client{}
	}
	for _, f := range rerankModelFiles {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("model: canceled: %w", err)
		}
		dst := filepath.Join(destDir, f.name)
		if rerankFileComplete(dst, f.size) {
			s.skip(f.size)
			continue
		}
		if err := downloadRerankOne(ctx, client, base, repo, destDir, f, s); err != nil {
			return err
		}
		s.filesDone++
	}
	return nil
}

func downloadRerankOne(ctx context.Context, client *http.Client, base, repo, destDir string, f rerankFile, s *rerankProgress) error {
	u := fmt.Sprintf("%s/%s/resolve/main/%s", base, repo, f.name)
	var linkedSize int64 = -1
	c := &http.Client{
		Timeout: 15 * time.Minute,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("model: too many redirects for %s", f.name)
			}
			if len(via) > 0 && via[len(via)-1].Response != nil {
				if v := strings.TrimSpace(via[len(via)-1].Response.Header.Get("X-Linked-Size")); v != "" {
					if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
						linkedSize = n
					}
				}
			}
			return nil
		},
	}
	if client.Transport != nil {
		c.Transport = client.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("model: build request for %s: %w", f.name, err)
	}
	req.Header.Set("User-Agent", "kbcli-model/1")
	if tok := os.Getenv("HF_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("model: fetch %s: %w", f.name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("model: fetch %s: HTTP %s", f.name, resp.Status)
	}
	switch {
	case linkedSize > 0 && linkedSize != f.size:
		return fmt.Errorf("model: %s reports %d bytes, want %d", f.name, linkedSize, f.size)
	case linkedSize <= 0 && resp.ContentLength > 0 && resp.ContentLength != f.size:
		return fmt.Errorf("model: %s reports %d bytes, want %d", f.name, resp.ContentLength, f.size)
	}
	return commitRerankStream(ctx, destDir, filepath.Join(destDir, f.name), resp.Body, f.size, "downloading", f.name, s)
}

func commitRerankStream(ctx context.Context, destDir, dst string, r io.Reader, expected int64, phase, file string, s *rerankProgress) error {
	tmp, err := os.CreateTemp(destDir, ".kbcli-dl-*")
	if err != nil {
		return fmt.Errorf("model: create temp for %s: %w", file, err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	buf := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("model: canceled: %w", err)
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				return fmt.Errorf("model: write temp for %s: %w", file, err)
			}
			written += int64(n)
			s.step(phase, file, int64(n))
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("model: read %s: %w", file, readErr)
		}
	}
	if written != expected {
		return fmt.Errorf("model: %s truncated: %d of %d bytes", file, written, expected)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("model: sync %s: %w", file, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("model: close temp for %s: %w", file, err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("model: commit %s: %w", file, err)
	}
	committed = true
	return nil
}

func unsupportedKind(kind Kind) error {
	return fmt.Errorf("model: unsupported kind %q (want %q or %q)", kind, Embedder, Reranker)
}
