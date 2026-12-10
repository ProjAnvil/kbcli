package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// noIndex is the host's answer to a directory without a .kbvec. The CLI maps
// it to exit code 3, as it does for its single-directory commands.
var noIndex = errors.New("no kbcli index found; run 'kbcli index <dir>' first")

// KBNames names each root by its base name. A repeated base name gets -2,
// -3 and so on in the order the roots were given, so every KB ID is unique.
func KBNames(roots []string) []string {
	used := make(map[string]int, len(roots))
	out := make([]string, len(roots))
	for i, root := range roots {
		base := filepath.Base(filepath.Clean(root))
		if base == "." || base == string(filepath.Separator) {
			if abs, err := filepath.Abs(root); err == nil {
				base = filepath.Base(abs)
			}
		}
		n := used[base] + 1
		used[base] = n
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		out[i] = name
	}
	return out
}

// multiKBs resolves each directory and discovers its index, in request order.
// A missing index is named with the directory that holds no file.
func multiKBs(cfg *config.Config, dirs []string) ([]engine.KB, error) {
	if len(dirs) == 0 {
		dirs = []string{""}
	}
	names := KBNames(dirs)
	kbs := make([]engine.KB, 0, len(dirs))
	for i, dir := range dirs {
		root, err := ResolveRoot(dir)
		if err != nil {
			return nil, err
		}
		indexPath := Discover(root, cfg)
		if indexPath == "" {
			return nil, fmt.Errorf("%s: %w", dir, noIndex)
		}
		if _, err := os.Stat(indexPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%s: %w", dir, noIndex)
			}
			return nil, fmt.Errorf("stat index %s: %w", indexPath, err)
		}
		kbs = append(kbs, hostKB(root, indexPath))
		kbs[len(kbs)-1].ID = names[i]
	}
	return kbs, nil
}

// SearchMany searches one or several knowledge bases through one engine call
// and returns the one fused, ranked list. The host owns no second path.
func SearchMany(ctx context.Context, cfg *config.Config, dirs []string, query string, k int) ([]engine.Hit, error) {
	kbs, err := multiKBs(cfg, dirs)
	if err != nil {
		return nil, err
	}
	e, err := engine.Open(sharedEngineOptions(cfg))
	if err != nil {
		return nil, fmt.Errorf("open engine: %w", err)
	}
	defer func() { _ = e.Close() }()
	opts := queryOptions(cfg)
	if k > 0 {
		opts.TopK = k
	}
	out, err := e.Search(ctx, engine.SearchRequest{
		KBs: kbs, Query: query, Model: buildModel(cfg),
		Profile: engine.Profile(cfg.Profile), Options: opts, Policy: engine.PolicyLenient,
	})
	if err != nil {
		return nil, err
	}
	return out.Hits, nil
}

// AskMany asks one question over one or several knowledge bases and returns
// the whole outcome: one evidence list, the KBs in request order, and the
// answer diagnostics, without the TUI's session memory.
func AskMany(ctx context.Context, cfg *config.Config, dirs []string, question string) (engine.Outcome, error) {
	return AskManyWithHooks(ctx, cfg, dirs, question, engine.Hooks{})
}

// AskManyWithHooks is AskMany with streaming hooks. Every intent route and
// every fallback delivers its answer text through hooks.OnDelta, so the
// headless CLI streams one answer over several knowledge bases as it does
// over one.
func AskManyWithHooks(ctx context.Context, cfg *config.Config, dirs []string, question string, hooks engine.Hooks) (engine.Outcome, error) {
	kbs, err := multiKBs(cfg, dirs)
	if err != nil {
		return engine.Outcome{}, err
	}
	e, err := engine.Open(sharedEngineOptions(cfg))
	if err != nil {
		return engine.Outcome{}, fmt.Errorf("open engine: %w", err)
	}
	defer func() { _ = e.Close() }()
	return e.Ask(ctx, engine.AskRequest{
		KBs: kbs, Question: question, Model: buildModel(cfg), IntentModel: intentModel(cfg),
		Profile: engine.Profile(cfg.Profile), Options: queryOptions(cfg), Policy: engine.PolicyLenient,
	}, hooks)
}
