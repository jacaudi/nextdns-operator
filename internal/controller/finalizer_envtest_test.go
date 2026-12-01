package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
)

// startEnvtest starts a real kube-apiserver with the operator's CRDs and
// returns a client for it. It fails when KUBEBUILDER_ASSETS is not set: a
// skipped envtest is a test that never ran.
func startEnvtest(t *testing.T) client.Client {
	t.Helper()
	c, err := client.New(startEnvtestConfig(t), client.Options{Scheme: newTestScheme()})
	require.NoError(t, err)
	return c
}

// startEnvtestConfig starts a real kube-apiserver with the operator's CRDs
// plus extraCRDPaths and returns its config. It fails when KUBEBUILDER_ASSETS
// is not set.
func startEnvtestConfig(t *testing.T, extraCRDPaths ...string) *rest.Config {
	t.Helper()
	return startEnvtestEnv(t, extraCRDPaths...).Config
}

// startEnvtestEnv is startEnvtestConfig returning the environment, for tests
// that add users.
func startEnvtestEnv(t *testing.T, extraCRDPaths ...string) *envtest.Environment {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Fatal("KUBEBUILDER_ASSETS is unset or empty: envtest assets are required; run `task test`, and if it was set by `setup-envtest use`, check that command did not fail")
	}

	env := &envtest.Environment{
		CRDDirectoryPaths:     append([]string{filepath.Join("..", "..", "config", "crd", "bases")}, extraCRDPaths...),
		ErrorIfCRDPathMissing: true,
	}
	_, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Errorf("stop envtest: %v", err)
		}
	})
	return env
}

// TestEnvtest_FinalizerKeepsExplicitEmptyLists pins the D5 trap: a typed
// Update drops `denylist: []` (omitempty), so the finalizer must be a merge
// patch that leaves the rest of the stored spec alone.
func TestEnvtest_FinalizerKeepsExplicitEmptyLists(t *testing.T) {
	c := startEnvtest(t)
	ctx := t.Context()

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "default"}}
	require.NoError(t, c.Create(ctx, secret))

	profile := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "nextdns.io/v1alpha1",
		"kind":       "NextDNSProfile",
		"metadata":   map[string]any{"name": "envtest-empty", "namespace": "default"},
		"spec": map[string]any{
			"name":           "X",
			"credentialsRef": map[string]any{"name": "s"},
			"denylist":       []any{},
			"allowlist":      []any{},
			"privacy":        map[string]any{"blocklists": []any{}},
		},
	}}
	require.NoError(t, c.Create(ctx, profile))

	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme()}
	key := types.NamespacedName{Name: "envtest-empty", Namespace: "default"}
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
	require.NoError(t, err)

	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(profile.GroupVersionKind())
	require.NoError(t, c.Get(ctx, key, got))

	for _, path := range [][]string{{"spec", "denylist"}, {"spec", "allowlist"}, {"spec", "privacy", "blocklists"}} {
		v, found, err := unstructured.NestedFieldNoCopy(got.Object, path...)
		require.NoError(t, err)
		assert.True(t, found, "%v is missing after the finalizer was added", path)
		assert.Equal(t, []any{}, v, "%v", path)
	}
	assert.Contains(t, got.GetFinalizers(), FinalizerName)
}

// TestEnvtest_SamplesAreValid dry-run creates every sample against the real
// CRDs, so a sample that drifts from the schema fails here.
func TestEnvtest_SamplesAreValid(t *testing.T) {
	c := startEnvtest(t)
	ctx := t.Context()

	files, err := filepath.Glob(filepath.Join("..", "..", "config", "samples", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)

		for doc := range strings.SplitSeq(string(data), "\n---\n") {
			if strings.TrimSpace(doc) == "" {
				continue
			}
			u := &unstructured.Unstructured{}
			if err := yaml.Unmarshal([]byte(doc), &u.Object); err != nil {
				t.Errorf("%s: decode: %v", file, err)
				continue
			}
			if len(u.Object) == 0 {
				continue // a document holding only comments
			}
			if u.GetNamespace() == "" {
				u.SetNamespace("default")
			}
			if ns := u.GetNamespace(); ns != "default" {
				err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
				if err != nil && !apierrors.IsAlreadyExists(err) {
					t.Errorf("%s: create namespace %s: %v", file, ns, err)
					continue
				}
			}
			if err := c.Create(ctx, u, client.DryRunAll); err != nil {
				t.Errorf("%s: %s %s: %v", file, u.GetKind(), u.GetName(), err)
			}
		}
	}
}
