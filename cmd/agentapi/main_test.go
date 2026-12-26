package main

import (
	"context"
	"testing"
	"time"
)

type fakeNoncePurger struct {
	cutoffs chan time.Time
}

func (purger *fakeNoncePurger) PurgeAgentRequestNonces(ctx context.Context, olderThan time.Time) error {
	select {
	case purger.cutoffs <- olderThan:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRunNoncePurgeUsesRetentionAndStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	purger := &fakeNoncePurger{cutoffs: make(chan time.Time, 1)}
	done := make(chan struct{})
	go func() {
		runNoncePurge(ctx, purger)
		close(done)
	}()

	startedAt := time.Now().UTC()
	var cutoff time.Time
	select {
	case cutoff = <-purger.cutoffs:
	case <-time.After(time.Second):
		t.Fatal("nonce purge did not run at startup")
	}
	if cutoff.Before(startedAt.Add(-nonceRetention-time.Second)) || cutoff.After(startedAt.Add(-nonceRetention+time.Second)) {
		t.Fatalf("nonce purge cutoff = %s, want about %s before start", cutoff, nonceRetention)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("nonce purge did not stop after context cancellation")
	}
}
