package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Shugur-Network/relay/internal/application"
	"github.com/Shugur-Network/relay/internal/config"
	"github.com/Shugur-Network/relay/internal/logger"
	"github.com/Shugur-Network/relay/internal/metrics"
	"go.uber.org/zap"

	"github.com/spf13/cobra"
)

// bootstrapLogger returns a logger for the config-loading phase, before
// config.yaml has been read and before the application logger is built.
//
// It deliberately writes to stderr only. config.Load needs a non-nil logger so
// it can report legacy environment variable names; the previous nil argument
// made that reporting unreachable. The file writer configured in config.yaml is
// set up later, when the application logger is initialised from the loaded
// config, so nothing is lost by starting with stderr here.
func bootstrapLogger() *zap.Logger {
	l, err := zap.NewDevelopment()
	if err != nil {
		return zap.NewNop()
	}
	return l
}

var (
	cfgFile string         // Path to custom config file (optional)
	cfg     *config.Config // Global reference to loaded configuration
)

// rootCmd defines the main command for relay.epochshield.com relay
var rootCmd = &cobra.Command{
	Use:   "relay",
	Short: "relay.epochshield.com is an open public Nostr relay server",
	Long:  `Open public Nostr relay infrastructure for portable identity, signed events, and resilient communication.`,
	Example: `
  relay start --db-host localhost --db-port 5432
  relay start --log-level debug --metrics-port 9090
  relay start --config /path/to/config.yaml`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Skip config loading for version command
		if cmd.Name() == "version" {
			return nil
		}

		// Load configuration.
		//
		// A real logger is required here, not optional: config.Load uses it to
		// report legacy SHUGUR_* variable names. Passing nil (as this did, with
		// the comment "avoid sync issues") made warnOnLegacyEnvironment return
		// immediately, so the deprecation warning was unreachable dead code --
		// measured on production, zero warnings across a restart that set
		// SHUGUR_DATABASE_URL. The warning is the whole point of a compatibility
		// alias: without it an operator has no signal to migrate.
		//
		// The logger is built from defaults at this stage; Load merges the file
		// and environment afterwards, so a logging.* override in config.yaml is
		// applied when the application logger is constructed later.
		var err error
		cfg, err = config.Load(cfgFile, bootstrapLogger())
		if err != nil {
			return fmt.Errorf("failed to load configuration: %v", err)
		}

		// Override config with command line flags if specified
		flags := cmd.Flags()
		if flags.Changed("relay-name") {
			cfg.Relay.Name, _ = flags.GetString("relay-name")
		}
		if flags.Changed("db-host") {
			cfg.Database.Server, _ = flags.GetString("db-host")
		}
		if flags.Changed("db-port") {
			cfg.Database.Port, _ = flags.GetInt("db-port")
		}
		if flags.Changed("metrics-port") {
			portStr, _ := flags.GetString("metrics-port")
			cfg.Metrics.Port, _ = strconv.Atoi(portStr)
		}

		return nil
	},
	Run: func(cmd *cobra.Command, args []string) {
		// Default behavior: show help when no subcommand is provided
		if err := cmd.Help(); err != nil {
			fmt.Fprintf(os.Stderr, "Error displaying help: %v\n", err)
		}
	},
}

