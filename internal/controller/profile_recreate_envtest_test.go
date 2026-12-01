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
