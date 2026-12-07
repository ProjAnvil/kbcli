package embed

import (
	"errors"
	"testing"
)

func TestDescriptorVersionForms(t *testing.T) {
	cases := []struct {
		name string
		d    Descriptor
		want string
	}{
		{"local", Descriptor{Provider: ProviderLocal, Domain: "v1"}, "local-v1"},
		{"rembed", Descriptor{Provider: ProviderRembed, Ref: "org/name", Domain: "v2"}, "rembed:org/name#v2"},
		{"remote", Descriptor{Provider: ProviderRemote, Ref: "bge-m3", Dim: 1024, Domain: "v1"}, "remote:bge-m3#d1024#v1"},
		{"raw override wins", Descriptor{Provider: ProviderRemote, Ref: "x", Dim: 8, Domain: "v1", rawVersion: "acme:v9"}, "acme:v9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.d.Version(); got != tc.want {
				t.Fatalf("Version() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseDomainRoundTripsEveryWrittenForm(t *testing.T) {
	cases := []struct {
		name, domain, provider, ref, domainTag string
		dim                                    int
		provision                              Provision
	}{
		{"legacy local", "local-v1", ProviderLocal, "", "v1", Dim, ProvisionDownload},
		{"legacy rembed", "rembed:hf:org/name#v2", ProviderRembed, "hf:org/name", "v2", Dim, ProvisionDownload},
		{"remote", "remote:bge-m3#d1024#v1", ProviderRemote, "bge-m3", "v1", 1024, ProvisionRemote},
		{"remote with slash ref", "remote:org/bge-m3#d768#v3", ProviderRemote, "org/bge-m3", "v3", 768, ProvisionRemote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := ParseDomain(tc.domain)
			if err != nil {
				t.Fatalf("ParseDomain(%q): %v", tc.domain, err)
			}
			if d.Provider != tc.provider || d.Ref != tc.ref || d.Dim != tc.dim ||
				d.Domain != tc.domainTag || d.Provision != tc.provision {
				t.Fatalf("ParseDomain(%q) = %+v", tc.domain, d)
			}
			if got := d.Version(); got != tc.domain {
				t.Fatalf("Version() = %q, want %q", got, tc.domain)
			}
			if d.BaseURL != "" || d.APIKey != "" || d.Client != nil {
				t.Fatal("ParseDomain must not carry credentials")
			}
		})
	}
}

func TestParseDomainRejectsUnknownAndMalformedKeys(t *testing.T) {
	for _, domain := range []string{
		"", "acme:v9", "local-v2", "rembed:org/name", "rembed:org/name#",
		"remote:bge-m3", "remote:bge-m3#d1024", "remote:bge-m3#d1024#",
		"remote:bge-m3#d0#v1", "remote:bge-m3#dx#v1", "remote:#d8#v1",
		"local-v1#extra",
	} {
		t.Run(domain, func(t *testing.T) {
			if _, err := ParseDomain(domain); err == nil {
				t.Fatalf("ParseDomain(%q) = nil error, want rejection", domain)
			}
		})
	}
}

func TestDescriptorValidate(t *testing.T) {
	d := Descriptor{Provider: ProviderRemote, Ref: "bge-m3", Dim: 1024, Domain: "v1"}
	key := d.Version()

	if err := d.Validate(1024, key); err != nil {
		t.Fatalf("Validate on a matching header: %v", err)
	}
	for _, tc := range []struct {
		name   string
		dim    uint32
		domain string
	}{
		{"wrong width", 384, key},
		{"zero width", 0, key},
		{"wrong domain", 1024, "remote:bge-m3#d768#v1"},
		{"empty domain", 1024, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := d.Validate(tc.dim, tc.domain)
			if err == nil {
				t.Fatal("Validate = nil, want an error")
			}
			if !errors.Is(err, ErrDescriptorMismatch) {
				t.Fatalf("Validate error = %v, want ErrDescriptorMismatch", err)
			}
		})
	}
	if err := (Descriptor{}).ValidateDim(8); err == nil {
		t.Fatal("a descriptor with no Dim must reject every width")
	}
}

func TestDescriptorOfKeepsUndescribedFakesValid(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		dim           int
	}{
		{"stub", "stub-v1", Dim},
		{"unknown domain", "acme:v9", 256},
		{"rembed custom", "rembed:org/x#v9", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &fakeVersionedEmbedder{version: tc.version, dim: tc.dim}
			d := DescriptorOf(e)
			if d.Dim != tc.dim {
				t.Fatalf("DescriptorOf.Dim = %d, want %d", d.Dim, tc.dim)
			}
			if got := d.Version(); got != tc.version {
				t.Fatalf("DescriptorOf.Version() = %q, want %q", got, tc.version)
			}
			if err := d.Validate(uint32(tc.dim), tc.version); err != nil {
				t.Fatalf("Validate on the fake's own header: %v", err)
			}
			if err := d.Validate(uint32(tc.dim), "other"); err == nil {
				t.Fatal("Validate accepted a foreign domain")
			}
		})
	}
}

