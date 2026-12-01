package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// crossNSProfile is a profile in "app" whose credentialsRef names
// platform/shared-creds.
func crossNSProfile() *nextdnsv1alpha1.NextDNSProfile {
	return &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "app"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:           "P",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "shared-creds", Namespace: "platform"},
		},
	}
}

func sharedCredsSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-creds", Namespace: "platform"},
		Data:       map[string][]byte{"api-key": []byte("cross-ns-api-key")},
	}
}

// grant builds a ReferenceGrant in ns from one from-entry to one to-entry.
func grant(ns string, from gatewayv1.ReferenceGrantFrom, to gatewayv1.ReferenceGrantTo) *gatewayv1.ReferenceGrant {
	return &gatewayv1.ReferenceGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "g", Namespace: ns},
		Spec: gatewayv1.ReferenceGrantSpec{
			From: []gatewayv1.ReferenceGrantFrom{from},
			To:   []gatewayv1.ReferenceGrantTo{to},
		},
	}
}

func profilesFrom(ns string) gatewayv1.ReferenceGrantFrom {
	return gatewayv1.ReferenceGrantFrom{Group: "nextdns.io", Kind: "NextDNSProfile", Namespace: gatewayv1.Namespace(ns)}
}

func toSecret(name string) gatewayv1.ReferenceGrantTo {
	to := gatewayv1.ReferenceGrantTo{Group: "", Kind: "Secret"}
	if name != "" {
		to.Name = new(gatewayv1.ObjectName(name))
	}
	return to
}

// noSecretGets fails the test if the client reads a Secret: an ungranted
// cross-namespace reference must be refused before the Secret is read.
func noSecretGets(t *testing.T) interceptor.Funcs {
	return interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*corev1.Secret); ok {
				t.Errorf("Secret %s was read for an ungranted cross-namespace reference", key)
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}
}

func TestGetAPIKey_CrossNamespaceNeedsReferenceGrant(t *testing.T) {
	tests := []struct {
		name    string
		grant   *gatewayv1.ReferenceGrant
		allowed bool
	}{
		{name: "no grant", allowed: false},
		{name: "grant to every Secret", grant: grant("platform", profilesFrom("app"), toSecret("")), allowed: true},
		{name: "grant to this Secret", grant: grant("platform", profilesFrom("app"), toSecret("shared-creds")), allowed: true},
		{name: "grant to another Secret", grant: grant("platform", profilesFrom("app"), toSecret("other")), allowed: false},
		{name: "grant from another namespace", grant: grant("platform", profilesFrom("other"), toSecret("")), allowed: false},
		{name: "grant from another kind", grant: grant("platform",
			gatewayv1.ReferenceGrantFrom{Group: "nextdns.io", Kind: "NextDNSCoreDNS", Namespace: "app"}, toSecret("")), allowed: false},
		{name: "grant from another group", grant: grant("platform",
			gatewayv1.ReferenceGrantFrom{Group: "example.com", Kind: "NextDNSProfile", Namespace: "app"}, toSecret("")), allowed: false},
		{name: "grant to ConfigMaps", grant: grant("platform", profilesFrom("app"),
			gatewayv1.ReferenceGrantTo{Group: "", Kind: "ConfigMap"}), allowed: false},
		{name: "grant to another group", grant: grant("platform", profilesFrom("app"),
			gatewayv1.ReferenceGrantTo{Group: "example.com", Kind: "Secret"}), allowed: false},
		{name: "grant in the profile's namespace", grant: grant("app", profilesFrom("app"), toSecret("")), allowed: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objs := []client.Object{sharedCredsSecret()}
			if tt.grant != nil {
				objs = append(objs, tt.grant)
			}
			b := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(objs...)
			if !tt.allowed {
				b = b.WithInterceptorFuncs(noSecretGets(t))
			}
			r := &NextDNSProfileReconciler{Client: b.Build(), Scheme: newTestScheme(), ReferenceGrantAvailable: true}

			key, err := r.getAPIKey(t.Context(), crossNSProfile())
			if tt.allowed {
				require.NoError(t, err)
				assert.Equal(t, "cross-ns-api-key", key)
				return
			}
			require.ErrorIs(t, err, errCredentialsRefNotPermitted)
			assert.Empty(t, key)
		})
	}
}

func TestGetAPIKey_CrossNamespaceRefusedWithoutReferenceGrantAPI(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(sharedCredsSecret(), grant("platform", profilesFrom("app"), toSecret(""))).
		WithInterceptorFuncs(noSecretGets(t)).Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: false}

	_, err := r.getAPIKey(t.Context(), crossNSProfile())
	require.ErrorIs(t, err, errCredentialsRefNotPermitted)
	assert.Contains(t, err.Error(), "not detected at operator startup")
	assert.Contains(t, err.Error(), "restart the operator")
}

