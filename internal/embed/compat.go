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
const ProviderRemote = engineEmbed.ProviderRemote
const ProvisionDownload = engineEmbed.ProvisionDownload
const ProvisionRemote = engineEmbed.ProvisionRemote
const RembedDomainVersion = engineEmbed.RembedDomainVersion

type ContextEmbedder = engineEmbed.ContextEmbedder
type Described = engineEmbed.Described
type Descriptor = engineEmbed.Descriptor
type Embedder = engineEmbed.Embedder
type LoadOptions = engineEmbed.LoadOptions
type Provision = engineEmbed.Provision
type QueryPrefixer = engineEmbed.QueryPrefixer
type TokenCounter = engineEmbed.TokenCounter
type TokenEmbedder = engineEmbed.TokenEmbedder
type TokenEmbeddings = engineEmbed.TokenEmbeddings

var ContextEmbedderOf = engineEmbed.ContextEmbedderOf
var DescriptorOf = engineEmbed.DescriptorOf
var DocumentText = engineEmbed.DocumentText
var DomainVersion = engineEmbed.DomainVersion
var EmbedDocuments = engineEmbed.EmbedDocuments
var EmbedDocumentsCtx = engineEmbed.EmbedDocumentsCtx
var EmbedQuery = engineEmbed.EmbedQuery
var EmbedQueryCtx = engineEmbed.EmbedQueryCtx
var ErrModelMissing = engineEmbed.ErrModelMissing
var ErrModelUnsupported = engineEmbed.ErrModelUnsupported
var Load = engineEmbed.Load
var LoadDescriptor = engineEmbed.LoadDescriptor
var ParseDomain = engineEmbed.ParseDomain
var TokenCounterOf = engineEmbed.TokenCounterOf
var TokenEmbedderOf = engineEmbed.TokenEmbedderOf
