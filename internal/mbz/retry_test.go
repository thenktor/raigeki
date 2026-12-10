package mbz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/queue"
)

// MusicBrainz answers 503 with a Retry-After when it is under load. The client
// has to retry instead of falling back to name matching.
func TestGetEntityRetriesBusyResponses(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"title":"Nude","length":255000}`))
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	track, err := c.GetTrack(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if track.Title != "Nude" || track.LengthMs != 255000 {
		t.Fatalf("unexpected track: %+v", track)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("server was called %d times, want 2", got)
	}
}

func TestGetEntityDoesNotRetryNotFound(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	if _, err := c.GetTrack(context.Background(), uuid.New()); err == nil {
		t.Fatal("expected an error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("server was called %d times, want 1", got)
	}
}

func TestGetEntityGivesUpAfterMaxAttempts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	if _, err := c.GetTrack(context.Background(), uuid.New()); err == nil {
		t.Fatal("expected an error")
	}
	if got := calls.Load(); int(got) != maxAttempts {
		t.Fatalf("server was called %d times, want %d", got, maxAttempts)
	}
}

func TestParseRetryAfter(t *testing.T) {
	if d := parseRetryAfter("2"); d != 2*time.Second {
		t.Errorf("got %v, want 2s", d)
	}
	if d := parseRetryAfter(""); d != 0 {
		t.Errorf("got %v, want 0", d)
	}
	if d := parseRetryAfter("nonsense"); d != 0 {
		t.Errorf("got %v, want 0", d)
	}
}

func newTestClient(url string) *MusicBrainzClient {
	return &MusicBrainzClient{
		url:          url,
		userAgent:    "raigeki-test",
		requestQueue: queue.NewRequestQueue(100, 100),
	}
}

// The wait has to cover the server's Retry-After plus a small margin: waiting
// exactly as long as asked lands on the boundary and earns another 503.
func TestRetryDelay(t *testing.T) {
	tests := []struct {
		attempt    int
		retryAfter time.Duration
		want       time.Duration
	}{
		{1, time.Second, 1050 * time.Millisecond},
		{2, time.Second, 1050 * time.Millisecond},
		{1, 3 * time.Second, 3050 * time.Millisecond},
		{1, 0, 550 * time.Millisecond},                              // no header: increasing base delay
		{2, 0, 1050 * time.Millisecond},                             //
		{1, 30 * time.Second, 30*time.Second + 50*time.Millisecond}, // server's Retry-After is followed, even beyond the cap
		{1, 10 * time.Second, 10*time.Second + 50*time.Millisecond}, // ditto
	}
	for _, tc := range tests {
		if got := retryDelay(tc.attempt, tc.retryAfter); got != tc.want {
			t.Errorf("retryDelay(%d, %v) = %v, want %v", tc.attempt, tc.retryAfter, got, tc.want)
		}
	}
}

// A 503 is about the whole client, not one request: MusicBrainz declines every
// request from the IP until the average drops, so a second request has to wait
// for the cooldown instead of hitting the server right away.
func TestBusyResponsePausesTheClient(t *testing.T) {
	var mu sync.Mutex
	var hits []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		mu.Unlock()
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = c.GetTrack(context.Background(), uuid.New()) }()
	// the second request starts while the first one is paused
	time.Sleep(150 * time.Millisecond)
	go func() { defer wg.Done(); _, _ = c.GetTrack(context.Background(), uuid.New()) }()
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(hits) < 2 {
		t.Fatalf("server saw %d requests, want at least 2", len(hits))
	}
	gap := hits[1].Sub(hits[0])
	if gap < 400*time.Millisecond {
		t.Fatalf("second request reached the server after %v, want it to wait for the cooldown", gap)
	}
}

func TestCooldownKeepsTheLongerWait(t *testing.T) {
	c := &MusicBrainzClient{}
	c.coolDown(200 * time.Millisecond)
	c.coolDown(50 * time.Millisecond)
	if left := c.cooldownLeft(); left < 100*time.Millisecond {
		t.Fatalf("cooldownLeft() = %v, a shorter cooldown must not shorten a longer one", left)
	}
}
