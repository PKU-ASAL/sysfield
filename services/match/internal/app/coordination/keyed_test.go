package coordination

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestKeyedRunsFIFOAndCancellationDoesNotBlockNext(t *testing.T) {
	c := NewKeyed()
	started := make(chan struct{})
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- c.Run(context.Background(), "team-a", func(context.Context) error { close(started); <-release; return nil })
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	waiting := make(chan error, 1)
	go func() {
		waiting <- c.Run(ctx, "team-a", func(context.Context) error { t.Error("cancelled waiter ran"); return nil })
	}()
	cancel()
	if err := <-waiting; err != context.Canceled {
		t.Fatalf("cancelled waiter: %v", err)
	}
	second := make(chan error, 1)
	go func() { second <- c.Run(context.Background(), "team-a", func(context.Context) error { return nil }) }()
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

func TestKeyedAllowsDifferentScopesToProgress(t *testing.T) {
	c := NewKeyed()
	block := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_ = c.Run(context.Background(), "team-a", func(context.Context) error { close(started); <-block; return nil })
	}()
	<-started
	done := make(chan error, 1)
	go func() { done <- c.Run(context.Background(), "team-b", func(context.Context) error { return nil }) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("independent scope blocked")
	}
	close(block)
}

func TestKeyedPreservesArrivalOrder(t *testing.T) {
	c := NewKeyed()
	release := make(chan struct{})
	var mu sync.Mutex
	order := []int{}
	started := make(chan struct{})
	go func() {
		_ = c.Run(context.Background(), "x", func(context.Context) error {
			close(started)
			<-release
			mu.Lock()
			order = append(order, 1)
			mu.Unlock()
			return nil
		})
	}()
	<-started
	done := make(chan struct{}, 2)
	for i := 2; i <= 3; i++ {
		i := i
		go func() {
			_ = c.Run(context.Background(), "x", func(context.Context) error {
				mu.Lock()
				order = append(order, i)
				mu.Unlock()
				done <- struct{}{}
				return nil
			})
		}()
		deadline := time.Now().Add(time.Second)
		for {
			c.mu.Lock()
			n := len(c.scopes["x"].queue)
			c.mu.Unlock()
			if n >= i-1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("waiter did not enqueue")
			}
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	<-done
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
		t.Fatalf("order=%v", order)
	}
}

func TestKeyedPanicReleasesScope(t *testing.T) {
	c := NewKeyed()
	func() {
		defer func() { _ = recover() }()
		_ = c.Run(context.Background(), "x", func(context.Context) error { panic("test") })
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Run(ctx, "x", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.scopes) != 0 {
		t.Fatal("idle scopes retained")
	}
}
