package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/FlogFr/bosun/internal/oidctest"
	"github.com/FlogFr/bosun/internal/server"
	"github.com/FlogFr/bosun/internal/testpki"
	"github.com/FlogFr/bosun/internal/upstream"
)

// Verifies: CLI-001
func TestRun_Version(t *testing.T) {
	old := version
	version = "v1.2.3-test"
	t.Cleanup(func() { version = old })

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--version"}, &stdout, &stderr, server.Options{})

	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got, want := stdout.String(), "v1.2.3-test\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

// Verifies: CLI-002
func TestRun_UsageError(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "no flag", args: nil},
		{name: "unknown flag", args: []string{"--no-such-flag"}},
		{name: "incomplete flag", args: []string{"--config"}},
		{name: "positional argument", args: []string{"serve"}},
		{name: "positional argument after config", args: []string{"--config", "bosun.yaml", "serve"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), tt.args, &stdout, &stderr, server.Options{})

			if code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), "Usage of bosun:") {
				t.Errorf("stderr = %q, want usage", stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

// Verifies: CLI-003
func TestRun_Help(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{arg}, &stdout, &stderr, server.Options{})

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			for _, flag := range []string{"-version", "-config"} {
				if !strings.Contains(stdout.String(), "Usage of bosun:") || !strings.Contains(stdout.String(), flag) {
					t.Errorf("stdout = %q, want usage listing %s", stdout.String(), flag)
				}
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

// writeConfig writes a configuration file for a fake IdP, a gateway
// certificate and an unreachable upstream, plus extra YAML.
func writeConfig(t *testing.T, upstreamYAML string) string {
	t.Helper()
	dir := t.TempDir()
	idp := oidctest.New(t)
	ca := testpki.NewCA(t, "gateway-ca")
	certPEM, keyPEM := ca.IssueServer(t, "127.0.0.1")
	cfg := fmt.Sprintf(`
listen:
  address: 127.0.0.1:0
  tlsCertFile: %s
  tlsKeyFile: %s
health:
  address: 127.0.0.1:0
identityProviders:
  - name: keycloak
    issuerURL: %s
    clientID: kubernetes
    caFile: %s
%s`, testpki.WriteFile(t, dir, "tls.crt", certPEM), testpki.WriteFile(t, dir, "tls.key", keyPEM),
		idp.Issuer, idp.CAFile(t), upstreamYAML)
	return testpki.WriteFile(t, dir, "bosun.yaml", []byte(cfg))
}

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// Verifies: CLI-004, LOG-001
func TestRun_ServesWithConfig(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, fmt.Sprintf("upstream:\n  server: https://127.0.0.1:1\n  tokenFile: %s\n",
		testpki.WriteFile(t, dir, "token", []byte("t"))))

	ctx, cancel := context.WithCancel(context.Background())
	health := make(chan net.Addr, 1)
	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"--config", path}, &stdout, &stderr, server.Options{
			Listening: func(_, h net.Addr) { health <- h },
		})
	}()
	addr := <-health
	resp, err := http.Get("http://" + addr.String() + "/healthz") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz = %d", resp.StatusCode)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	// LOG-001: every line on stdout is a JSON object with time, level, msg.
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if !strings.HasPrefix(line, `{"time":`) || !strings.Contains(line, `"level":`) || !strings.Contains(line, `"msg":`) {
			t.Errorf("log line %q is not a JSON object with time, level and msg", line)
		}
	}
}

// Verifies: CLI-005, UPSTR-002
func TestRun_RefusesToStart(t *testing.T) {
	invalid := filepath.Join(t.TempDir(), "invalid.yaml")
	if err := os.WriteFile(invalid, []byte("identityProviders: []\nunknown: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, path, want string
	}{
		{"missing file", filepath.Join(t.TempDir(), "missing.yaml"), "read configuration"},
		{"invalid file", invalid, `unknown field "unknown"`},
		// UPSTR-002: in-cluster mode outside a pod.
		{"not in a pod", writeConfig(t, ""), "does not run in a Kubernetes pod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"--config", tt.path}, &stdout, &stderr, server.Options{
				Upstream: upstream.Options{LookupEnv: func(string) (string, bool) { return "", false }},
			})
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.want)
			}
		})
	}
}
