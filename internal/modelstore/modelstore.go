// Package modelstore downloads the files of a Hugging Face sentence-transformers
// model into a directory the host owns, with byte-level progress and SHA-256
// verification where the release pins a file.
//
// The file layout follows github.com/rostamlabs/rembed/internal/hub
// (Apache-2.0); kbcli is MIT. This is an independent implementation of that
// layout, not a copy of rembed source, and it never uses rembed's Hub path.
package modelstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Progress is one checkpoint emitted while fetching a model. Downloaded and
// Total are per file; FilesDone and FilesTotal count the model's files.
type Progress struct {
	File                  string
	Downloaded, Total     int64
	FilesDone, FilesTotal int
}

// ErrUnsupportedModel reports a model_type this downloader cannot lay out.
var ErrUnsupportedModel = errors.New("modelstore: model architecture is not supported")

const (
	defaultBaseURL = "https://huggingface.co"
	copyBuffer     = 32 * 1024
	progressStep   = 256 * 1024
)

// Option configures Fetch. WithBaseURL points it at another host; tests use
// it to serve a small model without reaching the Hub.
type Option func(*fetchOptions)

type fetchOptions struct{ baseURL string }

// WithBaseURL replaces the Hub host.
func WithBaseURL(url string) Option {
	return func(o *fetchOptions) { o.baseURL = strings.TrimRight(strings.TrimSpace(url), "/") }
}

// Fetch downloads the files of one Hugging Face sentence-transformers model
// into dir. A file that is already complete is skipped. Each file lands
// through a temp file and a rename, so an interrupted fetch never leaves a
// file that looks complete. progress runs on the caller's goroutine, at least
// once per file and at least every 256 KiB.
func Fetch(ctx context.Context, modelID, dir string, progress func(Progress), opts ...Option) error {
	fo := &fetchOptions{baseURL: defaultBaseURL}
	for _, apply := range opts {
		apply(fo)
	}
	id := strings.TrimPrefix(strings.TrimSpace(modelID), "hf:")
	if id == "" || strings.Contains(id, "..") || strings.HasPrefix(id, "/") {
		return fmt.Errorf("modelstore: unsafe model id %q", modelID)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("modelstore: create %s: %w", dir, err)
	}
	f := &fetcher{
		ctx: ctx, dir: dir, id: id, base: fo.baseURL, progress: progress,
		filesTotal: 6, done: map[string]bool{}, etags: map[string]string{},
	}
	f.client = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 {
			if sha := via[len(via)-1].Header.Get("X-Linked-Etag"); sha != "" {
				f.etags[req.URL.String()] = normalizeSHA(sha)
			}
		}
		return nil
	}}
	if _, err := f.download("config.json", false); err != nil {
		return err
	}
	modelType, err := readJSONString(filepath.Join(dir, "config.json"), "model_type")
	if err != nil {
		return err
	}
	if !supportedModel(modelType) {
		return fmt.Errorf("%w: %q", ErrUnsupportedModel, modelType)
	}
	if _, err := f.download("tokenizer_config.json", false); err != nil {
		return err
	}
	tokenizerClass, err := readJSONString(filepath.Join(dir, "tokenizer_config.json"), "tokenizer_class")
	if err != nil {
		return err
	}
	tokenizer, optional := tokenizerPlan(modelType, tokenizerClass)
	f.tokenizerCount = len(tokenizer)
	f.bumpTotal(5 + len(tokenizer)) // config, tokenizer_config, tokenizer files, pooling, modules, weights
	for _, name := range tokenizer {
		if _, err := f.download(name, optional[name]); err != nil {
			return err
		}
	}
	for _, name := range []string{"1_Pooling/config.json", "modules.json"} {
		if _, err := f.download(name, false); err != nil {
			return err
		}
	}
	if modelType == "gemma3_text" || modelType == "gemma3" {
		f.bumpTotal(10)
		for _, name := range []string{
			"2_Dense/config.json", "2_Dense/model.safetensors",
			"3_Dense/config.json", "3_Dense/model.safetensors",
		} {
			if _, err := f.download(name, false); err != nil {
				return err
			}
		}
	}
	present, err := f.download("model.safetensors", true)
	if err != nil {
		return err
	}
	if !present {
		if _, err := f.download("model.safetensors.index.json", false); err != nil {
			return err
		}
		shards, err := shardNames(filepath.Join(dir, "model.safetensors.index.json"))
		if err != nil {
			return err
		}
		f.bumpTotal(6 + f.tokenizerCount + len(shards)) // index replaces model.safetensors
		for _, name := range shards {
			if _, err := f.download(name, false); err != nil {
				return err
			}
		}
	}
	return nil
}

