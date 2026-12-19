package writehold

import (
	"errors"
	"testing"
	"time"
)

func TestHoldCoversThePathAndBelow(t *testing.T) {
	release := Hold("/data/energystats")
	defer release()
	write := func() error { return nil }

	for target, held := range map[string]bool{
		"/data/energystats":               true,
		"/data/energystats/chains/a.json": true,
		"/data/energystats-other/a.json":  false,
		"/data/runtime.json":              false,
	} {
		if got := errors.Is(Do(target, write), ErrHeld); got != held {
			t.Errorf("Do(%q) held = %v, want %v", target, got, held)
		}
	}
	release()
	release()
	if err := Do("/data/energystats/a.json", write); err != nil {
		t.Errorf("Do after release = %v", err)
	}
}

func TestHoldWaitsForAWriteInFlight(t *testing.T) {
	started, finish, held := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		_ = Do("/data/a", func() error {
			close(started)
			<-finish
			return nil
		})
	}()
	<-started
	go func() {
		defer Hold("/data/a")()
		close(held)
	}()
	select {
	case <-held:
		t.Fatal("Hold returned while a write ran")
	case <-time.After(50 * time.Millisecond):
	}
	close(finish)
	<-held
}
