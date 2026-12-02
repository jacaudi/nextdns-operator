package controller

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// TestEnvtest_RecreateDeletedProfile runs the recreation against a real
// kube-apiserver: the status reset must pass the CRD's status schema
// (condition reason and message validation) and actually remove the old
// ID, and the next reconcile must create and record the replacement.
func TestEnvtest_RecreateDeletedProfile(t *testing.T) {
	c := startEnvtest(t)
	ctx := t.Context()

	api, h := goneAPI(t, nil)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	require.NoError(t, c.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-secret", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte("test-api-key")},
	}))
	p := managedProfile("envtest-recreate", nextdnsv1alpha1.NextDNSProfileSpec{}, "")
	p.Status = nextdnsv1alpha1.NextDNSProfileStatus{}
	require.NoError(t, c.Create(ctx, p))
	p.Status.ProfileID = goneID
	p.Status.Fingerprint = "fp-" + goneID
	p.Status.LastSyncTime = &metav1.Time{Time: time.Now().Add(-time.Hour)}
	p.Status.LastSyncKeyDigest = syncKeyDigest("test-api-key", goneID)
	require.NoError(t, c.Status().Update(ctx, p))

	r := &NextDNSProfileReconciler{
		Client:   c,
		Scheme:   newTestScheme(),
		Recorder: events.NewFakeRecorder(10),
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return nextdns.NewClient(apiKey, nextdns.WithBaseURL(srv.URL))
		},
	}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}

	res, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, ctrl.Result{}, res)
	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.Empty(t, got.Status.ProfileID)
	assert.Nil(t, got.Status.LastSyncTime)
	require.NotNil(t, apimeta.FindStatusCondition(got.Status.Conditions, ConditionTypeProfileRecreated))

	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.Equal(t, fakeProfileID, got.Status.ProfileID)
	ready := apimeta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, ready)
	assert.Equal(t, metav1.ConditionTrue, ready.Status)
	assert.Equal(t, 1, posts(api))
}

// TestEnvtest_StaleCRDDoesNotRewriteStatusEverySync: the installed CRD can
// predate status.lastSyncKeyDigest (not yet upgraded, or managed outside the
// chart with crds.install=false). The API server then prunes the field; a
// sync must not treat that as a status change, or every sync writes the
// status and enqueues the next one.
func TestEnvtest_StaleCRDDoesNotRewriteStatusEverySync(t *testing.T) {
	c := startEnvtest(t)
	ctx := t.Context()
	dropStatusField(t, c, "nextdnsprofiles.nextdns.io", "lastSyncKeyDigest")

	api, _ := newFakeNextDNS(t, `[]`, "")
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	require.NoError(t, c.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-secret", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte("test-api-key")},
	}))
	p := managedProfile("envtest-stale-crd", nextdnsv1alpha1.NextDNSProfileSpec{}, "")
	p.Status = nextdnsv1alpha1.NextDNSProfileStatus{}
	require.NoError(t, c.Create(ctx, p))

	r := &NextDNSProfileReconciler{
		Client:   c,
		Scheme:   newTestScheme(),
		Recorder: events.NewFakeRecorder(10),
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return nextdns.NewClient(apiKey, nextdns.WithBaseURL(srv.URL))
		},
	}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
	got := &nextdnsv1alpha1.NextDNSProfile{}
	for range 2 { // create, then the first sync of the created profile
		_, err := r.Reconcile(ctx, req)
		require.NoError(t, err)
	}
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	require.Empty(t, got.Status.LastSyncKeyDigest, "the stale CRD prunes the field")
	settled := got.ResourceVersion

	for range 2 {
		// lastSyncTime has one-second resolution: a rewrite within the same
		// second is a no-op on the server and would hide the loop.
		time.Sleep(1100 * time.Millisecond)
		_, err := r.Reconcile(ctx, req)
		require.NoError(t, err)
	}

	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.Equal(t, settled, got.ResourceVersion, "a pruned digest must not rewrite the status on every sync")
}

// dropStatusField removes a status property from an installed CRD's schema,
// as an older CRD would lack it, and waits until the API server prunes it.
func dropStatusField(t *testing.T, c client.Client, crdName, field string) {
	t.Helper()
	ctx := t.Context()
	crd := &unstructured.Unstructured{}
	crd.SetGroupVersionKind(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"})
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: crdName}, crd))
	versions, _, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
	require.NoError(t, err)
	for i := range versions {
		v := versions[i].(map[string]any)
		unstructured.RemoveNestedField(v, "schema", "openAPIV3Schema", "properties", "status", "properties", field)
		versions[i] = v
	}
	require.NoError(t, unstructured.SetNestedSlice(crd.Object, versions, "spec", "versions"))
	require.NoError(t, c.Update(ctx, crd))

	probe := managedProfile("prune-probe", nextdnsv1alpha1.NextDNSProfileSpec{}, "")
	require.NoError(t, c.Create(ctx, probe))
	require.Eventually(t, func() bool {
		probe.Status.LastSyncKeyDigest = "probe"
		if err := c.Status().Update(ctx, probe); err != nil {
			_ = c.Get(ctx, client.ObjectKeyFromObject(probe), probe)
			return false
		}
		return probe.Status.LastSyncKeyDigest == ""
	}, 10*time.Second, 100*time.Millisecond, "the API server never pruned %s", field)
	require.NoError(t, c.Delete(ctx, probe))
}
