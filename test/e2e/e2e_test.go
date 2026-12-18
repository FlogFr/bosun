//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/oidctest"
	"github.com/FlogFr/bosun/internal/server"
	"github.com/FlogFr/bosun/internal/testpki"
)

// requestTimeout bounds each request so that a broken stream fails the test
// instead of hanging it.
const requestTimeout = 30 * time.Second

// bosun is a Bosun gateway running in the test process.
type bosun struct {
	url    string
	addr   string
	client *http.Client
	roots  *x509.CertPool
	idp    *oidctest.IdP
}

// startBosun runs Bosun in front of the cluster. credential selects how
// Bosun authenticates to the API server: "tokenFile" or "clientCertificate".
func startBosun(t *testing.T, c *cluster, credential string) *bosun {
	t.Helper()
	dir := t.TempDir()
	b := &bosun{idp: oidctest.New(t)}

	var upstreamCredential string
	switch credential {
	case "tokenFile":
		upstreamCredential = "tokenFile: " + testpki.WriteFile(t, dir, "token", []byte(bosunToken))
	case "clientCertificate":
		cert, key := c.ca.IssueClient(t, bosunCertUser)
		upstreamCredential = fmt.Sprintf("clientCertificateFile: %s, clientKeyFile: %s",
			testpki.WriteFile(t, dir, "client.crt", cert), testpki.WriteFile(t, dir, "client.key", key))
	default:
		t.Fatalf("unknown credential %q", credential)
	}

	gwCA := testpki.NewCA(t, "gateway-ca")
	gwCert, gwKey := gwCA.IssueServer(t, "127.0.0.1")
	cfg, err := config.Parse(fmt.Appendf(nil, `
listen: {address: "127.0.0.1:0", tlsCertFile: %s, tlsKeyFile: %s}
health: {address: "127.0.0.1:0"}
identityProviders:
  - {name: keycloak, issuerURL: %s, clientID: %s, caFile: %s}
upstream: {server: %s, caFile: %s, %s}
`, testpki.WriteFile(t, dir, "tls.crt", gwCert), testpki.WriteFile(t, dir, "tls.key", gwKey),
		b.idp.Issuer, oidctest.ClientID, b.idp.CAFile(t), c.url, c.caFile, upstreamCredential))
	if err != nil {
		t.Fatal(err)
	}

	b.roots = x509.NewCertPool()
	b.roots.AddCert(gwCA.Cert)
	b.client = &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: b.roots, MinVersion: tls.VersionTLS12},
	}}
	t.Cleanup(b.client.CloseIdleConnections)

	logs := &syncBuffer{}
	ready := make(chan time.Duration, 100)
	after := func(d time.Duration) <-chan time.Time {
		select {
		case ready <- d:
		default:
		}
		return time.After(d)
	}
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		done <- server.Run(ctx, cfg, server.Options{
			Version: "e2e", Logger: slog.New(slog.NewJSONHandler(logs, nil)), After: after,
			Listening: func(gateway, _ net.Addr) { addrs <- gateway },
		})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Bosun: %v", err)
		}
		if t.Failed() {
			t.Logf("Bosun logs:\n%s", logs.String())
		}
	})

	select {
	case a := <-addrs:
		b.addr = a.String()
		b.url = "https://" + b.addr
	case err := <-done:
		t.Fatalf("Bosun did not start: %v\n%s", err, logs.String())
	}
	// The IdP's keys are loaded once Bosun schedules their refresh in 1 h.
	for d := range ready {
		if d == time.Hour {
			break
		}
	}
	return b
}

// token returns an ID token for a user of the IdP, with groups.
func (b *bosun) token(t *testing.T, email string, groups ...string) string {
	t.Helper()
	claims := b.idp.Claims(time.Now())
	claims["sub"] = "sub-" + email
	claims["email"] = email
	claims["groups"] = groups
	return b.idp.Sign(t, claims)
}

// do sends a request through Bosun and reads the whole response.
func (b *bosun) do(t *testing.T, method, path, token, body string, header http.Header) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	return send(t, b.client, method, b.url+path, token, r, header)
}

