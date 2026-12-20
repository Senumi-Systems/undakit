package site

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// StartupConfig holds all configuration loaded from env vars at boot.
// Replaces scattered os.Getenv calls across multiple files.
type StartupConfig struct {
	// Required when DB_DSN is set.
	DBType string // UNDAKIT_DB_TYPE — "mysql" or "libsql"
	DBDSN  string // DB_DSN — full connection string

	// Console (super-admin).
	ConsoleEmail    string // CONSOLE_EMAIL — defaults to admin@undakit.local
	ConsolePassword string // CONSOLE_PASSWORD — defaults to undakit123

	// Server.
	HTTPPort  int    // UNDAKIT_HTTP_PORT — defaults to 8000
	ConfigDir string // UNDAKIT_CONFIG_DIR — defaults to "."
	LogLevel  string // UNDAKIT_LOG_LEVEL — defaults to "info"
	LogFormat string // UNDAKIT_LOG_FORMAT — defaults to "json"

	// Feature flags.
	AllowConsoleOnboarding bool // UNDAKIT_CONSOLE_ONBOARDING_ENABLED — defaults to false
}

// LoadStartupConfig reads all config from environment variables.
func LoadStartupConfig() *StartupConfig {
	c := &StartupConfig{
		DBType:                 os.Getenv("UNDAKIT_DB_TYPE"),
		DBDSN:                  os.Getenv("DB_DSN"),
		ConsoleEmail:           envOrDefault("CONSOLE_EMAIL", "admin@undakit.local"),
		ConsolePassword:        envOrDefault("CONSOLE_PASSWORD", "undakit123"),
		HTTPPort:               envIntOrDefault("UNDAKIT_HTTP_PORT", 8000),
		ConfigDir:              envOrDefault("UNDAKIT_CONFIG_DIR", "."),
		LogLevel:               envOrDefault("UNDAKIT_LOG_LEVEL", "info"),
		LogFormat:              envOrDefault("UNDAKIT_LOG_FORMAT", "json"),
		AllowConsoleOnboarding: envBoolOrDefault("UNDAKIT_CONSOLE_ONBOARDING_ENABLED", false),
	}
	return c
}

// Validate checks required fields and returns all errors at once. If DB_DSN is
// set, UNDAKIT_DB_TYPE must be a supported SQL dialect.
func (c *StartupConfig) Validate() error {
	var errs []string

	if c.DBDSN != "" {
		if c.DBType == "" {
			errs = append(errs, "UNDAKIT_DB_TYPE is required when DB_DSN is set (must be 'mysql', 'postgres', or 'libsql')")
		} else if c.DBType != "mysql" && c.DBType != "postgres" && c.DBType != "libsql" {
			errs = append(errs, fmt.Sprintf("UNDAKIT_DB_TYPE must be 'mysql', 'postgres', or 'libsql', got '%s'", c.DBType))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("configuration errors:\n  - %s", joinErr(errs, "\n  - "))
	}
	return nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOrDefault(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBoolOrDefault(key string, fallback bool) bool {
	if v := strings.TrimSpace(strings.ToLower(os.Getenv(key))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func joinErr(errs []string, sep string) string {
	r := ""
	for i, e := range errs {
		if i > 0 {
			r += sep
		}
		r += e
	}
	return r
}
