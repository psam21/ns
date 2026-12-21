package relay

import (
	"context"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/constants"
	"github.com/psam21/ns/relay/internal/logger"
	"github.com/psam21/ns/relay/internal/metrics"
	"github.com/psam21/ns/relay/internal/relay/nips"
	"go.uber.org/zap"
)

func (c *WsConnection) handleRequest(_ context.Context, arr []interface{}) {
	// Log the start of request processing
	logger.Debug("Processing REQ command",
		zap.String("client", c.RemoteAddr()))

	// Validate array length
	if len(arr) < 3 {
		logger.Warn("Invalid REQ command: missing subscription ID or filter",
			zap.String("client", c.RemoteAddr()))
		c.sendNotice("REQ command missing subscription ID or filter")
		return
	}

	// Extract subscription ID
	subID, ok := arr[1].(string)
	if !ok || subID == "" {
		logger.Warn("Invalid REQ command: subscription ID must be a string",
			zap.String("client", c.RemoteAddr()))
		c.sendNotice("REQ command subscription ID must be a string")
		return
	}

	// Validate subscription ID length
	if len(subID) > 64 {
		c.sendNotice("Subscription ID too long (max 64 chars)")
		return
	}

	// A rejected replacement must not leave the old stream running under
	// an ID the relay just told the client was closed.
	reject := func(reason string) {
		c.removeSubscription(subID)
		c.sendClosed(subID, reason)
	}
	f, err := parseFilterFromRaw(arr[2])
	if err != nil {
		c.removeSubscription(subID)
		c.sendNotice("Invalid filter: " + err.Error())
		return
	}

	// Apply cap to limit if needed.
	//
	// Deliberately does not honour LimitZero: this is the REQ path, and a
	// `limit:0` filter has to reach storage as 0 so the query returns no stored
	// events while the subscription stays live for real-time delivery.
	if !f.LimitZero && (f.Limit <= 0 || f.Limit > constants.MaxLimit) {
		f.Limit = constants.MaxLimit
	}

	// Validate filter with the validator
	if err := c.node.GetValidator().ValidateFilter(f); err != nil {
		logger.Warn("Filter validation failed",
			zap.String("sub_id", subID),
			zap.Error(err),
			zap.String("client", c.RemoteAddr()))
		reject(nips.FormatErrorMessage(nips.ErrorCodeInvalidFilter, err.Error()))
		return
	}

	// Check special validation for specific filter types
	if len(f.Kinds) > 0 {
		switch {
		case containsKind(f.Kinds, nips.KindRelayList):
			if err := nips.ValidateRelayListFilter(f); err != nil {
				reject(nips.FormatErrorMessage(nips.ErrorCodeInvalidFilter, err.Error()))
				return
			}
		}
	}

	// Validate search if present
	if f.Search != "" {
		if err := nips.ValidateSearchFilter(f, nips.DefaultSearchOptions()); err != nil {
			reject(nips.FormatErrorMessage(nips.ErrorCodeInvalidFilter, err.Error()))
			return
		}
	}

	for _, k := range f.Kinds {
		if nips.IsAuthGatedKind(k) && !c.hasAuthentication() {
			reject("auth-required: this query requires authentication")
			return
		}
	}

	// Register before starting replay so a publish after EOSE cannot be missed.
	sub := c.addSubscription(subID, []nostr.Filter{f})
	if sub == nil {
		c.sendClosed(subID, "subscription-limit: too many active subscriptions")
		return
	}
	go c.processSubscription(sub, f)
}

// Each REQ owns its replay and queued writes, even when the client reuses an ID.
type subscription struct {
	id      string
	filters []nostr.Filter
	ctx     context.Context
	cancel  context.CancelFunc
}

