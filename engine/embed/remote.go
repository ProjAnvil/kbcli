package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// errRemoteRequest is the typed cause of every failed remote inference
// request. Error text never carries a base URL or an API key.
var errRemoteRequest = errors.New("embed: remote embeddings request failed")

// credentialOptionalDialects accept self-hosted endpoints with no key.
var credentialOptionalDialects = map[string]bool{
	"tei": true, "infinity": true, "ollama": true,
}

const defaultRemoteTimeout = 30 * time.Second

// LoadDescriptor builds a remote embedder from one complete descriptor.
// Load stays unchanged and serves local and rembed only.
func LoadDescriptor(ctx context.Context, d Descriptor) (Embedder, error) {
	if d.Provision != ProvisionRemote {
		return nil, fmt.Errorf("%w: provision %q is not remote", ErrModelUnsupported, d.Provision)
	}
	if d.Dim <= 0 {
		return nil, fmt.Errorf("%w: dimension must be positive", ErrModelUnsupported)
	}
	if d.Domain == "" {
		return nil, fmt.Errorf("%w: remote domain tag is empty", ErrModelUnsupported)
	}
	if err := d.ValidateRef(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrModelUnsupported, err)
	}
	if strings.TrimSpace(d.BaseURL) == "" {
		return nil, fmt.Errorf("%w: base URL is empty", ErrModelUnsupported)
	}
	if d.APIKey == "" && !credentialOptionalDialects[strings.ToLower(d.Dialect)] {
		return nil, fmt.Errorf("%w: API key is empty and dialect %q requires one", ErrModelUnsupported, d.Dialect)
	}
	client := d.Client
	if client == nil {
		timeout := d.Timeout
		if timeout <= 0 {
			timeout = defaultRemoteTimeout
		}
		client = &http.Client{Timeout: timeout}
	}
	e := &remoteEmbedder{d: d, client: client}
	if d.MaxTokens > 0 {
		return &remoteTokenEmbedder{remoteEmbedder: e}, nil
	}
	return e, nil
}

// remoteEmbedder encodes text through an OpenAI-compatible embeddings
// endpoint. It deliberately does not implement TokenEmbedder: a remote
// service cannot supply token-level hidden states for local_maxsim. It also
// does not implement TokenCounter: a zero token limit means unknown, not a
// one-token budget, so ingest must keep rune-based chunking.
type remoteEmbedder struct {
	d      Descriptor
	client *http.Client
}

// remoteTokenEmbedder adds the token-budget capability only when the host
// declares a limit. Embedding the base type promotes the other capabilities.
type remoteTokenEmbedder struct {
	*remoteEmbedder
}

func (e *remoteTokenEmbedder) CountForEmbedding(text string) int {
	return utf8.RuneCountInString(text)
}
func (e *remoteTokenEmbedder) MaxTokens() int { return e.d.MaxTokens }

func (e *remoteEmbedder) Dim() int        { return e.d.Dim }
func (e *remoteEmbedder) Version() string { return e.d.Version() }
func (e *remoteEmbedder) Close() error    { return nil }

// Descriptor returns model attributes with transport values scrubbed.
func (e *remoteEmbedder) Descriptor() Descriptor {
	d := e.d
	d.BaseURL, d.APIKey, d.Client = "", "", nil
	return d
}

func (e *remoteEmbedder) QueryPrefix() string    { return e.d.QueryPrefix }
func (e *remoteEmbedder) DocumentPrefix() string { return e.d.DocumentPrefix }

func (e *remoteEmbedder) Embed(text string) ([]float32, error) {
	return e.EmbedContext(context.Background(), text)
}

func (e *remoteEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	return e.EmbedBatchContext(context.Background(), texts)
}

func (e *remoteEmbedder) EmbedContext(ctx context.Context, text string) ([]float32, error) {
	vecs, err := e.EmbedBatchContext(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("%w: got %d vectors for one input", errRemoteRequest, len(vecs))
	}
	return vecs[0], nil
}

type embeddingItem struct {
	Index     int       `json:"index"`
	Embedding []float32 `json:"embedding"`
}

type embeddingsResponse struct {
	Data []embeddingItem `json:"data"`
}

// postEmbeddings sends one batch and returns the raw items. It does not judge
// vector widths: EmbedBatchContext validates them against the descriptor and
// ProbeEmbedding reports the width the endpoint actually produced.
func postEmbeddings(ctx context.Context, client *http.Client, d Descriptor, texts []string) ([]embeddingItem, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	body := map[string]any{
		"model": d.Ref,
		"input": texts,
	}
	if strings.EqualFold(d.Dialect, "openai") || d.Dialect == "" {
		body["dimensions"] = d.Dim
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("%w: encode request: %s", errRemoteRequest, err)
	}
	url := strings.TrimSuffix(d.BaseURL, "/") + "/v1/embeddings"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("%w: build request", errRemoteRequest)
	}
	req.Header.Set("Content-Type", "application/json")
	if d.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+d.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("%w: %s", errRemoteRequest, ctxErr)
		}
		return nil, fmt.Errorf("%w: request failed", errRemoteRequest)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("%w: endpoint returned status %d", errRemoteRequest, resp.StatusCode)
	}
	var parsed embeddingsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode response", errRemoteRequest)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("%w: got %d vectors for %d inputs", errRemoteRequest, len(parsed.Data), len(texts))
	}
	return parsed.Data, nil
}

// EmbedBatchContext sends one request for the whole batch, in input order.
// 429 and 5xx are errors; the engine does not retry, to avoid multiplying
// cost. A response with a wrong width is an error, not a silent truncation.
func (e *remoteEmbedder) EmbedBatchContext(ctx context.Context, texts []string) ([][]float32, error) {
	parsedData, err := postEmbeddings(ctx, e.client, e.d, texts)
	if err != nil {
		return nil, err
	}
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	// Some endpoints omit index or return items out of order. Sort by index
	// when present so the caller always sees input order.
	indexed := true
	for i := range parsedData {
		if parsedData[i].Index != i {
			indexed = false
			break
		}
	}
	if !indexed {
		sort.SliceStable(parsedData, func(i, j int) bool {
			return parsedData[i].Index < parsedData[j].Index
		})
	}
	out := make([][]float32, len(parsedData))
	for i, item := range parsedData {
		if len(item.Embedding) != e.d.Dim {
			return nil, fmt.Errorf("%w: vector %d has dimension %d, want %d",
				errRemoteRequest, i, len(item.Embedding), e.d.Dim)
		}
		out[i] = append([]float32(nil), item.Embedding...)
	}
	return out, nil
}
