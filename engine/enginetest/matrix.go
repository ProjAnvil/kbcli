package enginetest

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/projanvil/langchain-golang/core/language"
)

// Wiring is what RunStrictMatrix needs from a host. The engine must be open;
// KB names a knowledge base the host has indexed from Fixture, and Options is
// the query-time configuration a host would use: condense on, auto
// translation, a transform and llm reranking.
type Wiring struct {
	Engine  *engine.Engine
	KB      engine.KB
	Options engine.QueryOptions
}

// RunStrictMatrix runs the strict cases of contract.md against a host's own
// wiring. Each case must fail with the named stage and no outcome. A fault
// that does not trigger is a failure, not a skip: a changed prompt or an
// option that turns a stage off cannot make the matrix pass vacuously.
func RunStrictMatrix(t testing.TB, w Wiring) {
	t.Helper()
	for _, failure := range runStrictMatrix(w) {
		t.Errorf("strict matrix case %s: %s", failure.caseName, failure.problem)
	}
}

// matrixFailure is one case that did not behave as the contract requires.
type matrixFailure struct {
	caseName string
	problem  string
}

// runStrictMatrix is the body of RunStrictMatrix without a testing.TB, so a
// test can check that a missing fault is reported as a failure.
func runStrictMatrix(w Wiring) []matrixFailure {
	var failures []matrixFailure
	var dirs []string
	defer func() {
		for _, dir := range dirs {
			_ = os.RemoveAll(dir)
		}
	}()
	tmp := func() string {
		dir, err := os.MkdirTemp("", "enginetest-matrix-")
		if err != nil {
			failures = append(failures, matrixFailure{"fixture", fmt.Sprintf("make a temporary directory: %v", err)})
			return ""
		}
		dirs = append(dirs, dir)
		return dir
	}
	check := func(name string, err error, code engine.Code, stage engine.StageName, kb string, zero bool) {
		if err == nil {
			failures = append(failures, matrixFailure{name, "the injected fault did not trigger: the call succeeded"})
			return
		}
		var got *engine.Error
		if !errors.As(err, &got) || got == nil {
			failures = append(failures, matrixFailure{name, fmt.Sprintf("error is %v (%T), want a *engine.Error", err, err)})
			return
		}
		if got.Code != code || got.Stage != stage || (kb != "" && got.KB != kb) {
			failures = append(failures, matrixFailure{name, fmt.Sprintf("error is %v, want code %s in stage %s naming KB %q", got, code, stage, kb)})
			return
		}
		if !zero {
			failures = append(failures, matrixFailure{name, "a failed call returned an outcome, want none"})
		}
	}
	search := func(name string, kbs []engine.KB, query string, model *Model, history []engine.Turn, options engine.QueryOptions, code engine.Code, stage engine.StageName, kb string) {
		var chat language.ChatModel
		if model != nil {
			chat = model
		}
		req := engine.SearchRequest{
			KBs: kbs, Query: query, History: history, Model: chat,
			Profile: engine.ProfileCustom, Options: options, Policy: engine.PolicyStrict,
		}
		out, err := w.Engine.Search(context.Background(), req)
		check(name, err, code, stage, kb, reflect.DeepEqual(out, engine.SearchOutcome{}))
	}
	ask := func(name string, model *Model, question string, history []engine.Turn, options engine.QueryOptions, hooks engine.Hooks, code engine.Code, stage engine.StageName) {
		req := engine.AskRequest{
			KBs: []engine.KB{w.KB}, Question: question, History: history, Model: model,
			Profile: engine.ProfileCustom, Options: options, Policy: engine.PolicyStrict,
		}
		out, err := w.Engine.Ask(context.Background(), req, hooks)
		check(name, err, code, stage, "", reflect.DeepEqual(out, engine.Outcome{}))
	}

	if w.Engine == nil {
		return []matrixFailure{{"wiring", "Wiring.Engine is nil"}}
	}

	// index/missing: no index file at all.
	if root := tmp(); root != "" {
		search("index/missing", []engine.KB{{ID: w.KB.ID, Root: root}}, "retry policy",
			nil, nil, w.Options, engine.CodeIndexNotFound, engine.StageIndex, w.KB.ID)
	}

	// index/unsearchable: a header written by hand whose width is 16, not
	// the 384 the engine searches.
	if root := tmp(); root != "" {
		if err := writeUnsearchableIndex(filepath.Join(root, ".kbvec")); err != nil {
			failures = append(failures, matrixFailure{"index/unsearchable", fmt.Sprintf("write the index file: %v", err)})
		} else {
			search("index/unsearchable", []engine.KB{{ID: w.KB.ID, Root: root}}, "retry policy",
				nil, nil, w.Options, engine.CodeIndexIncompatible, engine.StageIndex, w.KB.ID)
		}
	}

	// Each stage after the index is isolated: the options of the case under
	// test are kept from the host, and every other model stage is turned off,
	// so only the injected fault can fail the call. A host that turns off the
	// stage under test sees the case fail rather than be skipped.
	search("condense", []engine.KB{w.KB}, "does it need a rebuild?", Failing(FaultCondense),
		History(), matrixOptions(w, "condense"), engine.CodeStageFailed, engine.StageCondense, "")
	search("translation", []engine.KB{w.KB}, "retry policy between attempts", Failing(FaultTranslation),
		nil, matrixOptions(w, "translation"), engine.CodeStageFailed, engine.StageTranslation, "")
	search("transform", []engine.KB{w.KB}, "retry policy between attempts", Failing(FaultTransform),
		nil, matrixOptions(w, "transform"), engine.CodeStageFailed, engine.StageTransform, "")
	search("rerank", []engine.KB{w.KB}, "retry policy between attempts", Failing(FaultRerank),
		nil, matrixOptions(w, "rerank"), engine.CodeStageFailed, engine.StageRerank, "")

	// The same stage faults must fail an Ask as well (spec §3 and §6): a
	// host reaches them through either call. The cases keep the stage under
	// test enabled and every other model stage off, as the Search cases do.
	ask("ask/condense", Failing(FaultCondense), "does it need a rebuild?", History(),
		matrixOptions(w, "condense"), engine.Hooks{}, engine.CodeStageFailed, engine.StageCondense)
	ask("ask/translation", Failing(FaultTranslation), "retry policy between attempts", nil,
		matrixOptions(w, "translation"), engine.Hooks{}, engine.CodeStageFailed, engine.StageTranslation)
	ask("ask/transform", Failing(FaultTransform), "retry policy between attempts", nil,
		matrixOptions(w, "transform"), engine.Hooks{}, engine.CodeStageFailed, engine.StageTransform)
	ask("ask/rerank", Failing(FaultRerank), "retry policy between attempts", nil,
		matrixOptions(w, "rerank"), engine.Hooks{}, engine.CodeStageFailed, engine.StageRerank)

	ask("intent", Failing(FaultIntent), "what is the retry policy?", nil,
		matrixOptions(w, "intent"), engine.Hooks{}, engine.CodeStageFailed, engine.StageIntent)
	ask("generation", Failing(FaultGeneration), "what is the retry policy?", nil,
		matrixOptions(w, "generation"), engine.Hooks{}, engine.CodeStageFailed, engine.StageGeneration)

	streamModel := Failing(FaultGenStream)
	ask("generation_stream", streamModel, "what is the retry policy?", nil,
		matrixOptions(w, "generation_stream"), engine.Hooks{OnDelta: func(string) {}},
		engine.CodeStageFailed, engine.StageGeneration)
	for _, call := range streamModel.Calls() {
		if !call.Streamed {
			failures = append(failures, matrixFailure{"generation_stream", "a failed stream was re-run through Invoke under PolicyStrict"})
			break
		}
	}

	// model_required: a nil Model asked to condense a pronoun into a
	// standalone query must fail with MODEL_REQUIRED, not fall back.
	search("model_required", []engine.KB{w.KB}, "does it need a rebuild?",
		nil, History(), matrixOptions(w, "model_required"), engine.CodeModelRequired, engine.StageCondense, "")

	return failures
}

