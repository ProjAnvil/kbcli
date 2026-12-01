// Package ingest provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/ingest; these
// aliases keep the root product's import paths and types identical.
package ingest

import engineIngest "github.com/ProjAnvil/kbcli/engine/ingest"

const ChunkerVersion = engineIngest.ChunkerVersion
const StrategyAuto = engineIngest.StrategyAuto
const StrategyFixed = engineIngest.StrategyFixed

type Options = engineIngest.Options
type Registry = engineIngest.Registry
type Result = engineIngest.Result
type Source = engineIngest.Source
type Strategy = engineIngest.Strategy

var Check = engineIngest.Check
var ChunkFile = engineIngest.ChunkFile
var DefaultOptions = engineIngest.DefaultOptions
var FileStateFor = engineIngest.FileStateFor
var NewRegistry = engineIngest.NewRegistry
var StrategyTable = engineIngest.StrategyTable
var Supports = engineIngest.Supports
var Walk = engineIngest.Walk
