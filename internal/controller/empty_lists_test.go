package controller

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// reconcileWithMock runs one full Reconcile of a profile that already carries
// its finalizer, against a MockClient, and returns the mock.
func reconcileWithMock(t *testing.T, spec nextdnsv1alpha1.NextDNSProfileSpec, objs ...client.Object) *nextdns.MockClient {
	t.Helper()

	spec.Name = "Empty Lists"
	spec.CredentialsRef = nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-credentials"}
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default", Generation: 1, Finalizers: []string{FinalizerName}},
		Spec:       spec,
		Status:     nextdnsv1alpha1.NextDNSProfileStatus{ProfileID: fakeProfileID},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-credentials", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte(fakeAPIKey)},
	}

	scheme := newTestScheme()
	k8s := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(append(objs, profile, secret)...).
		WithStatusSubresource(profile).
		WithInterceptorFuncs(interceptor.Funcs{Get: keepEmptyLists(spec)}).
		Build()

	mock := nextdns.NewMockClient()
	r := &NextDNSProfileReconciler{
		Client: k8s,
		Scheme: scheme,
		ClientFactory: func(string) (nextdns.ClientInterface, error) {
			return mock, nil
		},
	}
	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "p", Namespace: "default"}})
	require.NoError(t, err)
	return mock
}

// callsTo returns the recorded calls to method.
func callsTo(m *nextdns.MockClient, method string) []nextdns.MockCall {
	var out []nextdns.MockCall
	for _, c := range m.Calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func TestSyncWithNextDNS_ExplicitEmptyLists(t *testing.T) {
	emptyDeny := &nextdnsv1alpha1.NextDNSDenylist{
		ObjectMeta: metav1.ObjectMeta{Name: "empty-deny", Namespace: "default"},
	}
	zipTLDs := &nextdnsv1alpha1.NextDNSTLDList{
		ObjectMeta: metav1.ObjectMeta{Name: "tlds", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSTLDListSpec{TLDs: []nextdnsv1alpha1.TLDEntry{{TLD: "zip"}}},
	}

	tests := []struct {
		name          string
		spec          nextdnsv1alpha1.NextDNSProfileSpec
		objs          []client.Object
		wantDenyCalls int
		wantDeny      []nextdns.DomainEntry
		wantAllow     int // number of SyncAllowlist calls
	}{
		{
			name:          "denylist [] with no refs clears",
			spec:          nextdnsv1alpha1.NextDNSProfileSpec{Denylist: []nextdnsv1alpha1.DomainEntry{}},
			wantDenyCalls: 1,
			wantDeny:      []nextdns.DomainEntry{},
		},
		{
			name: "denylist absent sends nothing",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{},
		},
		{
			name: "denylist [] with an empty ref sends nothing",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Denylist:     []nextdnsv1alpha1.DomainEntry{},
				DenylistRefs: []nextdnsv1alpha1.ListReference{{Name: "empty-deny"}},
			},
			objs: []client.Object{emptyDeny},
		},
		{
			name: "denylist [] with a TLD ref sends the TLD",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Denylist:    []nextdnsv1alpha1.DomainEntry{},
				TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "tlds"}},
			},
			objs:          []client.Object{zipTLDs},
			wantDenyCalls: 1,
			wantDeny:      []nextdns.DomainEntry{{Domain: "zip", Active: true}},
		},
		{
			name:      "allowlist [] with no refs clears",
			spec:      nextdnsv1alpha1.NextDNSProfileSpec{Allowlist: []nextdnsv1alpha1.DomainEntry{}},
			wantAllow: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := reconcileWithMock(t, tc.spec, tc.objs...)

			deny := callsTo(mock, "SyncDenylist")
			require.Len(t, deny, tc.wantDenyCalls)
			if tc.wantDenyCalls == 1 {
				got, ok := deny[0].Args[1].([]nextdns.DomainEntry)
				require.True(t, ok)
				require.NotNil(t, got)
				assert.True(t, slices.Equal(tc.wantDeny, got), "got %v want %v", got, tc.wantDeny)
			}

			allow := callsTo(mock, "SyncAllowlist")
			require.Len(t, allow, tc.wantAllow)
			if tc.wantAllow == 1 {
				got, ok := allow[0].Args[1].([]nextdns.DomainEntry)
				require.True(t, ok)
				require.NotNil(t, got)
				assert.Empty(t, got)
			}
		})
	}
}

