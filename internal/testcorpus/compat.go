// Package testcorpus provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/testcorpus; these
// aliases keep the root product's import paths and types identical.
package testcorpus

import engineTestcorpus "github.com/ProjAnvil/kbcli/engine/testcorpus"

const BodyBytes = engineTestcorpus.BodyBytes
const ChunkCount = engineTestcorpus.ChunkCount
const DocumentCount = engineTestcorpus.DocumentCount
const ModelRootEnv = engineTestcorpus.ModelRootEnv
const Root = engineTestcorpus.Root
const Seed = engineTestcorpus.Seed

type Document = engineTestcorpus.Document

var AddTo = engineTestcorpus.AddTo
var Chunks = engineTestcorpus.Chunks
var Documents = engineTestcorpus.Documents
var Queries = engineTestcorpus.Queries
var RequireModelRoot = engineTestcorpus.RequireModelRoot
