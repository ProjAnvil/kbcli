package engine

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// TestClosureForbidsHostPathAndCredentialEnvReads replaces the old root-only
// scan. A host path may not be resolved under engine/*, and a credential env
// var may not be read there. Two documented carve-outs remain: the model
// downloader reads HF_TOKEN, and rembed's cache root reads REMBED_CACHE and
// falls back to os.UserCacheDir. Neither names a host config path.
func TestClosureForbidsHostPathAndCredentialEnvReads(t *testing.T) {
	allowed := map[string]bool{
		filepath.Join("model", "rerank.go") + "|HF_TOKEN":   true,
		filepath.Join("embed", "load.go") + "|REMBED_CACHE": true,
	}
	suspiciousWords := []string{"HOME", "USERPROFILE", "XDG_", "KBCLI_", "TOKEN", "KEY", "SECRET", "PASSWORD"}

	for _, path := range engineSourceFiles(t) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "os" {
				return true
			}
			switch sel.Sel.Name {
			case "UserHomeDir", "UserConfigDir", "ExpandEnv":
				t.Errorf("%s: os.%s resolves a host path", path, sel.Sel.Name)
			case "UserCacheDir":
				if path != filepath.Join("embed", "load.go") {
					t.Errorf("%s: os.UserCacheDir outside the documented rembed fallback", path)
				}
			case "Getenv", "LookupEnv":
				if len(call.Args) == 0 {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				name := strings.Trim(lit.Value, `"`)
				upper := strings.ToUpper(name)
				for _, word := range suspiciousWords {
					if strings.Contains(upper, word) && !allowed[path+"|"+name] {
						t.Errorf("%s: os.%s(%q) reads host state or a credential", path, sel.Sel.Name, name)
						break
					}
				}
			}
			return true
		})
	}
}

// remoteHeaderEmbedder writes a valid remote-domain file without a network
// connection. Its width matches the domain key so the header peek passes.
type remoteHeaderEmbedder struct{}

func (remoteHeaderEmbedder) Dim() int        { return 4 }
func (remoteHeaderEmbedder) Version() string { return "remote:bge-m3#d4#v1" }
func (remoteHeaderEmbedder) Close() error    { return nil }
func (remoteHeaderEmbedder) Embed(string) ([]float32, error) {
	return []float32{1, 0, 0, 0}, nil
}
func (remoteHeaderEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, nil
}

// A remote index whose descriptor the host did not register is refused on the
// query path. No model is downloaded and no socket is opened. This is the
// query-side mirror of TestAbsentModelWithoutDownloadIsProfileUnsupported.
func TestRemoteSearchWithoutDescriptorNeverOpensSocket(t *testing.T) {
	t.Setenv("REMBED_CACHE", t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")

	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	path := filepath.Join(t.TempDir(), "remote.kbvec")
	s := index.New(remoteHeaderEmbedder{}, root)
	if err := s.Add([]index.Chunk{{ID: "a", Text: "alpha", Body: "A"}}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	e := mustOpen(t, Options{})
	defer e.Close()
	_, err := e.Search(context.Background(), SearchRequest{
		KBs:     []KB{{ID: kbID, Root: root, IndexPath: path}},
		Query:   "alpha",
		Profile: ProfileCustom,
	})
	var got *Error
	if !errors.As(err, &got) || got.Code != CodeModelUnavailable {
		t.Fatalf("Search = %v, want MODEL_UNAVAILABLE", err)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		t.Fatalf("an unauthorized remote search opened a socket: %v", opErr)
	}
}

const (
	secretEmbedBaseURL  = "http://embed-secret-host.invalid/v1"
	secretEmbedAPIKey   = "embed-super-secret-key"
	secretRerankBaseURL = "http://rerank-secret-host.invalid"
	secretRerankAPIKey  = "rerank-super-secret-key"
)

// noSecretEmbedder stands in for the remote loader. Its Descriptor scrubs
// transport values, as the production remote embedder does.
type noSecretEmbedder struct{ d embed.Descriptor }

func (e *noSecretEmbedder) Dim() int        { return e.d.Dim }
func (e *noSecretEmbedder) Version() string { return e.d.Version() }
func (e *noSecretEmbedder) Close() error    { return nil }
func (e *noSecretEmbedder) Descriptor() embed.Descriptor {
	d := e.d
	d.BaseURL, d.APIKey, d.Client = "", "", nil
	return d
}
func (e *noSecretEmbedder) Embed(string) ([]float32, error) {
	return make([]float32, e.d.Dim), nil
}
func (e *noSecretEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, e.d.Dim)
	}
	return out, nil
}

// Every value the engine returns must be free of host transport secrets:
// SearchOutcome.KBs[].Effective, ModelInfo, KBStatus and error causes. The
// JSON shape is what --json and every status print consume.
func TestReturnedStructsCarryNoRemoteCredentials(t *testing.T) {
	t.Setenv("REMBED_CACHE", t.TempDir())
	d := embed.Descriptor{
		Provider: embed.ProviderRemote, Ref: "bge-m3", Dim: 4, Domain: "v1",
		Provision: embed.ProvisionRemote,
		BaseURL:   secretEmbedBaseURL, APIKey: secretEmbedAPIKey,
		Dialect: "openai",
	}
	withRemoteLoader(t, func(_ context.Context, got embed.Descriptor) (embed.Embedder, error) {
		return &noSecretEmbedder{d: got}, nil
	}, func() {
		e := mustOpen(t, Options{
			RemoteEmbedders: map[string]embed.Descriptor{"bge-m3": d},
			CurrentEmbedder: d,
		})
		defer e.Close()
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
		kb := KB{ID: kbID, Root: root}
		if _, err := e.Index(context.Background(), kb, IndexOptions{Embedder: embed.ProviderRemote, EmbedModel: "bge-m3"}, nil); err != nil {
			t.Fatalf("Index: %v", err)
		}
		status, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Embedder: embed.ProviderRemote, EmbedModel: "bge-m3"})
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		out, err := e.Search(context.Background(), SearchRequest{
			KBs:     []KB{kb},
			Query:   "alpha",
			Profile: ProfileCustom,
			Options: QueryOptions{
				RerankBaseURL: secretRerankBaseURL,
				RerankAPIKey:  secretRerankAPIKey,
			},
		})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		payload, err := json.Marshal(map[string]any{
			"models": e.Models(),
			"status": status,
			"search": out,
		})
		if err != nil {
			t.Fatalf("marshal returned values: %v", err)
		}
		for _, secret := range []string{secretEmbedBaseURL, secretEmbedAPIKey, secretRerankBaseURL, secretRerankAPIKey} {
			if strings.Contains(string(payload), secret) {
				t.Fatalf("returned values leak %q: %s", secret, payload)
			}
		}
	})
}
