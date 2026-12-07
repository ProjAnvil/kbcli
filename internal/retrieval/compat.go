// Package retrieval provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/retrieval; these
// aliases keep the root product's import paths and types identical.
package retrieval

import engineRetrieval "github.com/ProjAnvil/kbcli/engine/retrieval"

const DefaultRerankModel = engineRetrieval.DefaultRerankModel
const KBLanguageAuto = engineRetrieval.KBLanguageAuto
const KBLanguageEn = engineRetrieval.KBLanguageEn
const KBLanguageZh = engineRetrieval.KBLanguageZh
const QueryTranslationAuto = engineRetrieval.QueryTranslationAuto
const QueryTranslationOff = engineRetrieval.QueryTranslationOff
const QueryTranslationOn = engineRetrieval.QueryTranslationOn
const RerankAikit = engineRetrieval.RerankAikit
const RerankCrossEncoder = engineRetrieval.RerankCrossEncoder
const RerankDialectCohereV1 = engineRetrieval.RerankDialectCohereV1
const RerankDialectCohereV2 = engineRetrieval.RerankDialectCohereV2
const RerankDialectInfinity = engineRetrieval.RerankDialectInfinity
const RerankDialectTEI = engineRetrieval.RerankDialectTEI
const RerankLLM = engineRetrieval.RerankLLM
const RerankLocalMaxSim = engineRetrieval.RerankLocalMaxSim
const RetrievalBM25 = engineRetrieval.RetrievalBM25
const RetrievalHybrid = engineRetrieval.RetrievalHybrid
const RetrievalVector = engineRetrieval.RetrievalVector
const TransformDecomposition = engineRetrieval.TransformDecomposition
const TransformHyDE = engineRetrieval.TransformHyDE
const TransformMultiQuery = engineRetrieval.TransformMultiQuery
const TransformNone = engineRetrieval.TransformNone
const TransformStepBack = engineRetrieval.TransformStepBack

type CompleteFunc = engineRetrieval.CompleteFunc
type CondenseMeta = engineRetrieval.CondenseMeta
type CondenseReporter = engineRetrieval.CondenseReporter
type Input = engineRetrieval.Input
type Options = engineRetrieval.Options
type QuickRetriever = engineRetrieval.QuickRetriever
type Result = engineRetrieval.Result
type Retriever = engineRetrieval.Retriever
type Run = engineRetrieval.Run
type Settings = engineRetrieval.Settings
type TracedRetriever = engineRetrieval.TracedRetriever
type Turn = engineRetrieval.Turn

var DefaultSettings = engineRetrieval.DefaultSettings
var FormatCitationParts = engineRetrieval.FormatCitationParts
var FormatCitations = engineRetrieval.FormatCitations
var FormatSources = engineRetrieval.FormatSources
var FuseRRF = engineRetrieval.FuseRRF
var New = engineRetrieval.New
var Tokenize = engineRetrieval.Tokenize
var TrimToBudget = engineRetrieval.TrimToBudget