// status is the part of a Kubernetes Status object the tests read.
type status struct {
	Kind    string `json:"kind"`
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// Verifies: PROXY-005, AUTHN-010, AUTHN-013, UPSTR-007, UPSTR-008
func TestE2E_APIServerSeesTheOIDCIdentity(t *testing.T) {
	c := sharedCluster(t)
	for _, credential := range []string{"tokenFile", "clientCertificate"} {
		t.Run(credential, func(t *testing.T) {
			b := startBosun(t, c, credential)
			code, body := b.do(t, http.MethodPost, "/apis/authentication.k8s.io/v1/selfsubjectreviews",
				b.token(t, "alice@example.com", "developers", "admins"),
				`{"apiVersion": "authentication.k8s.io/v1", "kind": "SelfSubjectReview"}`, nil)
			if code != http.StatusCreated {
				t.Fatalf("status %d, want 201\n%s", code, body)
			}
			var review struct {
				Status struct {
					UserInfo struct {
						Username string   `json:"username"`
						Groups   []string `json:"groups"`
					} `json:"userInfo"`
				} `json:"status"`
			}
			if err := json.Unmarshal(body, &review); err != nil {
				t.Fatal(err)
			}
			got := review.Status.UserInfo
			if got.Username != "keycloak:alice@example.com" {
				t.Errorf("username = %q, want keycloak:alice@example.com", got.Username)
			}
			slices.Sort(got.Groups)
			want := []string{"keycloak:admins", "keycloak:developers", "system:authenticated"}
			if !slices.Equal(got.Groups, want) {
				t.Errorf("groups = %q, want %q", got.Groups, want)
			}
		})
	}
}

// Verifies: PROXY-004
func TestE2E_KubernetesRBACAppliesToTheUser(t *testing.T) {
	c := sharedCluster(t)
	b := startBosun(t, c, "tokenFile")
	alice := b.token(t, "alice@example.com", "developers")
	bob := b.token(t, "bob@example.com")

	// Method, path and body reach the API server: alice creates objects.
	for _, cm := range []string{
		`{"metadata": {"name": "labelled", "labels": {"app": "e2e"}}, "data": {"color": "blue"}}`,
		`{"metadata": {"name": "unlabelled"}}`,
	} {
		code, body := b.do(t, http.MethodPost, "/api/v1/namespaces/team-a/configmaps", alice, cm, nil)
		if code != http.StatusCreated {
			t.Fatalf("create: status %d, want 201\n%s", code, body)
		}
	}

	// The query string reaches the API server: the label selector filters.
	code, body := b.do(t, http.MethodGet, "/api/v1/namespaces/team-a/configmaps?labelSelector=app%3De2e", alice, "", nil)
	if code != http.StatusOK {
		t.Fatalf("list: status %d, want 200\n%s", code, body)
	}
	var list struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
			Data     map[string]string     `json:"data"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Metadata.Name != "labelled" || list.Items[0].Data["color"] != "blue" {
		t.Errorf("list with labelSelector = %s, want only the labelled config map", body)
	}

	// Kubernetes RBAC decides with the user's identity, not Bosun's.
	for _, tc := range []struct {
		name, token, path string
	}{
		{"other namespace", alice, "/api/v1/namespaces/default/configmaps"},
		{"other resource", alice, "/api/v1/namespaces/team-a/secrets"},
		{"user without the group", bob, "/api/v1/namespaces/team-a/configmaps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := b.do(t, http.MethodGet, tc.path, tc.token, "", nil)
			var s status
			_ = json.Unmarshal(body, &s)
			if code != http.StatusForbidden || s.Reason != "Forbidden" || strings.HasPrefix(s.Message, "Bosun:") {
				t.Errorf("status %d, want 403 from the API server\n%s", code, body)
			}
			if !strings.Contains(s.Message, "keycloak:") {
				t.Errorf("message %q does not name the impersonated user", s.Message)
			}
		})
	}
}

// Verifies: AUTHN-001, PROXY-007
func TestE2E_ClientCannotChooseItsIdentity(t *testing.T) {
	c := sharedCluster(t)
	b := startBosun(t, c, "tokenFile")
	alice := b.token(t, "alice@example.com", "developers")
	for _, tc := range []struct {
		name   string
		token  string
		header http.Header
		want   int
	}{
		{"no token", "", nil, http.StatusUnauthorized},
		{"API server token", adminToken, nil, http.StatusUnauthorized},
		{"impersonate the admin", alice, http.Header{"Impersonate-User": {"admin"}}, http.StatusForbidden},
		{"impersonate system:masters", alice, http.Header{"Impersonate-Group": {"system:masters"}}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := b.do(t, http.MethodGet, "/api/v1/namespaces/default/secrets", tc.token, "", tc.header)
			var s status
			_ = json.Unmarshal(body, &s)
			if code != tc.want || !strings.HasPrefix(s.Message, "Bosun:") {
				t.Errorf("status %d, want %d from Bosun\n%s", code, tc.want, body)
			}
		})
	}
}

// Verifies: PROXY-010
func TestE2E_WatchEventsStream(t *testing.T) {
	c := sharedCluster(t)
	b := startBosun(t, c, "tokenFile")
	alice := b.token(t, "alice@example.com", "developers")
	rv := resourceVersion(t, b, alice)

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		b.url+"/api/v1/namespaces/team-a/configmaps?watch=1&timeoutSeconds=600&resourceVersion="+rv, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+alice)
	resp, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("watch: status %d, want 200", resp.StatusCode)
	}

	// The watch is open; an object created now arrives while it stays open.
	c.create(t, "/api/v1/namespaces/team-a/configmaps", `{"metadata": {"name": "watched-http"}}`)
	var event watchEvent
	if err := json.NewDecoder(resp.Body).Decode(&event); err != nil {
		t.Fatalf("read watch event: %v", err)
	}
	if event.Type != "ADDED" || event.Object.Metadata.Name != "watched-http" {
		t.Errorf("event = %+v, want ADDED watched-http", event)
	}
}

// Verifies: PROXY-011
func TestE2E_WebSocketWatchIsRelayed(t *testing.T) {
	c := sharedCluster(t)
	b := startBosun(t, c, "tokenFile")
	alice := b.token(t, "alice@example.com", "developers")
	rv := resourceVersion(t, b, alice)

	dialer := &tls.Dialer{Config: &tls.Config{RootCAs: b.roots, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", b.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		b.url+"/api/v1/namespaces/team-a/configmaps?watch=1&timeoutSeconds=600&resourceVersion="+rv, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+alice)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Origin", b.url)
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d, want 101", resp.StatusCode)
	}

	c.create(t, "/api/v1/namespaces/team-a/configmaps", `{"metadata": {"name": "watched-websocket"}}`)
	var event watchEvent
	if err := json.Unmarshal(readFrame(t, r), &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "ADDED" || event.Object.Metadata.Name != "watched-websocket" {
		t.Errorf("event = %+v, want ADDED watched-websocket", event)
	}
}

type watchEvent struct {
	Type   string `json:"type"`
	Object struct {
		Metadata struct{ Name string } `json:"metadata"`
	} `json:"object"`
}

// resourceVersion returns the current resource version of the config maps
// in the team-a namespace, to watch from it.
func resourceVersion(t *testing.T, b *bosun, token string) string {
	t.Helper()
	code, body := b.do(t, http.MethodGet, "/api/v1/namespaces/team-a/configmaps", token, "", nil)
	if code != http.StatusOK {
		t.Fatalf("list: status %d, want 200\n%s", code, body)
	}
	var list struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	return list.Metadata.ResourceVersion
}

// readFrame reads one unfragmented, unmasked WebSocket frame (RFC 6455
// section 5.2), as a server sends it, and returns its payload.
func readFrame(t *testing.T, r *bufio.Reader) []byte {
	t.Helper()
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if head[0]&0x80 == 0 || head[1]&0x80 != 0 {
		t.Fatalf("frame header %x: want a final, unmasked frame", head)
	}
	size := uint64(head[1] & 0x7f)
	switch size {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			t.Fatal(err)
		}
		size = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			t.Fatal(err)
		}
		size = binary.BigEndian.Uint64(ext[:])
	}
	if size > 1<<20 {
		t.Fatalf("frame of %d bytes: too large for a watch event", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}
