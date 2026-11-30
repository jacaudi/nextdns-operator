package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	sdknextdns "github.com/jacaudi/nextdns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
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

// refsTestRig reconciles one profile repeatedly against a MockClient, so a test
// can edit the spec between reconciles and see what the operator remembers.
type refsTestRig struct {
	t    *testing.T
	k8s  client.Client
	r    *NextDNSProfileReconciler
	mock *nextdns.MockClient
	key  types.NamespacedName
}

func newRefsTestRig(t *testing.T, spec nextdnsv1alpha1.NextDNSProfileSpec, objs ...client.Object) *refsTestRig {
	t.Helper()
	spec.Name = "Refs"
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
	k8s := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(append(objs, profile, secret)...).WithStatusSubresource(profile).Build()
	mock := nextdns.NewMockClient()
	return &refsTestRig{
		t: t, k8s: k8s, mock: mock,
		key: types.NamespacedName{Name: "p", Namespace: "default"},
		r: &NextDNSProfileReconciler{Client: k8s, Scheme: scheme, ClientFactory: func(string) (nextdns.ClientInterface, error) {
			return mock, nil
		}},
	}
}

// reconcile edits the stored spec with edit, then runs one Reconcile.
func (g *refsTestRig) reconcile(edit func(*nextdnsv1alpha1.NextDNSProfileSpec)) {
	g.t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(g.t, g.k8s.Get(g.t.Context(), g.key, p))
	if edit != nil {
		edit(&p.Spec)
		require.NoError(g.t, g.k8s.Update(g.t.Context(), p))
	}
	_, err := g.r.Reconcile(g.t.Context(), ctrl.Request{NamespacedName: g.key})
	require.NoError(g.t, err)
}

func (g *refsTestRig) denylistIDs() []string {
	var ids []string
	for _, e := range g.mock.Denylists[fakeProfileID] {
		ids = append(ids, e.ID)
	}
	return ids
}

func (g *refsTestRig) appliedTLDs() []string {
	g.t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(g.t, g.k8s.Get(g.t.Context(), g.key, p))
	return p.Status.AppliedTLDs
}

func TestSyncWithNextDNS_RemovingOneRefKeepsListManaged(t *testing.T) {
	t.Run("denylistRefs", func(t *testing.T) {
		domains := func(name, domain string) *nextdnsv1alpha1.NextDNSDenylist {
			return &nextdnsv1alpha1.NextDNSDenylist{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
				Spec:       nextdnsv1alpha1.NextDNSDenylistSpec{Domains: []nextdnsv1alpha1.DomainEntry{{Domain: domain}}},
			}
		}
		rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
			DenylistRefs: []nextdnsv1alpha1.ListReference{{Name: "list-a"}, {Name: "list-b"}},
		}, domains("list-a", "a.example"), domains("list-b", "b.example"))

		rig.reconcile(nil)
		assert.Equal(t, []string{"a.example", "b.example"}, rig.denylistIDs())

		rig.reconcile(func(s *nextdnsv1alpha1.NextDNSProfileSpec) {
			s.DenylistRefs = []nextdnsv1alpha1.ListReference{{Name: "list-a"}}
		})
		assert.Equal(t, []string{"a.example"}, rig.denylistIDs())
	})

	t.Run("tldListRefs with unmanaged domains", func(t *testing.T) {
		tlds := func(name, tld string) *nextdnsv1alpha1.NextDNSTLDList {
			return &nextdnsv1alpha1.NextDNSTLDList{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
				Spec:       nextdnsv1alpha1.NextDNSTLDListSpec{TLDs: []nextdnsv1alpha1.TLDEntry{{TLD: tld}}},
			}
		}
		rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
			TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}, {Name: "t2"}},
		}, tlds("t1", "tk"), tlds("t2", "ml"))
		rig.mock.Denylists[fakeProfileID] = []*sdknextdns.DenylistEntry{{ID: "dash.example", Active: new(true)}}

		rig.reconcile(nil)
		assert.Equal(t, []string{"dash.example", "tk", "ml"}, rig.denylistIDs())
		assert.Equal(t, []string{"tk", "ml"}, rig.appliedTLDs())

		rig.reconcile(func(s *nextdnsv1alpha1.NextDNSProfileSpec) {
			s.TLDListRefs = []nextdnsv1alpha1.ListReference{{Name: "t1"}}
		})
		assert.Equal(t, []string{"dash.example", "tk"}, rig.denylistIDs())
		assert.Equal(t, []string{"tk"}, rig.appliedTLDs())

		rig.reconcile(func(s *nextdnsv1alpha1.NextDNSProfileSpec) { s.TLDListRefs = nil })
		assert.Equal(t, []string{"dash.example"}, rig.denylistIDs())
		assert.Nil(t, rig.appliedTLDs())
	})
}

