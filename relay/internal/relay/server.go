package relay

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Shugur-Network/relay/internal/config"
	"github.com/Shugur-Network/relay/internal/constants"
	"github.com/Shugur-Network/relay/internal/domain"
	"github.com/Shugur-Network/relay/internal/health"
	"github.com/Shugur-Network/relay/internal/logger"
	"github.com/Shugur-Network/relay/internal/metrics"
	"github.com/Shugur-Network/relay/internal/relay/nips"
	"github.com/Shugur-Network/relay/internal/storage"
	"github.com/Shugur-Network/relay/internal/web"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// wsBufferSize returns a per-connection WebSocket buffer size that is safe to
// hand to gorilla/websocket.
//
// RelayConfig.SendBufferSize is validated at load time to be a power of two in
// [1KB, 1MB], so in practice this is a passthrough. The clamping exists so a
// caller that constructs a RelayConfig directly (tests, embedded use) cannot
// reintroduce the OOM this guards against:
//
//   - <= 0 means "let gorilla choose", which is the safe default.
//   - above maxWSBufferSize would just relocate the memory pressure, so clamp.
func wsBufferSize(configured int) int {
	const maxWSBufferSize = 64 * 1024
	if configured <= 0 {
		return 0
	}
	if configured > maxWSBufferSize {
		return maxWSBufferSize
	}
	return configured
}

// Server holds references to the relay configuration and node logic.
type Server struct {
	cfg           config.RelayConfig
	fullCfg       *config.Config
	node          domain.NodeInterface
	webHandler    *web.Handler
	healthChecker *health.HealthChecker
}

// NewServer constructs a new Server with the given RelayConfig and NodeInterface.
func NewServer(relayCfg config.RelayConfig, node domain.NodeInterface, fullCfg *config.Config) *Server {
	webHandler := web.NewHandler(fullCfg, logger.New("web"), node)

	// Create adapters for health checker
	dbAdapter := &dbHealthAdapter{db: node.DB()}
	nodeAdapter := &nodeHealthAdapter{node: node}

	// Create health checker
	healthChecker := health.NewHealthChecker(
		dbAdapter,
		nodeAdapter,
		fullCfg,
		logger.New("health"),
		config.Version,
	)

	// Initialize NIP-29 group store
	InitGroupStore(fullCfg)

	return &Server{
		cfg:           relayCfg,
		fullCfg:       fullCfg,
		node:          node,
		webHandler:    webHandler,
		healthChecker: healthChecker,
	}
}