func (c *WsConnection) processSubscription(sub *subscription, f nostr.Filter) {
	subID := sub.id
	defer func() {
		if r := recover(); r != nil {
			logger.Error("Recovered from panic in processSubscription",
				zap.Any("panic", r),
				zap.String("client", c.RemoteAddr()),
				zap.String("sub_id", subID))
		}
	}()
	queryCtx, cancel := context.WithTimeout(sub.ctx, 30*time.Second)
	defer cancel()

	// Query events from the database
	start := time.Now()
	events, err := c.QueryEvents(queryCtx, f)
	duration := time.Since(start)
	if sub.ctx.Err() != nil {
		return
	}

	// Log query performance
	logger.Debug("Query execution completed",
		zap.String("sub_id", subID),
		zap.Duration("duration", duration),
		zap.Int("events_count", len(events)),
		zap.String("client", c.RemoteAddr()))

	if err != nil {
		logger.Error("Failed to query events",
			zap.String("sub_id", subID),
			zap.Error(err),
			zap.String("client", c.RemoteAddr()))
		c.sendNotice(nips.ErrDatabaseError)
		return
	}

	// Apply special validation for specific event kinds
	if len(f.Kinds) == 1 {
		switch f.Kinds[0] {
		case nips.KindRelayList:
			// Filter out invalid relay list events
			validEvents := make([]nostr.Event, 0, len(events))
			for _, evt := range events {
				if err := nips.ValidateKind10002(evt); err == nil {
					validEvents = append(validEvents, evt)
				}
			}
			events = validEvents
		}
	}

	// Send events to the client
	sentCount := 0
	for _, evt := range events {
		if sub.ctx.Err() != nil {
			return
		}
		if !c.canReadEvent(&evt) {
			continue
		}
		c.sendFrame(sub.ctx, "EVENT", subID, &evt)
		sentCount++
	}

	logger.Debug("Subscription events sent",
		zap.String("sub_id", subID),
		zap.Int("sent_count", sentCount),
		zap.String("client", c.RemoteAddr()))

	// Send EOSE (End of Stored Events)
	// Per NIP-67, include "finish" hint since the relay has sent every stored
	// event matching the subscription's filters (no internal cap is applied
	// beyond what the filter requested).
	//
	// An unauthenticated client also gets the "auth" hint when the filter could
	// match NIP-17 DM/gift-wrap events, because those are withheld from it: 101,087
	// such events are stored on the production relay. Without the hint the client
	// sees a short result and cannot tell "no more events" from "more events you
	// may not read yet". A filter that explicitly names a gated kind never gets
	// here -- it is rejected with CLOSED auth-required above -- so this only fires
	// for filters that can match gated events without naming them.
	if sub.ctx.Err() == nil {
		c.sendEOSE(sub.ctx, subID, c.eoseHintsFor(f)...)
	}
}

// A broad filter can match private events. Authorize the event itself at
// delivery time, for both stored results and live broadcasts.
func (c *WsConnection) canReadEvent(evt *nostr.Event) bool {
	if nips.IsExpired(*evt) {
		return false
	}
	if !nips.IsAuthGatedKind(evt.Kind) {
		return true
	}
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	now := time.Now()
	for pk, expiry := range c.authedPubkeys {
		if now.Before(expiry) && (pk == evt.PubKey || eventHasPTag(evt, pk)) {
			return true
		}
	}
	return false
}

// eventHasPTag checks if an event has a "p" tag with the given pubkey
func eventHasPTag(evt *nostr.Event, pubkey string) bool {
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && tag[0] == "p" && tag[1] == pubkey {
			return true
		}
	}
	return false
}

func (c *WsConnection) handleClose(arr []interface{}) {
	// Log the start of close processing
	logger.Debug("Processing CLOSE command",
		zap.String("client", c.RemoteAddr()))

	// Validate array length
	if len(arr) < 2 {
		logger.Warn("Invalid CLOSE command: missing subscription ID",
			zap.String("client", c.RemoteAddr()))
		c.sendNotice("CLOSE command missing subscription ID")
		return
	}

	// Extract and validate subscription ID
	subID, ok := arr[1].(string)
	if !ok {
		logger.Warn("Invalid CLOSE command: subscription ID must be a string",
			zap.String("client", c.RemoteAddr()))
		c.sendNotice("CLOSE command subscription ID must be a string")
		return
	}

	if !c.removeSubscription(subID) {
		c.sendClosed(subID, "subscription not found")
		return
	}
	c.sendClosed(subID, "subscription closed")
}

