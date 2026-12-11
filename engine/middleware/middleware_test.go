package middleware

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccessLogDeduperLogsFirstThreeThenSuppresses(t *testing.T) {
	d := newAccessLogDeduper()
	now := time.Now()

	for i := 1; i <= accessRepeatThreshold; i++ {
		lines := d.observe("k", "base", "ip1", true, now)
		require.Len(t, lines, 1, "entry %d is logged normally", i)
		assert.Equal(t, "base", lines[0].msg)
		assert.Equal(t, "ip1", lines[0].ip)
	}

	// from the 4th identical entry on, nothing is logged before the interval
	assert.Empty(t, d.observe("k", "base", "ip1", true, now.Add(time.Second)))
	assert.Empty(t, d.observe("k", "base", "ip1", true, now.Add(5*time.Second)))

	// after the interval, a summary counting only what was suppressed since the
	// last emitted line: 6 entries so far, 3 logged normally -> repeated 3
	lines := d.observe("k", "base", "ip1", true, now.Add(accessRepeatInterval))
	require.Len(t, lines, 1)
	assert.Equal(t, "base - last message repeated 3 times", lines[0].msg)

	assert.Empty(t, d.observe("k", "base", "ip1", true, now.Add(accessRepeatInterval+time.Second)))
	lines = d.observe("k", "base", "ip1", true, now.Add(2*accessRepeatInterval))
	require.Len(t, lines, 1)
	assert.Equal(t, "base - last message repeated 2 times", lines[0].msg, "count is since the last emitted line, not since the run started")
}

func TestAccessLogDeduperIdleRunStartsOver(t *testing.T) {
	d := newAccessLogDeduper()
	now := time.Now()

	// a healthy but slow endpoint: three entries over days, all normal
	for i := 0; i < 3; i++ {
		lines := d.observe("export", "base", "ip1", true, now.Add(time.Duration(i)*24*time.Hour))
		require.Len(t, lines, 1, "entry %d after a long idle gap is normal, not a summary", i)
		assert.Equal(t, "base", lines[0].msg)
	}
	// the 4th entry a day later must still be normal — the run went idle
	lines := d.observe("export", "base", "ip1", true, now.Add(4*24*time.Hour))
	require.Len(t, lines, 1)
	assert.Equal(t, "base", lines[0].msg, "no degenerate lifetime summary on slow endpoints")
	assert.NotContains(t, lines[0].msg, "repeated")
}

func TestAccessLogDeduperInterleavedKeysSuppressIndependently(t *testing.T) {
	d := newAccessLogDeduper()
	now := time.Now()

	// two spammers alternating on the same path: each key gets its own
	// threshold instead of every request resetting the suppression
	var logged int
	for i := 0; i < 12; i++ {
		logged += len(d.observe("a", "base-a", "ipA", true, now))
		logged += len(d.observe("b", "base-b", "ipB", true, now))
	}
	assert.Equal(t, 2*accessRepeatThreshold, logged, "3 normal lines per key, then silence")

	// after the interval each key gets its own summary, with its own IP
	linesA := d.observe("a", "base-a", "ipA", true, now.Add(accessRepeatInterval))
	require.Len(t, linesA, 1)
	assert.Equal(t, "base-a - last message repeated 10 times", linesA[0].msg, "12 suppressed after 3 normal = 10 since the last line")
	assert.Equal(t, "ipA", linesA[0].ip)
	linesB := d.observe("b", "base-b", "ipB", true, now.Add(accessRepeatInterval))
	require.Len(t, linesB, 1)
	assert.Equal(t, "base-b - last message repeated 10 times", linesB[0].msg)
	assert.Equal(t, "ipB", linesB[0].ip)
}

func TestAccessLogDeduperEvictsOldestKeyWithItsSummary(t *testing.T) {
	d := newAccessLogDeduper()
	now := time.Now()

	// a suppressed run on the oldest key
	for i := 0; i < accessRepeatThreshold+7; i++ {
		d.observe("old", "base-old", "ipOld", false, now)
	}
	// fill the map up to the cap with fresh keys (all emitted at later times)
	for i := 0; i < accessDeduperMaxKeys-1; i++ {
		d.observe(fmt.Sprintf("k%d", i), "base", "ip", true, now.Add(time.Duration(i+1)*time.Second))
	}
	require.Len(t, d.entries, accessDeduperMaxKeys)

	// the next new key evicts "old" and emits its pending summary first —
	// detached from the triggering request, at the level of its own path
	lines := d.observe("new", "base-new", "ipNew", true, now.Add(accessDeduperMaxKeys*time.Second))
	require.Len(t, lines, 2)
	assert.Equal(t, "base-old - last message repeated 7 times", lines[0].msg)
	assert.Equal(t, "ipOld", lines[0].ip)
	assert.True(t, lines[0].detached)
	assert.False(t, lines[0].api, "inherits the level of the evicted key's path, not the trigger's")
	assert.Equal(t, "base-new", lines[1].msg)
	assert.Len(t, d.entries, accessDeduperMaxKeys, "the map stays capped")
	_, stillThere := d.entries["old"]
	assert.False(t, stillThere)
}

func TestLoggerAccessLineHasIPAndSuppressesRepeats(t *testing.T) {
	var buf bytes.Buffer
	l := zerolog.New(&buf).Level(zerolog.DebugLevel)

	handler := WithRequestID(Logger(&l)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})))

	for i := 0; i < accessRepeatThreshold+7; i++ {
		req := httptest.NewRequest(http.MethodPost, "/apis/listenbrainz/1/1/submit-listens", nil)
		req.RemoteAddr = "127.0.0.1:9999" // local proxy peer, XFF is trusted
		req.Header.Set("X-Forwarded-For", "192.0.2.55")
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}

	out := buf.String()
	accessLines := func() []string {
		var lines []string
		for _, ln := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.Contains(ln, `"type":"access"`) {
				lines = append(lines, ln)
			}
		}
		return lines
	}

	lines := accessLines()
	assert.Len(t, lines, accessRepeatThreshold, "only the first N identical entries are logged")
	for _, ln := range lines {
		assert.Contains(t, ln, `"ip":"192.0.2.55"`, "every access line carries the source IP")
		assert.Contains(t, ln, "Responded with 404")
		assert.Contains(t, ln, `"request_id":"`)
	}
	assert.NotContains(t, out, "last message repeated", "no summary before the interval passes")
}

func TestLoggerAccessLineUsesForwardedIP(t *testing.T) {
	var buf bytes.Buffer
	l := zerolog.New(&buf).Level(zerolog.DebugLevel)

	handler := Logger(&l)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/apis/web/v1/health", nil)
	req.RemoteAddr = "10.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "203.0.113.7") // single entry: replace-style proxy
	handler.ServeHTTP(httptest.NewRecorder(), req)

	assert.Contains(t, buf.String(), `"ip":"203.0.113.7"`)
	assert.Contains(t, buf.String(), `"level":"info"`, "api paths stay at info level")
}
