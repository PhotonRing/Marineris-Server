package store

import (
	"context"
	"testing"
	"time"
)

// Tests change the clock while Marineris works in the background: the race
// detector must have nothing to say.
func TestTheClockChangesWhileTheStoreIsUsed(t *testing.T) {
	t.Parallel()
	s, err := OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			s.now()
		}
	}()
	later := time.Now().UTC().Add(time.Hour)
	for range 100 {
		s.SetClock(func() time.Time { return later })
	}
	<-done
	if got := s.now(); !got.Equal(later) {
		t.Fatalf("clock: %v, want %v", got, later)
	}
}
