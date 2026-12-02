package config

import (
	"testing"

	"github.com/spf13/viper"
)

func TestBindEnvironmentNamesUsesCanonicalName(t *testing.T) {
	t.Setenv("NOSTR_RELAY_NAME", "canonical-relay")

	v := viper.New()
	v.SetDefault("relay.name", "default-relay")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.name"); got != "canonical-relay" {
		t.Fatalf("relay.name = %q, want canonical NOSTR value", got)
	}
}

// TestBindEnvironmentNamesIgnoresLegacyName pins the removal of the SHUGUR_*
// fallback (#111). A legacy-only environment must fall back to the default, not
// be silently honoured: re-adding the alias re-opens a migration window that
// was explicitly closed.
func TestBindEnvironmentNamesIgnoresLegacyName(t *testing.T) {
	t.Setenv("SHUGUR_RELAY_NAME", "legacy-relay")

	v := viper.New()
	v.SetDefault("relay.name", "default-relay")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.name"); got != "default-relay" {
		t.Fatalf("relay.name = %q, want default; legacy SHUGUR_ name must be ignored", got)
	}
}

func TestBindEnvironmentNamesSupportsCanonicalFlatInstallerVariables(t *testing.T) {
	t.Setenv("NOSTR_WS_ADDR", ":8188")

	v := viper.New()
	v.SetDefault("relay.ws_addr", ":8080")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.ws_addr"); got != ":8188" {
		t.Fatalf("relay.ws_addr = %q, want canonical flat alias value", got)
	}
}

func TestBindEnvironmentNamesIgnoresLegacyFlatAlias(t *testing.T) {
	t.Setenv("SHUGUR_WS_ADDR", ":8188")

	v := viper.New()
	v.SetDefault("relay.ws_addr", ":8080")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.ws_addr"); got != ":8080" {
		t.Fatalf("relay.ws_addr = %q, want default; legacy flat alias must be ignored", got)
	}
}
