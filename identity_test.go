package main

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestClaimOnlyOnceAcrossConnections(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	a, err := openApp(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	b, err := openApp(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	claim, err := a.issueClaim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, candidate := range []*app{a, b} {
		wg.Go(func() { _, err := candidate.claim(ctx, claim, "operator", "just-for-this-test", "en"); results <- err })
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, errUnavailable) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful claims, want exactly 1", successes)
	}
	if _, err = a.issueClaim(ctx); !errors.Is(err, errUnavailable) {
		t.Fatalf("claim reissued: %v", err)
	}
}
