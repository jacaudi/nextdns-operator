package controller

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// startEnvtest starts a real kube-apiserver with the operator's CRDs and
// returns a client for it. It skips when KUBEBUILDER_ASSETS is not set.
func startEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Errorf("stop envtest: %v", err)
		}
	})

	c, err := client.New(cfg, client.Options{Scheme: newTestScheme()})
	require.NoError(t, err)
	return c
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
