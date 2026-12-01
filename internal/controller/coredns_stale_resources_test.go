package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

const (
	staleOldID = "old111"
	staleNewID = "new222"
)

// staleRig drives a NextDNSCoreDNS through a profile ID change.
type staleRig struct {
	c       client.Client
	r       *NextDNSCoreDNSReconciler
	coreDNS types.NamespacedName
	profile types.NamespacedName
}

func readyProfile(id string) *nextdnsv1alpha1.NextDNSProfile {
	return &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSProfileSpec{Name: "P"},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID:  id,
			Conditions: []metav1.Condition{{Type: ConditionTypeReady, Status: metav1.ConditionTrue, Reason: "Synced", LastTransitionTime: metav1.Now()}},
		},
	}
}

func staleCoreDNS(name string, spec nextdnsv1alpha1.NextDNSCoreDNSSpec) *nextdnsv1alpha1.NextDNSCoreDNS {
	spec.ProfileRef = nextdnsv1alpha1.ResourceReference{Name: "p"}
	return &nextdnsv1alpha1.NextDNSCoreDNS{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Finalizers: []string{CoreDNSFinalizerName}},
		Spec:       spec,
	}
}

func pdbSpec() nextdnsv1alpha1.NextDNSCoreDNSSpec {
	one := intstr.FromInt32(1)
	return nextdnsv1alpha1.NextDNSCoreDNSSpec{
		Deployment: &nextdnsv1alpha1.CoreDNSDeploymentConfig{PodDisruptionBudget: &nextdnsv1alpha1.CoreDNSPDBConfig{MaxUnavailable: &one}},
	}
}

// newStaleRig reconciles cd against a profile with staleOldID, marks that
// workload available, then switches the profile to staleNewID.
func newStaleRig(t *testing.T, cd *nextdnsv1alpha1.NextDNSCoreDNS, extra ...client.Object) *staleRig {
	t.Helper()
	return newStaleRigWith(t, interceptor.Funcs{}, cd, extra...)
}

func newStaleRigWith(t *testing.T, funcs interceptor.Funcs, cd *nextdnsv1alpha1.NextDNSCoreDNS, extra ...client.Object) *staleRig {
	t.Helper()
	scheme := newCoreDNSTestScheme()
	require.NoError(t, policyv1.AddToScheme(scheme))
	profile := readyProfile(staleOldID)
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(append([]client.Object{profile, cd}, extra...)...).
		WithStatusSubresource(profile, cd, &appsv1.Deployment{}, &appsv1.DaemonSet{}).
		WithInterceptorFuncs(funcs).
		Build()
	rig := &staleRig{
		c:       c,
		r:       &NextDNSCoreDNSReconciler{Client: c, Scheme: scheme},
		coreDNS: client.ObjectKeyFromObject(cd),
		profile: client.ObjectKeyFromObject(profile),
	}
	rig.reconcile(t)
	rig.markAvailable(t, staleOldID)

	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, c.Get(t.Context(), rig.profile, p))
	p.Status.ProfileID = staleNewID
	require.NoError(t, c.Status().Update(t.Context(), p))
	return rig
}

func (rig *staleRig) reconcile(t *testing.T) {
	t.Helper()
	_, err := rig.r.Reconcile(t.Context(), ctrl.Request{NamespacedName: rig.coreDNS})
	require.NoError(t, err)
}

func (rig *staleRig) name(id string) string { return rig.coreDNS.Name + "-" + id + "-coredns" }

// markAvailable reports the workload for id as fully available, as the
// Deployment or DaemonSet controller would.
func (rig *staleRig) markAvailable(t *testing.T, id string) {
	t.Helper()
	key := types.NamespacedName{Name: rig.name(id), Namespace: "default"}
	d := &appsv1.Deployment{}
	if err := rig.c.Get(t.Context(), key, d); err == nil {
		d.Status.ObservedGeneration = max(d.Generation, 1)
		d.Status.Replicas = *d.Spec.Replicas
		d.Status.UpdatedReplicas = *d.Spec.Replicas
		d.Status.AvailableReplicas = *d.Spec.Replicas
		require.NoError(t, rig.c.Status().Update(t.Context(), d))
		return
	}
	ds := &appsv1.DaemonSet{}
	require.NoError(t, rig.c.Get(t.Context(), key, ds))
	ds.Status.ObservedGeneration = max(ds.Generation, 1)
	ds.Status.DesiredNumberScheduled = 3
	ds.Status.UpdatedNumberScheduled = 3
	ds.Status.NumberAvailable = 3
	require.NoError(t, rig.c.Status().Update(t.Context(), ds))
}

