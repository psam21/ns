package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/willf/bloom"
)

type fakeDurableEventStore struct {
	inserted        bool
	insertErr       error
	deletionErr     error
	confirmed       bool
	confirmationErr error
	insertCalls     int
	deleteCalls     int
	confirmCalls    int
	started         chan struct{}
	release         chan struct{}
}

func (s *fakeDurableEventStore) InsertTldrEvent(ctx context.Context, _ nostr.Event) (bool, error) {
	s.insertCalls++
	if s.started != nil {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return s.inserted, s.insertErr
}

func (s *fakeDurableEventStore) persistDeletion(context.Context, nostr.Event) (bool, error) {
	s.deleteCalls++
	return s.inserted, s.deletionErr
}

func (s *fakeDurableEventStore) EventExists(context.Context, string) (bool, error) {
	s.confirmCalls++
	return s.confirmed, s.confirmationErr
}

func (s *fakeDurableEventStore) IsTldrEventAdmitted(context.Context, string) (bool, error) {
	s.confirmCalls++
	return s.confirmed, s.confirmationErr
}

func TestProcessDurableEventWaitsForAdmissionAndDoesNotWaitForIndexer(t *testing.T) {
	store := &fakeDurableEventStore{inserted: true}
	db := &DB{
		Bloom:           bloom.New(1000, 3),
		eventDispatcher: &EventDispatcher{eventBuffer: make(chan *nostr.Event)},
	}
	processor := &EventProcessor{db: db, durableStore: store}
	event := nostr.Event{ID: "thought-id", Kind: 2104}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := processor.ProcessDurableEvent(ctx, event); err != nil {
		t.Fatalf("durable admission failed: %v", err)
	}
	if store.insertCalls != 1 {
		t.Fatalf("InsertTldrEvent called %d times, want 1", store.insertCalls)
	}
}

func TestDurableAdmissionCannotFinishBeforeStorage(t *testing.T) {
	store := &fakeDurableEventStore{inserted: true, started: make(chan struct{}), release: make(chan struct{})}
	processor := &EventProcessor{db: &DB{Bloom: bloom.New(1000, 3)}, durableStore: store}
	finished := make(chan error, 1)
	go func() { finished <- processor.ProcessDurableEvent(t.Context(), nostr.Event{ID: "thought", Kind: 2104}) }()
	<-store.started
	select {
	case err := <-finished:
		t.Fatalf("admission returned before storage completed: %v", err)
	default:
	}
	close(store.release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestDurableAdmissionCanceledBeforeStorage(t *testing.T) {
	store := &fakeDurableEventStore{inserted: true}
	processor := &EventProcessor{db: &DB{Bloom: bloom.New(1000, 3)}, durableStore: store}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := processor.ProcessDurableEvent(ctx, nostr.Event{ID: "thought", Kind: 2104}); err == nil {
		t.Fatal("canceled admission returned success")
	}
	if store.insertCalls != 0 {
		t.Fatal("canceled admission attempted a write")
	}
}

func TestProcessDurableEventConfirmsUncertainCommit(t *testing.T) {
	store := &fakeDurableEventStore{
		insertErr: errors.New("connection lost after commit"),
		confirmed: true,
	}
	db := &DB{Bloom: bloom.New(1000, 3)}
	processor := &EventProcessor{db: db, durableStore: store}

	err := processor.ProcessDurableEvent(t.Context(), nostr.Event{ID: "thought-id", Kind: 2104})
	if err != nil {
		t.Fatalf("committed event was not confirmed: %v", err)
	}
	if store.confirmCalls != 1 {
		t.Fatalf("confirmation called %d times, want 1", store.confirmCalls)
	}
}

func TestProcessDurableEventRejectsUnconfirmedCommit(t *testing.T) {
	store := &fakeDurableEventStore{
		insertErr: errors.New("database unavailable"),
	}
	processor := &EventProcessor{
		db:           &DB{Bloom: bloom.New(1000, 3)},
		durableStore: store,
	}

	err := processor.ProcessDurableEvent(t.Context(), nostr.Event{ID: "thought-id", Kind: 2104})
	if err == nil {
		t.Fatal("unconfirmed event received success-shaped result")
	}
	if store.confirmCalls != 1 {
		t.Fatalf("confirmation called %d times, want 1", store.confirmCalls)
	}
}

func TestProcessDurableEventPersistsDeletionBeforeSuccess(t *testing.T) {
	store := &fakeDurableEventStore{}
	processor := &EventProcessor{
		db:           &DB{Bloom: bloom.New(1000, 3)},
		durableStore: store,
	}
	event := nostr.Event{ID: "deletion-id", Kind: 5}

	if err := processor.ProcessDurableEvent(t.Context(), event); err != nil {
		t.Fatalf("durable deletion failed: %v", err)
	}
	if store.deleteCalls != 1 {
		t.Fatalf("persistDeletion called %d times, want 1", store.deleteCalls)
	}
}

func TestProcessDurableEventDoesNotRetryAdmissionRejection(t *testing.T) {
	store := &fakeDurableEventStore{
		insertErr: errors.Join(ErrTldrAdmissionRejected, errors.New("deleted thought")),
	}
	processor := &EventProcessor{
		db:           &DB{Bloom: bloom.New(1000, 3)},
		durableStore: store,
	}

	if err := processor.ProcessDurableEvent(t.Context(), nostr.Event{ID: "reply-id", Kind: 1111}); err == nil {
		t.Fatal("rejected reply received success-shaped result")
	}
	if store.insertCalls != 1 {
		t.Fatalf("rejected admission retried %d times, want 1", store.insertCalls)
	}
}

func TestDurableAdmissionUnknownOutcomesAndUnsupportedKinds(t *testing.T) {
	for _, kind := range []int{2104, 1111, 5} {
		store := &fakeDurableEventStore{
			insertErr:       errors.New("write connection lost"),
			deletionErr:     errors.New("deletion connection lost"),
			confirmationErr: errors.New("confirmation connection lost"),
		}
		processor := &EventProcessor{db: &DB{Bloom: bloom.New(1000, 3)}, durableStore: store}
		if err := processor.ProcessDurableEvent(t.Context(), nostr.Event{ID: "event", Kind: kind}); err == nil {
			t.Fatalf("kind %d received success for an uncertain outcome", kind)
		}
		if store.confirmCalls != 1 {
			t.Fatalf("kind %d did not attempt bounded reconciliation", kind)
		}
	}
	store := &fakeDurableEventStore{}
	processor := &EventProcessor{durableStore: store}
	if err := processor.ProcessDurableEvent(t.Context(), nostr.Event{Kind: 1}); err == nil {
		t.Fatal("unsupported kind silently entered durable admission")
	}
}