// TestSyncWithNextDNS_ListsAreIndependent pins G19: each list is sent only when
// its own fields ask for it.
func TestSyncWithNextDNS_ListsAreIndependent(t *testing.T) {
	okList := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{Name: "ok-list", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSAllowlistSpec{Domains: []nextdnsv1alpha1.DomainEntry{{Domain: "ok.example"}}},
	}
	oisd := &nextdnsv1alpha1.PrivacySpec{Blocklists: []nextdnsv1alpha1.BlocklistEntry{{ID: "oisd"}}}

	tests := []struct {
		name string
		spec nextdnsv1alpha1.NextDNSProfileSpec
		objs []client.Object
		// wantCalls maps a method to the expected list argument.
		wantCalls  map[string]any
		wantAbsent []string
	}{
		{
			name:       "only privacy blocklists",
			spec:       nextdnsv1alpha1.NextDNSProfileSpec{Privacy: oisd},
			wantCalls:  map[string]any{"SyncPrivacyBlocklists": []string{"oisd"}},
			wantAbsent: []string{"SyncDenylist", "SyncAllowlist", "GetDenylist"},
		},
		{
			name:       "only allowlistRefs",
			spec:       nextdnsv1alpha1.NextDNSProfileSpec{AllowlistRefs: []nextdnsv1alpha1.ListReference{{Name: "ok-list"}}},
			objs:       []client.Object{okList},
			wantCalls:  map[string]any{"SyncAllowlist": []nextdns.DomainEntry{{Domain: "ok.example", Active: true}}},
			wantAbsent: []string{"SyncDenylist"},
		},
		{
			name: "empty denylist and blocklists",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{Denylist: []nextdnsv1alpha1.DomainEntry{}, Privacy: oisd},
			wantCalls: map[string]any{
				"SyncDenylist":          []nextdns.DomainEntry{},
				"SyncPrivacyBlocklists": []string{"oisd"},
			},
		},
		{
			name: "empty natives and allowlist",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Privacy:   &nextdnsv1alpha1.PrivacySpec{Natives: []nextdnsv1alpha1.NativeEntry{}},
				Allowlist: []nextdnsv1alpha1.DomainEntry{{Domain: "ok.example"}},
			},
			wantCalls: map[string]any{
				"SyncPrivacyNatives": []string{},
				"SyncAllowlist":      []nextdns.DomainEntry{{Domain: "ok.example", Active: true}},
			},
			wantAbsent: []string{"SyncPrivacyBlocklists"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := reconcileWithMock(t, tc.spec, tc.objs...)
			for method, want := range tc.wantCalls {
				calls := callsTo(mock, method)
				require.Len(t, calls, 1, method)
				assert.Equal(t, want, calls[0].Args[1], method)
			}
			for _, method := range tc.wantAbsent {
				assert.Empty(t, callsTo(mock, method), method)
			}
		})
	}
}