func (rig *staleRig) exists(t *testing.T, obj client.Object, name string) bool {
	t.Helper()
	err := rig.c.Get(t.Context(), types.NamespacedName{Name: name, Namespace: "default"}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

// assertSet checks every ID-named object of one profile ID.
func (rig *staleRig) assertSet(t *testing.T, id string, want bool, workload client.Object, withPDB bool) {
	t.Helper()
	n := rig.name(id)
	assert.Equal(t, want, rig.exists(t, &corev1.ConfigMap{}, n), "ConfigMap %s", n)
	assert.Equal(t, want, rig.exists(t, workload, n), "workload %s", n)
	assert.Equal(t, want, rig.exists(t, &corev1.Service{}, n), "Service %s", n)
	if withPDB {
		assert.Equal(t, want, rig.exists(t, &policyv1.PodDisruptionBudget{}, n+"-pdb"), "PDB %s-pdb", n)
	}
}

func TestCoreDNS_ProfileIDChange_KeepsOldSetUntilNewWorkloadAvailable(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", pdbSpec()))

	rig.reconcile(t)

	rig.assertSet(t, staleNewID, true, &appsv1.Deployment{}, true)
	rig.assertSet(t, staleOldID, true, &appsv1.Deployment{}, true)
}

func TestCoreDNS_ProfileIDChange_DeletesOldSetOnceNewWorkloadAvailable(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", pdbSpec()))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	rig.assertSet(t, staleNewID, true, &appsv1.Deployment{}, true)
	rig.assertSet(t, staleOldID, false, &appsv1.Deployment{}, true)
}

func TestCoreDNS_ProfileIDChange_DaemonSetMode(t *testing.T) {
	spec := nextdnsv1alpha1.NextDNSCoreDNSSpec{Deployment: &nextdnsv1alpha1.CoreDNSDeploymentConfig{Mode: nextdnsv1alpha1.DeploymentModeDaemonSet}}
	rig := newStaleRig(t, staleCoreDNS("cd", spec))
	rig.reconcile(t)
	rig.assertSet(t, staleOldID, true, &appsv1.DaemonSet{}, false)

	rig.markAvailable(t, staleNewID)
	rig.reconcile(t)

	rig.assertSet(t, staleNewID, true, &appsv1.DaemonSet{}, false)
	rig.assertSet(t, staleOldID, false, &appsv1.DaemonSet{}, false)
}

// TestCoreDNS_ProfileIDChange_TouchesOnlyOwnedObjects: label AND owner
// reference must both match.
func TestCoreDNS_ProfileIDChange_TouchesOnlyOwnedObjects(t *testing.T) {
	oldLabels := map[string]string{
		"app.kubernetes.io/name":       "coredns",
		"app.kubernetes.io/instance":   "cd",
		"app.kubernetes.io/component":  "dns",
		"app.kubernetes.io/managed-by": "nextdns-operator",
		"nextdns.io/profile-id":        staleOldID,
	}
	unowned := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hand-made", Namespace: "default", Labels: oldLabels}}
	otherOwner := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: "other-owner", Namespace: "default", Labels: oldLabels,
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: nextdnsv1alpha1.GroupVersion.String(), Kind: "NextDNSCoreDNS", Name: "cd", UID: "some-other-uid",
			Controller: new(true),
		}},
	}}
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}), unowned, otherOwner)
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	rig.assertSet(t, staleOldID, false, &appsv1.Deployment{}, false)
	assert.True(t, rig.exists(t, &corev1.ConfigMap{}, "hand-made"), "an object without our owner reference is never deleted")
	assert.True(t, rig.exists(t, &corev1.ConfigMap{}, "other-owner"), "an object owned by another UID is never deleted")
}

// TestCoreDNS_ProfileIDChange_NameOverrideServiceSurvives: the overridden
// Service is the same object across the switch and now carries the new ID.
func TestCoreDNS_ProfileIDChange_NameOverrideServiceSurvives(t *testing.T) {
	spec := nextdnsv1alpha1.NextDNSCoreDNSSpec{Service: &nextdnsv1alpha1.CoreDNSServiceConfig{NameOverride: "dns"}}
	rig := newStaleRig(t, staleCoreDNS("cd", spec))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	svc := &corev1.Service{}
	require.True(t, rig.exists(t, svc, "dns"))
	assert.Equal(t, staleNewID, svc.Labels["nextdns.io/profile-id"])
	assert.False(t, rig.exists(t, &appsv1.Deployment{}, rig.name(staleOldID)))
}

