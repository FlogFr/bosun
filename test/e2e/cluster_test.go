//go:build e2e

// Package e2e runs Bosun in front of a real kube-apiserver and etcd, started
// as local processes for the test run. Run it with `make test-e2e`, which
// downloads the pinned binaries into bin/tools and sets ENVTEST_DIR.
package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/FlogFr/bosun/internal/testpki"
)

// Identities known to the API server. Bosun authenticates either with
// bosunToken or with a client certificate for bosunCertUser.
const (
	bosunToken    = "bosun-e2e-token" // #nosec G101 -- test credential.
	adminToken    = "admin-e2e-token" // #nosec G101 -- test credential.
	bosunCertUser = "bosun-cert"
	namespace     = "team-a"
)

// startTimeout bounds the start of etcd and the API server.
const startTimeout = 90 * time.Second

// cluster is an etcd and a kube-apiserver running as child processes.
type cluster struct {
	dir    string
	url    string
	caFile string
	ca     *testpki.CA
	admin  *http.Client
	procs  []*process
}

type process struct {
	name   string
	cmd    *exec.Cmd
	log    string
	exited chan struct{}
}

var (
	clusterOnce sync.Once
	theCluster  *cluster
)

func TestMain(m *testing.M) {
	code := m.Run()
	if theCluster != nil {
		theCluster.stop()
	}
	os.Exit(code)
}

// sharedCluster starts the cluster on first use; every test shares it.
func sharedCluster(t *testing.T) *cluster {
	t.Helper()
	clusterOnce.Do(func() { startCluster(t) })
	if theCluster == nil || theCluster.admin == nil {
		t.Fatal("the cluster did not start: see the first failing test")
	}
	return theCluster
}

func startCluster(t *testing.T) {
	t.Helper()
	bin := os.Getenv("ENVTEST_DIR")
	if bin == "" {
		t.Fatal("ENVTEST_DIR is not set: run `make test-e2e`")
	}
	dir, err := os.MkdirTemp("", "bosun-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	c := &cluster{dir: dir, ca: testpki.NewCA(t, "e2e-ca")}
	theCluster = c

	c.caFile = testpki.WriteFile(t, dir, "ca.crt", c.ca.PEM)
	serverCert, serverKey := c.ca.IssueServer(t, "127.0.0.1", "localhost")
	certFile := testpki.WriteFile(t, dir, "apiserver.crt", serverCert)
	keyFile := testpki.WriteFile(t, dir, "apiserver.key", serverKey)
	// The API server requires a service account signing key, unused here.
	_, saKey := c.ca.IssueServer(t, "service-accounts")
	saKeyFile := testpki.WriteFile(t, dir, "sa.key", saKey)
	tokenFile := testpki.WriteFile(t, dir, "tokens.csv", []byte(
		bosunToken+",bosun,bosun-uid\n"+
			adminToken+`,admin,admin-uid,"system:masters"`+"\n"))

	etcdClient, etcdPeer, apiPort := freePort(t), freePort(t), freePort(t)
	c.start(t, "etcd", filepath.Join(bin, "etcd"),
		"--data-dir="+filepath.Join(dir, "etcd"),
		"--listen-client-urls=http://127.0.0.1:"+etcdClient,
		"--advertise-client-urls=http://127.0.0.1:"+etcdClient,
		"--listen-peer-urls=http://127.0.0.1:"+etcdPeer,
		"--initial-advertise-peer-urls=http://127.0.0.1:"+etcdPeer,
		"--initial-cluster=default=http://127.0.0.1:"+etcdPeer,
		"--unsafe-no-fsync=true",
	)
	c.start(t, "kube-apiserver", filepath.Join(bin, "kube-apiserver"),
		"--etcd-servers=http://127.0.0.1:"+etcdClient,
		"--bind-address=127.0.0.1",
		"--advertise-address=127.0.0.1",
		"--endpoint-reconciler-type=none", // a loopback address cannot be reconciled
		"--secure-port="+apiPort,
		"--cert-dir="+filepath.Join(dir, "certs"),
		"--tls-cert-file="+certFile,
		"--tls-private-key-file="+keyFile,
		"--client-ca-file="+c.caFile,
		"--token-auth-file="+tokenFile,
		"--authorization-mode=RBAC",
		"--service-account-issuer=https://kubernetes.default.svc",
		"--service-account-key-file="+saKeyFile,
		"--service-account-signing-key-file="+saKeyFile,
		"--service-cluster-ip-range=10.0.0.0/24",
	)
	c.url = "https://127.0.0.1:" + apiPort

	pool := x509.NewCertPool()
	pool.AddCert(c.ca.Cert)
	admin := &http.Client{Transport: &bearer{token: adminToken, next: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}}}
	c.waitReady(t, admin)
	c.admin = admin
	c.setUpRBAC(t)
}

