// Package agent provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/agent; these
// aliases keep the root product's import paths and types identical.
package agent

import engineAgent "github.com/ProjAnvil/kbcli/engine/agent"

type AnswerMeta = engineAgent.AnswerMeta
type AnswerOptions = engineAgent.AnswerOptions
type AnswerResult = engineAgent.AnswerResult
type AnswerRunner = engineAgent.AnswerRunner
type Answerer = engineAgent.Answerer
type HookedStreamAnswerer = engineAgent.HookedStreamAnswerer
type MetaAnswerer = engineAgent.MetaAnswerer
type Sink = engineAgent.Sink
type StreamAnswerer = engineAgent.StreamAnswerer
type StreamHooks = engineAgent.StreamHooks
type Turn = engineAgent.Turn

var CompleteWith = engineAgent.CompleteWith
var GroundingPrompt = engineAgent.GroundingPrompt
var NewAnswer = engineAgent.NewAnswer
var NewSink = engineAgent.NewSink
