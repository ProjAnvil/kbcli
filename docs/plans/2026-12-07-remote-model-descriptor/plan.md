# Implementation plan: remote model descriptor (v0.7.0)

Source of truth: `docs/specs/2026-12-07-remote-model-descriptor-spec.md`.
Branch: `feat/remote-model-descriptor`. Two modules: `./engine` and `.`.
Rule: RED test, watch it fail, minimal code, watch it pass. English only.

## Phase 1 — embed foundation (no callers yet)

1. `engine/embed/descriptor_test.go`: `Version` round trip for local/rembed/remote;
   `ParseDomain` on both legacy forms; `rawVersion` fallback for arbitrary fake
   versions; `ValidateDim`/`ValidateDomain`/`Validate`; `ErrDescriptorMismatch`;
   `Ref` rejects `://`, `@`, whitespace.
2. `engine/embed/descriptor.go`: `Descriptor`, `Provision`, `ParseDomain`,
   `Version`, `Validate*`, `ErrDescriptorMismatch`, `Described`, `DescriptorOf`.
3. `engine/embed/context_test.go`: `ContextEmbedder` prefix application and
   fallback to `Embed`/`EmbedBatch`.
4. `engine/embed/context.go`: `ContextEmbedder`, `EmbedQueryCtx`,
   `EmbedDocumentsCtx`.
5. `engine/embed/remote_test.go`: HTTP success, 401, 429, timeout, batch order,
   credential rules, `Version() == Descriptor().Version()`.
6. `engine/embed/remote.go` + `LoadDescriptor` in `load.go`.
7. Gate: `cd engine && go test ./embed/...`.

## Phase 2 — single validation path

1. RED: write/read a 1024-wide file (`engine/index`), `ReadPayload` accepts it.
2. `header.go`: drop the width check. `store.go`: `DescriptorOf(emb).Validate`
   replaces both comparisons; wrap the sentinel.
3. `engine/index.go`, `search.go`, `status.go`: `ParseDomain` peeks; drop raw
   `Version()` comparisons; `index.Load` maps the sentinel to
   `CodeIndexIncompatible`.
4. Rewrite every 384 assertion listed in spec Test plan step 2.
5. Gate: `cd engine && go test ./...`.

## Phase 3 — engine domain resolution

1. RED: historical header loads after a `Dim` change; removed registry entry
   is `MODEL_UNAVAILABLE`; same `Ref` with two dims does not share an embedder.
2. `Options.RemoteEmbedders`, `Options.CurrentEmbedder`; `descriptorFor`;
   `embedderFor(domain, allowDownload)`; domain-keyed cache; `ModelInfo`.
3. `staleFields` with `Descriptor`, `staleAgainst`, `policy.go` whitelist.
4. `indexOptionsFor` / `embedChoiceFor` remote branch; `ModelSpecs` skip;
   `IndexInfo.Effective` scrub.
5. Gate: `cd engine && go test ./...`.

## Phase 4 — retrieval, probe, query cache

1. RED: four rerank dialects, logit normalization, one truncation, timeout.
2. `rerank.go`, `retrieval/settings.go`, `QueryOptions` fields.
3. RED: `QueryCache` hits once per domain; `Probe` wrong dimension fails.
4. `revision.go` Ctx forms + `QueryCache`; `Probe` in `engine/probe.go`.
5. Gate: `cd engine && go test ./...`.

## Phase 5 — root product

1. RED: catalog golden 60/8, `SetField` round trip, `config test`.
2. Config fields, `Validate`, `IndexAffectingChanges`, `IndexSignature`,
   golden files.
3. `host.go` descriptor construction; `rootstore.go` width-only view;
   `cli/config.go` test command; `tui/settings.go` `t` key; compat aliases;
   README counts.
4. Gate: `go test ./...` at root.

## Phase 6 — contract and gate

1. Amend four spec/contract docs per spec "Spec amendments".
2. `hygiene_test.go` allowlists, no-secret assertions, host-path scan.
3. `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...` in both
   modules. English commit. No tag until the user asks for a release.