// handleCountRequest processes COUNT commands for NIP-45
func (c *WsConnection) handleCountRequest(ctx context.Context, arr []interface{}) {
	// Log the start of count request processing
	logger.Debug("Starting count request processing",
		zap.String("client", c.RemoteAddr()))

	// Parse the COUNT command using NIP-45 module
	countCmd, err := nips.ParseCountCommand(arr)
	if err != nil {
		logger.Warn("Invalid COUNT command",
			zap.Error(err),
			zap.String("client", c.RemoteAddr()))
		c.sendNotice("Invalid COUNT command: " + err.Error())
		return
	}

	// Parse the filter using existing parseFilterFromRaw
	if len(arr) >= 3 {
		filter, err := parseFilterFromRaw(arr[2])
		if err != nil {
			logger.Warn("Failed to parse filter for COUNT",
				zap.String("sub_id", countCmd.SubID),
				zap.Error(err),
				zap.String("client", c.RemoteAddr()))
			c.sendNotice("Invalid filter: " + err.Error())
			return
		}
		countCmd.Filter = filter
	} else {
		c.sendNotice("COUNT command missing filter")
		return
	}

	// Process count in a goroutine
	go func() {
		// Create a context with timeout for the count operation
		countCtx, cancel := context.WithTimeout(ctx, nips.CountTimeout)
		defer cancel()

		// Use the new HandleCountRequest which handles validation, counting, and HLL
		response, err := nips.HandleCountRequest(countCtx, countCmd.SubID, countCmd.Filter, c.node.DB())
		if err != nil {
			logger.Warn("COUNT request failed",
				zap.String("sub_id", countCmd.SubID),
				zap.Error(err),
				zap.String("client", c.RemoteAddr()))
			c.sendNotice("Invalid COUNT filter: " + err.Error())
			return
		}

		c.sendMessage("COUNT", countCmd.SubID, response)
	}()
}

// Wire REQ and the exported API share a single registration path. The
// dispatcher has one client per connection, regardless of subscription count.
func (c *WsConnection) addSubscription(subID string, filters []nostr.Filter) *subscription {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	if c.isClosed.Load() {
		return nil
	}
	if old := c.subscriptions[subID]; old != nil {
		old.cancel()
	} else {
		if len(c.subscriptions) >= constants.MaxSubscriptions {
			return nil
		}
		if len(c.subscriptions) == 0 {
			c.subscribeDispatcher()
		}
		metrics.IncrementActiveSubscriptions()
	}
	ctx, cancel := context.WithCancel(c.eventCtx)
	sub := &subscription{id: subID, filters: filters, ctx: ctx, cancel: cancel}
	c.subscriptions[subID] = sub
	return sub
}

func (c *WsConnection) subscriptionCount() int {
	c.subMu.RLock()
	defer c.subMu.RUnlock()
	return len(c.subscriptions)
}

func (c *WsConnection) removeSubscription(subID string) bool {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	sub := c.subscriptions[subID]
	if sub == nil {
		return false
	}
	sub.cancel()
	delete(c.subscriptions, subID)
	metrics.DecrementActiveSubscriptions()
	if len(c.subscriptions) == 0 {
		c.unsubscribeDispatcher()
	}
	return true
}

// GetSubscriptions returns all active subscriptions
func (c *WsConnection) GetSubscriptions() map[string][]nostr.Filter {
	c.subMu.RLock()
	defer c.subMu.RUnlock()

	// Create a copy to avoid concurrent access issues
	cp := make(map[string][]nostr.Filter, len(c.subscriptions))
	for k, v := range c.subscriptions {
		cp[k] = v.filters
	}
	return cp
}

// SendEvent sends a Nostr event to the client for a specific subscription
func (c *WsConnection) SendEvent(subID string, evt *nostr.Event) {
	c.subMu.RLock()
	sub := c.subscriptions[subID]
	c.subMu.RUnlock()
	if sub != nil && c.canReadEvent(evt) {
		c.sendFrame(sub.ctx, "EVENT", subID, evt)
	}
}

// containsKind checks if a slice of kinds contains a specific kind
func containsKind(kinds []int, kind int) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// eoseHints returns the NIP-67 hint array for a completed stored-event query on
// f.
//
// Split out from processSubscription so the decision is testable without a live
// database: processSubscription cannot reach its EOSE at all when the database
// handle is nil, which is the case in every unit test.
func (c *WsConnection) eoseHintsFor(f nostr.Filter) []string {
	return nips.EOSEHintsForSubscription(
		c.hasAuthentication(),
		nips.FilterMayMatchAuthGatedEvents(f.Kinds),
	)
}
