package index

import (
	"bufio"
	"fmt"
	"os"

	"github.com/ProjAnvil/kbcli/internal/embed"
)

// PeekHeader reads the header of a vector file and nothing else: no payload
// is decoded and no embedder is involved. The embedder domain is not
// validated, so the header of a file Load would reject by design can still be
// read. A file that carries no build signature (version 1) or no source tag
// (versions 1 and 2) returns "" for that field. An open error is wrapped with
// %w, so os.ErrNotExist stays detectable through the chain.
func PeekHeader(path string) (Header, error) {
	f, err := os.Open(path)
	if err != nil {
		return Header{}, fmt.Errorf("index: open %s: %w", path, err)
	}
	defer f.Close()

	h, err := readHeader(f)
	if err != nil {
		return Header{}, fmt.Errorf("index: read header of %s: %w", path, err)
	}
	return h, nil
}

// ReadPayload reads the header and the chunks and file states a vector file
// holds, without an embedder, so a caller that only inspects an index need
// not load a model. It validates exactly what Load does before the payload
// (magic, version, header strings) and rejects any vector width other than
// embed.Dim. It cannot check the embedder domain, which Load compares with
// its embedder; Header.EmbedderVersion is returned for the caller to judge.
// Sources come back in stored order, which Save makes path order.
func ReadPayload(path string) (Header, []Chunk, []FileState, error) {
	f, err := os.Open(path)
	if err != nil {
		return Header{}, nil, nil, fmt.Errorf("index: open %s: %w", path, err)
	}
	defer f.Close()

	// A single buffered reader is shared by the header parser and the gob
	// decoder so both observe the exact same byte stream position.
	br := bufio.NewReader(f)
	h, err := readHeader(br)
	if err != nil {
		return Header{}, nil, nil, fmt.Errorf("index: read header of %s: %w", path, err)
	}
	// Vectors of another width cannot be compared under L2 distance by any
	// embedder of this build.
	if h.Dim != uint32(embed.Dim) {
		return Header{}, nil, nil, fmt.Errorf("index: %s stores %d-dimensional vectors but kbcli uses %d; run 'kbcli reindex'", path, h.Dim, embed.Dim)
	}

	payload, err := decodePayload(br)
	if err != nil {
		return Header{}, nil, nil, fmt.Errorf("index: decode %s: %w", path, err)
	}
	return h, payload.Chunks, payload.Sources, nil
}

// PeekRoot reads the source directory recorded in a vector file header. It
// does not decode the payload and does not validate the embedder domain, so a
// full rebuild can locate its source even after the configured embedder
// changed. Load would reject such a file by design.
func PeekRoot(path string) (string, error) {
	h, err := PeekHeader(path)
	if err != nil {
		return "", err
	}
	if h.Root == "" {
		return "", fmt.Errorf("index: %s has an empty root in its header", path)
	}
	return h.Root, nil
}

// PeekBuildSignature reads the build signature recorded in a vector file
// header. It decodes only the header (never the gob payload), so the app can
// report stale index settings without loading any vectors. Legacy version-1
// files have no signature and return an empty string with no error; an
// unsupported version is reported as an error.
func PeekBuildSignature(path string) (string, error) {
	h, err := PeekHeader(path)
	if err != nil {
		return "", err
	}
	return h.BuildSignature, nil
}