func tldListObj(name string, tlds ...string) *nextdnsv1alpha1.NextDNSTLDList {
	l := &nextdnsv1alpha1.NextDNSTLDList{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
	for _, tld := range tlds {
		l.Spec.TLDs = append(l.Spec.TLDs, nextdnsv1alpha1.TLDEntry{TLD: tld})
	}
	return l
}

// setTLDs replaces the entries of the TLD list name.
func (g *refsTestRig) setTLDs(name string, tlds ...string) {
	g.t.Helper()
	l := &nextdnsv1alpha1.NextDNSTLDList{}
	require.NoError(g.t, g.k8s.Get(g.t.Context(), types.NamespacedName{Name: name, Namespace: "default"}, l))
	l.Spec.TLDs = tldListObj(name, tlds...).Spec.TLDs
	require.NoError(g.t, g.k8s.Update(g.t.Context(), l))
}

func newTLDRig(t *testing.T, spec nextdnsv1alpha1.NextDNSProfileSpec) *refsTestRig {
	t.Helper()
	spec.TLDListRefs = []nextdnsv1alpha1.ListReference{{Name: "t1"}}
	rig := newRefsTestRig(t, spec, tldListObj("t1", "tk"))
	rig.mock.Denylists[fakeProfileID] = []*sdknextdns.DenylistEntry{{ID: "dash.example", Active: new(true)}}
	return rig
}

// TestSyncWithNextDNS_TLDSwapWithEqualCountsIsRecorded: swapping one TLD for
// another changes no count or condition, yet status.appliedTLDs must follow.
func TestSyncWithNextDNS_TLDSwapWithEqualCountsIsRecorded(t *testing.T) {
	rig := newTLDRig(t, nextdnsv1alpha1.NextDNSProfileSpec{})
	rig.reconcile(nil)
	assert.Equal(t, []string{"tk"}, rig.appliedTLDs())

	rig.setTLDs("t1", "ml")
	rig.reconcile(nil)
	assert.Equal(t, []string{"ml"}, rig.appliedTLDs())
	assert.Equal(t, []string{"dash.example", "ml"}, rig.denylistIDs())

	rig.reconcile(func(s *nextdnsv1alpha1.NextDNSProfileSpec) { s.TLDListRefs = nil })
	assert.Equal(t, []string{"dash.example"}, rig.denylistIDs())
	assert.Nil(t, rig.appliedTLDs())
}

// TestSyncWithNextDNS_AppliedTLDsOnlyAfterSuccessfulPut: a failed read or PUT
// leaves the record of what is on the remote unchanged.
func TestSyncWithNextDNS_AppliedTLDsOnlyAfterSuccessfulPut(t *testing.T) {
	tests := []struct {
		name string
		fail func(*nextdns.MockClient)
		// wantPuts is the number of SyncDenylist calls in the failing reconcile.
		wantPuts int
	}{
		{"failing PUT", func(m *nextdns.MockClient) { m.SyncDenylistError = assert.AnError }, 1},
		{"failing GET", func(m *nextdns.MockClient) { m.GetDenylistError = assert.AnError }, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newTLDRig(t, nextdnsv1alpha1.NextDNSProfileSpec{})
			rig.reconcile(nil)
			require.Equal(t, []string{"tk"}, rig.appliedTLDs())

			rig.setTLDs("t1", "ml")
			rig.mock.Calls = nil
			tc.fail(rig.mock)
			rig.reconcile(nil)

			assert.Len(t, callsTo(rig.mock, "SyncDenylist"), tc.wantPuts)
			assert.Equal(t, []string{"tk"}, rig.appliedTLDs())
		})
	}
}

// TestSyncWithNextDNS_AppliedTLDsPersistWhenLaterStepFails: the denylist PUT
// succeeded, so the failure-path status write must record the new TLD set.
func TestSyncWithNextDNS_AppliedTLDsPersistWhenLaterStepFails(t *testing.T) {
	rig := newTLDRig(t, nextdnsv1alpha1.NextDNSProfileSpec{Allowlist: []nextdnsv1alpha1.DomainEntry{{Domain: "ok.example"}}})
	rig.reconcile(nil)
	require.Equal(t, []string{"tk"}, rig.appliedTLDs())

	rig.setTLDs("t1", "ml")
	rig.mock.SyncAllowlistError = assert.AnError
	rig.reconcile(nil)

	assert.Equal(t, []string{"ml"}, rig.appliedTLDs())
	assert.Equal(t, []string{"dash.example", "ml"}, rig.denylistIDs())
}

