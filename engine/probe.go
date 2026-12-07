package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// ProbeKind names the one remote component a Probe exercises.
type ProbeKind string

const (
	ProbeEmbed  ProbeKind = "embed"
	ProbeRerank ProbeKind = "rerank"
)

// ProbeResult reports one probe. It carries no transport value: BaseURL,
// APIKey, Client and host paths never appear in a result or an error cause.
type ProbeResult struct {
	Kind    ProbeKind
	Dim     int // vector width for embed; 0 for rerank
	Latency time.Duration
	Samples int // 1 document for embed, 2 for rerank
}

const (
	probeText     = "kbcli connectivity probe"
	probeDocument = "kbcli probe document"
)

// Probe tests one remote component. It writes no index, changes no setting,
// downloads nothing and never enters ModelStatus. Status never calls it.
//
// Each kind has one authorization source. ProbeEmbed needs a remote
// descriptor registered in opts.RemoteEmbedders; its transport values come
// only from that entry, so a caller cannot probe an arbitrary URL by passing
// credentials in d. ProbeRerank needs QueryOptions.RerankBaseURL, which the
// host injects; a local embedder with a remote rerank endpoint is valid.
func Probe(ctx context.Context, opts Options, d embed.Descriptor, kind ProbeKind, q QueryOptions) (ProbeResult, error) {
	switch kind {
	case ProbeEmbed:
		merged, err := authorizeProbe(opts, d)
		if err != nil {
			return ProbeResult{}, err
		}
		return probeEmbed(ctx, merged, d)
	case ProbeRerank:
		if strings.TrimSpace(q.RerankBaseURL) == "" {
			return ProbeResult{}, &Error{
				Code:  CodeInvalidArgument,
				Stage: StageRerank,
				Cause: fmt.Errorf("remote rerank probe needs a host-injected RerankBaseURL"),
			}
		}
		return probeRerank(ctx, q)
	default:
		return ProbeResult{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("unknown probe kind %q", kind),
		}
	}
}

// authorizeProbe resolves the registered transport for d. Static model
// attributes stay those of d; credentials come only from the registry.
func authorizeProbe(opts Options, d embed.Descriptor) (embed.Descriptor, error) {
	if d.Provider != embed.ProviderRemote {
		return embed.Descriptor{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("probe needs a remote descriptor, got provider %q", d.Provider),
		}
	}
	entry, ok := opts.RemoteEmbedders[d.Ref]
	if !ok {
		entry, ok = opts.RemoteEmbedders[d.Version()]
	}
	if !ok {
		return embed.Descriptor{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("remote model %q is not registered in Options.RemoteEmbedders", d.Ref),
		}
	}
	merged := d
	merged.BaseURL, merged.APIKey = entry.BaseURL, entry.APIKey
	merged.Timeout, merged.Client = entry.Timeout, entry.Client
	if entry.Dialect != "" {
		merged.Dialect = entry.Dialect
	}
	if entry.QueryPrefix != "" {
		merged.QueryPrefix = entry.QueryPrefix
	}
	if entry.DocumentPrefix != "" {
		merged.DocumentPrefix = entry.DocumentPrefix
	}
	return merged, nil
}

func probeEmbed(ctx context.Context, merged, d embed.Descriptor) (ProbeResult, error) {
	timeout := merged.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	width, err := embed.ProbeEmbedding(callCtx, merged, probeText)
	latency := time.Since(start)
	if err != nil {
		return ProbeResult{}, &Error{
			Code:  CodeModelUnavailable,
			Cause: fmt.Errorf("remote embedding probe failed: %w", err),
		}
	}
	// ValidateDim reports the typed mismatch before any index is written.
	if err := d.ValidateDim(uint32(width)); err != nil {
		return ProbeResult{}, &Error{
			Code:  CodeModelUnsupported,
			Cause: fmt.Errorf("remote embedding probe dimension: %w", err),
		}
	}
	return ProbeResult{Kind: ProbeEmbed, Dim: width, Latency: latency, Samples: 1}, nil
}

func probeRerank(ctx context.Context, q QueryOptions) (ProbeResult, error) {
	cfg := retrieval.Settings{
		RerankModel:   q.RerankModel,
		RerankBaseURL: q.RerankBaseURL,
		RerankAPIKey:  q.RerankAPIKey,
		RerankDialect: q.RerankDialect,
		RerankTimeout: q.RerankTimeout,
	}.WithDefaults()
	start := time.Now()
	samples, err := retrieval.ProbeRerank(ctx, cfg, probeText, probeDocument+" one", probeDocument+" two")
	latency := time.Since(start)
	if err != nil {
		return ProbeResult{}, &Error{
			Code:  probeRerankCode(err),
			Stage: StageRerank,
			Cause: fmt.Errorf("remote rerank probe failed: %w", err),
		}
	}
	return ProbeResult{Kind: ProbeRerank, Latency: latency, Samples: samples}, nil
}

// probeRerankCode maps a classified rerank failure onto the frozen Code set.
// Codes() is a published contract, so finer detail lives in Stage and in the
// typed *retrieval.RerankError cause rather than in new code values.
func probeRerankCode(err error) Code {
	var re *retrieval.RerankError
	if !errors.As(err, &re) {
		return CodeRetrievalFailed
	}
	switch re.Failure {
	case retrieval.RerankFailureConfig:
		return CodeInvalidArgument
	case retrieval.RerankFailureCanceled:
		return CodeCanceled
	case retrieval.RerankFailureResponse:
		return CodeModelUnsupported
	case retrieval.RerankFailureHTTP:
		// A 4xx (except rate limiting) is a bad URL, key, dialect or model:
		// a configuration error, not an unavailable service.
		if re.Status >= 400 && re.Status < 500 && re.Status != 429 {
			return CodeInvalidArgument
		}
		return CodeRetrievalFailed
	default: // timeout, transport
		return CodeRetrievalFailed
	}
}