type fetcher struct {
	ctx            context.Context
	dir, id, base  string
	progress       func(Progress)
	client         *http.Client
	etags          map[string]string
	filesTotal     int
	tokenizerCount int
	filesDone      int
	done           map[string]bool
}

func (f *fetcher) bumpTotal(n int) {
	if n > f.filesTotal {
		f.filesTotal = n
	}
}

func (f *fetcher) emit(file string, downloaded, total int64) {
	if f.progress == nil {
		return
	}
	if !f.done[file] {
		f.done[file] = true
		f.filesDone++
	}
	f.progress(Progress{
		File: file, Downloaded: downloaded, Total: total,
		FilesDone: f.filesDone, FilesTotal: f.filesTotal,
	})
}

// download fetches one file, unless it is already complete. An optional file
// whose server answer is 404 is simply absent. It reports whether the file is
// present when it returns.
func (f *fetcher) download(file string, optional bool) (bool, error) {
	if err := safeFile(file); err != nil {
		return false, err
	}
	path := filepath.Join(f.dir, filepath.FromSlash(file))
	sha, pinned := pinnedSHA(f.id, file)
	if fileComplete(path, sha, pinned) {
		info, err := os.Stat(path)
		if err != nil {
			return false, fmt.Errorf("modelstore: stat %s: %w", file, err)
		}
		f.emit(file, info.Size(), info.Size())
		return true, nil
	}
	url := fmt.Sprintf("%s/%s/resolve/main/%s", f.base, f.id, file)
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, fmt.Errorf("modelstore: request %s: %w", file, err)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("modelstore: download %s: %w", file, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && optional {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("modelstore: download %s: %s", file, resp.Status)
	}
	if !pinned {
		sha, pinned = f.etags[resp.Request.URL.String()], f.etags[resp.Request.URL.String()] != ""
	}
	if etag := resp.Header.Get("X-Linked-Etag"); etag != "" {
		sha, pinned = normalizeSHA(etag), true
	}
	total := resp.ContentLength
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("modelstore: create directory for %s: %w", file, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kbcli-fetch-*")
	if err != nil {
		return false, fmt.Errorf("modelstore: temp file for %s: %w", file, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	hash := sha256.New()
	buf := make([]byte, copyBuffer)
	var downloaded, sinceReport int64
	for {
		select {
		case <-f.ctx.Done():
			tmp.Close()
			return false, fmt.Errorf("modelstore: download %s: %w", file, f.ctx.Err())
		default:
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, err := io.MultiWriter(tmp, hash).Write(chunk); err != nil {
				tmp.Close()
				return false, fmt.Errorf("modelstore: write %s: %w", file, err)
			}
			downloaded += int64(n)
			sinceReport += int64(n)
			if sinceReport >= progressStep {
				sinceReport = 0
				f.emit(file, downloaded, total)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				tmp.Close()
				return false, fmt.Errorf("modelstore: read %s: %w", file, readErr)
			}
			break
		}
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("modelstore: close %s: %w", file, err)
	}
	if pinned {
		got := hex.EncodeToString(hash.Sum(nil))
		if got != sha {
			return false, fmt.Errorf("modelstore: %s checksum is %s, want %s", file, got, sha)
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return false, fmt.Errorf("modelstore: publish %s: %w", file, err)
	}
	f.emit(file, downloaded, total)
	return true, nil
}

func normalizeSHA(sha string) string {
	sha = strings.Trim(strings.TrimSpace(sha), `"`)
	sha = strings.TrimPrefix(sha, "sha256:")
	return strings.ToLower(sha)
}

// safeFile rejects a shard or file name that would escape the model directory.
func safeFile(file string) error {
	if file == "" || strings.ContainsAny(file, "\\\x00:") {
		return fmt.Errorf("modelstore: unsafe file name %q", file)
	}
	for _, seg := range strings.Split(file, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("modelstore: unsafe file name %q", file)
		}
	}
	return nil
}

func fileComplete(path, sha string, pinned bool) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	if !pinned {
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == sha
}

func readJSONString(path, key string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("modelstore: read %s: %w", path, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return "", fmt.Errorf("modelstore: parse %s: %w", path, err)
	}
	value, _ := obj[key].(string)
	return strings.TrimSpace(value), nil
}

func supportedModel(modelType string) bool {
	switch modelType {
	case "bert", "distilbert", "modernbert", "qwen3", "gemma3_text", "gemma3", "roberta", "xlm-roberta", "mpnet":
		return true
	}
	return false
}

// tokenizerPlan is the ordered file list and the subset whose absence is
// allowed (a 404), following rembed's hub file rules.
func tokenizerPlan(modelType, tokenizerClass string) ([]string, map[string]bool) {
	optional := map[string]bool{}
	switch {
	case modelType == "xlm-roberta" || strings.HasPrefix(tokenizerClass, "XLMRobertaTokenizer"):
		return []string{"sentencepiece.bpe.model"}, optional
	case modelType == "roberta":
		optional["sentencepiece.bpe.model"] = true
		return []string{"sentencepiece.bpe.model", "vocab.json", "merges.txt"}, optional
	case modelType == "modernbert", modelType == "qwen3", modelType == "gemma3_text", modelType == "gemma3":
		return []string{"tokenizer.json"}, optional
	default:
		optional["sentencepiece.bpe.model"] = true
		return []string{"sentencepiece.bpe.model", "vocab.txt"}, optional
	}
}

func shardNames(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("modelstore: read shard index: %w", err)
	}
	var index struct {
		WeightMap map[string]string `json:"weight_map"`
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("modelstore: parse shard index: %w", err)
	}
	seen := map[string]bool{}
	var names []string
	for _, weight := range index.WeightMap {
		if err := safeFile(weight); err != nil {
			return nil, err
		}
		if !seen[weight] {
			seen[weight] = true
			names = append(names, weight)
		}
	}
	return names, nil
}

// Complete reports whether dir holds every file the model needs. Pinned
// files are checked byte for byte; other files need only be present.
func Complete(dir string) bool {
	modelType, err := readJSONString(filepath.Join(dir, "config.json"), "model_type")
	if err != nil || !supportedModel(modelType) {
		return false
	}
	tokenizerClass, err := readJSONString(filepath.Join(dir, "tokenizer_config.json"), "tokenizer_class")
	if err != nil {
		return false
	}
	tokenizer, _ := tokenizerPlan(modelType, tokenizerClass)
	files := []string{"config.json", "tokenizer_config.json"}
	for _, name := range tokenizer {
		if name == "sentencepiece.bpe.model" && !regular(filepath.Join(dir, name)) {
			continue // a 404 is fine for this file
		}
		files = append(files, name)
	}
	files = append(files, "1_Pooling/config.json", "modules.json")
	if modelType == "gemma3_text" || modelType == "gemma3" {
		files = append(files, "2_Dense/config.json", "2_Dense/model.safetensors",
			"3_Dense/config.json", "3_Dense/model.safetensors")
	}
	if regular(filepath.Join(dir, "model.safetensors")) {
		files = append(files, "model.safetensors")
	} else {
		shards, err := shardNames(filepath.Join(dir, "model.safetensors.index.json"))
		if err != nil || len(shards) == 0 {
			return false
		}
		files = append(files, shards...)
	}
	for _, name := range files {
		if !regular(filepath.Join(dir, filepath.FromSlash(name))) {
			return false
		}
	}
	return true
}

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}
