//go:build integration

package storage

import (
	"context"
	"errors"
	"runtime"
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
	if _, err := db.persistDeletion(t.Context(), foreign); err == nil {
		t.Fatal("storage accepted another author's deletion")
	}
	if _, err := db.Pool.Exec(t.Context(),
		"INSERT INTO event_deletions (event_id,pubkey) VALUES ($1,$2)", event.ID, foreign.PubKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.persistDeletion(t.Context(), foreign); err == nil {
		t.Fatal("stale tombstone overrode the live event owner's identity")
	}
	deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", event.ID}})
	if _, err := db.persistDeletion(t.Context(), deletion); err != nil {
		t.Fatal(err)
	}
	if exists, err := db.EventExists(t.Context(), event.ID); err != nil || exists {
		t.Fatalf("target still present: %v %v", exists, err)
	}
	// Removing the signed deletion request must not resurrect its target.
	deleteRequest := signedTldr(t, key, 5, "", nostr.Tags{{"e", deletion.ID}})
	if _, err := db.persistDeletion(t.Context(), deleteRequest); err != nil {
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
	if _, err := db.persistDeletion(t.Context(), deletion); err != nil {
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
	targetKey := nostr.GeneratePrivateKey()
	target := signedTldr(t, targetKey, 2104, "Pre-migration target", nostr.Tags{})
	if err := db.InsertEvent(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	deletion := signedTldr(t, targetKey, 5, "", nostr.Tags{{"e", target.ID}})
	if err := db.InsertEvent(t.Context(), deletion); err != nil {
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
	var tombstoneCount int
	if err := pool.QueryRow(t.Context(),
		"SELECT count(*) FROM event_deletions WHERE event_id=$1 AND pubkey=$2 AND admitted_at IS NULL",
		target.ID, target.PubKey).Scan(&tombstoneCount); err != nil || tombstoneCount != 1 {
		t.Fatalf("legacy deletion was not preserved exactly once: count=%d err=%v", tombstoneCount, err)
	}
	var migrationCount int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM relay_schema_migrations WHERE version=1").Scan(&migrationCount); err != nil || migrationCount != 1 {
		t.Fatalf("expected one recorded migration, count=%d err=%v", migrationCount, err)
	}
}

func TestTldrReplyAndDeletionSerializeOnParent(t *testing.T) {
	for _, deletionFirst := range []bool{false, true} {
		name := "reply-first"
		if deletionFirst {
			name = "deletion-first"
		}
		t.Run(name, func(t *testing.T) {
			db := tldrTestDB(t)
			key := nostr.GeneratePrivateKey()
			parent := signedTldr(t, key, 2104, "Race parent", nostr.Tags{})
			if _, err := db.InsertTldrEvent(t.Context(), parent); err != nil {
				t.Fatal(err)
			}
			reply := signedTldr(t, nostr.GeneratePrivateKey(), 1111, "Race reply", nostr.Tags{
				{"E", parent.ID, "", parent.PubKey}, {"K", "2104"}, {"P", parent.PubKey},
				{"e", parent.ID, "", parent.PubKey}, {"k", "2104"}, {"p", parent.PubKey},
			})
			deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", parent.ID}})
			processor := NewEventProcessor(t.Context(), db, 1)
			t.Cleanup(processor.Shutdown)

			blocker, err := db.Pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Rollback(context.Background())
			if _, err := blocker.Exec(t.Context(),
				"SELECT pg_advisory_xact_lock(hashtext($1))", parent.ID); err != nil {
				t.Fatal(err)
			}
			type result struct {
				kind int
				err  error
			}
			results := make(chan result, 2)
			start := func(event nostr.Event) {
				go func() {
					results <- result{kind: event.Kind, err: processor.ProcessDurableEvent(t.Context(), event)}
				}()
			}
			if deletionFirst {
				start(deletion)
				waitForAdvisoryWaiters(t, db, 1)
				start(reply)
			} else {
				start(reply)
				waitForAdvisoryWaiters(t, db, 1)
				start(deletion)
			}
			waitForAdvisoryWaiters(t, db, 2)
			if err := blocker.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			var replyErr, deletionErr error
			for range 2 {
				select {
				case result := <-results:
					if result.kind == 1111 {
						replyErr = result.err
					} else {
						deletionErr = result.err
					}
				case <-time.After(5 * time.Second):
					t.Fatal("concurrent admission/deletion did not complete")
				}
			}
			if deletionErr != nil {
				t.Fatalf("authorized parent deletion failed: %v", deletionErr)
			}
			if deletionFirst && !errors.Is(replyErr, ErrTldrAdmissionRejected) {
				t.Fatalf("reply after committed parent deletion was not rejected: %v", replyErr)
			}
			if !deletionFirst && replyErr != nil {
				t.Fatalf("reply serialized before parent deletion was rejected: %v", replyErr)
			}
			if exists, err := db.EventExists(t.Context(), parent.ID); err != nil || exists {
				t.Fatalf("parent survived deletion: %v %v", exists, err)
			}
			replyExists, err := db.EventExists(t.Context(), reply.ID)
			if err != nil {
				t.Fatal(err)
			}
			if replyExists == deletionFirst {
				t.Fatalf("reply presence %v does not match serialized order deletionFirst=%v", replyExists, deletionFirst)
			}
		})
	}
}

func waitForAdvisoryWaiters(t *testing.T, db *DB, minimum int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		var count int
		err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE wait_event = 'advisory' AND query LIKE '%AS event_lock%'
			AND pid <> pg_backend_pid()`).Scan(&count)
		if err != nil {
			t.Fatalf("could not observe advisory lock waiters: %v", err)
		}
		if count >= minimum {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("observed %d advisory lock waiters, wanted at least %d: %v", count, minimum, ctx.Err())
		default:
			runtime.Gosched()
		}
	}
}

func TestTldrTombstoneMigrationSynthetic100k(t *testing.T) {
	pool := testutil.Postgres(t)
	if _, err := pool.Exec(t.Context(), `CREATE TABLE events (
		id TEXT PRIMARY KEY,
		pubkey TEXT NOT NULL,
		kind BIGINT NOT NULL,
		tags JSONB
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO events (id, pubkey, kind, tags)
		SELECT repeat(lpad(to_hex(n), 16, '0'), 4), repeat('a', 64), 5,
			jsonb_build_array(jsonb_build_array('e', repeat(lpad(to_hex(n + 100000), 16, '0'), 4)))
		FROM generate_series(1, 100000) AS n`); err != nil {
		t.Fatal(err)
	}
	db := &DB{Pool: pool, Bloom: bloom.New(1000, 3), state: DBStateConnected}
	started := time.Now()
	if err := db.InitializeSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("synthetic 100k kind-5 backfill duration: %s", time.Since(started))
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM event_deletions").Scan(&count); err != nil || count != 100000 {
		t.Fatalf("migrated %d of 100000 synthetic deletion references: %v", count, err)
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

func TestTldrUpgradeSkipsMalformedHistoricalTags(t *testing.T) {
	pool := testutil.Postgres(t)
	db := &DB{Pool: pool, Bloom: bloom.New(1000, 3), state: DBStateConnected}
	if _, err := pool.Exec(t.Context(), `CREATE TABLE events (id TEXT PRIMARY KEY, pubkey TEXT NOT NULL, kind BIGINT, tags JSONB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO events VALUES
		('old-null', repeat('a', 64), 5, 'null'::jsonb),
		('old-object', repeat('a', 64), 5, '{}'::jsonb),
		('valid', repeat('a', 64), 5, jsonb_build_array(jsonb_build_array('e', repeat('b', 64))))`); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM event_deletions").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected exactly one historical deletion, got %d (%v)", count, err)
	}
}

func TestTldrRestartDoesNotBlockOnEventReaders(t *testing.T) {
	db := tldrTestDB(t)
	reader, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback(context.Background())
	if _, err := reader.Exec(t.Context(), "LOCK TABLE events IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	// A second startup must not repeat ALTER TABLE against a populated relay.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := db.InitializeSchema(ctx); err != nil {
		t.Fatalf("restart with an ordinary reader: %v", err)
	}
}

func TestTldrAcknowledgedRetriesDoNotRebroadcast(t *testing.T) {
	db := tldrTestDB(t)
	db.eventDispatcher = NewEventDispatcher(db)
	t.Cleanup(db.eventDispatcher.Stop)
	processor := NewEventProcessor(t.Context(), db, 1)
	t.Cleanup(processor.Shutdown)
	key := nostr.GeneratePrivateKey()
	thought := signedTldr(t, key, 2104, "Only once", nostr.Tags{})
	deletion := signedTldr(t, key, 5, "", nostr.Tags{{"e", thought.ID}})
	for _, event := range []nostr.Event{thought, deletion} {
		for range 2 {
			if err := processor.ProcessDurableEvent(t.Context(), event); err != nil {
				t.Fatal(err)
			}
		}
		if n := len(db.eventDispatcher.eventBuffer); n != 1 {
			t.Fatalf("kind %d queued %d notifications for a single committed event", event.Kind, n)
		}
		if delivered := <-db.eventDispatcher.eventBuffer; delivered.ID != event.ID {
			t.Fatalf("wrong live event: %s", delivered.ID)
		}
	}
}
