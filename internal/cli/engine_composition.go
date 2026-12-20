package cli

import (
	purchasingengine "github.com/senumi-systems/undakit-engine/internal/application/purchasing/engineadapter"
	servicerequestengine "github.com/senumi-systems/undakit-engine/internal/application/servicerequest/engineadapter"
	"github.com/senumi-systems/undakit-engine/internal/engine"
)

// configureUndakitDomainAdapters is the shared host composition point used by
// Engine serve and offline config import. Go-authored workflow actions belong
// here or in an adapter called here, so packs are validated against the same
// trusted registrations that the tenant runtime receives.
func configureUndakitDomainAdapters(config *engine.Config) {
	purchasingengine.Configure(config)
	servicerequestengine.Configure(config)
}
