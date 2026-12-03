//go:build integration

package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/config"
	"github.com/psam21/ns/relay/internal/domain"
	"github.com/psam21/ns/relay/internal/storage"
	"github.com/psam21/ns/relay/internal/testutil"
	"golang.org/x/time/rate"
)

func relayTldrDB(t *testing.T) (*storage.DB, *PluginValidator) {
	t.Helper()
	pool := testutil.Postgres(t)
	db, err := storage.InitDB(t.Context(), pool.Config().ConnString(), 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.CloseDB(); err != nil {
			t.Error(err)
		}
	})
	if err := db.InitializeSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Relay: config.RelayConfig{ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000}}}
	return db, NewPluginValidator(cfg, db)
}

func signTldrIntegration(t *testing.T, key string, kind int, content string, tags nostr.Tags) nostr.Event {
	t.Helper()
	event := nostr.Event{Kind: kind, Content: content, Tags: tags, CreatedAt: 1700000000}
	if err := event.Sign(key); err != nil {
		t.Fatal(err)
	}
	return event
}

func TestTldrScopeCannotBeBypassedWithFalseKindTags(t *testing.T) {
	db, validator := relayTldrDB(t)
	key := nostr.GeneratePrivateKey()
	parent := signTldrIntegration(t, key, 2104, "Closed parent", nostr.Tags{{"replies", "disabled"}})
	if _, err := db.InsertTldrEvent(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	reply := signTldrIntegration(t, key, 1111, "Bypass", nostr.Tags{
		{"E", parent.ID, "", parent.PubKey}, {"K", "1"}, {"P", parent.PubKey},
		{"e", parent.ID, "", parent.PubKey}, {"k", "1"}, {"p", parent.PubKey},
	})
	valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply)
	if err != nil {
		t.Fatal(err)
	}
	if valid {
		t.Fatalf("kind-tag spoof bypassed disabled TLDR parent: %s", reason)
	}
	processor := storage.NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	deletion := signTldrIntegration(t, key, 5, "", nostr.Tags{{"e", parent.ID}})
	if err := processor.ProcessDurableEvent(t.Context(), deletion); err != nil {
		t.Fatal(err)
	}
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply); err != nil || valid {
		t.Fatalf("kind-tag spoof bypassed deleted TLDR parent: valid=%v reason=%s err=%v", valid, reason, err)
	}
}

func TestTldrDuplicateRequiresValidatedAdmission(t *testing.T) {
	db, validator := relayTldrDB(t)
	event := signTldrIntegration(t, nostr.GeneratePrivateKey(), 2104, "Existing unadmitted thought", nostr.Tags{})
	if err := db.InsertEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), event); err != nil || valid {
		t.Fatalf("unadmitted row treated as accepted duplicate: valid=%v reason=%s err=%v", valid, reason, err)
	}
}

func TestTldrDeletionDuplicateStillChecksOwnership(t *testing.T) {
	db, validator := relayTldrDB(t)
	targetKey := nostr.GeneratePrivateKey()
	target := signTldrIntegration(t, targetKey, 1, "Another author's event", nostr.Tags{})
	if err := db.InsertEvent(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	attacker := signTldrIntegration(t, nostr.GeneratePrivateKey(), 5, "", nostr.Tags{{"e", target.ID}})
	if err := db.InsertEvent(t.Context(), attacker); err != nil {
		t.Fatal(err)
	}
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), attacker); err != nil || valid {
		t.Fatalf("unvalidated deletion duplicate accepted: valid=%v reason=%s err=%v", valid, reason, err)
	}
}

