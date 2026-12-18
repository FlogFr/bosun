package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validKeycloak = `
listen:
  tlsCertFile: /tls/tls.crt
  tlsKeyFile: /tls/tls.key
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
`

// Verifies: CLI-004
func TestLoad_ValidFileWithDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bosun.yaml")
	if err := os.WriteFile(path, []byte(validKeycloak), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Listen.Address != ":8443" || c.Health.Address != ":8081" {
		t.Errorf("addresses = %q, %q; want defaults", c.Listen.Address, c.Health.Address)
	}
	if c.Limits.MaxInFlightRequests != 1000 {
		t.Errorf("maxInFlightRequests = %d, want 1000", c.Limits.MaxInFlightRequests)
	}
	if !c.Upstream.InCluster() {
		t.Error("upstream without server must be in-cluster")
	}
	p := c.IdentityProviders[0]
	if p.UsernameClaim != "email" || p.GroupsClaim != "groups" {
		t.Errorf("claims = %q, %q; want email, groups", p.UsernameClaim, p.GroupsClaim)
	}
	if *p.UsernamePrefix != "keycloak:" || *p.GroupsPrefix != "keycloak:" {
		t.Errorf("prefixes = %q, %q; want keycloak:", *p.UsernamePrefix, *p.GroupsPrefix)
	}
	if len(p.SigningAlgorithms) != 1 || p.SigningAlgorithms[0] != "RS256" {
		t.Errorf("signingAlgorithms = %v, want [RS256]", p.SigningAlgorithms)
	}
}

// Verifies: AUTHN-010, AUTHN-013
func TestParse_ExplicitEmptyPrefixIsKept(t *testing.T) {
	c, err := Parse([]byte(validKeycloak + `    usernamePrefix: ""
    groupsPrefix: "kc-"
`))
	if err != nil {
		t.Fatal(err)
	}
	p := c.IdentityProviders[0]
	if *p.UsernamePrefix != "" || *p.GroupsPrefix != "kc-" {
		t.Errorf("prefixes = %q, %q; want \"\", kc-", *p.UsernamePrefix, *p.GroupsPrefix)
	}
}

// Verifies: CLI-005
func TestLoad_UnreadableFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err == nil || !strings.Contains(err.Error(), "read configuration") {
		t.Fatalf("err = %v, want read error", err)
	}
}

// Verifies: CLI-005, AUTHN-026, AUTHN-027, AUTHN-028, AUTHN-029, AUTHN-030, UPSTR-004, UPSTR-006
func TestParse_Invalid(t *testing.T) {
	const tls = "listen: {tlsCertFile: /c, tlsKeyFile: /k}\n"
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"not yaml", "listen: [", "decode configuration"},
		{"unknown key", validKeycloak + "unknown: 1\n", `unknown field "unknown"`},
		{"no tls cert", "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c}]", "listen.tlsCertFile: required"},
		{"no idp", tls, "at least one identity provider"},
		{"bad name", tls + "identityProviders: [{name: Key_Cloak, issuerURL: 'https://a', clientID: c}]", ".name: must be a lowercase DNS label"},
		{"no client id", tls + "identityProviders: [{name: a, issuerURL: 'https://a'}]", ".clientID: required"},
		{"negative limit", validKeycloak + "limits: {maxInFlightRequests: -1}\n", "maxInFlightRequests: must be positive"},
		// AUTHN-026
		{"http issuer", tls + "identityProviders: [{name: a, issuerURL: 'http://a', clientID: c}]", ".issuerURL: must be an https:// URL"},
		{"issuer without host", tls + "identityProviders: [{name: a, issuerURL: 'https://', clientID: c}]", ".issuerURL: must be an https:// URL"},
		// AUTHN-027
		{"hmac algorithm", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c, signingAlgorithms: [HS256]}]", `"HS256" is not allowed`},
		{"none algorithm", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c, signingAlgorithms: [none]}]", `"none" is not allowed`},
		// AUTHN-028
		{"system username prefix", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c, usernamePrefix: 'system:'}]", ".usernamePrefix: must not start with"},
		{"system groups prefix", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c, groupsPrefix: 'system:x'}]", ".groupsPrefix: must not start with"},
		// AUTHN-029
		{"google without domains", tls + "identityProviders: [{name: google, issuerURL: 'https://accounts.google.com', clientID: c}]", ".hostedDomains: required for Google"},
		// AUTHN-030
		{"duplicate name", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c}, {name: a, issuerURL: 'https://b', clientID: c}]", "duplicate name"},
		{"duplicate issuer", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c}, {name: b, issuerURL: 'https://a', clientID: c}]", "duplicate issuer"},
		// UPSTR-004
		{"http server", validKeycloak + "upstream: {server: 'http://api:6443', tokenFile: /t}\n", "upstream.server: must be an https:// URL"},
		// UPSTR-006
		{"no upstream credential", validKeycloak + "upstream: {server: 'https://api:6443'}\n", "set exactly one of tokenFile, clientCertificateFile or eks, got 0"},
		{"two upstream credentials", validKeycloak + "upstream: {server: 'https://api:6443', tokenFile: /t, eks: {clusterName: c}}\n", "got 2"},
		{"cert without key", validKeycloak + "upstream: {server: 'https://api:6443', clientCertificateFile: /c}\n", "clientCertificateFile and clientKeyFile go together"},
		{"eks without cluster", validKeycloak + "upstream: {server: 'https://api:6443', eks: {region: eu-west-1}}\n", "upstream.eks.clusterName: required"},
		{"in-cluster with token file", validKeycloak + "upstream: {tokenFile: /t}\n", "upstream.tokenFile: requires upstream.server"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v\nwant it to contain %q", err, tt.want)
			}
		})
	}
}

// Verifies: AUTHN-029, UPSTR-006
func TestParse_ValidVariants(t *testing.T) {
	const tls = "listen: {tlsCertFile: /c, tlsKeyFile: /k}\n"
	tests := []struct{ name, yaml string }{
		{"google with domains", tls + "identityProviders: [{name: google, issuerURL: 'https://accounts.google.com', clientID: c, hostedDomains: [example.com]}]"},
		{"token file", validKeycloak + "upstream: {server: 'https://api:6443', caFile: /ca, tokenFile: /t}\n"},
		{"client certificate", validKeycloak + "upstream: {server: 'https://api:6443', clientCertificateFile: /c, clientKeyFile: /k}\n"},
		{"eks", validKeycloak + "upstream: {server: 'https://x.eks.amazonaws.com', eks: {clusterName: prod, region: eu-west-1}}\n"},
		{"several algorithms", tls + "identityProviders: [{name: a, issuerURL: 'https://a', clientID: c, signingAlgorithms: [RS256, ES256, EdDSA]}]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse([]byte(tt.yaml)); err != nil {
				t.Fatalf("Parse: %v", err)
			}
		})
	}
}
