package engine

import (
	"context"
	"errors"

	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
)

// completionKey is how a search or an ask hands its completion function to
// the retrievers it runs. A knowledge base keeps one retriever for as long as
// its index is in memory, and every request brings its own model, so the
// retriever cannot hold one: the context of the run carries it instead
// (ruling P71).
type completionKey struct{}

// errNoModel is what a request's retriever answers when the request has no
// Model. The stages that needed one report it as the reason they fell back.
var errNoModel = errors.New("the request has no Model")

// withComplete returns ctx carrying the completion function of one request.
func withComplete(ctx context.Context, complete retrieval.CompleteFunc) context.Context {
	return context.WithValue(ctx, completionKey{}, complete)
}

// completeFromContext is the completion function of the engine's cached
// retrievers: the one the context of the run carries.
func completeFromContext(ctx context.Context, system, user string) (string, error) {
	complete, _ := ctx.Value(completionKey{}).(retrieval.CompleteFunc)
	if complete == nil {
		return "", errNoModel
	}
	return complete(ctx, system, user)
}

// completeWith adapts a host's chat model into the completion function the
// retrieval pipeline calls for condense, translation, transforms and LLM
// reranking. It is agent.CompleteWith, so that one definition serves the
// engine's searches and asks and the agent's own work. A nil model gives a
// nil function: the stages that need one then run as unavailable, report
// MODEL_REQUIRED and fall back.
func completeWith(model language.ChatModel) retrieval.CompleteFunc {
	return agent.CompleteWith(model)
}
