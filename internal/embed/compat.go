// Package embed provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/embed; these
// aliases keep the root product's import paths and types identical.
package embed

import engineEmbed "github.com/ProjAnvil/kbcli/engine/embed"

const DefaultRembedRef = engineEmbed.DefaultRembedRef
const Dim = engineEmbed.Dim
const LocalVersion = engineEmbed.LocalVersion
const ProviderLocal = engineEmbed.ProviderLocal
const ProviderRembed = engineEmbed.ProviderRembed
const RembedDomainVersion = engineEmbed.RembedDomainVersion

type Embedder = engineEmbed.Embedder
type LoadOptions = engineEmbed.LoadOptions
type QueryPrefixer = engineEmbed.QueryPrefixer
type TokenCounter = engineEmbed.TokenCounter
type TokenEmbedder = engineEmbed.TokenEmbedder
type TokenEmbeddings = engineEmbed.TokenEmbeddings

var DocumentText = engineEmbed.DocumentText
var DomainVersion = engineEmbed.DomainVersion
var EmbedDocuments = engineEmbed.EmbedDocuments
var EmbedQuery = engineEmbed.EmbedQuery
var ErrModelMissing = engineEmbed.ErrModelMissing
var ErrModelUnsupported = engineEmbed.ErrModelUnsupported
var Load = engineEmbed.Load
var New = engineEmbed.New
var TokenCounterOf = engineEmbed.TokenCounterOf
var TokenEmbedderOf = engineEmbed.TokenEmbedderOf