// TestCoreDNS_ServiceSelectorOmitsProfileID: the Service selects the pods of
// this NextDNSCoreDNS whatever their profile ID, so old and new pods both
// serve while the new workload comes up; the workload keeps the ID in its
// own selector so the two sets never adopt each other's pods.
func TestCoreDNS_ServiceSelectorOmitsProfileID(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))
	rig.reconcile(t)

	svc := &corev1.Service{}
	require.True(t, rig.exists(t, svc, rig.name(staleNewID)))
	assert.NotContains(t, svc.Spec.Selector, "nextdns.io/profile-id")
	assert.Equal(t, "cd", svc.Spec.Selector["app.kubernetes.io/instance"])

	d := &appsv1.Deployment{}
	require.True(t, rig.exists(t, d, rig.name(staleNewID)))
	assert.Equal(t, staleNewID, d.Spec.Selector.MatchLabels["nextdns.io/profile-id"])
}

// TestCoreDNS_StaleCacheNeverDeletesCurrentService: the cached client can
// still show the current (nameOverride) Service with the old ID label right
// after reconcileService relabelled it. The object the controller reconciles
// under its current name is never stale, whatever the read says.
func TestCoreDNS_StaleCacheNeverDeletesCurrentService(t *testing.T) {
	staleList := interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
		if svcs, ok := list.(*corev1.ServiceList); ok {
			// Read everything, then show it as the cache could: the old label.
			if err := c.List(ctx, svcs); err != nil {
				return err
			}
			for i := range svcs.Items {
				svcs.Items[i].Labels[profileIDLabel] = staleOldID
			}
			return nil
		}
		return c.List(ctx, list, opts...)
	}}
	spec := nextdnsv1alpha1.NextDNSCoreDNSSpec{Service: &nextdnsv1alpha1.CoreDNSServiceConfig{NameOverride: "dns"}}
	rig := newStaleRigWith(t, staleList, staleCoreDNS("cd", spec))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	assert.True(t, rig.exists(t, &corev1.Service{}, "dns"), "the current Service must survive a stale read")
	assert.False(t, rig.exists(t, &appsv1.Deployment{}, rig.name(staleOldID)))
}

// TestCoreDNS_WorkloadGate pins every half of "rolled out and available".
func TestCoreDNS_WorkloadGate(t *testing.T) {
	three := int32(3)
	dep := func(gen, observed int64, available int32) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Generation: gen},
			Spec:       appsv1.DeploymentSpec{Replicas: &three},
			Status:     appsv1.DeploymentStatus{ObservedGeneration: observed, AvailableReplicas: available},
		}
	}
	ds := func(gen, observed int64, desired, available int32) *appsv1.DaemonSet {
		return &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Generation: gen},
			Status:     appsv1.DaemonSetStatus{ObservedGeneration: observed, DesiredNumberScheduled: desired, NumberAvailable: available},
		}
	}
	assert.True(t, deploymentAvailable(dep(2, 2, 3)), "rolled out, all available")
	assert.False(t, deploymentAvailable(dep(2, 2, 2)), "current generation, too few available")
	assert.False(t, deploymentAvailable(dep(2, 1, 3)), "all available, spec not yet observed")
	assert.True(t, daemonSetAvailable(ds(1, 1, 2, 2)), "rolled out, all available")
	assert.False(t, daemonSetAvailable(ds(1, 1, 2, 1)), "too few available")
	assert.False(t, daemonSetAvailable(ds(2, 1, 2, 2)), "spec not yet observed")
	assert.False(t, daemonSetAvailable(ds(1, 0, 0, 0)), "never observed: 0 of 0 is not a rollout")
}

func mustCoreDNS(t *testing.T, rig *staleRig) *nextdnsv1alpha1.NextDNSCoreDNS {
	t.Helper()
	cd := &nextdnsv1alpha1.NextDNSCoreDNS{}
	require.NoError(t, rig.c.Get(t.Context(), rig.coreDNS, cd))
	return cd
}

