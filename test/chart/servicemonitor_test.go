// Package chart_test renders the Helm chart and checks properties that
// `helm lint` and `helm template` cannot: whether the rendered objects refer to
// each other correctly.
package chart_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// chartDir is the chart under test, relative to this package.
const chartDir = "../../chart"

// serviceMonitor holds the ServiceMonitor fields this test reads; the
// prometheus-operator types are not a dependency of this module.
type serviceMonitor struct {
	Metadata metav1.ObjectMeta `json:"metadata"`
	Spec     struct {
		NamespaceSelector struct {
			MatchNames []string `json:"matchNames"`
		} `json:"namespaceSelector"`
		Selector  metav1.LabelSelector `json:"selector"`
		Endpoints []struct {
			Port string `json:"port"`
		} `json:"endpoints"`
	} `json:"spec"`
}

// TestServiceMonitorSelectsMetricsService asserts that the ServiceMonitor's
// selector matches the operator's Service and that every endpoint names a port
// that Service exposes. Prometheus otherwise scrapes nothing, and nothing in
// the chart reports it.
func TestServiceMonitorSelectsMetricsService(t *testing.T) {
	cases := []struct {
		name    string
		release string
		set     []string
	}{
		{name: "default release name", release: "release-test"},
		{name: "release name contains chart name", release: "nextdns-operator"},
		{name: "fullnameOverride", release: "release-test", set: []string{"global.fullnameOverride=custom-dns"}},
		{name: "nameOverride", release: "release-test", set: []string{"global.nameOverride=dns"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := append([]string{"metrics.serviceMonitor.enabled=true"}, tc.set...)
			services, monitors := render(t, tc.release, set)

			if len(monitors) != 1 {
				t.Fatalf("rendered %d ServiceMonitors, want 1", len(monitors))
			}
			sm := monitors[0]
			selector, err := metav1.LabelSelectorAsSelector(&sm.Spec.Selector)
			if err != nil {
				t.Fatalf("ServiceMonitor %s has an invalid selector: %v", sm.Metadata.Name, err)
			}

			var matched []corev1.Service
			for _, svc := range services {
				if slices.Contains(sm.Spec.NamespaceSelector.MatchNames, svc.Namespace) &&
					selector.Matches(labels.Set(svc.Labels)) {
					matched = append(matched, svc)
				}
			}
			if len(matched) != 1 {
				var got []map[string]string
				for _, svc := range services {
					got = append(got, svc.Labels)
				}
				t.Fatalf("ServiceMonitor %s selects %d Services, want 1\nselector: %s\nService labels: %v",
					sm.Metadata.Name, len(matched), selector, got)
			}

			if len(sm.Spec.Endpoints) == 0 {
				t.Fatalf("ServiceMonitor %s has no endpoints, so it scrapes nothing", sm.Metadata.Name)
			}
			svc := matched[0]
			for _, ep := range sm.Spec.Endpoints {
				if !slices.ContainsFunc(svc.Spec.Ports, func(p corev1.ServicePort) bool { return p.Name == ep.Port }) {
					t.Errorf("ServiceMonitor endpoint port %q is not a port of Service %s (ports: %v)",
						ep.Port, svc.Name, svc.Spec.Ports)
				}
			}
		})
	}
}

// render runs `helm template` and returns the Services and ServiceMonitors.
func render(t *testing.T, release string, set []string) ([]corev1.Service, []serviceMonitor) {
	t.Helper()
	var flags []string
	for _, s := range set {
		flags = append(flags, "--set", s)
	}
	var services []corev1.Service
	var monitors []serviceMonitor
	for _, doc := range renderDocs(t, release, flags...) {
		var meta metav1.TypeMeta
		decode(t, doc, &meta)
		switch meta.Kind {
		case "Service":
			var svc corev1.Service
			decode(t, doc, &svc)
			services = append(services, svc)
		case "ServiceMonitor":
			var sm serviceMonitor
			decode(t, doc, &sm)
			monitors = append(monitors, sm)
		}
	}
	return services, monitors
}

// renderDocs runs `helm template` with the given extra flags and returns every
// rendered document.
func renderDocs(t *testing.T, release string, flags ...string) []json.RawMessage {
	t.Helper()
	statChart(t)
	args := append([]string{"template", release, chartDir, "--namespace", "chart-test"}, flags...)
	cmd := exec.CommandContext(t.Context(), "helm", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm %v: %v\n%s\n(missing chart dependencies? run: task repo:chart:deps)", args, err, stderr.String())
	}

	var docs []json.RawMessage
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	for {
		var doc json.RawMessage
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("decode rendered chart: %v", err)
		}
		docs = append(docs, doc)
	}
	return docs
}

func decode(t *testing.T, doc json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(doc, v); err != nil {
		t.Fatalf("decode %s: %v", doc, err)
	}
}

// statChart stats every file of the chart. helm reads the chart in a child
// process, which Go's test cache cannot see; a stat here keys the cached
// result on each file's size and mtime, so a chart edit re-runs the test.
func statChart(t *testing.T) {
	t.Helper()
	err := filepath.WalkDir(chartDir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		_, err = os.Stat(path)
		return err
	})
	if err != nil {
		t.Fatalf("stat chart: %v", err)
	}
}