func TestGetAPIKey_ExplicitOwnNamespaceNeedsNoGrant(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "app"},
		Data:       map[string][]byte{"api-key": []byte("own-key")},
	}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(secret).Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme()}

	profile := crossNSProfile()
	profile.Spec.CredentialsRef = nextdnsv1alpha1.SecretKeySelector{Name: "creds", Namespace: "app"}
	key, err := r.getAPIKey(t.Context(), profile)
	require.NoError(t, err)
	assert.Equal(t, "own-key", key)
}

// The refusal must not tell an existing Secret (or key) from a missing one.
func TestGetAPIKey_RefusalDoesNotRevealSecretExistence(t *testing.T) {
	messages := map[string]string{}
	for name, objs := range map[string][]client.Object{
		"secret exists":  {sharedCredsSecret()},
		"secret missing": nil,
	} {
		c := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(objs...).Build()
		r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true}
		_, err := r.getAPIKey(t.Context(), crossNSProfile())
		require.ErrorIs(t, err, errCredentialsRefNotPermitted, name)
		messages[name] = err.Error()
	}
	assert.Equal(t, messages["secret exists"], messages["secret missing"])
}

func TestReconcile_CrossNamespaceWithoutGrantIsNotPermitted(t *testing.T) {
	profile := crossNSProfile()
	profile.Finalizers = []string{FinalizerName}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile, sharedCredsSecret()).
		WithStatusSubresource(&nextdnsv1alpha1.NextDNSProfile{}).
		WithInterceptorFuncs(noSecretGets(t)).Build()
	r := &NextDNSProfileReconciler{
		Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true, SyncPeriod: 2 * time.Hour,
		ClientFactory: func(string) (nextdns.ClientInterface, error) {
			t.Error("NextDNS client created for an ungranted credentialsRef")
			return nil, errors.New("unreachable")
		},
	}

	key := types.NamespacedName{Name: "p", Namespace: "app"}
	res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)
	// Slow requeue, as for terminal API errors: the grant watch reconciles sooner.
	assert.GreaterOrEqual(t, res.RequeueAfter, 108*time.Minute)

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, c.Get(t.Context(), key, got))
	cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, cond)
	assert.Equal(t, metav1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonCredentialsRefNotPermitted, cond.Reason)
	assert.Contains(t, cond.Message, "ReferenceGrant")
}

func TestReconcile_NotPermittedRequeuesHourlyWhenSyncIsOff(t *testing.T) {
	profile := crossNSProfile()
	profile.Finalizers = []string{FinalizerName}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile).WithStatusSubresource(&nextdnsv1alpha1.NextDNSProfile{}).Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true}

	res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "p", Namespace: "app"}})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, res.RequeueAfter)
}

// A revoked grant orphans the remote profile on delete: the finalizer goes,
// DeleteProfile is never called with the ungranted key.
func TestHandleDeletion_UngrantedCrossNamespaceSkipsRemoteDelete(t *testing.T) {
	profile := crossNSProfile()
	profile.Finalizers = []string{FinalizerName}
	profile.Status.ProfileID = "created-profile-123"
	mock := newMockNextDNSClient()
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile, sharedCredsSecret()).WithInterceptorFuncs(noSecretGets(t)).Build()
	r := &NextDNSProfileReconciler{
		Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true,
		ClientFactory: func(string) (nextdns.ClientInterface, error) { return mock, nil },
	}

	_, err := r.handleDeletion(t.Context(), profile)
	require.NoError(t, err)
	assert.False(t, mock.deleteProfileCalled)
	assert.NotContains(t, profile.Finalizers, FinalizerName)
}

func TestFindProfilesForReferenceGrant(t *testing.T) {
	cross := crossNSProfile()
	explicitOwn := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "own", Namespace: "platform"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "shared-creds", Namespace: "platform"},
		},
	}
	local := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "local", Namespace: "platform"},
		Spec:       nextdnsv1alpha1.NextDNSProfileSpec{CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "shared-creds"}},
	}
	elsewhere := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "elsewhere", Namespace: "app"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "c", Namespace: "other"},
		},
	}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(cross, explicitOwn, local, elsewhere).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, crossNamespaceCredentialsIndexField, crossNamespaceCredentialsIndexFunc).
		Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme()}

	reqs := r.findProfilesForReferenceGrant(t.Context(), grant("platform", profilesFrom("app"), toSecret("")))
	require.Len(t, reqs, 1)
	assert.Equal(t, types.NamespacedName{Name: "p", Namespace: "app"}, reqs[0].NamespacedName)

	assert.Nil(t, r.findProfilesForReferenceGrant(t.Context(), sharedCredsSecret()))
}

