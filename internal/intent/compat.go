// Package intent provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/intent; these
// aliases keep the root product's import paths and types identical.
package intent

import engineIntent "github.com/ProjAnvil/kbcli/engine/intent"

const DeepRAG = engineIntent.DeepRAG
const Direct = engineIntent.Direct
const EngineDeepRAG = engineIntent.EngineDeepRAG
const EngineLLM = engineIntent.EngineLLM
const EngineOff = engineIntent.EngineOff
const EngineRule = engineIntent.EngineRule
const ModeAdaptive = engineIntent.ModeAdaptive
const ModeBinary = engineIntent.ModeBinary
const ModeDeepRAG = engineIntent.ModeDeepRAG
const ModeOff = engineIntent.ModeOff
const QuickRAG = engineIntent.QuickRAG
const RAG = engineIntent.RAG

type Classifier = engineIntent.Classifier
type CompleteFunc = engineIntent.CompleteFunc
type Decision = engineIntent.Decision

var New = engineIntent.New
