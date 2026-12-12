package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The graceful shutdown path — signal in, background context canceled, HTTP server
// drained, exit 0 — is exercised against a real child process: the engine's cfg is
// loaded once per process, so a second in-process instance could not bind its own
// port in a test binary.
func TestShutdownOnSIGTERM(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "raigeki")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	cmd := exec.Command(bin, "server")
	cmd.Env = append(os.Environ(),
		"RAIGEKI_DB_DIR="+filepath.Join(t.TempDir(), "db"),
		"RAIGEKI_BIND_ADDR=127.0.0.1",
		"RAIGEKI_LISTEN_PORT="+strconv.Itoa(port),
		"RAIGEKI_DEFAULT_USERNAME=test",
		"RAIGEKI_DEFAULT_PASSWORD=testuser123",
		"RAIGEKI_DISABLE_MUSICBRAINZ=true",
		"RAIGEKI_DISABLE_DEEZER=true",
		"RAIGEKI_DISABLE_COVER_ART_ARCHIVE=true",
		"RAIGEKI_SKIP_IMPORT=true",
		"RAIGEKI_LOG_LEVEL=info",
	)
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
			cmd.Process.Kill()
		}
	})

	// wait until the web server answers
	health := fmt.Sprintf("http://127.0.0.1:%d/apis/web/v1/health", port)
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := client.Get(health)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start, logs:\n%s", logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case err := <-wait:
		require.NoError(t, err, "the server must exit 0 after SIGTERM, logs:\n%s", logs.String())
	case <-time.After(30 * time.Second):
		t.Fatalf("server did not shut down after SIGTERM, logs:\n%s", logs.String())
	}

	out := logs.String()
	assert.Contains(t, out, "Received server shutdown notice")
	assert.Contains(t, out, "Shutdown successful")
}