// remoteDenylistDouble serves a canned GetDenylist answer.
type remoteDenylistDouble struct {
	*nextdns.MockClient
	remote []*sdknextdns.DenylistEntry
}

func (d *remoteDenylistDouble) GetDenylist(ctx context.Context, profileID string) ([]*sdknextdns.DenylistEntry, error) {
	d.Calls = append(d.Calls, nextdns.MockCall{Method: "GetDenylist", Args: []any{profileID}})
	return d.remote, nil
}

func newDoubleRig(t *testing.T, remote []*sdknextdns.DenylistEntry) (*refsTestRig, *remoteDenylistDouble) {
	t.Helper()
	rig := newTLDRig(t, nextdnsv1alpha1.NextDNSProfileSpec{})
	d := &remoteDenylistDouble{MockClient: rig.mock, remote: remote}
	rig.r.ClientFactory = func(string) (nextdns.ClientInterface, error) { return d, nil }
	return rig, d
}

func TestSyncWithNextDNS_EmptyDenylistReadDoesNotPut(t *testing.T) {
	rig, d := newDoubleRig(t, nil)
	rig.reconcile(nil)

	assert.Empty(t, callsTo(d.MockClient, "SyncDenylist"))
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, rig.k8s.Get(t.Context(), rig.key, p))
	synced := apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeSynced)
	require.NotNil(t, synced)
	assert.Equal(t, "SyncFailed", synced.Reason)
	assert.Nil(t, p.Status.AppliedTLDs)
}

func TestSyncWithNextDNS_RemoteDenylistOddEntries(t *testing.T) {
	rig, d := newDoubleRig(t, []*sdknextdns.DenylistEntry{nil, {ID: "keep.example", Active: nil}})
	rig.reconcile(nil)

	puts := callsTo(d.MockClient, "SyncDenylist")
	require.Len(t, puts, 1)
	assert.Equal(t, []nextdns.DomainEntry{{Domain: "keep.example", Active: true}, {Domain: "tk", Active: true}}, puts[0].Args[1])
}

// reconcileAgainstFake runs one Reconcile of a profile that carries its
// finalizer through the real client wrapper against the fake NextDNS API, and
// returns the API and the stored profile.
func reconcileAgainstFake(t *testing.T, spec nextdnsv1alpha1.NextDNSProfileSpec, objs ...client.Object) (*fakeNextDNS, *nextdnsv1alpha1.NextDNSProfile) {
	t.Helper()
	api, srv := newFakeNextDNS(t, "", "")

	spec.Name = "Normalise"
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
	r := &NextDNSProfileReconciler{
		Client: k8s,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return nextdns.NewClient(apiKey, nextdns.WithBaseURL(srv.URL))
		},
	}
	key := types.NamespacedName{Name: "p", Namespace: "default"}
	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, k8s.Get(t.Context(), key, got))
	return api, got
}

// putBody returns the canonical JSON body of the single PUT to path, or fails.
func putBody(t *testing.T, api *fakeNextDNS, path string) string {
	t.Helper()
	var bodies []string
	for _, rq := range api.Requests() {
		if rq.Method == "PUT" && rq.Path == path {
			bodies = append(bodies, string(rq.Body))
		}
	}
	require.Len(t, bodies, 1, "PUT %s", path)
	return bodies[0]
}

func requireSynced(t *testing.T, p *nextdnsv1alpha1.NextDNSProfile) {
	t.Helper()
	synced := apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeSynced)
	require.NotNil(t, synced)
	require.Equal(t, metav1.ConditionTrue, synced.Status, "%s: %s", synced.Reason, synced.Message)
}

func TestSyncDenylist_StripsWildcard(t *testing.T) {
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		Denylist: []nextdnsv1alpha1.DomainEntry{{Domain: "*.ads.example"}, {Domain: "ads.example", Active: new(false)}},
	})

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"ads.example"}]`, putBody(t, api, "/profiles/abc123/denylist"))
}

func TestSyncAllowlist_StripsWildcard(t *testing.T) {
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		Allowlist: []nextdnsv1alpha1.DomainEntry{{Domain: "*.ok.example"}, {Domain: "ok.example", Active: new(false)}},
	})

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"ok.example"}]`, putBody(t, api, "/profiles/abc123/allowlist"))
}