// Execute runs the root command with the provided context
func Execute(ctx context.Context) {
	// crypto/rand is cryptographically secure and doesn't require seeding
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printWelcomeBanner() {
	fmt.Println("+------------------------------+")
	fmt.Println("|          RELAY.EPOCHSHIELD.COM           |")
	fmt.Println("+------------------------------+")
	fmt.Println("relay.epochshield.com relay - open public infrastructure for Nostr")
}

// init is automatically called before main(), sets up flags and loads config
func init() {
	// Add persistent flags (inherited by all subcommands)
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", "", "Path to custom config file (optional)")

	// CLI flags for relay configuration
	rootCmd.PersistentFlags().String("relay-name", "", "Name of the relay (max 30 chars)")
	rootCmd.PersistentFlags().String("db-host", "localhost", "PostgreSQL host")
	rootCmd.PersistentFlags().IntP("db-port", "", 5432, "PostgreSQL port")
	rootCmd.PersistentFlags().String("log-level", "info", "Logging level (debug, info, warn, error, fatal)")
	rootCmd.PersistentFlags().String("log-file", "", "Path to the log file")
	rootCmd.PersistentFlags().String("log-format", "text", "Log output format (text or json)")
	rootCmd.PersistentFlags().String("metrics-port", "8181", "Port for Prometheus metrics server")

	// A simple version subcommand
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the version number of relay.epochshield.com relay",
		Long:  "Print the version number of relay.epochshield.com relay along with build information",
		Run: func(cmd *cobra.Command, args []string) {
			// Check if detailed flag is provided
			if detailed, _ := cmd.Flags().GetBool("detailed"); detailed {
				fmt.Println(GetFullVersionInfo())
			} else {
				fmt.Println(GetVersionWithPrefix())
			}
		},
	})

	// Add detailed flag to version command
	versionCmd := rootCmd.Commands()[len(rootCmd.Commands())-1]
	versionCmd.Flags().BoolP("detailed", "d", false, "Show detailed version information")

	// Add start subcommand
	startCmd := &cobra.Command{
		Use:   "start",
		Short: "Start the relay.epochshield.com relay server",
		Long:  "Start the relay.epochshield.com relay server with the specified configuration",
		Run: func(cmd *cobra.Command, args []string) {
			printWelcomeBanner()

			cfgFile, _ = cmd.Flags().GetString("config")
			if cfgFile != "" {
				absPath, err := filepath.Abs(cfgFile)
				if err != nil {
					logger.Error("Failed to resolve absolute path for config", zap.Error(err))
					os.Exit(1)
				}
				cfgFile = absPath
			}
			logger.Info("Using config file", zap.String("config_file", cfgFile))

			// Use the context passed down from main.go
			ctx := cmd.Context()

			// Initialize metrics
			metrics.RegisterMetrics()

			// Start the metrics + pprof listener.
			//
			// METRICS_ENABLED and METRICS_PORT were parsed, validated and set in
			// every config file but nothing ever read them to start a server, so
			// the entire Prometheus surface was unreachable in production and
			// port 2112 was closed. Starting it here also makes /debug/pprof
			// available, which is the only way to answer "what is holding this
			// much heap" on a live process — the question that could not be
			// answered during the 2026-10-02 outage.
			//
			// Bound to loopback deliberately: pprof exposes heap contents and
			// goroutine stacks. Caddy publishes 443/80 only, so this stays
			// host-local unless someone explicitly proxies it.
			//
			// Started after RegisterMetrics so the first scrape is not empty,
			// and it returns immediately so it cannot delay the relay listener.
			if cfg.Metrics.Enabled {
				metrics.StartMetricsServer("127.0.0.1", cfg.Metrics.Port)
			} else {
				logger.Info("Metrics server disabled by configuration")
			}

			// Initialize the application/relay
			logger.Info("Starting relay...")
			app, err := application.New(ctx, cfg, nil)
			if err != nil {
				logger.Error("Failed to initialize the relay", zap.Error(err))
				os.Exit(1)
			}

			// Set up graceful shutdown handling
			go func() {
				<-ctx.Done() // Wait for cancellation signal
				logger.Info("Shutdown signal received, initiating graceful shutdown...")
				// Stop the metrics listener before tearing down the app, so a
				// scrape in flight does not observe a half-torn-down process.
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				if err := metrics.StopMetricsServer(shutdownCtx); err != nil {
					logger.Warn("Metrics server did not shut down cleanly", zap.Error(err))
				}
				cancel()
				app.Shutdown() // Call the enhanced shutdown method
			}()

			// Start the relay
			if err := app.Start(ctx); err != nil {
				logger.Error("Failed to start the relay", zap.Error(err))
				os.Exit(1)
			}

			logger.Info("relay.epochshield.com relay started successfully!")
		},
	}

	rootCmd.AddCommand(startCmd)
}
