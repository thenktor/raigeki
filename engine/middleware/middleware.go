package middleware

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/utils"
)

const requestIDKey MiddlewareContextKey = "requestID"

const base62Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func GenerateRequestID() string {
	const length = 8 // ~0.23% chance of collision in 1M requests
	id := make([]byte, length)
	for i := 0; i < length; i++ {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(base62Chars))))
		id[i] = base62Chars[n.Int64()]
	}
	return string(id)
}

func WithRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := GenerateRequestID()
		ctx := context.WithValue(r.Context(), requestIDKey, reqID)

		w.Header().Set("X-Request-ID", reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// GetRequestID extracts the request ID from context
func GetRequestID(ctx context.Context) string {
	if val, ok := ctx.Value(requestIDKey).(string); ok {
		return val
	}
	return ""
}

const (
	// accessRepeatThreshold: the first N identical access entries per key are
	// logged normally; from N+1 on they are suppressed.
	accessRepeatThreshold = 3
	// accessRepeatInterval: a "last message repeated X times" summary is logged
	// at most this often per key while the same entry keeps repeating.
	accessRepeatInterval = 10 * time.Second
	// accessDeduperMaxKeys caps the per-key state; the least recently emitted
	// key is evicted first. Keys are bounded by method x path x status x IP, so
	// this is only a guard against many distinct sources.
	accessDeduperMaxKeys = 256
)

// accessLogDeduper suppresses runs of identical access log entries. The key is
// method + path + status + IP — deliberately without the query string and the
// response time, so a hammering client collapses into one key. State is kept
// per key, so interleaved spammers are suppressed independently.
type accessLogDeduper struct {
	mu      sync.Mutex
	entries map[string]*accessEntry
}

type accessEntry struct {
	base       string
	ip         string
	api        bool
	count      int
	lastLogged int
	lastEmit   time.Time
	lastSeen   time.Time
}

// accessLine is one log line the deduper lets through. detached lines come from
// an evicted key and are logged through the base logger (no request ID of the
// triggering request), at the level of the path they belong to.
type accessLine struct {
	msg      string
	ip       string
	api      bool
	detached bool
}

func newAccessLogDeduper() *accessLogDeduper {
	return &accessLogDeduper{entries: make(map[string]*accessEntry)}
}

// observe decides which messages to log for an access entry. key identifies the
// repeating unit, base the message without the per-request duration. It returns
// the lines to emit: the normal line, or a repeat summary at most once per
// interval per key — nothing while a run is being suppressed.
func (d *accessLogDeduper) observe(key, base, ip string, api bool, now time.Time) []accessLine {
	d.mu.Lock()
	defer d.mu.Unlock()

	var pending []accessLine
	e, ok := d.entries[key]
	if !ok {
		if len(d.entries) >= accessDeduperMaxKeys {
			if evicted := d.evictOldestLocked(); evicted != nil {
				pending = append(pending, *evicted)
			}
		}
		e = &accessEntry{base: base, ip: ip, api: api}
		d.entries[key] = e
	}

	// A run that has been idle for longer than the interval starts over with a
	// normal line — "repeated" only counts consecutive entries, and a slow but
	// healthy endpoint must not degenerate into a lifetime summary.
	if now.Sub(e.lastSeen) > accessRepeatInterval {
		e.count, e.lastLogged, e.lastEmit = 0, 0, now
	}
	e.lastSeen = now

	e.count++
	if e.count <= accessRepeatThreshold {
		e.lastLogged = e.count
		return append(pending, accessLine{msg: base, ip: e.ip, api: api})
	}
	if now.Sub(e.lastEmit) < accessRepeatInterval {
		return pending
	}
	e.lastEmit = now
	repeated := e.count - e.lastLogged
	e.lastLogged = e.count
	return append(pending, accessLine{
		msg: fmt.Sprintf("%s - last message repeated %d times", base, repeated),
		ip:  e.ip,
		api: api,
	})
}

// evictOldestLocked drops the key whose last emission was longest ago and
// returns its final summary if it was being suppressed (count past the
// threshold), so the total is not lost. Callers must hold d.mu.
func (d *accessLogDeduper) evictOldestLocked() *accessLine {
	var oldestKey string
	var oldest time.Time
	var oldestEntry *accessEntry
	first := true
	for k, e := range d.entries {
		if first || e.lastEmit.Before(oldest) {
			oldestKey, oldest, oldestEntry, first = k, e.lastEmit, e, false
		}
	}
	delete(d.entries, oldestKey)
	if oldestEntry != nil && oldestEntry.count > accessRepeatThreshold {
		return &accessLine{
			msg:      fmt.Sprintf("%s - last message repeated %d times", oldestEntry.base, oldestEntry.count-oldestEntry.lastLogged),
			ip:       oldestEntry.ip,
			api:      oldestEntry.api,
			detached: true,
		}
	}
	return nil
}

// Logger logs requests and injects a request-scoped logger with a request ID into the context.
func Logger(baseLogger *zerolog.Logger) func(next http.Handler) http.Handler {
	deduper := newAccessLogDeduper()
	return func(next http.Handler) http.Handler {
		fn := func(w http.ResponseWriter, r *http.Request) {
			reqID := GetRequestID(r.Context())

			loggerCtx := baseLogger.With().Str("request_id", reqID)

			for key, values := range r.URL.Query() {
				if strings.Contains(strings.ToLower(key), "password") {
					continue
				}
				if len(values) > 0 {
					loggerCtx = loggerCtx.Str(fmt.Sprintf("query.%s", key), values[0])
				}
			}

			l := loggerCtx.Logger()

			// Inject logger into context
			r = logger.Inject(r, &l)

			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			t1 := time.Now()
			defer func() {
				t2 := time.Now()
				if rec := recover(); rec != nil {
					l.Error().
						Str("type", "error").
						Timestamp().
						Interface("recover_info", rec).
						Bytes("debug_stack", debug.Stack()).
						Msg("log system error")
					utils.WriteError(ww, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}

				pathS := strings.Split(r.URL.Path, "/")
				ip := utils.ClientIP(r)
				base := fmt.Sprintf("Received %s %s - Responded with %d",
					r.Method, r.URL.Path, ww.Status())
				msg := fmt.Sprintf("%s in %.2fms", base, float64(t2.Sub(t1).Nanoseconds())/1_000_000.0)
				key := base + " " + ip

				isAPI := len(pathS) > 1 && pathS[1] == "apis"
				lines := deduper.observe(key, base, ip, isAPI, t2)
				for _, line := range lines {
					out := line.msg
					if out == base {
						out = msg // the normal line keeps the response time
					}
					// A line from an evicted key belongs to no current
					// request: log it through the base logger so it carries
					// no foreign request_id, at the level of its own path.
					lg := l
					if line.detached {
						lg = *baseLogger
					}
					if line.api {
						lg.Info().Str("type", "access").Str("ip", line.ip).Timestamp().Msg(out)
					} else {
						lg.Debug().Str("type", "access").Str("ip", line.ip).Timestamp().Msg(out)
					}
				}
			}()

			next.ServeHTTP(ww, r)
		}
		return http.HandlerFunc(fn)
	}
}