func TestDescriptorOfUsesDescribedCapability(t *testing.T) {
	e := &fakeDescribedEmbedder{version: "remote:x#d3#v1", d: Descriptor{
		Provider: ProviderRemote, Ref: "x", Dim: 3, Domain: "v1",
	}}
	d := DescriptorOf(e)
	if d.Provider != ProviderRemote || d.Dim != 3 {
		t.Fatalf("DescriptorOf ignored Described: %+v", d)
	}
	if d.Version() != "remote:x#d3#v1" {
		t.Fatalf("Version() = %q", d.Version())
	}
}

func TestRemoteRefRejectsCredentialBearingNames(t *testing.T) {
	for _, ref := range []string{
		"", "https://api.example.com/v1", "user@host", "has space",
		"token=abc123", "a\tb",
	} {
		t.Run(ref, func(t *testing.T) {
			d := Descriptor{Provider: ProviderRemote, Ref: ref, Dim: 8, Domain: "v1"}
			if err := d.ValidateRef(); err == nil {
				t.Fatalf("ValidateRef(%q) = nil, want rejection", ref)
			}
			if got := d.Version(); got != "" {
				t.Fatalf("Version() = %q for an invalid ref, want empty", got)
			}
		})
	}
	for _, ref := range []string{"bge-m3", "org/bge-m3", "hf:org/name", "my-model_v2.1"} {
		d := Descriptor{Provider: ProviderRemote, Ref: ref, Dim: 8, Domain: "v1"}
		if err := d.ValidateRef(); err != nil {
			t.Fatalf("ValidateRef(%q) = %v, want nil", ref, err)
		}
	}
}

type fakeVersionedEmbedder struct {
	version string
	dim     int
}

func (e *fakeVersionedEmbedder) Dim() int        { return e.dim }
func (e *fakeVersionedEmbedder) Version() string { return e.version }
func (e *fakeVersionedEmbedder) Embed(string) ([]float32, error) {
	return make([]float32, e.dim), nil
}
func (e *fakeVersionedEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, e.dim)
	}
	return out, nil
}
func (e *fakeVersionedEmbedder) Close() error { return nil }

type fakeDescribedEmbedder struct {
	version string
	d       Descriptor
}

func (e *fakeDescribedEmbedder) Dim() int        { return e.d.Dim }
func (e *fakeDescribedEmbedder) Version() string { return e.version }
func (e *fakeDescribedEmbedder) Embed(string) ([]float32, error) {
	return make([]float32, e.d.Dim), nil
}
func (e *fakeDescribedEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, e.d.Dim)
	}
	return out, nil
}
func (e *fakeDescribedEmbedder) Close() error           { return nil }
func (e *fakeDescribedEmbedder) Descriptor() Descriptor { return e.d }
