//go:build integration

package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/testutil"
	"github.com/willf/bloom"
)

func tldrTestDB(t *testing.T) *DB {
	t.Helper()
	db := &DB{Pool: testutil.Postgres(t), Bloom: bloom.New(1000, 3), state: DBStateConnected}
	if err := db.InitializeSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db
}

func signedTldr(t *testing.T, key string, kind int, content string, tags nostr.Tags) nostr.Event {
	t.Helper()
	event := nostr.Event{Kind: kind, Content: content, Tags: tags, CreatedAt: 1700000000}
	if err := event.Sign(key); err != nil {
		t.Fatal(err)
	}
	return event
}

func TestTldrDurableAdmissionPostgres(t *testing.T) {
	db := tldrTestDB(t)
	key := nostr.GeneratePrivateKey()
	event := signedTldr(t, key, 2104, "A thought", nostr.Tags{})
	db.Bloom.AddString(event.ID) // Simulate a false-positive prefilter.
	processor := NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	if err := processor.ProcessDurableEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	var first time.Time
	if err := db.Pool.QueryRow(t.Context(), "SELECT admitted_at FROM events WHERE id=$1", event.ID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if first.Unix() <= int64(event.CreatedAt) {
		t.Fatal("admitted_at was derived from signed created_at")
	}
	// A second independent transaction sees the committed row, not a queued write.
	if err := processor.ProcessDurableEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	var second time.Time
	if err := db.Pool.QueryRow(t.Context(), "SELECT admitted_at FROM events WHERE id=$1", event.ID).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if !first.Equal(second) {
		t.Fatal("duplicate changed admission time")
	}
	legacy := signedTldr(t, key, 2104, "Legacy unadmitted row", nostr.Tags{})
	if err := db.InsertEvent(t.Context(), legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), legacy); !errors.Is(err, ErrTldrAdmissionRejected) {
		t.Fatalf("unadmitted duplicate accepted: %v", err)
	}
}

func TestTldrDeletionOwnershipAndTombstonePostgres(t *testing.T) {
	db := tldrTestDB(t)
	key := nostr.GeneratePrivateKey()
	event := signedTldr(t, key, 2104, "Deletion target", nostr.Tags{})
	if _, err := db.InsertTldrEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	foreign := signedTldr(t, nostr.GeneratePrivateKey(), 5, "", nostr.Tags{{"e", event.ID}})
	if err := db.persistDeletion(t.Context(), foreign); err == nil {
		t.Fatal("storage accepted another author's deletion")
	}
	deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", event.ID}})
	if err := db.persistDeletion(t.Context(), deletion); err != nil {
		t.Fatal(err)
	}
	if exists, err := db.EventExists(t.Context(), event.ID); err != nil || exists {
		t.Fatalf("target still present: %v %v", exists, err)
	}
	// Removing the signed deletion request must not resurrect its target.
	deleteRequest := signedTldr(t, key, 5, "", nostr.Tags{{"e", deletion.ID}})
	if err := db.persistDeletion(t.Context(), deleteRequest); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), event); !errors.Is(err, ErrTldrAdmissionRejected) {
		t.Fatalf("deleted thought resurrected after deleting request: %v", err)
	}
	var admission time.Time
	if err := db.Pool.QueryRow(t.Context(),
		"SELECT admitted_at FROM event_deletions WHERE event_id=$1 AND pubkey=$2", event.ID, event.PubKey,
	).Scan(&admission); err != nil {
		t.Fatalf("lost trusted admission data needed for earned participation: %v", err)
	}
}

func TestTldrReplyParentAndDeletionPostgres(t *testing.T) {
	db := tldrTestDB(t)
	key := nostr.GeneratePrivateKey()
	parent := signedTldr(t, key, 2104, "Parent", nostr.Tags{})
	reply := signedTldr(t, nostr.GeneratePrivateKey(), 1111, "Reply", nostr.Tags{
		{"E", parent.ID, "", parent.PubKey}, {"K", "2104"}, {"P", parent.PubKey},
		{"e", parent.ID, "", parent.PubKey}, {"k", "2104"}, {"p", parent.PubKey},
	})
	if _, err := db.InsertTldrEvent(t.Context(), reply); !errors.Is(err, ErrTldrAdmissionRejected) {
		t.Fatalf("orphan accepted: %v", err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", parent.ID}})
	if err := db.persistDeletion(t.Context(), deletion); err != nil {
		t.Fatal(err)
	}
	if exists, err := db.EventExists(t.Context(), reply.ID); err != nil || !exists {
		t.Fatalf("parent deletion erased another author's signed reply: %v %v", exists, err)
	}
	if _, err := db.InsertTldrEvent(t.Context(), reply); !errors.Is(err, ErrTldrAdmissionRejected) {
		t.Fatalf("deleted parent accepted on retry: %v", err)
	}
	disabled := signedTldr(t, key, 2104, "Closed", nostr.Tags{{"replies", "disabled"}})
	if _, err := db.InsertTldrEvent(t.Context(), disabled); err != nil {
		t.Fatal(err)
	}
	for i := range reply.Tags {
		if reply.Tags[i][0] == "e" || reply.Tags[i][0] == "E" {
			reply.Tags[i][1] = disabled.ID
		}
	}
	reply = signedTldr(t, key, 1111, "Not allowed", reply.Tags)
	if _, err := db.InsertTldrEvent(t.Context(), reply); !errors.Is(err, ErrTldrAdmissionRejected) {
		t.Fatalf("reply-disabled parent accepted: %v", err)
	}
}

func TestTldrMigrationPreservesLegacyAdmissionUnknown(t *testing.T) {
	pool := testutil.Postgres(t)
	db := &DB{Pool: pool, Bloom: bloom.New(1000, 3), state: DBStateConnected}
	legacyDDL := strings.Replace(schemaDDL, "  admitted_at TIMESTAMPTZ NULL,\n", "", 1)
	for _, stmt := range splitSQL(legacyDDL) {
		if _, err := pool.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	event := signedTldr(t, nostr.GeneratePrivateKey(), 1, "Legacy", nostr.Tags{})
	if err := db.InsertEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.InitializeSchema(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var unknown bool
	if err := pool.QueryRow(t.Context(), "SELECT admitted_at IS NULL FROM events WHERE id=$1", event.ID).Scan(&unknown); err != nil || !unknown {
		t.Fatalf("legacy admission was invented: %v %v", unknown, err)
	}
}

func TestTldrDeletionRollsBackOnPersistenceFailure(t *testing.T) {
	db := tldrTestDB(t)
	key := nostr.GeneratePrivateKey()
	event := signedTldr(t, key, 2104, "Must survive failed deletion", nostr.Tags{})
	if _, err := db.InsertTldrEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(t.Context(), "ALTER TABLE events ADD CONSTRAINT test_reject_deletion CHECK (kind <> 5)"); err != nil {
		t.Fatal(err)
	}
	deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", event.ID}})
	processor := NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	if err := processor.ProcessDurableEvent(t.Context(), deletion); err == nil {
		t.Fatal("failed deletion returned success")
	}
	if exists, err := db.EventExists(t.Context(), event.ID); err != nil || !exists {
		t.Fatalf("failed deletion lost original event: %v %v", exists, err)
	}
	var tombstone bool
	if err := db.Pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM event_deletions WHERE event_id=$1)", event.ID).Scan(&tombstone); err != nil || tombstone {
		t.Fatalf("failed deletion left a tombstone: %v %v", tombstone, err)
	}
}
