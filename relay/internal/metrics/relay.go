package metrics

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// SlidingWindow represents a simple sliding window for rate calculations
type SlidingWindow struct {
	mu      sync.RWMutex
	events  []int64 // timestamps of events
	window  time.Duration
	maxSize int
}

// NewSlidingWindow creates a new sliding window
func NewSlidingWindow(window time.Duration, maxSize int) *SlidingWindow {
	return &SlidingWindow{
		events:  make([]int64, 0, maxSize),
		window:  window,
		maxSize: maxSize,
	}
}

// Add adds an event timestamp to the window
func (sw *SlidingWindow) Add(timestamp int64) {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	// Add new timestamp
	sw.events = append(sw.events, timestamp)

	// Remove old events outside the window
	now := time.Now().Unix()
	cutoff := now - int64(sw.window.Seconds())

	// Find first event within window
	i := 0
	for i < len(sw.events) && sw.events[i] < cutoff {
		i++
	}

	// Keep only events within window
	if i > 0 {
		sw.events = sw.events[i:]
	}

	// Limit size if needed
	if len(sw.events) > sw.maxSize {
		sw.events = sw.events[len(sw.events)-sw.maxSize:]
	}
}

// Rate returns the current rate (events per second)
func (sw *SlidingWindow) Rate() float64 {
	sw.mu.RLock()
	defer sw.mu.RUnlock()

	if len(sw.events) == 0 {
		return 0
	}

	now := time.Now().Unix()
	cutoff := now - int64(sw.window.Seconds())

	// Count events within the window
	count := 0
	for _, timestamp := range sw.events {
		if timestamp >= cutoff {
			count++
		}
	}

	if count == 0 {
		return 0
	}

	return float64(count) / sw.window.Seconds()
}

// Global sliding windows for rate calculations
var (
	eventWindow      = NewSlidingWindow(60*time.Second, 10000) // 1 minute window, max 10k events
	connectionWindow = NewSlidingWindow(60*time.Second, 1000)  // 1 minute window, max 1k connections
)

// Global counters for dashboard display (since prometheus metrics can't be read directly)
var (
	messagesProcessedCount       int64
	activeConnectionsCount       int64
	totalConnectionsCount        int64
	messagesSentCount            int64
	activeSubscrCount            int64
	lastEventTimestamp           int64
	lastConnTimestamp            int64
	responseTimeSum              int64
	responseTimeCount            int64
	errorCount                   int64
	storedEventsCount            int64
	storedEventsCountReady       int32
	storedEventsCountUpdatedUnix int64
)

// SetStoredEventsCount records the database-backed count of persisted non-ephemeral events.
// The readiness bit is separate because zero is a valid, truthful count.
func SetStoredEventsCount(count int64) {
	if count < 0 {
		count = 0
	}
	EventsStored.Set(float64(count))
	atomic.StoreInt64(&storedEventsCount, count)
	atomic.StoreInt64(&storedEventsCountUpdatedUnix, time.Now().Unix())
	atomic.StoreInt32(&storedEventsCountReady, 1)
}

// GetStoredEventsCount returns the latest database-backed persisted-event count.
func GetStoredEventsCount() int64 {
	return atomic.LoadInt64(&storedEventsCount)
}

// StoredEventsCountReady reports whether a successful database count has initialized the value.
func StoredEventsCountReady() bool {
	return atomic.LoadInt32(&storedEventsCountReady) == 1
}

// IncrementStoredEvents increments the persisted-event count after a successful insert.
func IncrementStoredEvents() {
	EventsStored.Inc()
	atomic.AddInt64(&storedEventsCount, 1)
	atomic.StoreInt64(&storedEventsCountUpdatedUnix, time.Now().Unix())
}

// GetStoredEventsCountUpdatedAt returns when the stored-event count was last established or changed.
func GetStoredEventsCountUpdatedAt() time.Time {
	updatedUnix := atomic.LoadInt64(&storedEventsCountUpdatedUnix)
	if updatedUnix == 0 {
		return time.Time{}
	}
	return time.Unix(updatedUnix, 0).UTC()
}

// GetMessagesProcessedCount returns the current count of processed messages since start
func GetMessagesProcessedCount() int64 {
	return atomic.LoadInt64(&messagesProcessedCount)
}

// IncrementMessagesProcessed increments both the prometheus counter and our local counter
func IncrementMessagesProcessed() {
	MessagesReceived.Inc()
	atomic.AddInt64(&messagesProcessedCount, 1)
	now := time.Now().Unix()
	atomic.StoreInt64(&lastEventTimestamp, now)
	eventWindow.Add(now)
}

// GetActiveConnectionsCount returns the current number of active WebSocket connections
func GetActiveConnectionsCount() int64 {
	return atomic.LoadInt64(&activeConnectionsCount)
}

// IncrementActiveConnections increments both the prometheus gauge and our local counter
func IncrementActiveConnections() {
	ActiveConnections.Inc()
	atomic.AddInt64(&activeConnectionsCount, 1)
	atomic.AddInt64(&totalConnectionsCount, 1)
	now := time.Now().Unix()
	atomic.StoreInt64(&lastConnTimestamp, now)
	connectionWindow.Add(now)
}

