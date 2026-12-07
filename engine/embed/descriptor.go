package embed

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Provision names how a model becomes available at runtime.
type Provision string

const (
	// ProvisionDownload is a local model tree described by model.Spec.
	ProvisionDownload Provision = "download"
	// ProvisionRemote is an HTTP endpoint described by a Descriptor.
	ProvisionRemote Provision = "remote"
	// ProvisionInjected is an Embedder the host built itself.
	ProvisionInjected Provision = "injected"
)

// ErrDescriptorMismatch reports a header whose width or domain disagrees
// with the descriptor reconstructed from that header. index.Load maps it to
// CodeIndexIncompatible so a mismatched file keeps its original error code.
var ErrDescriptorMismatch = errors.New("embed: header does not match the descriptor")

// Descriptor is the single source of truth for a model's runtime attributes.
// Transport values are host-supplied, never persisted and never reported.
// The unexported rawVersion carries a domain key read from an index header.
type Descriptor struct {
	Provider       string // "local" | "rembed" | "remote" | ""
	Ref            string // model ref; "" for local
	Dim            int
	Domain         string // retrieval-domain tag, e.g. "v1"
	QueryPrefix    string
	DocumentPrefix string
	MaxTokens      int
	Precision      string // "fp32" | "int8" | ""
	Provision      Provision

	// Host-supplied transport values. Never persisted, never reported.
	BaseURL string
	APIKey  string
	Timeout time.Duration
	Client  *http.Client
	Dialect string

	rawVersion string
}

// Version returns the retrieval-domain key written into Header.
// EmbedderVersion. It contains no URL, no key and no host-specific path.
// A descriptor built by ParseDomain returns its header key verbatim.
func (d Descriptor) Version() string {
	if d.rawVersion != "" {
		return d.rawVersion
	}
	switch d.Provider {
	case ProviderLocal:
		return LocalVersion
	case ProviderRembed:
		return "rembed:" + d.Ref + "#" + d.Domain
	case ProviderRemote:
		if err := d.ValidateRef(); err != nil || d.Dim <= 0 || d.Domain == "" {
			return ""
		}
		return fmt.Sprintf("remote:%s#d%d#%s", d.Ref, d.Dim, d.Domain)
	default:
		return ""
	}
}

// ValidateRef rejects a model ref that could carry a credential or break the
// domain key. Call it before any descriptor is written into an index header.
func (d Descriptor) ValidateRef() error {
	ref := d.Ref
	if ref == "" {
		return fmt.Errorf("embed: remote model ref is empty")
	}
	for _, r := range ref {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '#' || r == '@' || r == '=' {
			return fmt.Errorf("embed: remote model ref contains a forbidden character")
		}
	}
	if strings.Contains(ref, "://") {
		return fmt.Errorf("embed: remote model ref must not be a URL")
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "sk-") || strings.Contains(lower, "bearer ") ||
		strings.Contains(lower, "secret") || strings.Contains(lower, "token") {
		return fmt.Errorf("embed: remote model ref looks like a credential")
	}
	return nil
}

// ValidateDim checks one vector width against this descriptor.
func (d Descriptor) ValidateDim(dim uint32) error {
	if dim == 0 || d.Dim <= 0 || int(dim) != d.Dim {
		return fmt.Errorf("%w: header width %d, descriptor width %d", ErrDescriptorMismatch, dim, d.Dim)
	}
	return nil
}

// ValidateDomain checks one domain key against this descriptor.
func (d Descriptor) ValidateDomain(domain string) error {
	if domain == "" || domain != d.Version() {
		return fmt.Errorf("%w: header domain %q, descriptor domain %q", ErrDescriptorMismatch, domain, d.Version())
	}
	return nil
}

// Validate runs both checks. Every full reader calls it.
func (d Descriptor) Validate(dim uint32, domain string) error {
	if err := d.ValidateDim(dim); err != nil {
		return err
	}
	return d.ValidateDomain(domain)
}

// ParseDomain is the inverse of Version for the static part. It returns a
// Descriptor with no credentials and a rawVersion that round-trips byte for
// byte, so a header always names the same model after a descriptor change.
func ParseDomain(domain string) (Descriptor, error) {
	fail := func() (Descriptor, error) {
		return Descriptor{}, fmt.Errorf("embed: unknown embedder domain %q", domain)
	}
	switch {
	case domain == LocalVersion:
		return Descriptor{
			Provider: ProviderLocal, Dim: Dim, Domain: "v1",
			Provision: ProvisionDownload, rawVersion: domain,
		}, nil
	case strings.HasPrefix(domain, "rembed:"):
		rest := strings.TrimPrefix(domain, "rembed:")
		i := strings.LastIndex(rest, "#")
		if i <= 0 || i == len(rest)-1 {
			return fail()
		}
		return Descriptor{
			Provider: ProviderRembed, Ref: rest[:i], Dim: Dim, Domain: rest[i+1:],
			Provision: ProvisionDownload, rawVersion: domain,
		}, nil
	case strings.HasPrefix(domain, "remote:"):
		rest := strings.TrimPrefix(domain, "remote:")
		i := strings.LastIndex(rest, "#")
		if i < 0 || i == len(rest)-1 {
			return fail()
		}
		tag := rest[i+1:]
		head := rest[:i]
		j := strings.LastIndex(head, "#")
		if j < 0 || !strings.HasPrefix(head[j+1:], "d") {
			return fail()
		}
		dim, err := strconv.Atoi(head[j+2:])
		if err != nil || dim <= 0 {
			return fail()
		}
		ref := head[:j]
		if ref == "" {
			return fail()
		}
		d := Descriptor{
			Provider: ProviderRemote, Ref: ref, Dim: dim, Domain: tag,
			Provision: ProvisionRemote, rawVersion: domain,
		}
		if err := d.ValidateRef(); err != nil {
			return fail()
		}
		return d, nil
	default:
		return fail()
	}
}

// Described is an optional capability. local, rembed and remote implement it.
type Described interface {
	// Descriptor returns the model attributes without transport secrets.
	Descriptor() Descriptor
}

// DescriptorOf never breaks an existing Embedder. A provider without
// Described gets an injected descriptor whose Version is the embedder's own
// version verbatim, so test fakes and host-built embedders keep validating.
func DescriptorOf(e Embedder) Descriptor {
	if described, ok := e.(Described); ok {
		return described.Descriptor()
	}
	version := e.Version()
	return Descriptor{
		Dim: e.Dim(), Domain: version, Provision: ProvisionInjected,
		rawVersion: version,
	}
}