// ListenAndServe starts your WebSocket relay server and serves NIP-11 on normal HTTP requests.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	// Ensure the event_kind_stats aggregate table exists, migrate it away from
	// the legacy materialized view if needed, then start the background
	// goroutine that keeps it (and the in-memory cache) fresh.
	// See https://github.com/psam21/ns/issues/100.
	//
	// Ordering matters: the migration must run before Ensure, because Ensure
	// creates a TABLE only if the name is free, and the migration needs the
	// view to still be there to detect.
	if db := s.node.DB(); db != nil {
		// The migration does a one-time full aggregate over `events`. Measured
		// at ~40s on the production dataset (1.2M rows), so it gets a longer
		// budget than the routine ensure. It is a no-op on every boot after the
		// first, and it runs before the listener binds, so give it room rather
		// than risk a half-migrated table on a tight timeout.
		migrateCtx, cancelMigrate := context.WithTimeout(ctx, 5*time.Minute)
		if err := db.MigrateEventKindStatsViewToTable(migrateCtx); err != nil {
			logger.Warn("event_kind_stats migration failed; dashboard will use the full-refresh path", zap.Error(err))
		}
		cancelMigrate()

		ensureCtx, cancelEnsure := context.WithTimeout(ctx, 30*time.Second)
		if err := db.EnsureEventKindStatsMV(ensureCtx); err != nil {
			logger.Warn("Failed to ensure event_kind_stats table; dashboard will fall back to legacy aggregation", zap.Error(err))
		}
		cancelEnsure()
		s.webHandler.StartEventKindStatsRefresher(ctx)
	}

	// WebSocket origin allow-list.
	//
	// A Nostr relay is a public, unauthenticated, read-and-write endpoint for
	// public events. It has no session, no cookie, and no privileged action
	// that a browser-origin check would protect — so unlike an application
	// server, there is nothing for the check to defend here. Defaulting to
	// same-host-only means a browser client served from ANY other domain gets
	// 403, which silently excludes every web Nostr client: marmots-web-chat,
	// WhiteNoise Web, and any hosted app that just wants a relay.
	//
	// Measured consequence before this change (relay.epochshield.com, 2026-09-26): 121
	// handshake rejections in a single interop run, while the relay was
	// healthy (ws=101, 313MB against a 768M MemoryHigh). MWC — a browser app
	// on localhost:5200 — could not connect at all, and its failures surfaced
	// as message timeouts three layers away.
	//
	// Explicitly empty AllowedOrigins now means "accept any origin", matching
	// the existing DashboardAllowedHosts convention in config/relay.go, where
	// empty already means "any host is allowed". Operators who want a
	// restrictive posture can enumerate origins in config; the safe default
	// for a public relay is to accept connections from anywhere.
	allowedOrigins := map[string]struct{}{}
	forbidForeignOrigins := false
	if s.fullCfg != nil {
		for _, o := range s.fullCfg.Relay.AllowedOrigins {
			if o = strings.ToLower(strings.TrimSpace(o)); o != "" {
				allowedOrigins[o] = struct{}{}
			}
		}
		if s.fullCfg.Relay.PublicURL != "" {
			if u, err := url.Parse(s.fullCfg.Relay.PublicURL); err == nil {
				host := strings.ToLower(u.Host)
				allowedOrigins[host] = struct{}{}
				allowedOrigins["https://"+host] = struct{}{}
				allowedOrigins["wss://"+host] = struct{}{}
			}
		}
		// Only enforce the list when the operator actually configured one.
		forbidForeignOrigins = len(s.fullCfg.Relay.AllowedOrigins) > 0
	}
	upgrader := websocket.Upgrader{
		// Honour the configured SEND_BUFFER_SIZE instead of hardcoding 1MB.
		//
		// gorilla/websocket keeps one read and one write buffer per connection
		// for the connection's lifetime. At the 1MB literal that was ~2MB of
		// resident memory per client, which is what OOM-killed this service 52
		// times in 7 days on a 1.8GB host: 95 live connections is ~190MB of
		// pure buffer before stacks, the event cache, or GC headroom. The
		// cgroup hit `memory.pressure full avg10=77.49` and the accept loop
		// stopped draining, so the port stayed bound while nothing was served
		// — systemd still reported `active (running)`.
		//
		// SEND_BUFFER_SIZE was already parsed, validated (power-of-two) and
		// defaulted; it was simply never read. On the live host it is 4096.
		// Applying it to both buffers makes the setting real, and the O(n)
		// per-connection cost small enough that MAX_CONNECTIONS is reachable
		// before the memory limit.
		//
		// Guard against a zero or absurd value: 0 lets gorilla pick its own
		// default, and an out-of-range value would just move the OOM.
		ReadBufferSize:  wsBufferSize(s.cfg.SendBufferSize),
		WriteBufferSize: wsBufferSize(s.cfg.SendBufferSize),
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				// Non-browser clients do not send Origin; allow.
				return true
			}
			if !forbidForeignOrigins {
				return true
			}
			u, err := url.Parse(origin)
			if err != nil {
				return false
			}
			if _, ok := allowedOrigins[strings.ToLower(u.Host)]; ok {
				return true
			}
			// Also accept same-host Origin (e.g. dashboard upgrade).
			return strings.EqualFold(u.Host, r.Host)
		},
		EnableCompression: true,
		HandshakeTimeout:  10 * time.Second,
	}

	// Start background task to clean expired bans
	go cleanExpiredBans()

	// Root handler
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Track request metrics
		metrics.HTTPRequests.Inc()
		start := time.Now()
		defer func() {
			metrics.HTTPRequestDuration.Observe(time.Since(start).Seconds())
		}()

		if isWebSocketRequest(r) {
			// Handle as relay WebSocket connection
			handleWebSocketConnection(ctx, w, r, upgrader, s.node, s.cfg)
		} else if r.Header.Get("Content-Type") == "application/nostr+json+rpc" {
			// NIP-86: Relay Management API (JSON-RPC)
			s.handleManagementAPI(w, r)
		} else {
			// Handle HTTP requests with input validation
			switch {
			case r.URL.Path == "/" && r.Header.Get("Accept") != "application/nostr+json":
				// Serve dashboard for browser requests with validation
				web.SecureValidatedHandlerFunc(s.webHandler.HandleDashboard)(w, r)
			case r.Header.Get("Accept") == "application/nostr+json":
				// Apply security headers for API endpoints
				apiHeaders := web.APISecurityHeaders()
				apiHeaders.Apply(w)
				// Serve NIP-11 metadata for Nostr clients
				metadata := constants.DefaultRelayMetadata(s.fullCfg)
				nips.ServeRelayMetadata(w, metadata)
			case strings.HasPrefix(r.URL.Path, "/static/"):
				// Serve static files with validation
				web.SecureValidatedHandlerFunc(s.webHandler.HandleStatic)(w, r)
			case r.URL.Path == "/api/info":
				// Apply security headers for API endpoints
				apiHeaders := web.APISecurityHeaders()
				apiHeaders.Apply(w)
				// Serve relay info API with validation
				web.ValidatedHandlerFunc(web.APIInputValidation(), func(w http.ResponseWriter, r *http.Request) {
					metadata := constants.DefaultRelayMetadata(s.fullCfg)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Access-Control-Allow-Origin", "*")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
					nips.ServeRelayMetadata(w, metadata)
				})(w, r)
			case r.URL.Path == "/api/stats":
				// Serve relay statistics API with validation
				web.SecureValidatedAPIHandlerFunc(s.webHandler.HandleStatsAPI)(w, r)
			case r.URL.Path == "/api/metrics":
				// Serve real-time metrics API with validation
				web.SecureValidatedAPIHandlerFunc(s.webHandler.HandleMetricsAPI)(w, r)
			case r.URL.Path == "/api/events":
				// Serve cached event breakdown API with validation
				web.SecureValidatedAPIHandlerFunc(s.webHandler.HandleEventsAPI)(w, r)

			case r.URL.Path == "/api/cluster":
				// Serve cluster information API with validation
				web.SecureValidatedAPIHandlerFunc(s.webHandler.HandleClusterAPI)(w, r)
			case r.URL.Path == "/events":
				// Serve events breakdown page with validation
				web.SecureValidatedHandlerFunc(s.webHandler.HandleEvents)(w, r)
			case r.URL.Path == "/health":
				// Serve health check endpoint - no validation needed for basic health checks
				s.healthChecker.HandleHealth(w, r)
			default:
				// Log invalid requests for security monitoring
				logger.Warn("Invalid request path",
					zap.String("path", r.URL.Path),
					zap.String("client_ip", r.RemoteAddr),
					zap.String("user_agent", r.Header.Get("User-Agent")))
				http.NotFound(w, r)
			}
		}
	})

	// These are deliberately literal rather than read from RelayConfig, and the
	// reason is worth stating because it is a trap:
	//
	//   - RelayConfig.WriteTimeout is parsed, validated and defaulted, and then
	//     never read anywhere in the tree. That is the same dead-config defect
	//     that SEND_BUFFER_SIZE had before commit 4da537e. A grep for
	//     WriteTimeout shows only the struct tag, the config files and the
	//     literal 15s below.
	//   - It cannot simply be wired up here. gorilla/websocket calls
	//     netConn.SetDeadline(time.Time{}) immediately after Hijack()
	//     (websocket@v1.5.3/server.go:251), so the HTTP server's read/write
	//     deadlines never apply to an upgraded WebSocket connection. Binding
	//     the value to http.Server.WriteTimeout would therefore make the
	//     setting look live while changing nothing observable for the relay's
	//     actual traffic, which is worse than leaving it obviously unused.
	//
	// So: HTTP values stay hardcoded. ReadTimeout is 15s and WriteTimeout is
	// 30s, deliberately asymmetric, because the dashboard aggregation queries
	// (full-table scans over events) are read-heavy: a response that starts
	// promptly can legitimately take longer to finish than a request takes to
	// arrive. At 15s/15s a slow aggregation was cut off mid-response, which the
	// dashboard renders as an empty panel rather than as an error. IdleTimeout
	// is 60s so keep-alive connections are reclaimed rather than accumulating.
	//
	// Keep these non-zero. A zero timeout in Go means *no deadline at all*, not
	// "no limit on duration" — it is a silent permanent hang, which is exactly
	// the failure mode the whole service is currently exhibiting.
	httpSrv := &http.Server{
		Addr:         addr,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown when context is canceled
	go func() {
		<-ctx.Done()
		logger.Info("Shutting down WebSocket server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	logger.Info("Relay WebSocket server listening", zap.String("address", addr))
	return httpSrv.ListenAndServe()
}

// isWebSocketRequest checks if the request is a WebSocket upgrade request
func isWebSocketRequest(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") &&
		strings.ToLower(r.Header.Get("Upgrade")) == "websocket"
}

// dbHealthAdapter adapts storage.DB to health.DatabaseInterface
type dbHealthAdapter struct {
	db *storage.DB
}

func (d *dbHealthAdapter) Ping() error {
	return d.db.Ping()
}

func (d *dbHealthAdapter) Stats() health.DatabaseStats {
	stats := d.db.Stats()
	return health.DatabaseStats{
		OpenConnections:    stats.OpenConnections,
		InUse:              stats.InUse,
		Idle:               stats.Idle,
		MaxOpenConnections: stats.MaxOpenConnections,
		MaxIdleConnections: stats.MaxIdleConnections,
	}
}

func (d *dbHealthAdapter) GetClusterHealth(ctx context.Context) (map[string]interface{}, error) {
	return d.db.GetClusterHealth(ctx)
}

// nodeHealthAdapter adapts domain.NodeInterface to health.NodeInterface
type nodeHealthAdapter struct {
	node domain.NodeInterface
}

func (n *nodeHealthAdapter) GetConnectionCount() int {
	return n.node.GetConnectionCount()
}

func (n *nodeHealthAdapter) GetStartTime() time.Time {
	return n.node.GetStartTime()
}
