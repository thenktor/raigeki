package engine

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// A panic in a startup task must be logged instead of terminating the process:
// a plain goroutine panic takes the whole server down, which turns one bad data
// set into a restart loop.
func TestSafeGoRecoversFromPanic(t *testing.T) {
	l := zerolog.Nop()

	ran := make(chan struct{})
	safeGo(&l, "test", func() {
		defer close(ran)
		panic("boom")
	})

	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not run")
	}

	// give the deferred recover a moment; if it did not run the process would
	// already be gone and this test would never report a result
	time.Sleep(50 * time.Millisecond)

	var after atomic.Bool
	safeGo(&l, "after", func() { after.Store(true) })
	deadline := time.Now().Add(2 * time.Second)
	for !after.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !after.Load() {
		t.Fatal("subsequent background task did not run")
	}
}
