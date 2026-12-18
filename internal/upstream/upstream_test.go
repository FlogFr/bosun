package upstream

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/testpki"
)

// apiServer is a fake API server over TLS that answers with the common name
// of the client certificate, if any.
func apiServer(t *testing.T, ca *testpki.CA, clientCAs *x509.CertPool) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cn := ""
		if len(r.TLS.PeerCertificates) > 0 {
			cn = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		_, _ = io.WriteString(w, "cn="+cn) // #nosec G705 -- test server, plain text.
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	certPEM, keyPEM := ca.IssueServer(t, "127.0.0.1")
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	if clientCAs != nil {
		srv.TLS.ClientAuth = tls.RequireAndVerifyClientCert
		srv.TLS.ClientCAs = clientCAs
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, u *Upstream) (string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u.URL.String()+"/version", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := u.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func noEnv(string) (string, bool) { return "", false }

// Verifies: UPSTR-001
func TestNew_InCluster(t *testing.T) {
	ca := testpki.NewCA(t, "cluster-ca")
	srv := apiServer(t, ca, nil)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	testpki.WriteFile(t, dir, "ca.crt", ca.PEM)
	testpki.WriteFile(t, dir, "token", []byte("sa-token\n"))
	env := map[string]string{"KUBERNETES_SERVICE_HOST": host, "KUBERNETES_SERVICE_PORT": port}

	u, err := New(context.Background(), config.Upstream{}, Options{
		LookupEnv:         func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		ServiceAccountDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.URL.String() != srv.URL {
		t.Errorf("URL = %s, want %s", u.URL, srv.URL)
	}
	if tok, err := u.Credential(); err != nil || tok != "sa-token" {
		t.Errorf("Credential = %q, %v; want sa-token", tok, err)
	}
	if !u.Ready() {
		t.Error("not ready")
	}
	if body, err := get(t, u); err != nil || body != "cn=" {
		t.Errorf("GET = %q, %v", body, err)
	}
}

// Verifies: UPSTR-002
func TestNew_InClusterOutsideAPod(t *testing.T) {
	_, err := New(context.Background(), config.Upstream{}, Options{LookupEnv: noEnv})
	if err == nil || !strings.Contains(err.Error(), "does not run in a Kubernetes pod") {
		t.Fatalf("err = %v", err)
	}
}

// Verifies: UPSTR-003, UPSTR-005, UPSTR-007
func TestNew_ServerWithTokenFile(t *testing.T) {
	ca := testpki.NewCA(t, "talos-ca")
	srv := apiServer(t, ca, nil)
	dir := t.TempDir()
	cfg := config.Upstream{
		Server:    srv.URL,
		CAFile:    testpki.WriteFile(t, dir, "ca.crt", ca.PEM),
		TokenFile: testpki.WriteFile(t, dir, "token", []byte("bosun-token")),
	}
	u, err := New(context.Background(), cfg, Options{LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if tok, _ := u.Credential(); tok != "bosun-token" {
		t.Errorf("Credential = %q", tok)
	}
	if _, err := get(t, u); err != nil {
		t.Fatalf("GET with caFile: %v", err)
	}

	// UPSTR-005: without caFile, the system CAs do not trust a private CA.
	cfg.CAFile = ""
	u, err = New(context.Background(), cfg, Options{LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	var unknown x509.UnknownAuthorityError
	if _, err := get(t, u); !errors.As(err, &unknown) {
		t.Fatalf("GET with system CAs: err = %v, want unknown authority", err)
	}
}

// Verifies: UPSTR-008
func TestNew_ClientCertificate(t *testing.T) {
	ca := testpki.NewCA(t, "talos-ca")
	clientCA := testpki.NewCA(t, "client-ca")
	pool := x509.NewCertPool()
	pool.AddCert(clientCA.Cert)
	srv := apiServer(t, ca, pool)
	certPEM, keyPEM := clientCA.IssueClient(t, "bosun")
	dir := t.TempDir()
	u, err := New(context.Background(), config.Upstream{
		Server:                srv.URL,
		CAFile:                testpki.WriteFile(t, dir, "ca.crt", ca.PEM),
		ClientCertificateFile: testpki.WriteFile(t, dir, "tls.crt", certPEM),
		ClientKeyFile:         testpki.WriteFile(t, dir, "tls.key", keyPEM),
	}, Options{LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := u.Credential(); err != nil || tok != "" {
		t.Errorf("Credential = %q, %v; want no bearer token", tok, err)
	}
	if body, err := get(t, u); err != nil || body != "cn=bosun" {
		t.Fatalf("GET = %q, %v; want cn=bosun", body, err)
	}
}

// fakeAfter lets a test run one iteration of a background loop at a time.
type fakeAfter struct {
	calls chan time.Duration
	fire  chan time.Time
}

func newFakeAfter() *fakeAfter {
	return &fakeAfter{calls: make(chan time.Duration), fire: make(chan time.Time)}
}

func (f *fakeAfter) After(d time.Duration) <-chan time.Time {
	f.calls <- d
	return f.fire
}

// Verifies: UPSTR-009
func TestStart_ReloadsChangedFiles(t *testing.T) {
	oldCA, newCA := testpki.NewCA(t, "old-ca"), testpki.NewCA(t, "new-ca")
	srv := apiServer(t, newCA, nil)
	dir := t.TempDir()
	caFile := testpki.WriteFile(t, dir, "ca.crt", oldCA.PEM)
	tokenFile := testpki.WriteFile(t, dir, "token", []byte("token-1"))
	after := newFakeAfter()
	u, err := New(context.Background(), config.Upstream{Server: srv.URL, CAFile: caFile, TokenFile: tokenFile},
		Options{LookupEnv: noEnv, After: after.After})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := get(t, u); err == nil {
		t.Fatal("the old CA must not trust the server")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.Start(ctx)
	if d := <-after.calls; d > 60*time.Second {
		t.Fatalf("reload interval = %v, want at most 60s", d)
	}
	testpki.WriteFile(t, dir, "ca.crt", newCA.PEM)
	testpki.WriteFile(t, dir, "token", []byte("token-2"))
	after.fire <- time.Now()
	<-after.calls // the reload is done

	if tok, _ := u.Credential(); tok != "token-2" {
		t.Errorf("Credential = %q, want token-2", tok)
	}
	if _, err := get(t, u); err != nil {
		t.Errorf("GET after the CA change: %v", err)
	}
}

// Verifies: UPSTR-013
func TestCredential_UnreadableTokenFile(t *testing.T) {
	ca := testpki.NewCA(t, "ca")
	dir := t.TempDir()
	u, err := New(context.Background(), config.Upstream{
		Server:    "https://127.0.0.1:6443",
		CAFile:    testpki.WriteFile(t, dir, "ca.crt", ca.PEM),
		TokenFile: dir + "/missing-token",
	}, Options{LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Credential(); !errors.Is(err, ErrNoCredential) {
		t.Errorf("Credential err = %v, want ErrNoCredential", err)
	}
	if u.Ready() {
		t.Error("ready without a credential")
	}
}

func staticAWS(region string) AWSConfigLoader {
	return func(_ context.Context, r string) (aws.Config, error) {
		if r == "" {
			r = region
		}
		return aws.Config{
			Region:      r,
			Credentials: credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", ""),
		}, nil
	}
}

// Verifies: UPSTR-010, UPSTR-011
func TestEKSToken_Format(t *testing.T) {
	tests := []struct {
		name, configRegion, defaultRegion, wantHost string
	}{
		{"region from config", "eu-west-1", "us-east-1", "sts.eu-west-1.amazonaws.com"},
		{"region from AWS defaults", "", "us-east-2", "sts.us-east-2.amazonaws.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := New(context.Background(), config.Upstream{
				Server: "https://ABC.gr7.eu-west-1.eks.amazonaws.com",
				EKS:    &config.EKS{ClusterName: "prod", Region: tt.configRegion},
			}, Options{LookupEnv: noEnv, LoadAWSConfig: staticAWS(tt.defaultRegion)})
			if err != nil {
				t.Fatal(err)
			}
			if err := u.eks.refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			token, err := u.Credential()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(token, "k8s-aws-v1.") {
				t.Fatalf("token %q lacks the k8s-aws-v1. prefix", token)
			}
			raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, "k8s-aws-v1."))
			if err != nil {
				t.Fatal(err)
			}
			p, err := url.Parse(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			q := p.Query()
			if p.Scheme != "https" || p.Host != tt.wantHost {
				t.Errorf("URL = %s, want https://%s", p, tt.wantHost)
			}
			for k, want := range map[string]string{
				"Action":        "GetCallerIdentity",
				"Version":       "2011-06-15",
				"X-Amz-Expires": "60",
			} {
				if q.Get(k) != want {
					t.Errorf("%s = %q, want %q", k, q.Get(k), want)
				}
			}
			if !strings.Contains(q.Get("X-Amz-SignedHeaders"), "x-k8s-aws-id") {
				t.Errorf("signed headers %q lack x-k8s-aws-id", q.Get("X-Amz-SignedHeaders"))
			}
			if !strings.HasPrefix(q.Get("X-Amz-Credential"), "AKIDEXAMPLE/") || q.Get("X-Amz-Signature") == "" {
				t.Errorf("token is not signed with the AWS credentials: %s", p.RawQuery)
			}
			// The secret key never appears in the token.
			if strings.Contains(string(raw), "wJalrXUtnFEMI") {
				t.Error("the token contains the AWS secret key")
			}
		})
	}
}

// Verifies: UPSTR-011
func TestNew_EKSWithoutRegion(t *testing.T) {
	_, err := New(context.Background(), config.Upstream{
		Server: "https://ABC.eks.amazonaws.com",
		EKS:    &config.EKS{ClusterName: "prod"},
	}, Options{LookupEnv: noEnv, LoadAWSConfig: staticAWS("")})
	if err == nil || !strings.Contains(err.Error(), "no AWS region") {
		t.Fatalf("err = %v", err)
	}
}

type manualClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *manualClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// Verifies: UPSTR-012, UPSTR-013
func TestEKSTokens_Lifetime(t *testing.T) {
	clk := &manualClock{t: time.Unix(1_800_000_000, 0)}
	n := 0
	failing := false
	e := &eksTokens{now: clk.Now, presign: func(context.Context) (string, error) {
		if failing {
			return "", errors.New("no AWS credentials")
		}
		n++
		return "k8s-aws-v1.token-" + strconv.Itoa(n), nil
	}}
	after := newFakeAfter()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.run(ctx, after.After, slogDiscard())

	// A token is generated at once, and a new one 10 minutes later.
	if d := <-after.calls; d != 10*time.Minute {
		t.Fatalf("refresh interval = %v, want 10m", d)
	}
	if tok, _ := e.token(); tok != "k8s-aws-v1.token-1" {
		t.Fatalf("token = %q", tok)
	}

	// When generation fails, Bosun retries every 10 s and keeps the token
	// until it is 14 minutes old.
	failing = true
	clk.Advance(10 * time.Minute)
	after.fire <- clk.Now()
	if d := <-after.calls; d != 10*time.Second {
		t.Fatalf("retry interval = %v, want 10s", d)
	}
	clk.Advance(3*time.Minute + 59*time.Second)
	if _, err := e.token(); err != nil {
		t.Fatalf("token rejected at 13m59s: %v", err)
	}
	clk.Advance(time.Second)
	if _, err := e.token(); !errors.Is(err, ErrNoCredential) {
		t.Fatalf("token at 14m: err = %v, want ErrNoCredential", err)
	}

	failing = false
	after.fire <- clk.Now()
	<-after.calls
	if tok, err := e.token(); err != nil || tok != "k8s-aws-v1.token-2" {
		t.Fatalf("token after recovery = %q, %v", tok, err)
	}
}

func slogDiscard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Verifies: LOG-008
func TestReload_LogsErrors(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	ca := testpki.NewCA(t, "ca")
	dir := t.TempDir()
	_, err := New(context.Background(), config.Upstream{
		Server:    "https://api.example.com:6443",
		CAFile:    testpki.WriteFile(t, dir, "ca.crt", ca.PEM),
		TokenFile: dir + "/missing-token",
	}, Options{LookupEnv: noEnv, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"level":"ERROR"`, `"upstream":"https://api.example.com:6443"`,
		"cannot read the upstream token file", "missing-token"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log %s lacks %s", logs.String(), want)
		}
	}
}