func TestTldrDeletionCanBeRetriedAgainstOwnedTombstone(t *testing.T) {
	db, validator := relayTldrDB(t)
	key := nostr.GeneratePrivateKey()
	target := signTldrIntegration(t, key, 2104, "Delete once", nostr.Tags{})
	if _, err := db.InsertTldrEvent(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	processor := storage.NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	first := signTldrIntegration(t, key, 5, "", nostr.Tags{{"e", target.ID}})
	if err := processor.ProcessDurableEvent(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	retry := signTldrIntegration(t, key, 5, "Authorized repeat request", nostr.Tags{{"e", target.ID}})
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), retry); err != nil || !valid {
		t.Fatalf("owned tombstone was not recognized for a repeat deletion: valid=%v reason=%s err=%v", valid, reason, err)
	}
	if err := processor.ProcessDurableEvent(t.Context(), retry); err != nil {
		t.Fatalf("authorized repeat deletion was not durable: %v", err)
	}
	foreign := signTldrIntegration(t, nostr.GeneratePrivateKey(), 5, "", nostr.Tags{{"e", target.ID}})
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), foreign); err != nil || valid {
		t.Fatalf("foreign author was authorized by target tombstone: valid=%v reason=%s err=%v", valid, reason, err)
	}
	if _, err := db.Pool.Exec(t.Context(),
		"INSERT INTO event_deletions (event_id,pubkey) VALUES ($1,$2)", target.ID, foreign.PubKey); err != nil {
		t.Fatal(err)
	}
	stillLive := signTldrIntegration(t, key, 2104, "Live event takes precedence over stale tombstone", nostr.Tags{})
	if _, err := db.InsertTldrEvent(t.Context(), stillLive); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(t.Context(),
		"INSERT INTO event_deletions (event_id,pubkey) VALUES ($1,$2)", stillLive.ID, foreign.PubKey); err != nil {
		t.Fatal(err)
	}
	staleForeignTombstone := signTldrIntegration(t, foreign.PubKey, 5, "", nostr.Tags{{"e", stillLive.ID}})
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), staleForeignTombstone); err != nil || valid {
		t.Fatalf("stale tombstone overrode live owner's identity: valid=%v reason=%s err=%v", valid, reason, err)
	}
}

type admissionNode struct {
	stubNode
	db        *storage.DB
	validator *PluginValidator
	processor *storage.EventProcessor
}

func (n *admissionNode) DB() *storage.DB                            { return n.db }
func (n *admissionNode) GetValidator() domain.EventValidator        { return n.validator }
func (n *admissionNode) GetEventProcessor() *storage.EventProcessor { return n.processor }

func TestTldrWebSocketACKFollowsCommitAndDeletion(t *testing.T) {
	db, validator := relayTldrDB(t)
	processor := storage.NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	conn, client := newTestConnection(t, t.Context())
	conn.node = &admissionNode{db: db, validator: validator, processor: processor}
	conn.limiter = rate.NewLimiter(rate.Inf, 1)
	t.Cleanup(func() { conn.pingTicker.Stop(); conn.eventCancel() })
	key := nostr.GeneratePrivateKey()
	event := signTldrIntegration(t, key, 2104, "Commit before ACK", nostr.Tags{})

	// Lock the row's admission key before publishing, then observe PostgreSQL
	// reporting the handler blocked on that lock. This is not a timing sleep.
	tx, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtext($1))", event.ID); err != nil {
		t.Fatal(err)
	}
	type ack struct {
		ID       string
		Accepted bool
		Message  string
		Err      error
	}
	readACK := func() <-chan ack {
		t.Helper()
		result := make(chan ack, 1)
		go func() {
			var data []json.RawMessage
			if err := client.ReadJSON(&data); err != nil {
				result <- ack{Err: err}
				return
			}
			var response ack
			var kind string
			if len(data) != 4 {
				result <- ack{Err: fmt.Errorf("expected four ACK fields, received %d", len(data))}
				return
			}
			for i, target := range []any{&kind, &response.ID, &response.Accepted, &response.Message} {
				if err := json.Unmarshal(data[i], target); err != nil {
					response.Err = err
				}
				if kind != "OK" && response.Err == nil {
					response.Err = fmt.Errorf("expected OK frame, received %q", kind)
				}
			}
			result <- response
		}()
		return result
	}
	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	result := readACK()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn.handleEvent(t.Context(), []interface{}{"EVENT", event})
	}()
	waitCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for {
		var blocked bool
		if err := db.Pool.QueryRow(waitCtx, `SELECT EXISTS(
			SELECT 1 FROM pg_stat_activity WHERE wait_event = 'advisory'
			AND query LIKE '%AS event_lock%' AND pid <> pg_backend_pid())`).Scan(&blocked); err != nil {
			t.Fatalf("handler did not reach transaction lock: %v", err)
		}
		if blocked {
			break
		}
		select {
		case <-done:
			t.Fatal("handler returned before its transaction could commit")
		default:
		}
	}
	select {
	case response := <-result:
		t.Fatalf("ACK before commit: %+v", response)
	default:
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	response := <-result
	<-done
	if response.Err != nil || !response.Accepted || response.ID != event.ID {
		t.Fatalf("unexpected ACK: %+v", response)
	}
	if admitted, err := db.IsTldrEventAdmitted(t.Context(), event.ID); err != nil || !admitted {
		t.Fatalf("ACK without independently readable admission: %v %v", admitted, err)
	}

	for _, target := range []nostr.Event{
		signTldrIntegration(t, key, 5, "", nostr.Tags{{"e", event.ID}}),
		event,
	} {
		if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		result := readACK()
		conn.handleEvent(t.Context(), []interface{}{"EVENT", target})
		response := <-result
		if response.Err != nil || response.ID != target.ID || response.Accepted != (target.Kind == 5) {
			t.Fatalf("deletion/replay ACK wrong: %+v", response)
		}
		if exists, err := db.EventExists(t.Context(), event.ID); err != nil || exists {
			t.Fatalf("deleted thought remains after ACK: %v %v", exists, err)
		}
	}
}