func TestSyncWithNextDNS_AllInactiveListsSendEmpty(t *testing.T) {
	off := new(false)
	spec := nextdnsv1alpha1.NextDNSProfileSpec{
		Privacy: &nextdnsv1alpha1.PrivacySpec{
			Blocklists: []nextdnsv1alpha1.BlocklistEntry{{ID: "oisd", Active: off}},
			Natives:    []nextdnsv1alpha1.NativeEntry{{ID: "apple", Active: off}},
		},
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{
			Categories: []nextdnsv1alpha1.CategoryEntry{{ID: "porn", Active: off}},
			Services:   []nextdnsv1alpha1.ServiceEntry{{ID: "tiktok", Active: off}},
		},
	}
	mock := reconcileWithMock(t, spec)

	bl := callsTo(mock, "SyncPrivacyBlocklists")
	require.Len(t, bl, 1)
	gotBL, ok := bl[0].Args[1].([]string)
	require.True(t, ok)
	require.NotNil(t, gotBL)
	assert.Empty(t, gotBL)

	nat := callsTo(mock, "SyncPrivacyNatives")
	require.Len(t, nat, 1)
	gotNat, ok := nat[0].Args[1].([]string)
	require.True(t, ok)
	require.NotNil(t, gotNat)
	assert.Empty(t, gotNat)

	pc := callsTo(mock, "UpdateParentalControl")
	require.Len(t, pc, 1)
	cfg, ok := pc[0].Args[1].(*nextdns.ParentalControlConfig)
	require.True(t, ok)
	require.NotNil(t, cfg.Categories)
	assert.Empty(t, cfg.Categories)
	require.NotNil(t, cfg.Services)
	assert.Empty(t, cfg.Services)
}

func TestSyncWithNextDNS_ParentalControlWithoutListsSendsNil(t *testing.T) {
	mock := reconcileWithMock(t, nextdnsv1alpha1.NextDNSProfileSpec{
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{SafeSearch: new(true)},
	})

	pc := callsTo(mock, "UpdateParentalControl")
	require.Len(t, pc, 1)
	cfg, ok := pc[0].Args[1].(*nextdns.ParentalControlConfig)
	require.True(t, ok)
	assert.Nil(t, cfg.Categories)
	assert.Nil(t, cfg.Services)
}

// patchRecorder captures merge patches sent for NextDNSProfile objects and
// fails the test on any Update of one.
type patchRecorder struct {
	patchType types.PatchType
	data      []byte
}

func (p *patchRecorder) funcs(t *testing.T) interceptor.Funcs {
	t.Helper()
	return interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*nextdnsv1alpha1.NextDNSProfile); ok {
				t.Errorf("finalizer was written with Update; it would drop fields the typed struct omits")
			}
			return c.Update(ctx, obj, opts...)
		},
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			data, err := patch.Data(obj)
			require.NoError(t, err)
			p.patchType, p.data = patch.Type(), data
			return c.Patch(ctx, obj, patch, opts...)
		},
	}
}

func TestReconcile_AddsFinalizerWithMergePatch(t *testing.T) {
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSProfileSpec{Name: "P"},
	}
	rec := &patchRecorder{}
	scheme := newTestScheme()
	k8s := fake.NewClientBuilder().WithScheme(scheme).WithObjects(profile).
		WithInterceptorFuncs(rec.funcs(t)).Build()

	r := &NextDNSProfileReconciler{Client: k8s, Scheme: scheme}
	key := types.NamespacedName{Name: "p", Namespace: "default"}
	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)

	assert.Equal(t, types.MergePatchType, rec.patchType)
	assertFinalizerPatch(t, rec.data, FinalizerName)

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, k8s.Get(t.Context(), key, got))
	assert.Equal(t, []string{FinalizerName}, got.Finalizers)
}

func TestMigrateFinalizerDomain_UsesMergePatch(t *testing.T) {
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default", Finalizers: []string{"nextdns.io/finalizer"}},
		Spec:       nextdnsv1alpha1.NextDNSProfileSpec{Name: "P"},
	}
	rec := &patchRecorder{}
	k8s := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(profile).
		WithInterceptorFuncs(rec.funcs(t)).Build()

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, k8s.Get(t.Context(), client.ObjectKeyFromObject(profile), got))
	migrated, err := migrateFinalizerDomain(t.Context(), k8s, got, "nextdns.io/finalizer", FinalizerName)
	require.NoError(t, err)
	require.True(t, migrated)

	assert.Equal(t, types.MergePatchType, rec.patchType)
	assertFinalizerPatch(t, rec.data, FinalizerName)
}

// assertFinalizerPatch checks that data is a merge patch touching only
// metadata.finalizers (== [want]) and the optimistic-lock resourceVersion.
func assertFinalizerPatch(t *testing.T, data []byte, want string) {
	t.Helper()

	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc), "patch: %s", data)
	require.Equal(t, []string{"metadata"}, slices.Collect(maps.Keys(doc)), "patch: %s", data)

	md, ok := doc["metadata"].(map[string]any)
	require.True(t, ok, "patch: %s", data)
	keys := slices.Sorted(maps.Keys(md))
	require.Equal(t, []string{"finalizers", "resourceVersion"}, keys, "patch: %s", data)
	assert.Equal(t, []any{want}, md["finalizers"])
	assert.NotEmpty(t, md["resourceVersion"])
}
