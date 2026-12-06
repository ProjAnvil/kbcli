package model

import (
	"bufio"
	"bytes"
	_ "embed"
	"strings"
)

//go:embed pins/model.sha256
var embeddedPins []byte

var pins = parsePins(embeddedPins)

// parsePins reads lines of "<sha256>  <org>/<name>/<file>".
func parsePins(data []byte) map[string]string {
	out := map[string]string{}
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) != 2 {
			continue
		}
		out[fields[1]] = strings.ToLower(fields[0])
	}
	return out
}

// pinnedSHA returns the pinned digest of file in modelID, where modelID is the
// ref without an "hf:" prefix. Cross-encoder pins use "<org>/<name>/<file>";
// embedder pins use "rembed/<org>--<name>/<file>".
func pinnedSHA(modelID, file string) (string, bool) {
	id := strings.TrimPrefix(strings.TrimSpace(modelID), "hf:")
	keys := []string{
		id + "/" + file,
		"rembed/" + strings.ReplaceAll(id, "/", "--") + "/" + file,
	}
	for _, key := range keys {
		if sha, ok := pins[key]; ok {
			return sha, true
		}
	}
	return "", false
}
