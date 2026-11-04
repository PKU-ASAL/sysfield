package coordination

import (
	"context"
	"testing"
	"time"
)

func TestCampaignWriterPreventsTeamOvertake(t *testing.T) {
	c := NewResources()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 3)
	go func() {
		done <- c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"a"}}, func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	writer := make(chan struct{})
	wrRelease := make(chan struct{})
	go func() {
		done <- c.RunCampaign(context.Background(), "c", func(context.Context) error { close(writer); <-wrRelease; return nil })
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		n := len(c.pending)
		c.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("writer failed to enqueue")
		}
		time.Sleep(time.Millisecond)
	}
	late := make(chan struct{})
	go func() {
		done <- c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"b"}}, func(context.Context) error { close(late); return nil })
	}()
	if err := c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "other", TeamIDs: [2]string{"a"}}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-writer
	select {
	case <-late:
		t.Fatal("team overtook campaign writer")
	default:
	}
	close(wrRelease)
	for i := 0; i < 3; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.active) != 0 || len(c.pending) != 0 {
		t.Fatal("idle state retained")
	}
}
func TestResourceCancellationAndPanicRelease(t *testing.T) {
	c := NewResources()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.RunParticipants(ctx, ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"a"}}, func(context.Context) error { t.Fatal("cancelled callback ran"); return nil }); err != context.Canceled {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		_ = c.RunCampaign(context.Background(), "c", func(context.Context) error { panic("test") })
	}()
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.RunParticipants(ctx, ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"a"}}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestCancelledCampaignWaiterUnblocksOtherTeam(t *testing.T) {
	c := NewResources()
	entered := make(chan struct{})
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"a"}}, func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- c.RunCampaign(ctx, "c", func(context.Context) error { t.Error("cancelled writer executed"); return nil })
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		n := len(c.pending)
		c.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("writer failed to enqueue")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if err := c.RunParticipants(ctx2, ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"b"}}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.active) != 0 || len(c.pending) != 0 {
		t.Fatal("idle state retained")
	}
}

func TestSharedParticipantsConflictAcrossEitherSeat(t *testing.T) {
	c := NewResources()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"red", "blue"}}, func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	for _, teams := range [][2]string{{"blue", "other"}, {"other", "red"}, {"blue", "red"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		err := c.RunParticipants(ctx, ParticipantScope{CampaignID: "c", TeamIDs: teams}, func(context.Context) error { t.Error("shared participant interleaved"); return nil })
		cancel()
		if err != context.DeadlineExceeded {
			t.Fatalf("got %v", err)
		}
	}
	if err := c.RunParticipants(context.Background(), ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"unrelated", ""}}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
