package chart_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// imageRepo is the repository ci-build pushes the operator image to.
const imageRepo = "ghcr.io/jacaudi/nextdns-operator"

// TestDeploymentImage asserts the image the operator Deployment runs. ci-build
// tags releases v<semver> while appVersion is bare, so the default tag must be
// "v" + appVersion: a bare :1.0.0 does not exist and the pod never pulls. An
// explicit image.tag is the user's exact reference and must render verbatim.
func TestDeploymentImage(t *testing.T) {
	const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name string
		tag  string // image.tag; empty leaves the chart default
		want string
	}{
		{name: "default is v + appVersion", want: imageRepo + ":v" + strings.TrimPrefix(appVersion(t), "v")},
		{name: "explicit v tag", tag: "v9.9.9", want: imageRepo + ":v9.9.9"},
		// "1.0" also guards the template's quote: unquoted, YAML re-reads it as 1.
		{name: "explicit bare tag is verbatim", tag: "1.0", want: imageRepo + ":1.0"},
		{name: "explicit tag@digest", tag: "v1.0.0@" + digest, want: imageRepo + ":v1.0.0@" + digest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var flags []string
			if tc.tag != "" {
				flags = []string{"--set-string", "image.tag=" + tc.tag}
			}
			var deployments []appsv1.Deployment
			for _, doc := range renderDocs(t, "release-test", flags...) {
				var meta metav1.TypeMeta
				decode(t, doc, &meta)
				if meta.Kind == "Deployment" {
					var d appsv1.Deployment
					decode(t, doc, &d)
					deployments = append(deployments, d)
				}
			}
			if len(deployments) != 1 {
				t.Fatalf("rendered %d Deployments, want 1", len(deployments))
			}
			containers := deployments[0].Spec.Template.Spec.Containers
			if len(containers) != 1 {
				t.Fatalf("Deployment has %d containers, want 1", len(containers))
			}
			if got := containers[0].Image; got != tc.want {
				t.Errorf("image = %q, want %q", got, tc.want)
			}
		})
	}
}

// appVersion reads the chart's appVersion from Chart.yaml.
func appVersion(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(chartDir, "Chart.yaml"))
	if err != nil {
		t.Fatalf("read Chart.yaml: %v", err)
	}
	var chart struct {
		AppVersion string `json:"appVersion"`
	}
	if err := yaml.Unmarshal(raw, &chart); err != nil {
		t.Fatalf("parse Chart.yaml: %v", err)
	}
	if chart.AppVersion == "" {
		t.Fatal("Chart.yaml has no appVersion")
	}
	return chart.AppVersion
}