func TestTldrParentVisibilityAndNormalComments(t *testing.T) {
	db, validator := relayTldrDB(t)
	key := nostr.GeneratePrivateKey()
	parent := signTldrIntegration(t, key, 2104, "Visible parent", nostr.Tags{})
	if _, err := db.InsertTldrEvent(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	reply := signTldrIntegration(t, key, 1111, "Reply", nostr.Tags{
		{"E", parent.ID, "", parent.PubKey}, {"K", "2104"}, {"P", parent.PubKey},
		{"e", parent.ID, "", parent.PubKey}, {"k", "2104"}, {"p", parent.PubKey},
	})
	mgmtState.mu.Lock()
	mgmtState.bannedEvents[parent.ID] = true
	mgmtState.mu.Unlock()
	t.Cleanup(func() {
		mgmtState.mu.Lock()
		delete(mgmtState.bannedEvents, parent.ID)
		mgmtState.mu.Unlock()
	})
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply); err != nil || valid {
		t.Fatalf("hidden parent accepted: valid=%v reason=%s err=%v", valid, reason, err)
	}
	mgmtState.mu.Lock()
	delete(mgmtState.bannedEvents, parent.ID)
	mgmtState.mu.Unlock()
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply); err != nil || !valid {
		t.Fatalf("visible parent rejected: valid=%v reason=%s err=%v", valid, reason, err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply); err != nil || !valid || !strings.HasPrefix(reason, "duplicate:") {
		t.Fatalf("admitted duplicate reply rejected: valid=%v reason=%s err=%v", valid, reason, err)
	}
	normal := signTldrIntegration(t, key, 1111, "A general NIP-22 comment may link https://example.com", nostr.Tags{
		{"E", strings.Repeat("a", 64), "", parent.PubKey}, {"K", "1"}, {"P", parent.PubKey},
		{"e", strings.Repeat("a", 64), "", parent.PubKey}, {"k", "1"}, {"p", parent.PubKey},
	})
	if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), normal); err != nil || !valid {
		t.Fatalf("general comment behavior changed: valid=%v reason=%s err=%v", valid, reason, err)
	}
}

func TestTldrReplyRequiresMatchingEnabledParent(t *testing.T) {
	db, validator := relayTldrDB(t)
	key := nostr.GeneratePrivateKey()
	parent := signTldrIntegration(t, key, 2104, "Closed", nostr.Tags{{"replies", "disabled"}})
	if _, err := db.InsertTldrEvent(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []struct {
		id     string
		author string
	}{
		{parent.ID, parent.PubKey},
		{strings.Repeat("a", 64), parent.PubKey},
		{parent.ID, strings.Repeat("b", 64)},
	} {
		reply := signTldrIntegration(t, key, 1111, "Not allowed", nostr.Tags{
			{"E", scope.id, "", scope.author}, {"K", "2104"}, {"P", scope.author},
			{"e", scope.id, "", scope.author}, {"k", "2104"}, {"p", scope.author},
		})
		if valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), reply); err != nil || valid {
			t.Fatalf("invalid parent accepted: valid=%v reason=%s err=%v", valid, reason, err)
		}
	}
}
