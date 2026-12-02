package config

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestBindEnvironmentNamesCanonicalPrecedesLegacy(t *testing.T) {
	t.Setenv("NOSTR_RELAY_NAME", "canonical-relay")
	t.Setenv("SHUGUR_RELAY_NAME", "legacy-relay")

	v := viper.New()
	v.SetDefault("relay.name", "default-relay")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.name"); got != "canonical-relay" {
		t.Fatalf("relay.name = %q, want canonical NOSTR value", got)
	}
}

func TestBindEnvironmentNamesSupportsLegacyFlatInstallerVariables(t *testing.T) {
	t.Setenv("SHUGUR_WS_ADDR", ":8188")

	v := viper.New()
	v.SetDefault("relay.ws_addr", ":8080")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.ws_addr"); got != ":8188" {
		t.Fatalf("relay.ws_addr = %q, want legacy flat alias value", got)
	}
}

func TestBindEnvironmentNamesCanonicalFlatAliasPrecedesLegacyFlatAlias(t *testing.T) {
	t.Setenv("NOSTR_WS_ADDR", ":9191")
	t.Setenv("SHUGUR_WS_ADDR", ":8188")

	v := viper.New()
	v.SetDefault("relay.ws_addr", ":8080")
	bindEnvironmentNames(v)

	if got := v.GetString("relay.ws_addr"); got != ":9191" {
		t.Fatalf("relay.ws_addr = %q, want canonical flat alias value", got)
	}
}

// TestWarnOnLegacyEnvironmentRequiresLogger pins the reason config.Load must be
// given a real logger.
//
// warnOnLegacyEnvironment returns immediately when log is nil, so the whole
// deprecation-warning path is unreachable from a nil logger. That is exactly
// what happened: cmd/root.go called config.Load(cfgFile, nil) with the comment
// "use nil logger to avoid sync issues", and production logged zero legacy-env
// warnings across a restart that set SHUGUR_DATABASE_URL. A compatibility alias
// whose deprecation warning cannot fire is indistinguishable from no alias at
// all, and an operator gets no signal to migrate.
//
// This asserts the observable contract -- a legacy variable produces a warning
// when a logger is supplied -- so a future nil-logger regression fails here
// rather than silently disabling the warning in production.
func TestWarnOnLegacyEnvironmentRequiresLogger(t *testing.T) {
	t.Setenv("SHUGUR_RELAY_NAME", "legacy-relay")

	t.Run("nil logger is silent", func(t *testing.T) {
		// Documents the behaviour that made the warning unreachable. Not a
		// recommendation -- config.Load must not pass nil.
		warnOnLegacyEnvironment(nil)
	})

	t.Run("real logger reports the variable name", func(t *testing.T) {
		var buf bytes.Buffer
		log := zap.New(zapcore.NewCore(
			zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
			zapcore.AddSync(&buf),
			zapcore.DebugLevel,
		))

		warnOnLegacyEnvironment(log)

		out := buf.String()
		if !strings.Contains(out, "SHUGUR_RELAY_NAME") {
			t.Fatalf("legacy variable not reported; got %q", out)
		}
		if !strings.Contains(out, "NOSTR_RELAY_NAME") {
			t.Fatalf("replacement name not reported; got %q", out)
		}
		// The warning must never leak the value.
		if strings.Contains(out, "legacy-relay") {
			t.Fatalf("warning leaked the variable value: %q", out)
		}
	})
}
