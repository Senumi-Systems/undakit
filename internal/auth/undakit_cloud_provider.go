package auth

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// UndakitCloudProviderID is the built-in provider for signing in with Undakit Cloud.
const UndakitCloudProviderID = "undakit-cloud"

// UndakitCloudIssuerEnv names Undakit Cloud's OIDC issuer. When set, every tenant
// offers "Log in with Undakit Cloud" as soon as its client secret is stored at
// secret://auth/oidc/undakit-cloud/client-secret.
const UndakitCloudIssuerEnv = "UNDAKIT_CLOUD_OIDC_ISSUER"

type providerLister interface {
	providerReader
	List(ctx context.Context, site string) ([]OIDCProvider, error)
}

// siteProviders layers the built-in Undakit Cloud provider under a tenant's own
// provider rows. A stored "undakit-cloud" row always wins.
type siteProviders struct {
	rows        providerLister
	secrets     secretReader
	cloudIssuer string
	tenantID    string
}

func newSiteProviders(c *gin.Context, rows providerLister, secrets secretReader, cloudIssuer string) siteProviders {
	tenantID := strings.TrimSpace(c.GetString("site_id"))
	if tenantID == "" {
		tenantID = c.GetString("site_name")
	}
	return siteProviders{rows: rows, secrets: secrets, cloudIssuer: strings.TrimSpace(cloudIssuer), tenantID: tenantID}
}

// undakitCloud returns the built-in provider. Its client_id is the tenant's
// stable ID, as registered by Undakit Cloud, and it is enabled only once the
// client secret is stored.
func (p siteProviders) undakitCloud(site string) (OIDCProvider, bool) {
	if p.cloudIssuer == "" || p.tenantID == "" {
		return OIDCProvider{}, false
	}
	provider := OIDCProvider{
		ID: UndakitCloudProviderID, DisplayName: "Undakit Cloud", Issuer: p.cloudIssuer,
		ClientID: p.tenantID, Scopes: []string{"openid", "email"},
	}.Normalize()
	if secretValue, err := p.secrets.Get(site, provider.ClientSecretKey); err == nil && secretValue != "" {
		provider.Enabled = true
	}
	return provider, true
}

func (p siteProviders) Get(ctx context.Context, site, id string) (OIDCProvider, error) {
	provider, err := p.rows.Get(ctx, site, id)
	if errors.Is(err, ErrProviderNotFound) && id == UndakitCloudProviderID {
		if builtIn, ok := p.undakitCloud(site); ok {
			return builtIn, nil
		}
	}
	return provider, err
}

func (p siteProviders) List(ctx context.Context, site string) ([]OIDCProvider, error) {
	providers, err := p.rows.List(ctx, site)
	if err != nil {
		return nil, err
	}
	for _, provider := range providers {
		if provider.ID == UndakitCloudProviderID {
			return providers, nil
		}
	}
	if builtIn, ok := p.undakitCloud(site); ok {
		providers = append([]OIDCProvider{builtIn}, providers...)
	}
	return providers, nil
}

func undakitCloudIssuerFromEnv() string {
	return strings.TrimSpace(os.Getenv(UndakitCloudIssuerEnv))
}
