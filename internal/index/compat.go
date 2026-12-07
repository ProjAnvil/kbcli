// Package index provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/index; these
// aliases keep the root product's import paths and types identical.
package index

import engineIndex "github.com/ProjAnvil/kbcli/engine/index"

const ChunkerVersion = engineIndex.ChunkerVersion
const DefaultFileName = engineIndex.DefaultFileName
const FileMagic = engineIndex.FileMagic
const FileVersion = engineIndex.FileVersion
const LegacyFileName = engineIndex.LegacyFileName
const LegacyFileVersion = engineIndex.LegacyFileVersion

type Chunk = engineIndex.Chunk
type FileState = engineIndex.FileState
type Header = engineIndex.Header
type Hit = engineIndex.Hit
type QueryCache = engineIndex.QueryCache
type Revision = engineIndex.Revision
type SignatureInput = engineIndex.SignatureInput
type Source = engineIndex.Source
type Staged = engineIndex.Staged
type Store = engineIndex.Store

var Load = engineIndex.Load
var New = engineIndex.New
var NewFromPayload = engineIndex.NewFromPayload
var NewQueryCache = engineIndex.NewQueryCache
var ParseSignature = engineIndex.ParseSignature
var QueryVector = engineIndex.QueryVector
var PeekBuildSignature = engineIndex.PeekBuildSignature
var PeekHeader = engineIndex.PeekHeader
var PeekRoot = engineIndex.PeekRoot
var ReadPayload = engineIndex.ReadPayload
var Signature = engineIndex.Signature
var SignatureChanges = engineIndex.SignatureChanges