// start runs a binary in the background, with its output in a log file.
func (c *cluster) start(t *testing.T, name, bin string, args ...string) {
	t.Helper()
	logFile := filepath.Join(c.dir, name+".log")
	out, err := os.Create(logFile) // #nosec G304 -- path built by the test.
	if err != nil {
		t.Fatal(err)
	}
	// #nosec G204 G702 -- the test runs the pinned envtest binaries.
	cmd := exec.CommandContext(context.Background(), bin, args...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = sysProcAttr()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	p := &process{name: name, cmd: cmd, log: logFile, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		_ = out.Close()
		close(p.exited)
	}()
	c.procs = append(c.procs, p)
}

// waitReady returns once the API server answers /readyz with 200 OK.
//
// Decision: poll /readyz every 100 ms. A child process has no other
// readiness signal; the poll ends on success, on process exit or after
// startTimeout, so it adds no fixed delay and cannot hang.
func (c *cluster) waitReady(t *testing.T, client *http.Client) {
	t.Helper()
	deadline := time.After(startTimeout)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		status, _ := send(t, client, http.MethodGet, c.url+"/readyz", "", nil, nil)
		if status == http.StatusOK {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("the API server is not ready after %s\n%s", startTimeout, c.logs())
		case <-c.procs[0].exited:
			t.Fatalf("etcd exited\n%s", c.logs())
		case <-c.procs[1].exited:
			t.Fatalf("kube-apiserver exited\n%s", c.logs())
		}
	}
}

// setUpRBAC grants Bosun's two identities the right to impersonate, with the
// rules of the Helm chart, and grants the group keycloak:developers read and
// create access to config maps in the team-a namespace.
func (c *cluster) setUpRBAC(t *testing.T) {
	t.Helper()
	c.create(t, "/api/v1/namespaces", `{"metadata": {"name": "team-a"}}`)
	c.create(t, "/apis/rbac.authorization.k8s.io/v1/clusterroles", `{
		"metadata": {"name": "bosun-impersonator"},
		"rules": [{"apiGroups": [""], "resources": ["users", "groups"], "verbs": ["impersonate"]}]}`)
	c.create(t, "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings", `{
		"metadata": {"name": "bosun-impersonator"},
		"roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "bosun-impersonator"},
		"subjects": [
			{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "bosun"},
			{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "`+bosunCertUser+`"}]}`)
	c.create(t, "/apis/rbac.authorization.k8s.io/v1/clusterroles", `{
		"metadata": {"name": "configmap-editor"},
		"rules": [{"apiGroups": [""], "resources": ["configmaps"], "verbs": ["get", "list", "watch", "create"]}]}`)
	c.create(t, "/apis/rbac.authorization.k8s.io/v1/namespaces/team-a/rolebindings", `{
		"metadata": {"name": "developers"},
		"roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "configmap-editor"},
		"subjects": [{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "keycloak:developers"}]}`)
}

// create posts an object to the API server as the cluster administrator.
func (c *cluster) create(t *testing.T, path, object string) {
	t.Helper()
	status, body := send(t, c.admin, http.MethodPost, c.url+path, "", strings.NewReader(object), nil)
	if status != http.StatusCreated {
		t.Fatalf("POST %s: status %d, want 201\n%s", path, status, body)
	}
}

// stop terminates the processes, then removes the working directory.
func (c *cluster) stop() {
	for i := len(c.procs) - 1; i >= 0; i-- {
		p := c.procs[i]
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.exited:
		case <-time.After(10 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.exited
		}
	}
	_ = os.RemoveAll(c.dir)
}

// logs returns the end of each process's output, to explain a failure.
func (c *cluster) logs() string {
	var b strings.Builder
	for _, p := range c.procs {
		data, _ := os.ReadFile(p.log)
		if len(data) > 4000 {
			data = data[len(data)-4000:]
		}
		fmt.Fprintf(&b, "--- %s ---\n%s\n", p.name, data)
	}
	return b.String()
}

// freePort returns a TCP port that is free on 127.0.0.1.
//
// Decision: the port is closed before the child process binds it, so another
// process could take it in between. The binaries take no listener from their
// parent, and a collision fails the start loudly instead of corrupting a test.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// bearer adds a bearer token to each request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b *bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// send makes a request and reads the whole response. A connection error
// returns status 0.
func send(t *testing.T, client *http.Client, method, url, token string, body io.Reader, header http.Header) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, buf.Bytes()
}
