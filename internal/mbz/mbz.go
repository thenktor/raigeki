// package mbz provides functions for interacting with the musicbrainz api
package mbz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/queue"
)

type MusicBrainzArea struct {
	Name           string   `json:"name"`
	Iso3166_1Codes []string `json:"iso-3166-1-codes"`
}

type MusicBrainzClient struct {
	url          string
	userAgent    string
	requestQueue *queue.RequestQueue

	// cooldownUntil pauses every request of this client after MusicBrainz
	// answered 503: it declines all requests from an IP until the average is
	// back under its limit, so continuing at the normal pace only extends the
	// block. Stored as unix nanoseconds.
	cooldownUntil atomic.Int64
}

type MusicBrainzCaller interface {
	GetArtistPrimaryAliases(ctx context.Context, id uuid.UUID) ([]string, error)
	GetReleaseTitles(ctx context.Context, RGID uuid.UUID) ([]string, error)
	GetTrack(ctx context.Context, id uuid.UUID) (*MusicBrainzTrack, error)
	GetReleaseGroup(ctx context.Context, id uuid.UUID) (*MusicBrainzReleaseGroup, error)
	GetRelease(ctx context.Context, id uuid.UUID) (*MusicBrainzRelease, error)
	Shutdown()
}

func NewMusicBrainzClient() *MusicBrainzClient {
	ret := new(MusicBrainzClient)
	ret.url = cfg.MusicBrainzUrl()
	ret.userAgent = cfg.UserAgent()
	rps := cfg.MusicBrainzRateLimit()
	ret.requestQueue = queue.NewRequestQueue(rps, int(math.Ceil(rps)))
	return ret
}

func (c *MusicBrainzClient) Shutdown() {
	c.requestQueue.Shutdown()
}

// cooldownLeft is how long the client still has to stay quiet.
func (c *MusicBrainzClient) cooldownLeft() time.Duration {
	until := c.cooldownUntil.Load()
	if until == 0 {
		return 0
	}
	return time.Until(time.Unix(0, until))
}

// coolDown blocks all requests for d, counted from now. A longer cooldown that
// is already running is kept.
func (c *MusicBrainzClient) coolDown(d time.Duration) {
	if d <= 0 {
		return
	}
	until := time.Now().Add(d).UnixNano()
	for {
		cur := c.cooldownUntil.Load()
		if cur >= until || c.cooldownUntil.CompareAndSwap(cur, until) {
			return
		}
	}
}

// StatusError is returned for non-2xx responses so callers can decide whether
// a request is worth retrying, and — exported — so they can tell a server-state
// answer apart from a per-entity miss.
type StatusError struct {
	Code       int
	Status     string
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("received non-ok status from MusicBrainz: %s", e.Status)
}

// Busy reports whether MusicBrainz asked us to come back later (it answers 503
// with a Retry-After when it is under load): the server is declining requests
// from this IP right now, not just this one entity.
func (e *StatusError) Busy() bool {
	switch e.Code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

const (
	maxAttempts    = 3
	retryBaseDelay = 500 * time.Millisecond
	retryMaxDelay  = 5 * time.Second
	// retryMargin is added to every wait. Retry-After is what the server
	// measured on its side, so landing exactly on the boundary tends to earn
	// another 503. Half the round trip plus scheduling jitter is what has to be
	// covered, 50ms does that with room to spare and costs nothing: it only
	// applies to the two retries of a request that failed anyway.
	retryMargin = 50 * time.Millisecond
)

// retryDelay returns how long to wait before the next attempt. A Retry-After
// the server sent is followed as-is (plus the margin), even beyond
// retryMaxDelay — the server measured it on its side. The cap only applies to
// our own backoff when no header was sent.
func retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return retryAfter + retryMargin
	}
	return min(retryBaseDelay*time.Duration(attempt)+retryMargin, retryMaxDelay)
}

func (c *MusicBrainzClient) getEntity(ctx context.Context, fmtStr string, id uuid.UUID, result any) error {
	l := logger.FromContext(ctx)
	url := fmt.Sprintf(fmtStr, c.url, id.String())
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		l.Err(err).Msg("Failed to build MusicBrainz request")
		return fmt.Errorf("getEntity: %w", err)
	}

	var body []byte
	for attempt := 1; ; attempt++ {
		if wait := c.cooldownLeft(); wait > 0 {
			l.Debug().Dur("wait", wait).Msg("MusicBrainz asked us to slow down, waiting")
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return fmt.Errorf("getEntity: %w", ctx.Err())
			}
		}
		l.Debug().Msg("Adding MusicBrainz request to queue")
		body, err = c.queue(ctx, req)
		if err == nil {
			break
		}
		var statusErr *StatusError
		if !errors.As(err, &statusErr) || !statusErr.Busy() || attempt >= maxAttempts {
			l.Err(err).Msg("MusicBrainz request failed")
			return fmt.Errorf("getEntity: %w", err)
		}

		delay := retryDelay(attempt, statusErr.RetryAfter)
		// A 503 is not about this one request: MusicBrainz declines everything
		// from the IP until the average drops, so the whole client has to wait.
		if statusErr.Code == http.StatusServiceUnavailable || statusErr.Code == http.StatusTooManyRequests {
			c.coolDown(delay)
		}
		l.Warn().Str("status", statusErr.Status).Int("attempt", attempt).
			Dur("retry_in", delay).Msg("MusicBrainz is busy, retrying")

		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return fmt.Errorf("getEntity: %w", ctx.Err())
		}
	}

	err = json.Unmarshal(body, result)
	if err != nil {
		l.Err(err).Str("body", string(body)).Msg("Failed to unmarshal MusicBrainz response body")
		return fmt.Errorf("getEntity: %w", err)
	}

	return nil
}

func (c *MusicBrainzClient) queue(ctx context.Context, req *http.Request) ([]byte, error) {
	l := logger.FromContext(ctx)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resultChan := c.requestQueue.Enqueue(func(client *http.Client, done chan<- queue.RequestResult) {
		resp, err := client.Do(req)
		if err != nil {
			l.Err(err).Str("url", req.RequestURI).Msg("Failed to contact MusicBrainz")
			done <- queue.RequestResult{Err: err}
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			done <- queue.RequestResult{Err: &StatusError{
				Code:       resp.StatusCode,
				Status:     resp.Status,
				RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			}}
			return
		}

		body, err := io.ReadAll(resp.Body)
		done <- queue.RequestResult{Body: body, Err: err}
	})

	result := <-resultChan
	return result.Body, result.Err
}

// parseRetryAfter understands both forms of the header: delta seconds and a
// HTTP date. It returns 0 when the header is missing or unparsable.
func parseRetryAfter(value string) time.Duration {
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}
