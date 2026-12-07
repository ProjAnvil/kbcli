package engine

import (
	"fmt"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// refuseLocalMaxSim enforces the profile rule at search time, using the
// descriptors the engine actually loaded. local_maxsim reranks through one
// token embedder bound to the request; a remote model never supplies token
// vectors, so custom + remote + local_maxsim is INVALID_ARGUMENT.
//
// Non-remote embedders keep their existing behaviour: when one has no
// TokenEmbedder capability the rerank stage fails open, as it did before
// remote models existed. The pro profile forces rembed + local_maxsim, and
// that rule does not change.
//
// The engine refuses instead of silently switching to cross_encoder. A Go
// host that imports only engine therefore gets the same rule as the CLI.
// Search and Ask both call this, for one knowledge base and for several.
func refuseLocalMaxSim(options QueryOptions, embeds []embed.Embedder, kb string) error {
	if options.RerankType != RerankLocalMaxSim {
		return nil
	}
	for _, emb := range embeds {
		if emb == nil {
			continue
		}
		if embed.DescriptorOf(emb).Provider == embed.ProviderRemote {
			return &Error{
				Code:  CodeInvalidArgument,
				KB:    kb,
				Cause: fmt.Errorf("local_maxsim is unavailable for a remote embedder"),
			}
		}
	}
	return nil
}
