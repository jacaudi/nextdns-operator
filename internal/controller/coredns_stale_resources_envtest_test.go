package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// TestEnvtest_ProfileIDChangeRemovesOnlyOwnedOldSet runs the switch against a
// real kube-apiserver: real UIDs and owner references, a real "!=" label
// selector, ClusterIP allocation, and a Background delete that must not leave
// the object behind. Envtest runs no controller-manager, so workload status
// is set by hand and pod/ReplicaSet garbage collection is not exercised.
func TestEnvtest_ProfileIDChangeRemovesOnlyOwnedOldSet(t *testing.T) {
	c := startEnvtest(t)
	ctx := t.Context()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:           "P",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "s"},
		},
	}
	require.NoError(t, c.Create(ctx, profile))
	setProfileID(t, c, staleOldID)

	plain := staleCoreDNS("plain", nextdnsv1alpha1.NextDNSCoreDNSSpec{})
	pinned := staleCoreDNS("pinned", nextdnsv1alpha1.NextDNSCoreDNSSpec{Service: &nextdnsv1alpha1.CoreDNSServiceConfig{NameOverride: "pinned-dns"}})
	require.NoError(t, c.Create(ctx, plain))
	require.NoError(t, c.Create(ctx, pinned))

	unowned := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hand-made", Namespace: "default", Labels: map[string]string{
		"app.kubernetes.io/managed-by": "nextdns-operator",
		"app.kubernetes.io/instance":   "plain",
		profileIDLabel:                 staleOldID,
	}}}
	require.NoError(t, c.Create(ctx, unowned))

	r := &NextDNSCoreDNSReconciler{Client: c, Scheme: newCoreDNSTestScheme()}
	reconcileBoth := func() {
		for _, name := range []string{"plain", "pinned"} {
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: name, Namespace: "default"}})
			require.NoError(t, err)
		}
	}
	markRolledOut := func(id string) {
		for _, name := range []string{"plain", "pinned"} {
			d := &appsv1.Deployment{}
			require.NoError(t, c.Get(ctx, types.NamespacedName{Name: name + "-" + id + "-coredns", Namespace: "default"}, d))
			d.Status.ObservedGeneration = d.Generation
			d.Status.Replicas = *d.Spec.Replicas
			d.Status.UpdatedReplicas = *d.Spec.Replicas
			d.Status.ReadyReplicas = *d.Spec.Replicas
			d.Status.AvailableReplicas = *d.Spec.Replicas
			require.NoError(t, c.Status().Update(ctx, d))
		}
	}
	service := func(name string) *corev1.Service {
		s := &corev1.Service{}
		require.NoError(t, c.Get(ctx, types.NamespacedName{Name: name, Namespace: "default"}, s))
		return s
	}
	gone := func(obj client.Object, name string) bool {
		err := c.Get(ctx, types.NamespacedName{Name: name, Namespace: "default"}, obj)
		return apierrors.IsNotFound(err)
	}

	reconcileBoth()
	markRolledOut(staleOldID)
	oldPlainSvc := service("plain-" + staleOldID + "-coredns")
	pinnedBefore := service("pinned-dns")

	setProfileID(t, c, staleNewID)
	reconcileBoth()
	// The new workloads are not available yet: the old sets keep serving.
	assert.False(t, gone(&appsv1.Deployment{}, "plain-"+staleOldID+"-coredns"))
	assert.False(t, gone(&corev1.Service{}, "plain-"+staleOldID+"-coredns"))

	markRolledOut(staleNewID)
	reconcileBoth()

	for _, name := range []string{"plain", "pinned"} {
		old := name + "-" + staleOldID + "-coredns"
		assert.True(t, gone(&appsv1.Deployment{}, old), "Deployment %s", old)
		assert.True(t, gone(&corev1.ConfigMap{}, old), "ConfigMap %s", old)
		assert.False(t, gone(&appsv1.Deployment{}, name+"-"+staleNewID+"-coredns"), "new Deployment of %s", name)
	}

	// Without nameOverride: a new Service with a new ClusterIP; the old one is gone.
	assert.True(t, gone(&corev1.Service{}, oldPlainSvc.Name))
	newPlainSvc := service("plain-" + staleNewID + "-coredns")
	assert.NotEqual(t, oldPlainSvc.Spec.ClusterIP, newPlainSvc.Spec.ClusterIP)

	// With nameOverride: the same Service object and ClusterIP, now on the new ID.
	pinnedAfter := service("pinned-dns")
	assert.Equal(t, pinnedBefore.UID, pinnedAfter.UID)
	assert.Equal(t, pinnedBefore.Spec.ClusterIP, pinnedAfter.Spec.ClusterIP)
	assert.Equal(t, staleNewID, pinnedAfter.Labels[profileIDLabel])

	assert.False(t, gone(&corev1.ConfigMap{}, "hand-made"), "an object without our owner reference is never deleted")
}

func setProfileID(t *testing.T, c client.Client, id string) {
	t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, c.Get(t.Context(), types.NamespacedName{Name: "p", Namespace: "default"}, p))
	p.Status.ProfileID = id
	p.Status.Conditions = []metav1.Condition{{Type: ConditionTypeReady, Status: metav1.ConditionTrue, Reason: "Synced", LastTransitionTime: metav1.Now()}}
	require.NoError(t, c.Status().Update(t.Context(), p))
}