func TestSyncDenylist_LowercasesIDs(t *testing.T) {
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		Denylist: []nextdnsv1alpha1.DomainEntry{{Domain: "Upper.Example.COM"}},
	})

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"upper.example.com"}]`, putBody(t, api, "/profiles/abc123/denylist"))
}

func TestSyncDenylist_CaseDuplicateWithTLD(t *testing.T) {
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		Denylist:    []nextdnsv1alpha1.DomainEntry{{Domain: "CO.UK", Active: new(false)}},
		TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}},
	}, tldListObj("t1", "co.uk"))

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"co.uk"}]`, putBody(t, api, "/profiles/abc123/denylist"))
}

func TestSyncWithNextDNS_InvalidRecreationTimezone(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{Recreation: &nextdnsv1alpha1.RecreationSpec{
			Timezone: "Mars/Olympus",
			Times: nextdnsv1alpha1.RecreationTimes{
				Monday: &nextdnsv1alpha1.RecreationInterval{Start: "18:00:00", End: "20:00:00"},
			},
		}},
	})

	rig.reconcile(nil)

	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, rig.k8s.Get(t.Context(), rig.key, p))
	synced := apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeSynced)
	require.NotNil(t, synced)
	assert.Equal(t, metav1.ConditionFalse, synced.Status)
	assert.Equal(t, "SyncFailed", synced.Reason)
	assert.Contains(t, synced.Message, "Mars/Olympus")
	assert.Empty(t, rig.mock.Calls, "no API call at all")
}

// TestSyncWithNextDNS_InvalidRecreationTimezoneNewProfile: with no profile ID
// anywhere, a bad timezone must stop the sync before CreateProfile too.
func TestSyncWithNextDNS_InvalidRecreationTimezoneNewProfile(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{Recreation: &nextdnsv1alpha1.RecreationSpec{
			Timezone: "Mars/Olympus",
			Times: nextdnsv1alpha1.RecreationTimes{
				Monday: &nextdnsv1alpha1.RecreationInterval{Start: "18:00:00", End: "20:00:00"},
			},
		}},
	})
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, rig.k8s.Get(t.Context(), rig.key, p))
	p.Status.ProfileID = ""
	require.NoError(t, rig.k8s.Status().Update(t.Context(), p))
	require.Empty(t, p.Spec.ProfileID)

	rig.reconcile(nil)

	assert.Empty(t, callsTo(rig.mock, "CreateProfile"))
	assert.Empty(t, rig.mock.Calls, "no API call at all")
}

// TestReadFullProfile_DenylistEntryWithoutActiveIsActive: observe mode reads an
// entry without the active key as active (as the managed path does) and skips
// nil elements in every list.
func TestReadFullProfile_DenylistEntryWithoutActiveIsActive(t *testing.T) {
	mock := nextdns.NewMockClient()
	mock.SetProfile("abc123", "Nil Elements", "fp")
	mock.Denylists["abc123"] = []*sdknextdns.DenylistEntry{{ID: "a.example"}, nil}
	mock.Allowlists["abc123"] = []*sdknextdns.AllowlistEntry{{ID: "b.example"}, nil}
	mock.PrivacyBlocklists["abc123"] = []*sdknextdns.PrivacyBlocklist{nil}
	mock.PrivacyNatives["abc123"] = []*sdknextdns.PrivacyNative{nil}
	mock.ParentalControlCategories["abc123"] = []*sdknextdns.ParentalControlCategoryEntry{nil}
	mock.ParentalControlServices["abc123"] = []*sdknextdns.ParentalControlServiceEntry{nil}
	mock.Rewrites["abc123"] = []*sdknextdns.Rewrite{nil}

	r := &NextDNSProfileReconciler{}
	var (
		observed *nextdnsv1alpha1.ObservedConfig
		err      error
	)
	require.NotPanics(t, func() { observed, _, _, err = r.readFullProfile(t.Context(), mock, "abc123") })
	require.NoError(t, err)

	assert.Equal(t, []nextdnsv1alpha1.ObservedDomainEntry{{Domain: "a.example", Active: true}}, observed.Denylist)
	assert.Equal(t, []nextdnsv1alpha1.ObservedDomainEntry{{Domain: "b.example", Active: true}}, observed.Allowlist)
	assert.Empty(t, observed.Privacy.Blocklists)
	assert.Empty(t, observed.Privacy.Natives)
	assert.Empty(t, observed.ParentalControl.Categories)
	assert.Empty(t, observed.ParentalControl.Services)
	assert.Empty(t, observed.Rewrites)

	s := buildSuggestedSpec(observed)
	require.Len(t, s.Denylist, 1)
	assert.Equal(t, new(true), s.Denylist[0].Active)
}

