package retrieval

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

// RerankFailure names why a remote rerank call failed. A host branches on
// this with errors.As instead of parsing a message that may change.
type RerankFailure string

const (
	RerankFailureTimeout   RerankFailure = "timeout"   // RerankTimeout elapsed
	RerankFailureCanceled  RerankFailure = "canceled"  // the caller cancelled
	RerankFailureTransport RerankFailure = "transport" // endpoint unreachable
	RerankFailureHTTP      RerankFailure = "http"      // non-2xx status
	RerankFailureResponse  RerankFailure = "response"  // malformed wire shape
	RerankFailureConfig    RerankFailure = "config"    // bad local setting
)

// RerankError is a classified remote rerank failure. It never carries a URL,
// an API key, a host path or a raw transport error: Detail is built only from
// status codes, timeouts and scrubbed response text.
type RerankError struct {
	Failure RerankFailure
	Status  int           // RerankFailureHTTP only
	Timeout time.Duration // RerankFailureTimeout only
	Detail  string        // scrubbed, bounded, actionable

	cause error // RerankFailureCanceled only; keeps errors.Is(context.Canceled)
}

// Error renders one short, actionable line. Every hint names a setting the
// user can change; none quotes an endpoint or a credential.
func (e *RerankError) Error() string {
	var b strings.Builder
	b.WriteString("retrieval: remote rerank ")
	switch e.Failure {
	case RerankFailureTimeout:
		fmt.Fprintf(&b, "timed out after %s (increase rerank_timeout_seconds or check the endpoint)", e.Timeout)
	case RerankFailureCanceled:
		b.WriteString("canceled")
	case RerankFailureTransport:
		b.WriteString("endpoint is unreachable")
	case RerankFailureHTTP:
		fmt.Fprintf(&b, "failed (HTTP %d)", e.Status)
	case RerankFailureResponse:
		b.WriteString("returned an invalid response")
	case RerankFailureConfig:
		b.WriteString("is misconfigured")
	default:
		b.WriteString("failed")
	}
	if e.Detail != "" {
		b.WriteString(": ")
		b.WriteString(e.Detail)
	}
	return b.String()
}

// Unwrap exposes only the cancellation cause. Transport errors are never
// wrapped because a *url.Error can contain the endpoint URL.
func (e *RerankError) Unwrap() error { return e.cause }

func rerankConfigError(detail string) error {
	return &RerankError{Failure: RerankFailureConfig, Detail: detail}
}

func rerankResponseError(detail string) error {
	return &RerankError{Failure: RerankFailureResponse, Detail: detail}
}

// transportReason reduces a raw transport error to one stable category. It
// never returns err.Error(), which would echo the endpoint URL.
func transportReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "the endpoint did not respond in time"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "the endpoint did not respond in time"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "DNS lookup failed"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Err != nil &&
		strings.Contains(strings.ToLower(opErr.Err.Error()), "refused") {
		return "connection refused"
	}
	return "the connection failed"
}

// urlPattern removes any URL an endpoint might echo back in an error body.
var urlPattern = regexp.MustCompile(`(?i)https?://[^\s"'<>\\]+`)

// scrubRerankBody keeps a short, printable excerpt of an error body with all
// URLs and credentials redacted. It is the only path that lets endpoint text
// into an error, so it must stay conservative.
func scrubRerankBody(raw []byte, cfg Settings) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	if key := strings.TrimSpace(cfg.RerankAPIKey); key != "" {
		text = strings.ReplaceAll(text, key, "[redacted]")
	}
	if base := strings.TrimSpace(cfg.RerankBaseURL); base != "" {
		text = strings.ReplaceAll(text, base, "[redacted]")
	}
	text = urlPattern.ReplaceAllString(text, "[redacted]")
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 160 {
		text = string(runes[:160]) + "..."
	}
	return text
}

// scrubRerankDetail cleans a locally produced message (for example a JSON
// decode error) before it becomes a RerankError Detail.
func scrubRerankDetail(detail string, cfg Settings) string {
	return scrubRerankBody([]byte(detail), cfg)
}

// httpRerankError turns a status code into advice a user can act on. The
// scrubbed body is appended only when it adds information.
func httpRerankError(status int, raw []byte, cfg Settings) *RerankError {
	e := &RerankError{Failure: RerankFailureHTTP, Status: status}
	switch {
	case status == 401 || status == 403:
		e.Detail = "check rerank_api_key"
	case status == 404:
		e.Detail = "check rerank_base_url and rerank_dialect"
	case status == 400 || status == 422:
		e.Detail = "check rerank_dialect and rerank_model"
	case status == 429:
		e.Detail = "rate limited; retry later"
	case status >= 500:
		e.Detail = "the rerank service failed; retry later"
	default:
		e.Detail = "check the endpoint"
	}
	if body := scrubRerankBody(raw, cfg); body != "" {
		e.Detail += "; endpoint said: " + body
	}
	return e
}
