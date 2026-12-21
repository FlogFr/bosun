//go:build chart

// Package chart tests the Helm chart in charts/bosun by rendering it with
// helm. Run it with `make test-chart`, which installs a pinned helm.
package chart

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/FlogFr/bosun/internal/config"
)

const chartDir = "../../charts/bosun"

const baseValues = `
tls:
  secretName: bosun-tls
config:
  identityProviders:
    - name: keycloak
      issuerURL: https://sso.example.com/realms/acme
      clientID: kubernetes
`

// helm runs the helm binary named by $HELM.
func helm(t *testing.T, values string, args ...string) (string, error) {
	t.Helper()
	bin := os.Getenv("HELM")
	if bin == "" {
		t.Fatal("HELM is not set: run `make test-chart`")
	}
	path := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(path, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	args = append(args, "--values", path)
	// #nosec G204 G702 -- the test runs the pinned helm with fixed arguments.
	out, err := exec.CommandContext(context.Background(), bin, args...).CombinedOutput()
	return string(out), err
}

// render returns the objects the chart renders, by kind and name.
func render(t *testing.T, values string) map[string]map[string]any {
	t.Helper()
	out, err := helm(t, values, "template", "bosun", chartDir, "--namespace", "platform")
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	objects := map[string]map[string]any{}
	for _, doc := range strings.Split(out, "\n---") {
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			t.Fatalf("rendered YAML: %v\n%s", err, doc)
		}
		if obj == nil {
			continue
		}
		objects[obj["kind"].(string)+"/"+get(obj, "metadata", "name").(string)] = obj
	}
	return objects
}

// get walks a decoded object along keys and list indexes.
func get(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestChart_Lint(t *testing.T) {
	if out, err := helm(t, baseValues, "lint", "--strict", chartDir); err != nil {
		t.Fatalf("helm lint: %v\n%s", err, out)
	}
}

// Verifies: HELM-001
func TestChart_RBACOnlyImpersonatesUsersAndGroups(t *testing.T) {
	objects := render(t, baseValues)
	role := objects["ClusterRole/bosun-impersonator"]
	if role == nil {
		t.Fatalf("no ClusterRole bosun-impersonator in %v", reflect.ValueOf(objects).MapKeys())
	}
	want := `[{"apiGroups":[""],"resources":["users","groups"],"verbs":["impersonate"]}]`
	if got := asJSON(role["rules"]); got != want {
		t.Errorf("rules = %s\nwant %s", got, want)
	}
	binding := objects["ClusterRoleBinding/bosun-impersonator"]
	if got := asJSON(binding["subjects"]); got != `[{"kind":"ServiceAccount","name":"bosun","namespace":"platform"}]` {
		t.Errorf("subjects = %s", got)
	}
	// No other RBAC object.
	for name := range objects {
		if (strings.HasPrefix(name, "Role/") || strings.HasPrefix(name, "ClusterRole/")) && name != "ClusterRole/bosun-impersonator" {
			t.Errorf("unexpected RBAC object %s", name)
		}
	}

	objects = render(t, baseValues+"rbac:\n  create: false\n")
	if objects["ClusterRole/bosun-impersonator"] != nil || objects["ClusterRoleBinding/bosun-impersonator"] != nil {
		t.Error("rbac.create=false still creates RBAC objects")
	}
}

// Verifies: HELM-002
func TestChart_HardenedPod(t *testing.T) {
	d := render(t, baseValues)["Deployment/bosun"]
	pod := get(d, "spec", "template", "spec")
	if got := asJSON(get(pod, "securityContext")); got != `{"runAsGroup":65532,"runAsNonRoot":true,"runAsUser":65532,"seccompProfile":{"type":"RuntimeDefault"}}` {
		t.Errorf("pod securityContext = %s", got)
	}
	if got := asJSON(get(pod, "containers", 0, "securityContext")); got != `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true,"runAsNonRoot":true}` {
		t.Errorf("container securityContext = %s", got)
	}
}

// Verifies: HELM-003
func TestChart_Probes(t *testing.T) {
	c := get(render(t, baseValues)["Deployment/bosun"], "spec", "template", "spec", "containers", 0)
	if got := asJSON(get(c, "livenessProbe", "httpGet")); got != `{"path":"/healthz","port":"health"}` {
		t.Errorf("liveness = %s", got)
	}
	if got := asJSON(get(c, "readinessProbe", "httpGet")); got != `{"path":"/readyz","port":"health"}` {
		t.Errorf("readiness = %s", got)
	}
	if got := asJSON(get(c, "ports")); got != `[{"containerPort":8443,"name":"gateway","protocol":"TCP"},{"containerPort":8081,"name":"health","protocol":"TCP"}]` {
		t.Errorf("ports = %s", got)
	}
}

// Verifies: HELM-004
func TestChart_DefaultImageIsTheChartsRelease(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(chartDir, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var chart struct {
		AppVersion string `json:"appVersion"`
	}
	if err := yaml.Unmarshal(data, &chart); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ values, want string }{
		{baseValues, "ghcr.io/flogfr/bosun:v" + chart.AppVersion},
		{baseValues + "image:\n  tag: v9.9.9\n", "ghcr.io/flogfr/bosun:v9.9.9"},
	} {
		c := get(render(t, tc.values)["Deployment/bosun"], "spec", "template", "spec", "containers", 0)
		if got := get(c, "image"); got != tc.want {
			t.Errorf("image = %v, want %s", got, tc.want)
		}
	}
}

// The configuration file the chart writes is valid for Bosun, and matches the
// container's ports and mounts.
func TestChart_ConfigIsValid(t *testing.T) {
	values := baseValues + `
  upstream:
    server: https://ABC.gr7.eu-west-1.eks.amazonaws.com
    caFile: /etc/bosun/upstream/ca.crt
    eks: {clusterName: prod, region: eu-west-1}
  limits: {maxInFlightRequests: 500}
`
	objects := render(t, values)
	data := get(objects["ConfigMap/bosun"], "data", "config.yaml").(string)
	cfg, err := config.Parse([]byte(data))
	if err != nil {
		t.Fatalf("the chart's configuration is invalid: %v\n%s", err, data)
	}
	if cfg.Listen.Address != ":8443" || cfg.Health.Address != ":8081" ||
		cfg.Listen.TLSCertFile != "/etc/bosun/tls/tls.crt" || cfg.Upstream.EKS.ClusterName != "prod" ||
		cfg.Limits.MaxInFlightRequests != 500 {
		t.Errorf("config = %+v", cfg)
	}
	c := get(objects["Deployment/bosun"], "spec", "template", "spec", "containers", 0)
	if got := asJSON(get(c, "args")); got != `["--config=/etc/bosun/config/config.yaml"]` {
		t.Errorf("args = %s", got)
	}
}

func TestChart_RequiredValues(t *testing.T) {
	tests := []struct{ name, values, want string }{
		{"no TLS secret", "config:\n  identityProviders: [{name: a, issuerURL: 'https://a', clientID: c}]\n", "tls.secretName"},
		{"no identity provider", "tls: {secretName: bosun-tls}\n", "config.identityProviders"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := helm(t, tt.values, "template", "bosun", chartDir)
			if err == nil || !strings.Contains(out, tt.want) {
				t.Fatalf("helm template: err = %v, want a failure naming %s\n%s", err, tt.want, out)
			}
		})
	}
}