// TestCoreDNS_WorkloadNotInCacheYetIsNotAnError: right after the new workload
// is created the cached client may not have it; that is "not available yet".
func TestCoreDNS_WorkloadNotInCacheYetIsNotAnError(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))

	ok, err := rig.r.workloadAvailable(t.Context(), mustCoreDNS(t, rig), readyProfile("never-created"))

	require.NoError(t, err)
	assert.False(t, ok)
}

// TestCoreDNS_OwnedObjectWithoutIDLabelKept: "!=" alone matches objects
// without the label; an owned object that carries no profile ID is not stale.
func TestCoreDNS_OwnedObjectWithoutIDLabelKept(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))
	cd := mustCoreDNS(t, rig)
	noID := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "no-id", Namespace: "default", Labels: map[string]string{
		"app.kubernetes.io/name": "coredns", "app.kubernetes.io/instance": "cd",
		"app.kubernetes.io/component": "dns", "app.kubernetes.io/managed-by": "nextdns-operator",
	}}}
	noID.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(cd, nextdnsv1alpha1.GroupVersion.WithKind("NextDNSCoreDNS"))})
	require.NoError(t, rig.c.Create(t.Context(), noID))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	assert.True(t, rig.exists(t, &corev1.ConfigMap{}, "no-id"))
	assert.False(t, rig.exists(t, &corev1.ConfigMap{}, rig.name(staleOldID)))
}

// TestCoreDNS_ProfileSwitchPendingCondition: while the old set waits for the
// new workload the CR says so; the condition goes once the old set is gone.
func TestCoreDNS_ProfileSwitchPendingCondition(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))

	rig.reconcile(t)

	c := meta.FindStatusCondition(mustCoreDNS(t, rig).Status.Conditions, ConditionTypeProfileSwitchPending)
	require.NotNil(t, c)
	assert.Equal(t, metav1.ConditionTrue, c.Status)
	assert.Equal(t, "WaitingForNewWorkload", c.Reason)
	assert.Contains(t, c.Message, staleOldID)

	rig.markAvailable(t, staleNewID)
	rig.reconcile(t)

	assert.Nil(t, meta.FindStatusCondition(mustCoreDNS(t, rig).Status.Conditions, ConditionTypeProfileSwitchPending))
}

// TestCoreDNS_NameOverrideEqualToOldDefaultName: pinning the Service to the
// old default name keeps that Service, but the old workload and ConfigMap
// with the same name are still stale. The current-name skip is per kind.
func TestCoreDNS_NameOverrideEqualToOldDefaultName(t *testing.T) {
	rig := newStaleRig(t, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))
	cd := mustCoreDNS(t, rig)
	cd.Spec.Service = &nextdnsv1alpha1.CoreDNSServiceConfig{NameOverride: rig.name(staleOldID)}
	require.NoError(t, rig.c.Update(t.Context(), cd))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)

	svc := &corev1.Service{}
	require.True(t, rig.exists(t, svc, rig.name(staleOldID)), "the pinned Service stays")
	assert.Equal(t, staleNewID, svc.Labels[profileIDLabel])
	assert.False(t, rig.exists(t, &appsv1.Deployment{}, rig.name(staleOldID)), "old Deployment")
	assert.False(t, rig.exists(t, &corev1.ConfigMap{}, rig.name(staleOldID)), "old ConfigMap")
}

// TestCoreDNS_StaleReadDeleteConflictsAndIsRetried: a delete based on an
// out-of-date read carries its resourceVersion and fails with a conflict
// instead of deleting; the next reconcile, with a fresh read, deletes.
func TestCoreDNS_StaleReadDeleteConflictsAndIsRetried(t *testing.T) {
	staleRV := true
	funcs := interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
		if err := c.List(ctx, list, opts...); err != nil {
			return err
		}
		if dl, ok := list.(*appsv1.DeploymentList); ok && staleRV {
			for i := range dl.Items {
				dl.Items[i].ResourceVersion = "1"
			}
		}
		return nil
	}}
	rig := newStaleRigWith(t, funcs, staleCoreDNS("cd", nextdnsv1alpha1.NextDNSCoreDNSSpec{}))
	rig.reconcile(t)
	rig.markAvailable(t, staleNewID)

	rig.reconcile(t)
	assert.True(t, rig.exists(t, &appsv1.Deployment{}, rig.name(staleOldID)), "a stale read must not delete")

	staleRV = false
	rig.reconcile(t)
	assert.False(t, rig.exists(t, &appsv1.Deployment{}, rig.name(staleOldID)))
}
