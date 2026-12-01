// Package enginetest gives a host the doubles and the strict matrix it needs
// to test its own wiring against the engine.
//
// Model is a scripted language.ChatModel; Failing injects a fault in exactly
// one pipeline stage; Fixture and History build a knowledge base and a
// conversation that exercise condense, translation, transform and rerank. A
// host runs RunStrictMatrix in its own repository, against its own engine and
// knowledge base, to check that every stage named by PolicyStrict fails the
// call instead of falling back.
package enginetest