// DecrementActiveConnections decrements both the prometheus gauge and our local
// counter. The local counter is floored at 0 via a CAS loop so a future
// caller that decrements without a matching increment cannot drive the
// value negative (issue #99). The Prometheus gauge is left at the raw
// value because Prometheus collectors can represent a negative gauge
// meaningfully and the dashboard reads the local counter.
func DecrementActiveConnections() {
	for {
		cur := atomic.LoadInt64(&activeConnectionsCount)
		if cur <= 0 {
			// Floor reached. Still mirror the no-op to the gauge so a
			// negative gauge value is not retained after the relay
			// restarts; the prom gauge is process-local so it is reset
			// to its zero default on every restart anyway.
			ActiveConnections.Set(0)
			return
		}
		if atomic.CompareAndSwapInt64(&activeConnectionsCount, cur, cur-1) {
			ActiveConnections.Dec()
			return
		}
	}
}

// GetTotalConnectionsCount returns the cumulative number of connections since start
func GetTotalConnectionsCount() int64 {
	return atomic.LoadInt64(&totalConnectionsCount)
}

// GetMessagesSentCount returns the current count of sent messages
func GetMessagesSentCount() int64 {
	return atomic.LoadInt64(&messagesSentCount)
}

// IncrementMessagesSent increments the sent messages counter
func IncrementMessagesSent() {
	MessagesSent.Inc()
	atomic.AddInt64(&messagesSentCount, 1)
}

// GetActiveSubscriptionsCount returns the current number of active subscriptions
func GetActiveSubscriptionsCount() int64 {
	return atomic.LoadInt64(&activeSubscrCount)
}

// IncrementActiveSubscriptions increments the active subscriptions counter
func IncrementActiveSubscriptions() {
	ActiveSubscriptions.Inc()
	atomic.AddInt64(&activeSubscrCount, 1)
}

// DecrementActiveSubscriptions decrements the active subscriptions counter
func DecrementActiveSubscriptions() {
	ActiveSubscriptions.Dec()
	atomic.AddInt64(&activeSubscrCount, -1)
}

// AddResponseTime adds a response time measurement
func AddResponseTime(responseTimeMs float64) {
	atomic.AddInt64(&responseTimeSum, int64(responseTimeMs))
	atomic.AddInt64(&responseTimeCount, 1)
}

// GetAverageResponseTime returns the average response time in milliseconds
func GetAverageResponseTime() float64 {
	sum := atomic.LoadInt64(&responseTimeSum)
	count := atomic.LoadInt64(&responseTimeCount)
	if count == 0 {
		return 0
	}
	return float64(sum) / float64(count)
}

// IncrementErrorCount increments the error counter
func IncrementErrorCount() {
	atomic.AddInt64(&errorCount, 1)
}

// GetErrorCount returns the current error count
func GetErrorCount() int64 {
	return atomic.LoadInt64(&errorCount)
}

// GetEventsPerSecond calculates events per second using a sliding window
func GetEventsPerSecond() float64 {
	return eventWindow.Rate()
}

// GetConnectionsPerSecond calculates new connections per second using a sliding window
func GetConnectionsPerSecond() float64 {
	return connectionWindow.Rate()
}

// GetErrorRate calculates the error rate as a percentage
func GetErrorRate() float64 {
	errors := atomic.LoadInt64(&errorCount)
	messages := atomic.LoadInt64(&messagesProcessedCount)
	if messages == 0 {
		return 0
	}
	return (float64(errors) / float64(messages)) * 100
}