// matrixOptions isolates one stage of w.Options. The stage under test keeps
// the host's own enabling fields: a host that disables it must see that case
// fail. The standard Wiring leaves IntentMode empty, which resolves to
// adaptive, and a transform of hyde with llm reranking.
func matrixOptions(w Wiring, stage string) engine.QueryOptions {
	q := w.Options
	if stage != "intent" {
		q.IntentMode = engine.IntentOff
	}
	if stage != "condense" && stage != "model_required" {
		q.CondenseEnabled = engine.Bool(false)
	}
	if stage != "translation" {
		q.QueryTranslation = engine.QueryTranslationOff
	}
	if stage != "transform" {
		q.QueryTransform = engine.TransformNone
	}
	if stage != "rerank" {
		q.RerankEnabled = false
	}
	return q
}

// writeUnsearchableIndex writes only the header of a current-format index
// file, by hand, with a vector width of 16. PeekHeader reads it without an
// embedder, and the engine refuses it before loading any model. The layout is
// engine/index/format.go's: magic, version, width, then four length-prefixed
// strings (embedder domain, root, build signature and source tag).
func writeUnsearchableIndex(path string) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	// engine/index/types.go, FileMagic.
	if _, err := f.WriteString("KBCLI\x00"); err != nil {
		return err
	}
	for _, n := range []uint32{3, 16} {
		if err := binary.Write(f, binary.LittleEndian, n); err != nil {
			return err
		}
	}
	for _, s := range []string{"local-v1", "", "", ""} {
		if err := binary.Write(f, binary.LittleEndian, uint32(len(s))); err != nil {
			return err
		}
		if _, err := f.WriteString(s); err != nil {
			return err
		}
	}
	return nil
}
