package embed

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// ProbeEmbedding posts one short string to a remote embeddings endpoint and
// returns the vector width the endpoint actually produced. It does not compare
// that width with d.Dim: the caller decides, so a model that returns 1024 when
// 384 was configured can be reported before any index is written.
//
// Error text never carries a base URL or an API key.
func ProbeEmbedding(ctx context.Context, d Descriptor, text string) (int, error) {
	if d.Provision != ProvisionRemote {
		return 0, fmt.Errorf("%w: provision %q is not remote", ErrModelUnsupported, d.Provision)
	}
	if d.Dim <= 0 {
		return 0, fmt.Errorf("%w: dimension must be positive", ErrModelUnsupported)
	}
	if err := d.ValidateRef(); err != nil {
		return 0, fmt.Errorf("%w: %s", ErrModelUnsupported, err)
	}
	if strings.TrimSpace(d.BaseURL) == "" {
		return 0, fmt.Errorf("%w: base URL is empty", ErrModelUnsupported)
	}
	if d.APIKey == "" && !credentialOptionalDialects[strings.ToLower(d.Dialect)] {
		return 0, fmt.Errorf("%w: API key is empty and dialect %q requires one", ErrModelUnsupported, d.Dialect)
	}
	client := d.Client
	if client == nil {
		timeout := d.Timeout
		if timeout <= 0 {
			timeout = defaultRemoteTimeout
		}
		client = &http.Client{Timeout: timeout}
	}
	items, err := postEmbeddings(ctx, client, d, []string{d.QueryPrefix + text})
	if err != nil {
		return 0, err
	}
	if len(items) != 1 {
		return 0, fmt.Errorf("%w: got %d vectors for one probe input", errRemoteRequest, len(items))
	}
	return len(items[0].Embedding), nil
}