func TestSyncDenylist_NormalisesRefEntries(t *testing.T) {
	ref := &nextdnsv1alpha1.NextDNSDenylist{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-deny", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSDenylistSpec{Domains: []nextdnsv1alpha1.DomainEntry{{Domain: "*.Ref.Example"}}},
	}
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		DenylistRefs: []nextdnsv1alpha1.ListReference{{Name: "shared-deny"}},
		Denylist:     []nextdnsv1alpha1.DomainEntry{{Domain: "ref.example"}},
	}, ref)

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"ref.example"}]`, putBody(t, api, "/profiles/abc123/denylist"))
}

func TestSyncAllowlist_NormalisesRefEntries(t *testing.T) {
	ref := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-allow", Namespace: "default"},
		Spec:       nextdnsv1alpha1.NextDNSAllowlistSpec{Domains: []nextdnsv1alpha1.DomainEntry{{Domain: "*.Ref.Example"}}},
	}
	api, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		AllowlistRefs: []nextdnsv1alpha1.ListReference{{Name: "shared-allow"}},
		Allowlist:     []nextdnsv1alpha1.DomainEntry{{Domain: "ref.example"}},
	}, ref)

	requireSynced(t, p)
	assert.JSONEq(t, `[{"active":true,"id":"ref.example"}]`, putBody(t, api, "/profiles/abc123/allowlist"))
}

// TestReconcile_CountsAfterNormalisation: *.x.example and x.example are one
// entry on the wire, so they count once.
func TestReconcile_CountsAfterNormalisation(t *testing.T) {
	_, p := reconcileAgainstFake(t, nextdnsv1alpha1.NextDNSProfileSpec{
		Denylist:  []nextdnsv1alpha1.DomainEntry{{Domain: "*.x.example"}, {Domain: "x.example"}},
		Allowlist: []nextdnsv1alpha1.DomainEntry{{Domain: "*.y.example"}, {Domain: "y.example"}},
	})

	requireSynced(t, p)
	require.NotNil(t, p.Status.AggregatedCounts)
	assert.Equal(t, 1, p.Status.AggregatedCounts.DenylistDomains)
	assert.Equal(t, 1, p.Status.AggregatedCounts.AllowlistDomains)
}

// setStatus edits the stored profile's status.
func (g *refsTestRig) setStatus(edit func(*nextdnsv1alpha1.NextDNSProfileStatus)) {
	g.t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(g.t, g.k8s.Get(g.t.Context(), g.key, p))
	edit(&p.Status)
	require.NoError(g.t, g.k8s.Status().Update(g.t.Context(), p))
}

func (g *refsTestRig) profile() *nextdnsv1alpha1.NextDNSProfile {
	g.t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(g.t, g.k8s.Get(g.t.Context(), g.key, p))
	return p
}

func remoteEntries(ids ...string) []*sdknextdns.DenylistEntry {
	out := make([]*sdknextdns.DenylistEntry, 0, len(ids))
	for _, id := range ids {
		out = append(out, &sdknextdns.DenylistEntry{ID: id, Active: new(true)})
	}
	return out
}

// TestSyncWithNextDNS_TamperedAppliedTLDsKeepRemote: a status that names a
// dashboard entry as an applied TLD, without a matching digest, must not make
// the operator delete that entry.
func TestSyncWithNextDNS_TamperedAppliedTLDsKeepRemote(t *testing.T) {
	tests := []struct {
		name   string
		digest string
	}{
		{"no digest", ""},
		{"digest for another list", appliedTLDsDigest(fakeAPIKey, fakeProfileID, []string{"tk"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
				TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}},
			}, tldListObj("t1", "tk"))
			rig.mock.Denylists[fakeProfileID] = remoteEntries("ads.example.com", "tk")
			rig.setStatus(func(s *nextdnsv1alpha1.NextDNSProfileStatus) {
				s.AppliedTLDs = []string{"ads.example.com"}
				s.AppliedTLDsDigest = tc.digest
			})

			rig.reconcile(nil)

			assert.Contains(t, rig.denylistIDs(), "ads.example.com")
			assert.Contains(t, rig.denylistIDs(), "tk")
			p := rig.profile()
			assert.Equal(t, []string{"tk"}, p.Status.AppliedTLDs)
			assert.Equal(t, appliedTLDsDigest(fakeAPIKey, fakeProfileID, []string{"tk"}), p.Status.AppliedTLDsDigest)
		})
	}
}

func TestSyncWithNextDNS_RemovingAllTLDRefsStillRemovesApplied(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{})
	rig.mock.Denylists[fakeProfileID] = remoteEntries("dash.example", "tk")
	rig.setStatus(func(s *nextdnsv1alpha1.NextDNSProfileStatus) {
		s.AppliedTLDs = []string{"tk"}
		s.AppliedTLDsDigest = appliedTLDsDigest(fakeAPIKey, fakeProfileID, []string{"tk"})
	})

	rig.reconcile(nil)

	assert.Equal(t, []string{"dash.example"}, rig.denylistIDs())
	p := rig.profile()
	assert.Nil(t, p.Status.AppliedTLDs)
	assert.Empty(t, p.Status.AppliedTLDsDigest)
}

func TestSyncWithNextDNS_ListCapExceeded(t *testing.T) {
	domains := func(n int) []nextdnsv1alpha1.DomainEntry {
		out := make([]nextdnsv1alpha1.DomainEntry, n)
		for i := range out {
			out[i] = nextdnsv1alpha1.DomainEntry{Domain: fmt.Sprintf("d%04d.example", i+1)}
		}
		return out
	}
	tests := []struct {
		name    string
		spec    nextdnsv1alpha1.NextDNSProfileSpec
		objs    []client.Object
		remote  []*sdknextdns.DenylistEntry
		wantErr bool
		// wantNoCalls: the mock recorded nothing at all.
		wantNoCalls bool
		wantMethods map[string]int // exact call counts, checked when set
	}{
		{name: "inline denylist 5001", spec: nextdnsv1alpha1.NextDNSProfileSpec{Denylist: domains(5001)}, wantErr: true, wantNoCalls: true},
		{
			name: "TLD list 5001",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}}},
			objs: []client.Object{tldListObj("t1", func() []string {
				ids := make([]string, 5001)
				for i := range ids {
					ids[i] = fmt.Sprintf("t%04d", i)
				}
				return ids
			}()...)},
			wantErr: true, wantNoCalls: true,
		},
		{name: "inline allowlist 5001", spec: nextdnsv1alpha1.NextDNSProfileSpec{Allowlist: domains(5001)}, wantErr: true, wantNoCalls: true},
		{
			name: "keep-remote body 5001",
			spec: nextdnsv1alpha1.NextDNSProfileSpec{TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}}},
			objs: []client.Object{tldListObj("t1", "tk", "ml")},
			remote: func() []*sdknextdns.DenylistEntry {
				ids := make([]string, 4999)
				for i := range ids {
					ids[i] = fmt.Sprintf("dash%04d.example", i)
				}
				return remoteEntries(ids...)
			}(),
			wantErr:     true,
			wantMethods: map[string]int{"GetDenylist": 1, "SyncDenylist": 0},
		},
		{name: "inline denylist exactly 5000", spec: nextdnsv1alpha1.NextDNSProfileSpec{Denylist: domains(5000)}, wantMethods: map[string]int{"SyncDenylist": 1}},
		{name: "inline allowlist exactly 5000", spec: nextdnsv1alpha1.NextDNSProfileSpec{Allowlist: domains(5000)}, wantMethods: map[string]int{"SyncAllowlist": 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRefsTestRig(t, tc.spec, tc.objs...)
			if tc.remote != nil {
				rig.mock.Denylists[fakeProfileID] = tc.remote
			}
			rig.reconcile(nil)

			synced := apimeta.FindStatusCondition(rig.profile().Status.Conditions, ConditionTypeSynced)
			require.NotNil(t, synced)
			if tc.wantErr {
				assert.Equal(t, metav1.ConditionFalse, synced.Status)
				assert.Equal(t, "SyncFailed", synced.Reason)
				assert.Contains(t, synced.Message, "5000")
			} else {
				assert.Equal(t, metav1.ConditionTrue, synced.Status, synced.Message)
			}
			if tc.wantNoCalls {
				assert.Empty(t, rig.mock.Calls)
			}
			for method, n := range tc.wantMethods {
				assert.Len(t, callsTo(rig.mock, method), n, method)
			}
		})
	}
}

func TestSyncWithNextDNS_KeepRemoteNoOpSkipsPut(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
		TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}},
	}, tldListObj("t1", "tk", "xyz"))
	rig.mock.Denylists[fakeProfileID] = remoteEntries("xyz", "tk", "dash.example")
	rig.setStatus(func(s *nextdnsv1alpha1.NextDNSProfileStatus) {
		s.AppliedTLDs = []string{"tk", "xyz"}
		s.AppliedTLDsDigest = appliedTLDsDigest(fakeAPIKey, fakeProfileID, []string{"tk", "xyz"})
	})

	rig.reconcile(nil)

	assert.Empty(t, callsTo(rig.mock, "SyncDenylist"))
	assert.Len(t, callsTo(rig.mock, "GetDenylist"), 1)
	p := rig.profile()
	assert.Equal(t, []string{"tk", "xyz"}, p.Status.AppliedTLDs)
	assert.Equal(t, appliedTLDsDigest(fakeAPIKey, fakeProfileID, []string{"tk", "xyz"}), p.Status.AppliedTLDsDigest)
}

// TestSyncWithNextDNS_DigestOnlyChangeIsPersisted: when only the digest
// changes (a rotated key), the new digest must still reach the stored status.
func TestSyncWithNextDNS_DigestOnlyChangeIsPersisted(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{
		TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "t1"}},
	}, tldListObj("t1", "tk", "xyz"))
	rig.mock.Denylists[fakeProfileID] = remoteEntries("xyz", "tk", "dash.example")
	rig.reconcile(nil) // settles conditions, counts and lastSyncTime

	ids := []string{"tk", "xyz"}
	rig.setStatus(func(s *nextdnsv1alpha1.NextDNSProfileStatus) {
		s.AppliedTLDs = ids
		s.AppliedTLDsDigest = appliedTLDsDigest("old-key", fakeProfileID, ids)
	})
	rig.mock.Calls = nil

	rig.reconcile(nil)

	assert.Empty(t, callsTo(rig.mock, "SyncDenylist"))
	assert.Equal(t, appliedTLDsDigest(fakeAPIKey, fakeProfileID, ids), rig.profile().Status.AppliedTLDsDigest)
}

// TestSyncWithNextDNS_UntrustedRecordIsCleared: a record without a valid
// digest is dropped from status even when the profile manages no denylist.
func TestSyncWithNextDNS_UntrustedRecordIsCleared(t *testing.T) {
	rig := newRefsTestRig(t, nextdnsv1alpha1.NextDNSProfileSpec{})
	rig.setStatus(func(s *nextdnsv1alpha1.NextDNSProfileStatus) { s.AppliedTLDs = []string{"ads.example.com"} })

	rig.reconcile(nil)

	assert.Empty(t, callsTo(rig.mock, "GetDenylist"))
	assert.Empty(t, callsTo(rig.mock, "SyncDenylist"))
	p := rig.profile()
	assert.Empty(t, p.Status.AppliedTLDs)
	assert.Empty(t, p.Status.AppliedTLDsDigest)
}