// A grant allows only when one grant pairs the from and to entries; any entry
// of either list may match.
func TestReferenceGrantsAllow_PairsWithinOneGrant(t *testing.T) {
	split := []gatewayv1.ReferenceGrant{
		*grant("platform", profilesFrom("app"), toSecret("other")),
		*grant("platform", profilesFrom("other"), toSecret("shared-creds")),
	}
	assert.False(t, referenceGrantsAllow(split, "app", "shared-creds"), "from and to matched across two grants")

	second := gatewayv1.ReferenceGrant{Spec: gatewayv1.ReferenceGrantSpec{
		From: []gatewayv1.ReferenceGrantFrom{profilesFrom("other"), profilesFrom("app")},
		To:   []gatewayv1.ReferenceGrantTo{toSecret("other"), toSecret("shared-creds")},
	}}
	assert.True(t, referenceGrantsAllow([]gatewayv1.ReferenceGrant{second}, "app", "shared-creds"), "second entries ignored")
}

// The Secret watch must not enqueue an ungranted cross-namespace profile:
// its sync-error metric would otherwise tick when another namespace's Secret
// appears or changes.
func TestFindProfilesForSecret_SkipsUngrantedCrossNamespace(t *testing.T) {
	ungranted := crossNSProfile()
	granted := crossNSProfile()
	granted.Namespace = "granted"
	local := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "local", Namespace: "platform"},
		Spec:       nextdnsv1alpha1.NextDNSProfileSpec{CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "shared-creds"}},
	}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(ungranted, granted, local, grant("platform", profilesFrom("granted"), toSecret("shared-creds"))).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true}

	var got []types.NamespacedName
	for _, req := range r.findProfilesForSecret(t.Context(), sharedCredsSecret()) {
		got = append(got, req.NamespacedName)
	}
	assert.ElementsMatch(t, []types.NamespacedName{
		{Name: "p", Namespace: "granted"},
		{Name: "local", Namespace: "platform"},
	}, got)
}

// A failed ReferenceGrant list is retried like a missing Secret, never
// treated as a grant.
func TestReconcile_ReferenceGrantListFailureRetries(t *testing.T) {
	profile := crossNSProfile()
	profile.Finalizers = []string{FinalizerName}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile, sharedCredsSecret()).
		WithStatusSubresource(&nextdnsv1alpha1.NextDNSProfile{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: noSecretGets(t).Get,
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if _, ok := list.(*gatewayv1.ReferenceGrantList); ok {
					return errors.New("apiserver unavailable")
				}
				return c.List(ctx, list, opts...)
			},
		}).Build()
	r := &NextDNSProfileReconciler{Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true, SyncPeriod: time.Hour}

	key := types.NamespacedName{Name: "p", Namespace: "app"}
	res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, res.RequeueAfter)

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, c.Get(t.Context(), key, got))
	cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, cond)
	assert.Equal(t, "CredentialsNotFound", cond.Reason)
	assert.Contains(t, cond.Message, "list ReferenceGrants")
}

// The grant lifecycle through the watch's map function and Reconcile, with a
// fake client, so it runs without envtest assets: create lets the profile
// through, delete revokes it.
func TestReferenceGrantLifecycle_EnqueuesAndRevokes(t *testing.T) {
	profile := crossNSProfile()
	profile.Finalizers = []string{FinalizerName}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile, sharedCredsSecret()).
		WithStatusSubresource(&nextdnsv1alpha1.NextDNSProfile{}).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, crossNamespaceCredentialsIndexField, crossNamespaceCredentialsIndexFunc).
		Build()
	var clients int
	r := &NextDNSProfileReconciler{
		Client: c, Scheme: newTestScheme(), ReferenceGrantAvailable: true, SyncPeriod: time.Hour,
		ClientFactory: func(string) (nextdns.ClientInterface, error) {
			clients++
			return newMockNextDNSClient(), nil
		},
	}
	key := types.NamespacedName{Name: "p", Namespace: "app"}
	readyReason := func() string {
		got := &nextdnsv1alpha1.NextDNSProfile{}
		require.NoError(t, c.Get(t.Context(), key, got))
		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
		require.NotNil(t, cond)
		return cond.Reason
	}
	reconcileFor := func(g *gatewayv1.ReferenceGrant) {
		reqs := r.findProfilesForReferenceGrant(t.Context(), g)
		require.Len(t, reqs, 1)
		require.Equal(t, key, reqs[0].NamespacedName)
		_, err := r.Reconcile(t.Context(), reqs[0])
		require.NoError(t, err)
	}

	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)
	require.Equal(t, reasonCredentialsRefNotPermitted, readyReason())
	require.Zero(t, clients, "a NextDNS client was created for an ungranted credentialsRef")

	g := grant("platform", profilesFrom("app"), toSecret("shared-creds"))
	require.NoError(t, c.Create(t.Context(), g))
	reconcileFor(g)
	assert.NotEqual(t, reasonCredentialsRefNotPermitted, readyReason())
	assert.Positive(t, clients, "the granted key never reached the NextDNS client")
	clients = 0

	require.NoError(t, c.Delete(t.Context(), g))
	reconcileFor(g)
	assert.Equal(t, reasonCredentialsRefNotPermitted, readyReason())
	assert.Zero(t, clients, "a NextDNS client was created after the grant was revoked")
}