// SyncActiveConnectionsCount synchronizes the internal counter with the actual count
// This helps prevent drift between the metrics counter and reality
func SyncActiveConnectionsCount(actualCount int64) {
	currentCount := atomic.LoadInt64(&activeConnectionsCount)
	if currentCount != actualCount {
		// Update our internal counter to match reality
		atomic.StoreInt64(&activeConnectionsCount, actualCount)

		// Update prometheus gauge as well
		ActiveConnections.Set(float64(actualCount))
	}
} // Metrics for tracking relay performance and usage
var (
	// Connection metrics
	ActiveConnections = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "nostr_relay_active_connections",
		Help: "The number of active WebSocket connections",
	})

	ActiveSubscriptions = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "nostr_relay_active_subscriptions",
		Help: "The number of active subscriptions",
	})

	// Message metrics
	MessagesReceived = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nostr_relay_messages_received_total",
		Help: "The total number of messages received",
	})

	MessagesSent = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nostr_relay_messages_sent_total",
		Help: "The total number of messages sent",
	})

	MessageSizeBytes = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "nostr_relay_message_size_bytes",
		Help:    "Size of received messages in bytes",
		Buckets: prometheus.ExponentialBuckets(10, 10, 6), // 10, 100, 1000, ..., 1000000
	})

	MessageSizeBytesSent = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "nostr_relay_message_size_bytes_sent",
		Help:    "Size of sent messages in bytes",
		Buckets: prometheus.ExponentialBuckets(10, 10, 6), // 10, 100, 1000, ..., 1000000
	})

	// Command metrics
	CommandsReceived = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_commands_received_total",
		Help: "The total number of commands received by type",
	}, []string{"type"}) // "EVENT", "REQ", "CLOSE", etc.

	// RateLimited counts commands dropped by a rate limiter, by command type.
	//
	// A non-zero value here is the only externally visible signal that the
	// limiters are actually engaging. When MAX_REQUESTS_PER_SECOND was
	// configured but unread, this metric did not exist and there was no way to
	// tell "no one is exceeding the limit" from "the limit does not exist".
	RateLimited = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_rate_limited_total",
		Help: "Commands dropped because the client exceeded a rate limit",
	}, []string{"type"})

	CommandProcessingDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "nostr_relay_command_processing_duration_seconds",
		Help:    "Time to process different command types",
		Buckets: prometheus.ExponentialBuckets(0.001, 10, 5), // 0.001, 0.01, 0.1, 1, 10
	}, []string{"type"})

	// Event metrics
	EventsProcessed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_events_processed_total",
		Help: "The total number of events processed by kind",
	}, []string{"kind"})

	EventsStored = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "nostr_relay_events_stored",
		Help: "The total number of events currently stored in the database",
	})

	DuplicateEvents = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nostr_relay_duplicate_events_total",
		Help: "The total number of duplicate events received",
	})

	EventsBanned = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nostr_relay_events_banned_total",
		Help: "The total number of events rejected because their ID was on the NIP-86 ban list",
	})

	EventsDropped = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_events_dropped_total",
		Help: "The total number of events dropped due to admission-control pressure",
	}, []string{"reason"})

	// ValidationWarnings counts events that violate a NIP requirement this
	// relay has chosen to warn about rather than reject.
	//
	// It exists so a warn-first rollout is observable. A warning that nothing
	// counts is indistinguishable from a validator that is not running, which
	// is the same failure mode as a limit that validates but is never read.
	// The label is the NIP identifier so an operator can see which rule is
	// firing before deciding to enforce it.
	ValidationWarnings = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_validation_warnings_total",
		Help: "The total number of events that violated a NIP requirement currently in warn-first mode",
	}, []string{"nip"})

	// HTTP metrics
	HTTPRequests = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nostr_relay_http_requests_total",
		Help: "The total number of HTTP requests",
	})

	HTTPRequestDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "nostr_relay_http_request_duration_seconds",
		Help:    "HTTP request duration in seconds",
		Buckets: prometheus.ExponentialBuckets(0.01, 10, 5), // 0.01, 0.1, 1, 10, 100
	})

	// Error metrics
	ErrorsCount = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_errors_total",
		Help: "The total number of errors by type",
	}, []string{"type"}) // "validation", "database", "websocket", etc.

	// Database metrics
	DBConnections = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_db_connections_total",
		Help: "Total number of database connections by status",
	}, []string{"status"}) // "success", "failure", "closed"

	DBErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_db_errors_total",
		Help: "Total number of database errors by type",
	}, []string{"error_type"})

	DBOperations = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nostr_relay_db_operations_total",
		Help: "Total number of database operations by type",
	}, []string{"operation"})
)

// RegisterMetrics ensures all metrics are registered with Prometheus
func RegisterMetrics() {
	// Pre-register common command types
	commandTypes := []string{"EVENT", "REQ", "CLOSE", "COUNT"}
	for _, cmdType := range commandTypes {
		CommandsReceived.WithLabelValues(cmdType)
		CommandProcessingDuration.WithLabelValues(cmdType)
	}

	// Pre-register common event kinds
	eventKinds := []string{"0", "1", "2", "3", "4", "5", "7", "40", "41", "1059"}
	for _, kind := range eventKinds {
		EventsProcessed.WithLabelValues(kind)
	}

	// Pre-register error types
	errorTypes := []string{
		"validation", "database", "websocket", "rate_limit",
		"max_connections", "auth", "timeout",
	}
	for _, errType := range errorTypes {
		ErrorsCount.WithLabelValues(errType)
	}

	// Pre-register DB connection statuses
	dbStatuses := []string{"success", "failure", "closed"}
	for _, status := range dbStatuses {
		DBConnections.WithLabelValues(status)
	}

	// Pre-register DB error types
	dbErrorTypes := []string{
		"connection_failed", "transaction_start_failed", "batch_execution_failed",
		"transaction_commit_failed", "command_execution_failed", "bloom_filter_fetch_failed",
		"bloom_filter_scan_failed",
	}
	for _, errType := range dbErrorTypes {
		DBErrors.WithLabelValues(errType)
	}

	// Pre-register DB operations
	dbOps := []string{"batch_success", "bloom_filter_rebuild_success"}
	for _, op := range dbOps {
		DBOperations.WithLabelValues(op)
	}
}
