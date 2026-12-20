package envcompat

import (
	"log/slog"
	"os"
	"strings"
)

// IntegrationTokenEnv names the one secret Cloud and the Engine share. Cloud
// sends it to the Engine (management API, channel credentials, runtime reload)
// and the Engine sends it to Cloud (pack downloads, sign-in handoff, AI gateway,
// analytics events). Set UNDAKIT_INTEGRATION_TOKEN in both processes.
const IntegrationTokenEnv = "UNDAKIT_INTEGRATION_TOKEN"

// retiredIntegrationTokenEnvs were separate secrets before IntegrationTokenEnv
// replaced them. They are no longer read.
var retiredIntegrationTokenEnvs = []string{
	"UNDAKIT_ENGINE_MANAGEMENT_TOKEN",
	"UNDAKIT_ENGINE_MANAGEMENT_ARTIFACT_TOKEN",
	"UNDAKIT_ENGINE_PROVISIONING_TOKEN",
	"UNDAKIT_ENGINE_CLOUD_IDENTITY_TOKEN",
	"UNDAKIT_RELOAD_TOKEN",
	"UNDAKIT_CLOUD_AI_GATEWAY_TOKEN",
	"UNDAKIT_CLOUD_EVENTS_TOKEN",
}

// IntegrationToken returns the shared Cloud and Engine secret, or "".
func IntegrationToken() string {
	return strings.TrimSpace(os.Getenv(IntegrationTokenEnv))
}

// WarnRetiredTokens logs names of old split token variables that are still set.
// It never reads or logs their values.
func WarnRetiredTokens(log *slog.Logger) {
	warnRetiredTokens(log, os.Getenv)
}

// retiredTokensSet lists the retired token names that are still set, so the
// operator can remove them. It never returns values.
func retiredTokensSet(lookup func(string) string) []string {
	var set []string
	for _, name := range retiredIntegrationTokenEnvs {
		if strings.TrimSpace(lookup(name)) != "" {
			set = append(set, name)
		}
	}
	return set
}

func warnRetiredTokens(log *slog.Logger, lookup func(string) string) {
	if set := retiredTokensSet(lookup); len(set) > 0 && log != nil {
		log.Warn("these token variables are no longer read; set "+IntegrationTokenEnv+" once instead and remove them", "variables", set)
	}
}
