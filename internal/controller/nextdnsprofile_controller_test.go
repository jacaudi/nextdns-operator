package controller

import (
	"context"
	"fmt"
	"testing"
	"time"

	sdknextdns "github.com/jacaudi/nextdns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

func newTestScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(nextdnsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(gatewayv1.Install(scheme))
	return scheme
}

func TestBoolValue(t *testing.T) {
	tests := []struct {
		name         string
		ptr          *bool
		defaultValue bool
		expected     bool
	}{
		{
			name:         "nil pointer returns default true",
			ptr:          nil,
			defaultValue: true,
			expected:     true,
		},
		{
			name:         "nil pointer returns default false",
			ptr:          nil,
			defaultValue: false,
			expected:     false,
		},
		{
			name:         "true pointer returns true",
			ptr:          new(true),
			defaultValue: false,
			expected:     true,
		},
		{
			name:         "false pointer returns false",
			ptr:          new(false),
			defaultValue: true,
			expected:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := boolValue(tt.ptr, tt.defaultValue)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestParseRetentionSeconds(t *testing.T) {
	tests := []struct {
		name      string
		retention string
		expected  int
	}{
		{name: "empty string returns default 7d in seconds", retention: "", expected: 604800},
		{name: "1h returns 3600", retention: "1h", expected: 3600},
		{name: "6h returns 21600", retention: "6h", expected: 21600},
		{name: "1d returns 86400", retention: "1d", expected: 86400},
		{name: "7d returns 604800", retention: "7d", expected: 604800},
		{name: "30d returns 2592000", retention: "30d", expected: 2592000},
		{name: "90d returns 7776000", retention: "90d", expected: 7776000},
		{name: "1y returns 31536000", retention: "1y", expected: 31536000},
		{name: "2y returns 63072000", retention: "2y", expected: 63072000},
		{name: "uppercase 7D returns 604800", retention: "7D", expected: 604800},
		{name: "with whitespace", retention: "  30d  ", expected: 2592000},
		{name: "invalid string returns default", retention: "invalid", expected: 604800},
		{name: "invalid number returns default", retention: "abcd", expected: 604800},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseRetentionSeconds(tt.retention)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestResolvedLists(t *testing.T) {
	resolved := &ResolvedLists{
		Allowlist: []nextdns.DomainEntry{
			{Domain: "good.com", Active: true},
			{Domain: "allowed.com", Active: true},
		},
		Denylist: []nextdns.DomainEntry{
			{Domain: "bad.com", Active: true},
			{Domain: "blocked.com", Active: true},
		},
		TLDs: []nextdns.DomainEntry{{Domain: "xyz", Active: true}, {Domain: "tk", Active: true}},
		ResourceStatus: &nextdnsv1alpha1.ReferencedResources{
			Allowlists: []nextdnsv1alpha1.ReferencedResourceStatus{
				{Name: "allowlist-1", Namespace: "default", Ready: true, Count: 2},
			},
			Denylists: []nextdnsv1alpha1.ReferencedResourceStatus{
				{Name: "denylist-1", Namespace: "default", Ready: true, Count: 2},
			},
			TLDLists: []nextdnsv1alpha1.ReferencedResourceStatus{
				{Name: "tldlist-1", Namespace: "default", Ready: true, Count: 2},
			},
		},
	}

	assert.Equal(t, 2, len(resolved.Allowlist))
	assert.Equal(t, 2, len(resolved.Denylist))
	assert.Equal(t, 2, len(resolved.TLDs))
	assert.Equal(t, 1, len(resolved.ResourceStatus.Allowlists))
	assert.Equal(t, 1, len(resolved.ResourceStatus.Denylists))
	assert.Equal(t, 1, len(resolved.ResourceStatus.TLDLists))
}

func TestGetAPIKey(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	tests := []struct {
		name        string
		profile     *nextdnsv1alpha1.NextDNSProfile
		secret      *corev1.Secret
		expectError bool
		expectedKey string
	}{
		{
			name: "successful retrieval with default key",
			profile: &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-profile",
					Namespace: "default",
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name: "Test Profile",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name: "nextdns-secret",
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nextdns-secret",
					Namespace: "default",
				},
				Data: map[string][]byte{
					"api-key": []byte("test-api-key-12345"),
				},
			},
			expectError: false,
			expectedKey: "test-api-key-12345",
		},
		{
			name: "successful retrieval with custom key",
			profile: &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-profile",
					Namespace: "default",
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name: "Test Profile",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name: "nextdns-secret",
						Key:  "custom-key",
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nextdns-secret",
					Namespace: "default",
				},
				Data: map[string][]byte{
					"custom-key": []byte("custom-api-key"),
				},
			},
			expectError: false,
			expectedKey: "custom-api-key",
		},
		{
			name: "secret not found",
			profile: &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-profile",
					Namespace: "default",
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name: "Test Profile",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name: "missing-secret",
					},
				},
			},
			secret:      nil,
			expectError: true,
		},
		{
			name: "key not found in secret",
			profile: &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-profile",
					Namespace: "default",
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name: "Test Profile",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name: "nextdns-secret",
						Key:  "missing-key",
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nextdns-secret",
					Namespace: "default",
				},
				Data: map[string][]byte{
					"other-key": []byte("value"),
				},
			},
			expectError: true,
		},
		{
			name: "different namespace without a ReferenceGrant is refused",
			profile: &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-profile",
					Namespace: "app-namespace",
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name: "Test Profile",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name:      "shared-secret",
						Namespace: "platform-system",
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "shared-secret",
					Namespace: "platform-system",
				},
				Data: map[string][]byte{
					"api-key": []byte("cross-ns-api-key"),
				},
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var objects []client.Object
			if tt.secret != nil {
				objects = append(objects, tt.secret)
			}
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()

			reconciler := &NextDNSProfileReconciler{
				Client: fakeClient,
				Scheme: scheme,
			}

			apiKey, err := reconciler.getAPIKey(ctx, tt.profile)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expectedKey, apiKey)
			}
		})
	}
}

func TestResolveListReferences(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Create test allowlist
	allowlist := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-allowlist",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSAllowlistSpec{
			Domains: []nextdnsv1alpha1.DomainEntry{
				{Domain: "allowed1.com"},
				{Domain: "allowed2.com", Active: new(true)},
				{Domain: "inactive.com", Active: new(false)},
			},
		},
	}

	// Create test denylist
	denylist := &nextdnsv1alpha1.NextDNSDenylist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-denylist",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSDenylistSpec{
			Domains: []nextdnsv1alpha1.DomainEntry{
				{Domain: "blocked1.com"},
				{Domain: "blocked2.com"},
			},
		},
	}

	// Create test TLD list
	tldList := &nextdnsv1alpha1.NextDNSTLDList{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-tldlist",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSTLDListSpec{
			TLDs: []nextdnsv1alpha1.TLDEntry{
				{TLD: "xyz"},
				{TLD: "tk", Active: new(true)},
				{TLD: "ml", Active: new(false)},
			},
		},
	}

	// Create test profile with references
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-allowlist"},
			},
			DenylistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-denylist"},
			},
			TLDListRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-tldlist"},
			},
			Allowlist: []nextdnsv1alpha1.DomainEntry{
				{Domain: "inline-allowed.com"},
			},
			Denylist: []nextdnsv1alpha1.DomainEntry{
				{Domain: "inline-blocked.com"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(allowlist, denylist, tldList, profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	resolved, err := reconciler.resolveListReferences(ctx, profile)
	require.NoError(t, err)

	// Check allowlist (3 from ref including inactive + 1 inline)
	assert.Equal(t, 4, len(resolved.Allowlist))
	assertContainsDomainEntry(t, resolved.Allowlist, "allowed1.com", true)
	assertContainsDomainEntry(t, resolved.Allowlist, "allowed2.com", true)
	assertContainsDomainEntry(t, resolved.Allowlist, "inactive.com", false)
	assertContainsDomainEntry(t, resolved.Allowlist, "inline-allowed.com", true)

	// Check denylist (2 from ref + 1 inline)
	assert.Equal(t, 3, len(resolved.Denylist))
	assertContainsDomainEntry(t, resolved.Denylist, "blocked1.com", true)
	assertContainsDomainEntry(t, resolved.Denylist, "blocked2.com", true)
	assertContainsDomainEntry(t, resolved.Denylist, "inline-blocked.com", true)

	// Check TLDs (every entry is kept; inactive ones carry Active=false)
	assert.Equal(t, 3, len(resolved.TLDs))
	assertContainsDomainEntry(t, resolved.TLDs, "xyz", true)
	assertContainsDomainEntry(t, resolved.TLDs, "tk", true)
	assertContainsDomainEntry(t, resolved.TLDs, "ml", false)

	// Check resource status
	assert.Equal(t, 1, len(resolved.ResourceStatus.Allowlists))
	assert.Equal(t, "test-allowlist", resolved.ResourceStatus.Allowlists[0].Name)
	assert.Equal(t, 2, resolved.ResourceStatus.Allowlists[0].Count)

	assert.Equal(t, 1, len(resolved.ResourceStatus.Denylists))
	assert.Equal(t, "test-denylist", resolved.ResourceStatus.Denylists[0].Name)
	assert.Equal(t, 2, resolved.ResourceStatus.Denylists[0].Count)

	assert.Equal(t, 1, len(resolved.ResourceStatus.TLDLists))
	assert.Equal(t, "test-tldlist", resolved.ResourceStatus.TLDLists[0].Name)
	assert.Equal(t, 2, resolved.ResourceStatus.TLDLists[0].Count)
}

func TestResolveListReferences_MissingResource(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "missing-allowlist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	_, err := reconciler.resolveListReferences(ctx, profile)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get allowlist")
}

func TestResolveListReferences_CrossNamespace(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Create allowlist in different namespace
	allowlist := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-allowlist",
			Namespace: "shared",
		},
		Spec: nextdnsv1alpha1.NextDNSAllowlistSpec{
			Domains: []nextdnsv1alpha1.DomainEntry{
				{Domain: "shared.com"},
			},
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "shared-allowlist", Namespace: "shared"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(allowlist, profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	resolved, err := reconciler.resolveListReferences(ctx, profile)
	require.NoError(t, err)

	assert.Equal(t, 1, len(resolved.Allowlist))
	assertContainsDomainEntry(t, resolved.Allowlist, "shared.com", true)
	assert.Equal(t, "shared", resolved.ResourceStatus.Allowlists[0].Namespace)
}

func TestFindProfilesForAllowlist(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	allowlist := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-allowlist",
			Namespace: "default",
		},
	}

	profile1 := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-1",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 1",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-allowlist"},
			},
		},
	}

	profile2 := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-2",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 2",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "other-allowlist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(allowlist, profile1, profile2).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	requests := reconciler.findProfilesForAllowlist(ctx, allowlist)

	assert.Equal(t, 1, len(requests))
	assert.Equal(t, "profile-1", requests[0].Name)
	assert.Equal(t, "default", requests[0].Namespace)
}

func TestFindProfilesForDenylist(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	denylist := &nextdnsv1alpha1.NextDNSDenylist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-denylist",
			Namespace: "default",
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-1",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 1",
			DenylistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-denylist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(denylist, profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	requests := reconciler.findProfilesForDenylist(ctx, denylist)

	assert.Equal(t, 1, len(requests))
	assert.Equal(t, "profile-1", requests[0].Name)
}

func TestFindProfilesForTLDList(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	tldList := &nextdnsv1alpha1.NextDNSTLDList{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-tldlist",
			Namespace: "default",
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-1",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 1",
			TLDListRefs: []nextdnsv1alpha1.ListReference{
				{Name: "test-tldlist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(tldList, profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	requests := reconciler.findProfilesForTLDList(ctx, tldList)

	assert.Equal(t, 1, len(requests))
	assert.Equal(t, "profile-1", requests[0].Name)
}

func TestFindProfilesForSecret(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-1",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 1",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(secret, profile).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	requests := reconciler.findProfilesForSecret(ctx, secret)

	assert.Equal(t, 1, len(requests))
	assert.Equal(t, "profile-1", requests[0].Name)
}

func TestFindProfilesForWrongType(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	// Test with wrong object type
	wrongObj := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
		},
	}

	// These should return nil for wrong types
	assert.Nil(t, reconciler.findProfilesForAllowlist(ctx, wrongObj))
	assert.Nil(t, reconciler.findProfilesForDenylist(ctx, wrongObj))
	assert.Nil(t, reconciler.findProfilesForTLDList(ctx, wrongObj))
	assert.Nil(t, reconciler.findProfilesForSecret(ctx, wrongObj))
}

func TestReconcile_ProfileNotFound(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "non-existent",
			Namespace: "default",
		},
	})

	assert.NoError(t, err)
	assert.Equal(t, ctrl.Result{}, result)
}

func TestReconcile_AddFinalizer(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})

	assert.NoError(t, err)
	assert.Greater(t, result.RequeueAfter, time.Duration(0))

	// Verify finalizer was added
	updatedProfile := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-profile", Namespace: "default"}, updatedProfile)
	require.NoError(t, err)
	assert.Contains(t, updatedProfile.Finalizers, FinalizerName)
}

func TestReconcile_MissingCredentials(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "missing-secret",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})

	assert.NoError(t, err)
	assert.NotZero(t, result.RequeueAfter)
}

func TestSetCondition(t *testing.T) {
	scheme := newTestScheme()

	reconciler := &NextDNSProfileReconciler{
		Scheme: scheme,
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Generation: 1,
		},
	}

	reconciler.setCondition(profile, ConditionTypeReady, metav1.ConditionTrue, "TestReason", "Test message")

	assert.Equal(t, 1, len(profile.Status.Conditions))
	assert.Equal(t, ConditionTypeReady, profile.Status.Conditions[0].Type)
	assert.Equal(t, metav1.ConditionTrue, profile.Status.Conditions[0].Status)
	assert.Equal(t, "TestReason", profile.Status.Conditions[0].Reason)
	assert.Equal(t, "Test message", profile.Status.Conditions[0].Message)

	// Update the same condition
	reconciler.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "NewReason", "New message")

	assert.Equal(t, 1, len(profile.Status.Conditions))
	assert.Equal(t, metav1.ConditionFalse, profile.Status.Conditions[0].Status)
	assert.Equal(t, "NewReason", profile.Status.Conditions[0].Reason)
}

func TestConstants(t *testing.T) {
	assert.Equal(t, "nextdns.io/profile-finalizer", FinalizerName)
	assert.Equal(t, "Ready", ConditionTypeReady)
	assert.Equal(t, "Synced", ConditionTypeSynced)
	assert.Equal(t, "ReferencesResolved", ConditionTypeReferencesResolved)
	assert.Equal(t, "ObserveOnly", ConditionTypeObserveOnly)
}

func TestFindProfilesForAllowlist_InvalidType(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	// Pass a different object type
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
		},
	}

	requests := reconciler.findProfilesForAllowlist(ctx, secret)
	assert.Nil(t, requests)
}

func TestFindProfilesForDenylist_InvalidType(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	// Pass a different object type
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
		},
	}

	requests := reconciler.findProfilesForDenylist(ctx, secret)
	assert.Nil(t, requests)
}

func TestFindProfilesForTLDList_InvalidType(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	// Pass a different object type
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
		},
	}

	requests := reconciler.findProfilesForTLDList(ctx, secret)
	assert.Nil(t, requests)
}

func TestFindProfilesForSecret_InvalidType(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	// Pass a different object type
	allowlist := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
		},
	}

	requests := reconciler.findProfilesForSecret(ctx, allowlist)
	assert.Nil(t, requests)
}

func TestFindProfilesForSecret_CrossNamespace(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Profile in "app" namespace references secret in "platform" namespace,
	// allowed by a ReferenceGrant there
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cross-ns-profile",
			Namespace: "app",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Cross NS Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name:      "shared-creds",
				Namespace: "platform",
			},
		},
	}

	// Profile in "platform" namespace with same-namespace ref (should also match)
	localProfile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "local-profile",
			Namespace: "platform",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Local Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "shared-creds",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, localProfile, grant("platform", profilesFrom("app"), toSecret("shared-creds"))).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:                  fakeClient,
		Scheme:                  scheme,
		ReferenceGrantAvailable: true,
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-creds",
			Namespace: "platform",
		},
	}

	requests := reconciler.findProfilesForSecret(ctx, secret)

	// Should find both: cross-ns profile and local profile
	assert.Equal(t, 2, len(requests))

	names := make(map[string]string)
	for _, req := range requests {
		names[req.Name] = req.Namespace
	}
	assert.Equal(t, "app", names["cross-ns-profile"])
	assert.Equal(t, "platform", names["local-profile"])
}

func TestFindProfilesForAllowlist_MultipleProfiles(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	allowlist := &nextdnsv1alpha1.NextDNSAllowlist{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-allowlist",
			Namespace: "default",
		},
	}

	profile1 := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-1",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 1",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "shared-allowlist"},
			},
		},
	}

	profile2 := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "profile-2",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Profile 2",
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "shared-allowlist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(allowlist, profile1, profile2).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	requests := reconciler.findProfilesForAllowlist(ctx, allowlist)

	assert.Equal(t, 2, len(requests))
	names := []string{requests[0].Name, requests[1].Name}
	assert.Contains(t, names, "profile-1")
	assert.Contains(t, names, "profile-2")
}

// Test for handling deletion scenarios
func TestHandleDeletion_NoFinalizer(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
			// No finalizer
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.handleDeletion(ctx, profile)
	assert.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)
}

func TestSyncWithNextDNS_CreateNewProfile(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:        "Test Profile",
			TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "tlds"}},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{
		Allowlist: []nextdns.DomainEntry{{Domain: "allowed.com", Active: true}},
		Denylist:  []nextdns.DomainEntry{{Domain: "blocked.com", Active: true}},
		TLDs:      []nextdns.DomainEntry{{Domain: "xyz", Active: true}},
	}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	// Verify profile was created
	assert.NotEmpty(t, profile.Status.ProfileID)
	assert.Equal(t, "fp-mock-mock-profile-1", profile.Status.Fingerprint)

	// Verify mock was called
	assert.True(t, mockClient.createProfileCalled)
	assert.True(t, mockClient.updateProfileCalled)
	assert.True(t, mockClient.syncDenylistCalled)
	assert.True(t, mockClient.syncAllowlistCalled)
	assert.Contains(t, mockClient.syncedDenylist, nextdns.DomainEntry{Domain: "xyz", Active: true})
}

func TestSyncWithNextDNS_AdoptExistingProfile(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:      "Adopted Profile",
			ProfileID: "existing-profile-123",
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{
		Allowlist: []nextdns.DomainEntry{},
		Denylist:  []nextdns.DomainEntry{},
		TLDs:      []nextdns.DomainEntry{},
	}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	// Verify profile was adopted (not created)
	assert.Equal(t, "existing-profile-123", profile.Status.ProfileID)
	assert.Equal(t, "fp-mock-existing-profile-123", profile.Status.Fingerprint)
	assert.False(t, mockClient.createProfileCalled)
	assert.True(t, mockClient.getProfileCalled)
}

func TestSyncWithNextDNS_WithSecuritySettings(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Security Profile",
			Security: &nextdnsv1alpha1.SecuritySpec{
				AIThreatDetection:  new(true),
				GoogleSafeBrowsing: new(true),
				Cryptojacking:      new(false),
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "existing-id",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	assert.True(t, mockClient.updateSecurityCalled)
	assert.NotNil(t, mockClient.securityConfig)
	assert.True(t, mockClient.securityConfig.AIThreatDetection)
	assert.True(t, mockClient.securityConfig.GoogleSafeBrowsing)
	assert.False(t, mockClient.securityConfig.Cryptojacking)
}

func TestSyncWithNextDNS_WithPrivacySettings(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Privacy Profile",
			Privacy: &nextdnsv1alpha1.PrivacySpec{
				DisguisedTrackers: new(true),
				AllowAffiliate:    new(false),
				Blocklists: []nextdnsv1alpha1.BlocklistEntry{
					{ID: "blocklist-1"},
					{ID: "blocklist-2", Active: new(false)},
				},
				Natives: []nextdnsv1alpha1.NativeEntry{
					{ID: "apple"},
					{ID: "windows"},
				},
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "existing-id",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	assert.True(t, mockClient.updatePrivacyCalled)
	assert.True(t, mockClient.syncPrivacyBlocklistsCalled)
	assert.True(t, mockClient.syncPrivacyNativesCalled)
	assert.Equal(t, 1, len(mockClient.blocklists)) // Only active one
	assert.Equal(t, 2, len(mockClient.natives))
}

func TestSyncWithNextDNS_WithParentalControl(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Parental Profile",
			ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{
				SafeSearch:            new(true),
				YouTubeRestrictedMode: new(true),
				BlockBypass:           new(true),
				Categories: []nextdnsv1alpha1.CategoryEntry{
					{ID: "adult"},
					{ID: "gambling", Active: new(true)},
					{ID: "drugs", Active: new(false)},
				},
				Services: []nextdnsv1alpha1.ServiceEntry{
					{ID: "tiktok"},
					{ID: "instagram"},
				},
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "existing-id",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	assert.True(t, mockClient.updateParentalControlCalled)
	assert.NotNil(t, mockClient.parentalControlConfig)
	assert.True(t, mockClient.parentalControlConfig.SafeSearch)
	assert.True(t, mockClient.parentalControlConfig.YouTubeRestrictedMode)
	assert.True(t, mockClient.parentalControlConfig.BlockBypass)
	assert.Equal(t, 2, len(mockClient.parentalControlConfig.Categories)) // Only active ones
	assert.Equal(t, 2, len(mockClient.parentalControlConfig.Services))
}

func TestSyncWithNextDNS_WithSettings(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Settings Profile",
			Settings: &nextdnsv1alpha1.SettingsSpec{
				Logs: &nextdnsv1alpha1.LogsSpec{
					Enabled:   new(true),
					Retention: "30d",
				},
				BlockPage: &nextdnsv1alpha1.BlockPageSpec{
					Enabled: new(true),
				},
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "existing-id",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	lists := &ResolvedLists{}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	require.NoError(t, err)

	assert.True(t, mockClient.updateSettingsCalled)
	assert.NotNil(t, mockClient.settingsConfig)
	assert.True(t, mockClient.settingsConfig.LogsEnabled)
	assert.Equal(t, 2592000, mockClient.settingsConfig.LogRetention)
	assert.True(t, mockClient.settingsConfig.BlockPageEnable)
}

func TestSyncWithNextDNS_ClientFactoryError(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return nil, assert.AnError
		},
	}

	lists := &ResolvedLists{}

	err := reconciler.syncWithNextDNS(ctx, profile, "test-api-key", lists)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create NextDNS client")
}

func TestHandleDeletion_WithFinalizer_CreatedProfile(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			// No ProfileID means it was created by the operator
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "created-profile-123",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	result, err := reconciler.handleDeletion(ctx, profile)
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)

	// Verify profile was deleted from NextDNS
	assert.True(t, mockClient.deleteProfileCalled)
	assert.Equal(t, "created-profile-123", mockClient.deletedProfileID)

	// Verify finalizer was removed
	assert.NotContains(t, profile.Finalizers, FinalizerName)
}

func TestHandleDeletion_WithFinalizer_AdoptedProfile(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:      "Adopted Profile",
			ProfileID: "adopted-profile-123", // Has ProfileID means it was adopted
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "adopted-profile-123",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	result, err := reconciler.handleDeletion(ctx, profile)
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)

	// Verify profile was NOT deleted from NextDNS (because it was adopted)
	assert.False(t, mockClient.deleteProfileCalled)

	// Verify finalizer was still removed
	assert.NotContains(t, profile.Finalizers, FinalizerName)
}

func TestHandleDeletion_MissingCredentials(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "missing-secret",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "profile-123",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.handleDeletion(ctx, profile)
	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)

	// Finalizer should still be removed even if credentials are missing
	assert.NotContains(t, profile.Finalizers, FinalizerName)
}

func TestReconcile_FullFlow_WithMock(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Full Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			Security: &nextdnsv1alpha1.SecuritySpec{
				AIThreatDetection: new(true),
			},
			Privacy: &nextdnsv1alpha1.PrivacySpec{
				DisguisedTrackers: new(true),
			},
			Allowlist: []nextdnsv1alpha1.DomainEntry{
				{Domain: "allowed.com"},
			},
			Denylist: []nextdnsv1alpha1.DomainEntry{
				{Domain: "blocked.com"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})

	require.NoError(t, err)
	assert.Equal(t, ctrl.Result{}, result)

	// Verify mock was called
	assert.True(t, mockClient.createProfileCalled)
	assert.True(t, mockClient.updateProfileCalled)
	assert.True(t, mockClient.updateSecurityCalled)
	assert.True(t, mockClient.updatePrivacyCalled)
	assert.True(t, mockClient.syncDenylistCalled)
	assert.True(t, mockClient.syncAllowlistCalled)

	// Verify status was updated
	updatedProfile := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-profile", Namespace: "default"}, updatedProfile)
	require.NoError(t, err)
	assert.NotEmpty(t, updatedProfile.Status.ProfileID)
	assert.NotNil(t, updatedProfile.Status.LastSyncTime)
}

func TestReconcile_FailedSync(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	mockClient := newMockNextDNSClient()
	mockClient.createProfileError = assert.AnError

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockClient, nil
		},
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})

	// Should not return error but requeue
	assert.NoError(t, err)
	assert.NotZero(t, result.RequeueAfter)
}

func TestReconcile_FailedListResolution(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			AllowlistRefs: []nextdnsv1alpha1.ListReference{
				{Name: "missing-allowlist"},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})

	// Should not return error but requeue
	assert.NoError(t, err)
	assert.NotZero(t, result.RequeueAfter)
}

func TestDefaultClientFactory(t *testing.T) {
	// Test that DefaultClientFactory returns error for empty API key
	ndClient, err := DefaultClientFactory("")
	assert.Error(t, err)
	assert.Nil(t, ndClient)
}

// mockNextDNSClient is a test mock for the NextDNS client
type mockNextDNSClient struct {
	// Call tracking
	createProfileCalled         bool
	getProfileCalled            bool
	updateProfileCalled         bool
	deleteProfileCalled         bool
	updateSecurityCalled        bool
	updatePrivacyCalled         bool
	updateParentalControlCalled bool
	updateSettingsCalled        bool
	syncDenylistCalled          bool
	syncAllowlistCalled         bool
	syncPrivacyBlocklistsCalled bool
	syncPrivacyNativesCalled    bool

	// Captured values
	createdProfileName    string
	deletedProfileID      string
	securityConfig        *nextdns.SecurityConfig
	privacyConfig         *nextdns.PrivacyConfig
	parentalControlConfig *nextdns.ParentalControlConfig
	settingsConfig        *nextdns.SettingsConfig
	blocklists            []string
	natives               []string
	syncedDenylist        []nextdns.DomainEntry

	// Error injection
	createProfileError error
	getProfileError    error

	// Profile counter for generating IDs
	profileCounter int
}

func newMockNextDNSClient() *mockNextDNSClient {
	return &mockNextDNSClient{
		profileCounter: 0,
	}
}

func (m *mockNextDNSClient) CreateProfile(ctx context.Context, name string) (string, error) {
	m.createProfileCalled = true
	m.createdProfileName = name
	if m.createProfileError != nil {
		return "", m.createProfileError
	}
	m.profileCounter++
	return fmt.Sprintf("mock-profile-%d", m.profileCounter), nil
}

func (m *mockNextDNSClient) GetProfile(ctx context.Context, profileID string) (*sdknextdns.Profile, error) {
	m.getProfileCalled = true
	if m.getProfileError != nil {
		return nil, m.getProfileError
	}
	return &sdknextdns.Profile{
		Name:        new("Mock Profile"),
		Fingerprint: "fp-mock-" + profileID,
	}, nil
}

func (m *mockNextDNSClient) UpdateProfile(ctx context.Context, profileID, name string) error {
	m.updateProfileCalled = true
	return nil
}

func (m *mockNextDNSClient) DeleteProfile(ctx context.Context, profileID string) error {
	m.deleteProfileCalled = true
	m.deletedProfileID = profileID
	return nil
}

func (m *mockNextDNSClient) UpdateSecurity(ctx context.Context, profileID string, config *nextdns.SecurityConfig) error {
	m.updateSecurityCalled = true
	m.securityConfig = config
	return nil
}

func (m *mockNextDNSClient) GetSecurity(ctx context.Context, profileID string) (*sdknextdns.Security, error) {
	return &sdknextdns.Security{}, nil
}

func (m *mockNextDNSClient) UpdatePrivacy(ctx context.Context, profileID string, config *nextdns.PrivacyConfig) error {
	m.updatePrivacyCalled = true
	m.privacyConfig = config
	return nil
}

func (m *mockNextDNSClient) GetPrivacy(ctx context.Context, profileID string) (*sdknextdns.Privacy, error) {
	return &sdknextdns.Privacy{}, nil
}

func (m *mockNextDNSClient) SyncPrivacyBlocklists(ctx context.Context, profileID string, blocklists []string) error {
	m.syncPrivacyBlocklistsCalled = true
	m.blocklists = blocklists
	return nil
}

func (m *mockNextDNSClient) SyncPrivacyNatives(ctx context.Context, profileID string, natives []string) error {
	m.syncPrivacyNativesCalled = true
	m.natives = natives
	return nil
}

func (m *mockNextDNSClient) UpdateParentalControl(ctx context.Context, profileID string, config *nextdns.ParentalControlConfig) error {
	m.updateParentalControlCalled = true
	m.parentalControlConfig = config
	return nil
}

func (m *mockNextDNSClient) GetParentalControl(ctx context.Context, profileID string) (*sdknextdns.ParentalControl, error) {
	return &sdknextdns.ParentalControl{}, nil
}

func (m *mockNextDNSClient) SyncDenylist(ctx context.Context, profileID string, entries []nextdns.DomainEntry) error {
	m.syncDenylistCalled = true
	m.syncedDenylist = entries
	return nil
}

func (m *mockNextDNSClient) SyncAllowlist(ctx context.Context, profileID string, entries []nextdns.DomainEntry) error {
	m.syncAllowlistCalled = true
	return nil
}

func (m *mockNextDNSClient) GetDenylist(ctx context.Context, profileID string) ([]*sdknextdns.DenylistEntry, error) {
	return []*sdknextdns.DenylistEntry{}, nil
}

func (m *mockNextDNSClient) GetAllowlist(ctx context.Context, profileID string) ([]*sdknextdns.AllowlistEntry, error) {
	return []*sdknextdns.AllowlistEntry{}, nil
}

func (m *mockNextDNSClient) UpdateSettings(ctx context.Context, profileID string, config *nextdns.SettingsConfig, csam *bool) error {
	m.updateSettingsCalled = true
	m.settingsConfig = config
	return nil
}

func (m *mockNextDNSClient) GetSettings(ctx context.Context, profileID string) (*sdknextdns.Settings, error) {
	return &sdknextdns.Settings{}, nil
}

func (m *mockNextDNSClient) GetPrivacyBlocklists(ctx context.Context, profileID string) ([]*sdknextdns.PrivacyBlocklist, error) {
	return []*sdknextdns.PrivacyBlocklist{}, nil
}

func (m *mockNextDNSClient) GetPrivacyNatives(ctx context.Context, profileID string) ([]*sdknextdns.PrivacyNative, error) {
	return []*sdknextdns.PrivacyNative{}, nil
}

func (m *mockNextDNSClient) GetParentalControlCategories(ctx context.Context, profileID string) ([]*sdknextdns.ParentalControlCategoryEntry, error) {
	return []*sdknextdns.ParentalControlCategoryEntry{}, nil
}

func (m *mockNextDNSClient) GetParentalControlServices(ctx context.Context, profileID string) ([]*sdknextdns.ParentalControlServiceEntry, error) {
	return []*sdknextdns.ParentalControlServiceEntry{}, nil
}

func (m *mockNextDNSClient) SyncRewrites(ctx context.Context, profileID string, entries []nextdns.RewriteEntry) error {
	return nil
}

func (m *mockNextDNSClient) GetRewrites(ctx context.Context, profileID string) ([]*sdknextdns.Rewrite, error) {
	return []*sdknextdns.Rewrite{}, nil
}

func (m *mockNextDNSClient) GetSetup(ctx context.Context, profileID string) (*sdknextdns.Setup, error) {
	return &sdknextdns.Setup{}, nil
}

func TestReconcileConfigMap(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Create a profile with ConfigMapRef enabled
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-credentials",
			},
			ConfigMapRef: &nextdnsv1alpha1.ConfigMapRef{
				Enabled: true,
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID:   "abc123",
			Fingerprint: "abc123.dns.nextdns.io",
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-credentials",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			mock := nextdns.NewMockClient()
			mock.SetProfile("abc123", "Test Profile", "abc123.dns.nextdns.io")
			return mock, nil
		},
	}

	// Reconcile
	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})
	require.NoError(t, err)

	// Verify ConfigMap was created
	configMap := &corev1.ConfigMap{}
	err = fakeClient.Get(ctx, types.NamespacedName{
		Name:      "test-profile-nextdns",
		Namespace: "default",
	}, configMap)
	require.NoError(t, err, "ConfigMap should be created")

	// Verify ConfigMap data
	assert.Equal(t, "abc123", configMap.Data["NEXTDNS_PROFILE_ID"])
	assert.Equal(t, "abc123.dns.nextdns.io", configMap.Data["NEXTDNS_DOT"])
	assert.Equal(t, "https://dns.nextdns.io/abc123", configMap.Data["NEXTDNS_DOH"])
	assert.Equal(t, "quic://abc123.dns.nextdns.io", configMap.Data["NEXTDNS_DOQ"])
	assert.Equal(t, "45.90.28.0", configMap.Data["NEXTDNS_IPV4_1"])
	assert.Equal(t, "45.90.30.0", configMap.Data["NEXTDNS_IPV4_2"])
	assert.Equal(t, "2a07:a8c0::", configMap.Data["NEXTDNS_IPV6_1"])
	assert.Equal(t, "2a07:a8c1::", configMap.Data["NEXTDNS_IPV6_2"])

	// Verify owner reference
	require.Len(t, configMap.OwnerReferences, 1)
	assert.Equal(t, "test-profile", configMap.OwnerReferences[0].Name)
	assert.Equal(t, "NextDNSProfile", configMap.OwnerReferences[0].Kind)
}

func TestReconcileConfigMapCustomName(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-credentials",
			},
			ConfigMapRef: &nextdnsv1alpha1.ConfigMapRef{
				Enabled: true,
				Name:    "my-custom-config",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID:   "xyz789",
			Fingerprint: "xyz789.dns.nextdns.io",
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-credentials",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			mock := nextdns.NewMockClient()
			mock.SetProfile("xyz789", "Test Profile", "xyz789.dns.nextdns.io")
			return mock, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})
	require.NoError(t, err)

	// Verify ConfigMap was created with custom name
	configMap := &corev1.ConfigMap{}
	err = fakeClient.Get(ctx, types.NamespacedName{
		Name:      "my-custom-config",
		Namespace: "default",
	}, configMap)
	require.NoError(t, err, "ConfigMap with custom name should be created")
	assert.Equal(t, "xyz789", configMap.Data["NEXTDNS_PROFILE_ID"])
}

func TestReconcileConfigMapDisabled(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-credentials",
			},
			// ConfigMapRef not set - should not create ConfigMap
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID:   "abc123",
			Fingerprint: "abc123.dns.nextdns.io",
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-credentials",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			mock := nextdns.NewMockClient()
			mock.SetProfile("abc123", "Test Profile", "abc123.dns.nextdns.io")
			return mock, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})
	require.NoError(t, err)

	// Verify ConfigMap was NOT created
	configMap := &corev1.ConfigMap{}
	err = fakeClient.Get(ctx, types.NamespacedName{
		Name:      "test-profile-nextdns",
		Namespace: "default",
	}, configMap)
	assert.True(t, apierrors.IsNotFound(err), "ConfigMap should not be created when disabled")
}

func TestReconcileConfigMapUpdate(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-profile",
			Namespace:  "default",
			UID:        "test-uid",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-credentials",
			},
			ConfigMapRef: &nextdnsv1alpha1.ConfigMapRef{
				Enabled: true,
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID:   "newid456",
			Fingerprint: "newid456.dns.nextdns.io",
		},
	}

	// Pre-existing ConfigMap with old data
	existingConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile-nextdns",
			Namespace: "default",
		},
		Data: map[string]string{
			"NEXTDNS_PROFILE_ID": "oldid123",
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-credentials",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret, existingConfigMap).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			mock := nextdns.NewMockClient()
			mock.SetProfile("newid456", "Test Profile", "newid456.dns.nextdns.io")
			return mock, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      "test-profile",
			Namespace: "default",
		},
	})
	require.NoError(t, err)

	// Verify ConfigMap was updated
	configMap := &corev1.ConfigMap{}
	err = fakeClient.Get(ctx, types.NamespacedName{
		Name:      "test-profile-nextdns",
		Namespace: "default",
	}, configMap)
	require.NoError(t, err)
	assert.Equal(t, "newid456", configMap.Data["NEXTDNS_PROFILE_ID"])
}

func TestFindProfilesForConfigMap(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile",
			Namespace: "default",
			UID:       "profile-uid-123",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Test Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-credentials",
			},
		},
	}

	// ConfigMap owned by the profile
	ownedConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-profile-nextdns",
			Namespace: "default",
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: nextdnsv1alpha1.GroupVersion.String(),
					Kind:       "NextDNSProfile",
					Name:       "test-profile",
					UID:        "profile-uid-123",
				},
			},
		},
	}

	// ConfigMap not owned by any profile
	unownedConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "other-configmap",
			Namespace: "default",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	t.Run("owned ConfigMap triggers reconcile", func(t *testing.T) {
		requests := reconciler.findProfilesForConfigMap(ctx, ownedConfigMap)
		require.Len(t, requests, 1)
		assert.Equal(t, "test-profile", requests[0].Name)
		assert.Equal(t, "default", requests[0].Namespace)
	})

	t.Run("unowned ConfigMap does not trigger reconcile", func(t *testing.T) {
		requests := reconciler.findProfilesForConfigMap(ctx, unownedConfigMap)
		assert.Empty(t, requests)
	})
}

func TestProfileModeConstants(t *testing.T) {
	assert.Equal(t, nextdnsv1alpha1.ProfileMode("observe"), nextdnsv1alpha1.ProfileModeObserve)
	assert.Equal(t, nextdnsv1alpha1.ProfileMode("managed"), nextdnsv1alpha1.ProfileModeManaged)
}

func TestProfileSpecModeField(t *testing.T) {
	profile := &nextdnsv1alpha1.NextDNSProfile{
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode: nextdnsv1alpha1.ProfileModeObserve,
		},
	}
	assert.Equal(t, nextdnsv1alpha1.ProfileModeObserve, profile.Spec.Mode)
}

func TestObservedConfigTypes(t *testing.T) {
	observed := &nextdnsv1alpha1.ObservedConfig{
		Name: "Test Profile",
		Security: &nextdnsv1alpha1.ObservedSecurity{
			AIThreatDetection:  true,
			GoogleSafeBrowsing: true,
		},
		Privacy: &nextdnsv1alpha1.ObservedPrivacy{
			DisguisedTrackers: true,
			Blocklists: []nextdnsv1alpha1.ObservedBlocklistEntry{
				{ID: "nextdns-recommended"},
			},
		},
		Denylist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "bad.com", Active: true},
		},
		Allowlist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "good.com", Active: true},
		},
		Settings: &nextdnsv1alpha1.ObservedSettings{
			Web3: true,
		},
		Rewrites: []nextdnsv1alpha1.ObservedRewriteEntry{
			{Name: "example.com", Content: "1.2.3.4"},
		},
	}

	assert.Equal(t, "Test Profile", observed.Name)
	assert.True(t, observed.Security.AIThreatDetection)
	assert.Equal(t, 1, len(observed.Privacy.Blocklists))
	assert.Equal(t, 1, len(observed.Denylist))
}

func TestObservedConfigInStatus(t *testing.T) {
	profile := &nextdnsv1alpha1.NextDNSProfile{}
	profile.Status.ObservedConfig = &nextdnsv1alpha1.ObservedConfig{
		Name: "Observed Profile",
	}
	assert.Equal(t, "Observed Profile", profile.Status.ObservedConfig.Name)
}

func findCondition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}
	return nil
}

func TestReconcile_ObserveMode_Success(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-observe",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeObserve,
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Remote Profile", "fp04d207c439ee4858")
	mockNDS.Security["abc123"] = &sdknextdns.Security{
		AIThreatDetection:  new(true),
		GoogleSafeBrowsing: new(true),
	}
	mockNDS.Privacy["abc123"] = &sdknextdns.Privacy{
		DisguisedTrackers: new(true),
	}
	mockNDS.ParentalControl["abc123"] = &sdknextdns.ParentalControl{
		SafeSearch:  new(true),
		BlockBypass: new(true),
		Recreation: &sdknextdns.ParentalControlRecreation{
			Timezone: new("America/New_York"),
			Times: &sdknextdns.ParentalControlRecreationTimes{
				Monday:   &sdknextdns.ParentalControlRecreationInterval{Start: new("15:00"), End: new("20:00")},
				Saturday: &sdknextdns.ParentalControlRecreationInterval{Start: new("09:00"), End: new("21:00")},
			},
		},
	}
	mockNDS.ParentalControlCategories["abc123"] = []*sdknextdns.ParentalControlCategoryEntry{
		{ID: "gambling", Active: new(true), Recreation: new(true)},
		{ID: "adult", Active: new(true), Recreation: new(false)},
	}
	mockNDS.Denylists["abc123"] = []*sdknextdns.DenylistEntry{
		{ID: "bad.com", Active: new(true)},
	}
	mockNDS.Allowlists["abc123"] = []*sdknextdns.AllowlistEntry{
		{ID: "good.com", Active: new(true)},
	}
	mockNDS.SetupData["abc123"] = &sdknextdns.Setup{
		IPv4:     []string{"45.90.28.0"},
		IPv6:     []string{"2a07:a8c0::"},
		DNSCrypt: "sdns://test-stamp",
		LinkedIP: &sdknextdns.SetupLinkedIP{
			Servers:     []string{"45.90.28.0", "45.90.30.0"},
			IP:          "203.0.113.1",
			DDNS:        new("test.dns1.nextdns.io"),
			UpdateToken: "secret-token-should-not-appear",
		},
	}
	mockNDS.Settings["abc123"] = &sdknextdns.Settings{
		Logs: &sdknextdns.SettingsLogs{
			Enabled:   new(true),
			Retention: new(sdknextdns.Retention7d),
			Location:  new(sdknextdns.LogLocationEU),
			Drop: &sdknextdns.SettingsLogsDrop{
				IP:     new(false),
				Domain: new(false),
			},
		},
		BlockPage: &sdknextdns.SettingsBlockPage{Enabled: new(true)},
		Performance: &sdknextdns.SettingsPerformance{
			ECS:             new(true),
			CacheBoost:      new(true),
			CNAMEFlattening: new(true),
		},
		Web3: new(false),
		BAV:  new(true),
	}

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-observe", Namespace: "default"},
	})
	require.NoError(t, err)
	assert.True(t, result.RequeueAfter > 0)

	// Verify status was updated
	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-observe", Namespace: "default"}, updated)
	require.NoError(t, err)

	assert.Equal(t, "abc123", updated.Status.ProfileID)
	assert.Equal(t, "fp04d207c439ee4858", updated.Status.Fingerprint)
	assert.NotNil(t, updated.Status.ObservedConfig)
	assert.Equal(t, "Remote Profile", updated.Status.ObservedConfig.Name)
	assert.True(t, updated.Status.ObservedConfig.Security.AIThreatDetection)
	assert.True(t, updated.Status.ObservedConfig.Privacy.DisguisedTrackers)
	assert.Equal(t, 1, len(updated.Status.ObservedConfig.Denylist))
	assert.Equal(t, 1, len(updated.Status.ObservedConfig.Allowlist))
	assert.True(t, updated.Status.ObservedConfig.Settings.Logs.Enabled)
	assert.True(t, updated.Status.ObservedConfig.Settings.Logs.LogClientsIPs)
	assert.True(t, updated.Status.ObservedConfig.Settings.Logs.LogDomains)
	assert.Equal(t, "eu", updated.Status.ObservedConfig.Settings.Logs.Location)
	assert.True(t, updated.Status.ObservedConfig.Settings.BAV)

	// Verify parental control BlockBypass and Recreation were observed
	require.NotNil(t, updated.Status.ObservedConfig.ParentalControl)
	assert.True(t, updated.Status.ObservedConfig.ParentalControl.SafeSearch)
	assert.True(t, updated.Status.ObservedConfig.ParentalControl.BlockBypass)
	require.NotNil(t, updated.Status.ObservedConfig.ParentalControl.Recreation)
	assert.Equal(t, "America/New_York", updated.Status.ObservedConfig.ParentalControl.Recreation.Timezone)
	require.NotNil(t, updated.Status.ObservedConfig.ParentalControl.Recreation.Times)
	require.NotNil(t, updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Monday)
	assert.Equal(t, "15:00", updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Monday.Start)
	assert.Equal(t, "20:00", updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Monday.End)
	require.NotNil(t, updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Saturday)
	assert.Equal(t, "09:00", updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Saturday.Start)
	assert.Equal(t, "21:00", updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Saturday.End)
	assert.Nil(t, updated.Status.ObservedConfig.ParentalControl.Recreation.Times.Tuesday)
	// Verify categories have Recreation field
	require.Equal(t, 2, len(updated.Status.ObservedConfig.ParentalControl.Categories))
	assert.Equal(t, "gambling", updated.Status.ObservedConfig.ParentalControl.Categories[0].ID)
	assert.True(t, updated.Status.ObservedConfig.ParentalControl.Categories[0].Recreation)
	assert.Equal(t, "adult", updated.Status.ObservedConfig.ParentalControl.Categories[1].ID)
	assert.False(t, updated.Status.ObservedConfig.ParentalControl.Categories[1].Recreation)

	// Verify suggestedSpec parental control has BlockBypass and category Recreation
	require.NotNil(t, updated.Status.SuggestedSpec)
	require.NotNil(t, updated.Status.SuggestedSpec.ParentalControl)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.ParentalControl.BlockBypass)
	require.Equal(t, 2, len(updated.Status.SuggestedSpec.ParentalControl.Categories))
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.ParentalControl.Categories[0].Recreation)
	assert.Equal(t, new(false), updated.Status.SuggestedSpec.ParentalControl.Categories[1].Recreation)

	// Verify suggestedSpec was populated
	require.NotNil(t, updated.Status.SuggestedSpec)
	assert.Equal(t, "Remote Profile", updated.Status.SuggestedSpec.Name)
	require.NotNil(t, updated.Status.SuggestedSpec.Security)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Security.AIThreatDetection)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Security.GoogleSafeBrowsing)
	require.NotNil(t, updated.Status.SuggestedSpec.Privacy)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Privacy.DisguisedTrackers)
	require.Equal(t, 1, len(updated.Status.SuggestedSpec.Denylist))
	assert.Equal(t, "bad.com", updated.Status.SuggestedSpec.Denylist[0].Domain)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Denylist[0].Active)
	require.Equal(t, 1, len(updated.Status.SuggestedSpec.Allowlist))
	require.NotNil(t, updated.Status.SuggestedSpec.Settings)
	require.NotNil(t, updated.Status.SuggestedSpec.Settings.Logs)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Settings.Logs.Enabled)
	assert.Equal(t, "7d", updated.Status.SuggestedSpec.Settings.Logs.Retention)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Settings.Logs.LogClientsIPs)
	assert.Equal(t, new(true), updated.Status.SuggestedSpec.Settings.Logs.LogDomains)
	assert.Equal(t, "eu", updated.Status.SuggestedSpec.Settings.Logs.Location)

	// Verify conditions
	readyCondition := findCondition(updated.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, readyCondition)
	assert.Equal(t, metav1.ConditionTrue, readyCondition.Status)
	assert.Equal(t, "Observed", readyCondition.Reason)

	observeCondition := findCondition(updated.Status.Conditions, ConditionTypeObserveOnly)
	require.NotNil(t, observeCondition)
	assert.Equal(t, metav1.ConditionTrue, observeCondition.Status)

	// Verify no write methods were called
	assert.False(t, mockNDS.WasMethodCalled("UpdateSecurity"))
	assert.False(t, mockNDS.WasMethodCalled("UpdatePrivacy"))
	assert.False(t, mockNDS.WasMethodCalled("UpdateProfile"))
	assert.False(t, mockNDS.WasMethodCalled("CreateProfile"))
}

func TestReconcile_ObserveMode_MissingProfileID(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-observe-no-id",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode: nextdnsv1alpha1.ProfileModeObserve,
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-observe-no-id", Namespace: "default"},
	})
	require.NoError(t, err)
	assert.True(t, result.RequeueAfter > 0)

	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-observe-no-id", Namespace: "default"}, updated)
	require.NoError(t, err)

	readyCondition := findCondition(updated.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, readyCondition)
	assert.Equal(t, metav1.ConditionFalse, readyCondition.Status)
	assert.Equal(t, "ProfileIDRequired", readyCondition.Reason)
}

func TestReconcile_TransitionBlocked(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-transition",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeManaged,
			Name:      "Test Profile",
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ObservedConfig: &nextdnsv1alpha1.ObservedConfig{
				Name: "Remote Profile",
			},
			SuggestedSpec: &nextdnsv1alpha1.SuggestedSpec{
				Name: "Remote Profile",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-transition", Namespace: "default"},
	})
	require.NoError(t, err)
	assert.True(t, result.RequeueAfter > 0)

	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-transition", Namespace: "default"}, updated)
	require.NoError(t, err)

	readyCondition := findCondition(updated.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, readyCondition)
	assert.Equal(t, metav1.ConditionFalse, readyCondition.Status)
	assert.Equal(t, "TransitionBlocked", readyCondition.Reason)
}

func TestReconcile_ManagedMode_MissingName(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-no-name",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode: nextdnsv1alpha1.ProfileModeManaged,
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-no-name", Namespace: "default"},
	})
	require.NoError(t, err)
	assert.True(t, result.RequeueAfter > 0)

	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-no-name", Namespace: "default"}, updated)
	require.NoError(t, err)

	readyCondition := findCondition(updated.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, readyCondition)
	assert.Equal(t, metav1.ConditionFalse, readyCondition.Status)
	assert.Equal(t, "NameRequired", readyCondition.Reason)
}

func TestReadFullProfile_LogDropInversion(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Test with Drop.IP=true (don't log IPs) and Drop.Domain=true (don't log domains)
	t.Run("drop true inverts to false", func(t *testing.T) {
		profile := &nextdnsv1alpha1.NextDNSProfile{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-drop-true",
				Namespace:  "default",
				Finalizers: []string{FinalizerName},
			},
			Spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Mode:      nextdnsv1alpha1.ProfileModeObserve,
				ProfileID: "abc123",
				CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
					Name: "nextdns-secret",
				},
			},
		}

		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nextdns-secret",
				Namespace: "default",
			},
			Data: map[string][]byte{
				"api-key": []byte("test-api-key"),
			},
		}

		mockNDS := nextdns.NewMockClient()
		mockNDS.SetProfile("abc123", "Test", "abc123.dns.nextdns.io")
		mockNDS.Settings["abc123"] = &sdknextdns.Settings{
			Logs: &sdknextdns.SettingsLogs{
				Enabled:   new(true),
				Retention: new(sdknextdns.Retention7d),
				Drop: &sdknextdns.SettingsLogsDrop{
					IP:     new(true), // Don't log IPs
					Domain: new(true), // Don't log domains
				},
			},
			BlockPage: &sdknextdns.SettingsBlockPage{Enabled: new(true)},
		}

		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(profile, secret).
			WithStatusSubresource(profile).
			WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
			Build()

		reconciler := &NextDNSProfileReconciler{
			Client:     fakeClient,
			Scheme:     scheme,
			SyncPeriod: 5 * time.Minute,
			ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
				return mockNDS, nil
			},
		}

		_, err := reconciler.Reconcile(ctx, ctrl.Request{
			NamespacedName: types.NamespacedName{Name: "test-drop-true", Namespace: "default"},
		})
		require.NoError(t, err)

		updated := &nextdnsv1alpha1.NextDNSProfile{}
		err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-drop-true", Namespace: "default"}, updated)
		require.NoError(t, err)

		// Drop.IP=true -> LogClientsIPs=false
		assert.False(t, updated.Status.ObservedConfig.Settings.Logs.LogClientsIPs)
		// Drop.Domain=true -> LogDomains=false
		assert.False(t, updated.Status.ObservedConfig.Settings.Logs.LogDomains)
	})

	// Test with nil Drop (should default to logging both)
	t.Run("nil drop defaults to true", func(t *testing.T) {
		profile := &nextdnsv1alpha1.NextDNSProfile{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-drop-nil",
				Namespace:  "default",
				Finalizers: []string{FinalizerName},
			},
			Spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Mode:      nextdnsv1alpha1.ProfileModeObserve,
				ProfileID: "def456",
				CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
					Name: "nextdns-secret",
				},
			},
		}

		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nextdns-secret",
				Namespace: "default",
			},
			Data: map[string][]byte{
				"api-key": []byte("test-api-key"),
			},
		}

		mockNDS := nextdns.NewMockClient()
		mockNDS.SetProfile("def456", "Test", "def456.dns.nextdns.io")
		mockNDS.Settings["def456"] = &sdknextdns.Settings{
			Logs: &sdknextdns.SettingsLogs{
				Enabled:   new(true),
				Retention: new(sdknextdns.Retention30d),
				// Drop is nil
			},
			BlockPage: &sdknextdns.SettingsBlockPage{Enabled: new(true)},
		}

		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(profile, secret).
			WithStatusSubresource(profile).
			WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
			Build()

		reconciler := &NextDNSProfileReconciler{
			Client:     fakeClient,
			Scheme:     scheme,
			SyncPeriod: 5 * time.Minute,
			ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
				return mockNDS, nil
			},
		}

		_, err := reconciler.Reconcile(ctx, ctrl.Request{
			NamespacedName: types.NamespacedName{Name: "test-drop-nil", Namespace: "default"},
		})
		require.NoError(t, err)

		updated := &nextdnsv1alpha1.NextDNSProfile{}
		err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-drop-nil", Namespace: "default"}, updated)
		require.NoError(t, err)

		// nil Drop defaults to logging both
		assert.True(t, updated.Status.ObservedConfig.Settings.Logs.LogClientsIPs)
		assert.True(t, updated.Status.ObservedConfig.Settings.Logs.LogDomains)
	})
}

func TestReconcile_ObserveMode_APIError(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-observe-error",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeObserve,
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Remote Profile", "fp04d207c439ee4858")
	mockNDS.GetSecurityError = fmt.Errorf("API rate limited")

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	result, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-observe-error", Namespace: "default"},
	})
	require.NoError(t, err)
	assert.True(t, result.RequeueAfter > 0)

	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-observe-error", Namespace: "default"}, updated)
	require.NoError(t, err)

	readyCondition := findCondition(updated.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, readyCondition)
	assert.Equal(t, metav1.ConditionFalse, readyCondition.Status)
	assert.Equal(t, "ObserveFailed", readyCondition.Reason)
}

func TestHandleDeletion_ObserveMode(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()
	now := metav1.Now()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-observe-delete",
			Namespace:         "default",
			Finalizers:        []string{FinalizerName},
			DeletionTimestamp: &now,
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeObserve,
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ProfileID: "abc123",
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	mockNDS := nextdns.NewMockClient()

	reconciler := &NextDNSProfileReconciler{
		Client: fakeClient,
		Scheme: scheme,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-observe-delete", Namespace: "default"},
	})
	require.NoError(t, err)

	// DeleteProfile should NOT have been called — observe mode doesn't own the profile
	assert.False(t, mockNDS.WasMethodCalled("DeleteProfile"))
}

func TestSpecHasConfig(t *testing.T) {
	tests := []struct {
		name     string
		spec     nextdnsv1alpha1.NextDNSProfileSpec
		expected bool
	}{
		{
			name:     "empty spec",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{},
			expected: false,
		},
		{
			name:     "only name and mode (no config)",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Name: "test", Mode: nextdnsv1alpha1.ProfileModeManaged},
			expected: false,
		},
		{
			name:     "security set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Security: &nextdnsv1alpha1.SecuritySpec{}},
			expected: true,
		},
		{
			name:     "privacy set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Privacy: &nextdnsv1alpha1.PrivacySpec{}},
			expected: true,
		},
		{
			name:     "parental control set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{}},
			expected: true,
		},
		{
			name:     "settings set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Settings: &nextdnsv1alpha1.SettingsSpec{}},
			expected: true,
		},
		{
			name:     "denylist set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Denylist: []nextdnsv1alpha1.DomainEntry{{Domain: "bad.com"}}},
			expected: true,
		},
		{
			name:     "allowlist set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Allowlist: []nextdnsv1alpha1.DomainEntry{{Domain: "good.com"}}},
			expected: true,
		},
		{
			name:     "rewrites set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{Rewrites: []nextdnsv1alpha1.RewriteEntry{{From: "a", To: "b"}}},
			expected: true,
		},
		{
			name:     "denylist refs set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{DenylistRefs: []nextdnsv1alpha1.ListReference{{Name: "ref"}}},
			expected: true,
		},
		{
			name:     "allowlist refs set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{AllowlistRefs: []nextdnsv1alpha1.ListReference{{Name: "ref"}}},
			expected: true,
		},
		{
			name:     "tld list refs set",
			spec:     nextdnsv1alpha1.NextDNSProfileSpec{TLDListRefs: []nextdnsv1alpha1.ListReference{{Name: "ref"}}},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, specHasConfig(&tt.spec))
		})
	}
}

func TestFormatRetentionString(t *testing.T) {
	tests := []struct {
		name     string
		seconds  int
		expected string
	}{
		{name: "3600 seconds is 1h", seconds: 3600, expected: "1h"},
		{name: "21600 seconds is 6h", seconds: 21600, expected: "6h"},
		{name: "86400 seconds is 1d", seconds: 86400, expected: "1d"},
		{name: "604800 seconds is 7d", seconds: 604800, expected: "7d"},
		{name: "2592000 seconds is 30d", seconds: 2592000, expected: "30d"},
		{name: "7776000 seconds is 90d", seconds: 7776000, expected: "90d"},
		{name: "31536000 seconds is 1y", seconds: 31536000, expected: "1y"},
		{name: "63072000 seconds is 2y", seconds: 63072000, expected: "2y"},
		// Edge cases: clamp to nearest valid enum
		{name: "zero clamps to 1h", seconds: 0, expected: "1h"},
		{name: "negative clamps to 1h", seconds: -1, expected: "1h"},
		{name: "1800 clamps to 1h", seconds: 1800, expected: "1h"},
		{name: "43200 (12h) clamps to 1d", seconds: 43200, expected: "1d"},
		{name: "172800 (2d) clamps to 7d", seconds: 172800, expected: "7d"},
		{name: "1296000 (15d) clamps to 30d", seconds: 1296000, expected: "30d"},
		{name: "5184000 (60d) clamps to 90d", seconds: 5184000, expected: "90d"},
		{name: "15552000 (180d) clamps to 1y", seconds: 15552000, expected: "1y"},
		{name: "huge value clamps to 2y", seconds: 999999999, expected: "2y"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatRetentionString(tt.seconds)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestBuildSuggestedSpec(t *testing.T) {
	observed := &nextdnsv1alpha1.ObservedConfig{
		Name: "Test Profile",
		Security: &nextdnsv1alpha1.ObservedSecurity{
			AIThreatDetection:       true,
			ThreatIntelligenceFeeds: true,
			GoogleSafeBrowsing:      true,
			Cryptojacking:           false,
			DNSRebinding:            true,
			NRD:                     false,
			DDNS:                    false,
			Parking:                 true,
			CSAM:                    true,
		},
		Privacy: &nextdnsv1alpha1.ObservedPrivacy{
			DisguisedTrackers: true,
			AllowAffiliate:    false,
			Blocklists: []nextdnsv1alpha1.ObservedBlocklistEntry{
				{ID: "nextdns-recommended"},
				{ID: "oisd"},
			},
			Natives: []nextdnsv1alpha1.ObservedNativeEntry{
				{ID: "apple"},
				{ID: "windows"},
			},
		},
		ParentalControl: &nextdnsv1alpha1.ObservedParentalControl{
			SafeSearch:            true,
			YouTubeRestrictedMode: false,
			BlockBypass:           true,
			Categories: []nextdnsv1alpha1.ObservedCategoryEntry{
				{ID: "gambling", Active: true, Recreation: true},
				{ID: "adult", Active: false, Recreation: false},
			},
			Services: []nextdnsv1alpha1.ObservedServiceEntry{
				{ID: "tiktok", Active: true},
			},
		},
		Denylist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "bad.com", Active: true},
			{Domain: "worse.com", Active: false},
		},
		Allowlist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "good.com", Active: true},
		},
		Settings: &nextdnsv1alpha1.ObservedSettings{
			Logs:      &nextdnsv1alpha1.ObservedLogs{Enabled: true, Retention: 2592000, LogClientsIPs: true, LogDomains: false, Location: "eu"},
			BlockPage: &nextdnsv1alpha1.ObservedBlockPage{Enabled: true},
			Performance: &nextdnsv1alpha1.ObservedPerformance{
				ECS:             true,
				CacheBoost:      true,
				CNAMEFlattening: false,
			},
			Web3: true,
			BAV:  true,
		},
		Rewrites: []nextdnsv1alpha1.ObservedRewriteEntry{
			{Name: "app.example.com", Content: "192.168.1.1"},
		},
		BlockedTLDs: []string{"xyz", "tk"},
	}

	suggested := buildSuggestedSpec(observed)

	// Name
	assert.Equal(t, "Test Profile", suggested.Name)

	// Security: bool -> *bool
	require.NotNil(t, suggested.Security)
	assert.Equal(t, new(true), suggested.Security.AIThreatDetection)
	assert.Equal(t, new(true), suggested.Security.GoogleSafeBrowsing)
	assert.Equal(t, new(false), suggested.Security.Cryptojacking)
	assert.Equal(t, new(true), suggested.Security.DNSRebinding)
	assert.Nil(t, suggested.Security.IDNHomographs)
	assert.Nil(t, suggested.Security.Typosquatting)
	assert.Nil(t, suggested.Security.DGA)
	assert.Equal(t, new(false), suggested.Security.NRD)
	assert.Equal(t, new(false), suggested.Security.DDNS)
	assert.Equal(t, new(true), suggested.Security.Parking)
	assert.Equal(t, new(true), suggested.Security.CSAM)
	assert.Equal(t, new(true), suggested.Security.ThreatIntelligenceFeeds)

	// Privacy: bool -> *bool, blocklists/natives get Active: true
	require.NotNil(t, suggested.Privacy)
	assert.Equal(t, new(true), suggested.Privacy.DisguisedTrackers)
	assert.Equal(t, new(false), suggested.Privacy.AllowAffiliate)
	require.Equal(t, 2, len(suggested.Privacy.Blocklists))
	assert.Equal(t, "nextdns-recommended", suggested.Privacy.Blocklists[0].ID)
	assert.Equal(t, new(true), suggested.Privacy.Blocklists[0].Active)
	assert.Equal(t, "oisd", suggested.Privacy.Blocklists[1].ID)
	assert.Equal(t, new(true), suggested.Privacy.Blocklists[1].Active)
	require.Equal(t, 2, len(suggested.Privacy.Natives))
	assert.Equal(t, "apple", suggested.Privacy.Natives[0].ID)
	assert.Equal(t, new(true), suggested.Privacy.Natives[0].Active)

	// ParentalControl: bool -> *bool, categories/services preserve Active
	require.NotNil(t, suggested.ParentalControl)
	assert.Equal(t, new(true), suggested.ParentalControl.SafeSearch)
	assert.Equal(t, new(false), suggested.ParentalControl.YouTubeRestrictedMode)
	assert.Equal(t, new(true), suggested.ParentalControl.BlockBypass)
	require.Equal(t, 2, len(suggested.ParentalControl.Categories))
	assert.Equal(t, "gambling", suggested.ParentalControl.Categories[0].ID)
	assert.Equal(t, new(true), suggested.ParentalControl.Categories[0].Active)
	assert.Equal(t, new(true), suggested.ParentalControl.Categories[0].Recreation)
	assert.Equal(t, "adult", suggested.ParentalControl.Categories[1].ID)
	assert.Equal(t, new(false), suggested.ParentalControl.Categories[1].Active)
	assert.Equal(t, new(false), suggested.ParentalControl.Categories[1].Recreation)
	require.Equal(t, 1, len(suggested.ParentalControl.Services))
	assert.Equal(t, "tiktok", suggested.ParentalControl.Services[0].ID)
	assert.Equal(t, new(true), suggested.ParentalControl.Services[0].Active)

	// Denylist/Allowlist: Active preserved as *bool
	require.Equal(t, 2, len(suggested.Denylist))
	assert.Equal(t, "bad.com", suggested.Denylist[0].Domain)
	assert.Equal(t, new(true), suggested.Denylist[0].Active)
	assert.Equal(t, "worse.com", suggested.Denylist[1].Domain)
	assert.Equal(t, new(false), suggested.Denylist[1].Active)
	require.Equal(t, 1, len(suggested.Allowlist))
	assert.Equal(t, "good.com", suggested.Allowlist[0].Domain)
	assert.Equal(t, new(true), suggested.Allowlist[0].Active)

	// Settings: retention int -> string, bool -> *bool
	require.NotNil(t, suggested.Settings)
	require.NotNil(t, suggested.Settings.Logs)
	assert.Equal(t, new(true), suggested.Settings.Logs.Enabled)
	assert.Equal(t, "30d", suggested.Settings.Logs.Retention)
	assert.Equal(t, new(true), suggested.Settings.Logs.LogClientsIPs)
	assert.Equal(t, new(false), suggested.Settings.Logs.LogDomains)
	assert.Equal(t, "eu", suggested.Settings.Logs.Location)
	require.NotNil(t, suggested.Settings.BlockPage)
	assert.Equal(t, new(true), suggested.Settings.BlockPage.Enabled)
	require.NotNil(t, suggested.Settings.Performance)
	assert.Equal(t, new(true), suggested.Settings.Performance.ECS)
	assert.Equal(t, new(true), suggested.Settings.Performance.CacheBoost)
	assert.Equal(t, new(false), suggested.Settings.Performance.CNAMEFlattening)
	assert.Equal(t, new(true), suggested.Settings.Web3)
	assert.Equal(t, new(true), suggested.Settings.BAV)

	// Rewrites: ObservedRewriteEntry (Name/Content) -> RewriteEntry (From/To)
	require.Equal(t, 1, len(suggested.Rewrites))
	assert.Equal(t, "app.example.com", suggested.Rewrites[0].From)
	assert.Equal(t, "192.168.1.1", suggested.Rewrites[0].To)
	assert.Equal(t, new(true), suggested.Rewrites[0].Active)

	// BlockedTLDs
	assert.Equal(t, []string{"xyz", "tk"}, suggested.BlockedTLDs)
}

func TestBuildSuggestedSpec_NilSections(t *testing.T) {
	// nil observed returns nil
	assert.Nil(t, buildSuggestedSpec(nil))

	// minimal observed with nil sub-sections
	observed := &nextdnsv1alpha1.ObservedConfig{
		Name: "Minimal Profile",
	}

	suggested := buildSuggestedSpec(observed)

	assert.Equal(t, "Minimal Profile", suggested.Name)
	assert.Nil(t, suggested.Security)
	assert.Nil(t, suggested.Privacy)
	assert.Nil(t, suggested.ParentalControl)
	assert.Nil(t, suggested.Settings)
	assert.Empty(t, suggested.Denylist)
	assert.Empty(t, suggested.Allowlist)
	assert.Empty(t, suggested.Rewrites)
	assert.Empty(t, suggested.BlockedTLDs)
}

func TestReconcile_TransitionClearsSuggestedSpec(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-transition-clear",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeManaged,
			Name:      "Test Profile",
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			Security: &nextdnsv1alpha1.SecuritySpec{
				AIThreatDetection: new(true),
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{
			ObservedConfig: &nextdnsv1alpha1.ObservedConfig{
				Name: "Remote Profile",
			},
			SuggestedSpec: &nextdnsv1alpha1.SuggestedSpec{
				Name: "Remote Profile",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Test Profile", "abc123.dns.nextdns.io")

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-transition-clear", Namespace: "default"},
	})
	require.NoError(t, err)

	updated := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, types.NamespacedName{Name: "test-transition-clear", Namespace: "default"}, updated)
	require.NoError(t, err)

	assert.Nil(t, updated.Status.ObservedConfig, "observedConfig should be cleared after transition")
	assert.Nil(t, updated.Status.SuggestedSpec, "suggestedSpec should be cleared after transition")
}

func TestSyncWithNextDNS_FullSettings(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-full-settings",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:      "Full Settings Profile",
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			Settings: &nextdnsv1alpha1.SettingsSpec{
				Logs: &nextdnsv1alpha1.LogsSpec{
					Enabled:       new(true),
					LogClientsIPs: new(true),
					LogDomains:    new(false),
					Retention:     "30d",
					Location:      "ch",
				},
				BlockPage: &nextdnsv1alpha1.BlockPageSpec{
					Enabled: new(true),
				},
				Performance: &nextdnsv1alpha1.PerformanceSpec{
					ECS:             new(true),
					CacheBoost:      new(false),
					CNAMEFlattening: new(true),
				},
				Web3: new(true),
				BAV:  new(true),
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Full Settings Profile", "abc123.dns.nextdns.io")

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-full-settings", Namespace: "default"},
	})
	require.NoError(t, err)

	assert.True(t, mockNDS.WasMethodCalled("UpdateSettings"))

	settings := mockNDS.Settings["abc123"]
	require.NotNil(t, settings)
	assert.True(t, boolValue(settings.Web3, false))
	assert.True(t, boolValue(settings.BAV, false))
	require.NotNil(t, settings.Performance)
	assert.True(t, boolValue(settings.Performance.ECS, false))
	assert.False(t, boolValue(settings.Performance.CacheBoost, true))
	assert.True(t, boolValue(settings.Performance.CNAMEFlattening, false))
	require.NotNil(t, settings.Logs)
	require.NotNil(t, settings.Logs.Drop)
	// LogClientsIPs=true -> Drop.IP=false (inverted)
	assert.False(t, boolValue(settings.Logs.Drop.IP, true), "LogClientsIPs=true should mean Drop.IP=false")
	// LogDomains=false -> Drop.Domain=true (inverted)
	assert.True(t, boolValue(settings.Logs.Drop.Domain, false), "LogDomains=false should mean Drop.Domain=true")
	// Location should be passed through
	assert.Equal(t, sdknextdns.LogLocationCH, valueOr(settings.Logs.Location, ""), "Location should be passed through to SDK")
}

func TestSyncWithNextDNS_Rewrites(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-rewrites",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:      "Rewrites Profile",
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			Rewrites: []nextdnsv1alpha1.RewriteEntry{
				{From: "app.example.com", To: "192.168.1.1"},
				{From: "api.example.com", To: "192.168.1.2"},
				{From: "inactive.example.com", To: "10.0.0.1", Active: new(false)},
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Rewrites Profile", "abc123.dns.nextdns.io")

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-rewrites", Namespace: "default"},
	})
	require.NoError(t, err)

	assert.True(t, mockNDS.WasMethodCalled("SyncRewrites"))

	rewrites := mockNDS.Rewrites["abc123"]
	require.Equal(t, 2, len(rewrites))
}

func TestFindProfilesForSecret_WithFieldIndex(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	// Profile in "app" namespace references secret in "platform" namespace,
	// allowed by a ReferenceGrant there
	crossNsProfile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cross-ns-profile",
			Namespace: "app",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Cross NS Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name:      "shared-creds",
				Namespace: "platform",
			},
		},
	}

	// Profile in "platform" namespace with same-namespace ref
	localProfile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "local-profile",
			Namespace: "platform",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Local Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "shared-creds",
			},
		},
	}

	// Profile referencing a different secret (should NOT match)
	unrelatedProfile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "unrelated-profile",
			Namespace: "platform",
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Unrelated Profile",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "other-creds",
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(crossNsProfile, localProfile, unrelatedProfile, grant("platform", profilesFrom("app"), toSecret("shared-creds"))).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:                  fakeClient,
		Scheme:                  scheme,
		ReferenceGrantAvailable: true,
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-creds",
			Namespace: "platform",
		},
	}

	requests := reconciler.findProfilesForSecret(ctx, secret)

	// Should find cross-ns and local, but NOT unrelated
	assert.Equal(t, 2, len(requests))

	names := make(map[string]string)
	for _, req := range requests {
		names[req.Name] = req.Namespace
	}
	assert.Equal(t, "app", names["cross-ns-profile"])
	assert.Equal(t, "platform", names["local-profile"])
	_, hasUnrelated := names["unrelated-profile"]
	assert.False(t, hasUnrelated)
}

func TestReconcile_ObserveMode_SkipsUpdateWhenUnchanged(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-skip-update",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Mode:      nextdnsv1alpha1.ProfileModeObserve,
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Test Profile", "fp-abc123")
	mockNDS.Security["abc123"] = &sdknextdns.Security{
		AIThreatDetection:  new(true),
		GoogleSafeBrowsing: new(true),
	}
	mockNDS.Privacy["abc123"] = &sdknextdns.Privacy{
		DisguisedTrackers: new(true),
	}
	mockNDS.Settings["abc123"] = &sdknextdns.Settings{
		Logs:      &sdknextdns.SettingsLogs{Enabled: new(true), Retention: new(sdknextdns.Retention7d)},
		BlockPage: &sdknextdns.SettingsBlockPage{Enabled: new(true)},
	}
	mockNDS.SetupData["abc123"] = &sdknextdns.Setup{}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	nn := types.NamespacedName{Name: "test-skip-update", Namespace: "default"}
	req := ctrl.Request{NamespacedName: nn}

	// First reconcile - populates status
	_, err := reconciler.Reconcile(ctx, req)
	require.NoError(t, err)

	first := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, nn, first)
	require.NoError(t, err)
	require.NotNil(t, first.Status.LastSyncTime, "LastSyncTime should be set after first reconcile")

	// Set LastSyncTime to a known past time so we can detect if it gets overwritten
	pastTime := metav1.NewTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	first.Status.LastSyncTime = &pastTime
	err = fakeClient.Status().Update(ctx, first)
	require.NoError(t, err)

	// Second reconcile - nothing changed in API
	_, err = reconciler.Reconcile(ctx, req)
	require.NoError(t, err)

	second := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, nn, second)
	require.NoError(t, err)

	// LastSyncTime should still be the past time we set - not overwritten with Now()
	require.NotNil(t, second.Status.LastSyncTime, "LastSyncTime should still be set")
	assert.True(t, pastTime.Equal(second.Status.LastSyncTime),
		"LastSyncTime should not change when observed data is unchanged; expected %v, got %v",
		pastTime.Time, second.Status.LastSyncTime.Time)
}

func TestReconcile_ManagedMode_SkipsUpdateWhenUnchanged(t *testing.T) {
	scheme := newTestScheme()
	ctx := context.Background()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-managed-skip",
			Namespace:  "default",
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:      "Test Profile",
			ProfileID: "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
				Name: "nextdns-secret",
			},
			Security: &nextdnsv1alpha1.SecuritySpec{
				AIThreatDetection: new(true),
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nextdns-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"api-key": []byte("test-api-key"),
		},
	}

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Test Profile", "fp-abc123")

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		WithIndex(&nextdnsv1alpha1.NextDNSProfile{}, credentialsRefIndexField, credentialsRefIndexFunc).
		Build()

	reconciler := &NextDNSProfileReconciler{
		Client:     fakeClient,
		Scheme:     scheme,
		SyncPeriod: 5 * time.Minute,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			return mockNDS, nil
		},
	}

	nn := types.NamespacedName{Name: "test-managed-skip", Namespace: "default"}
	req := ctrl.Request{NamespacedName: nn}

	// First reconcile - populates status
	_, err := reconciler.Reconcile(ctx, req)
	require.NoError(t, err)

	first := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, nn, first)
	require.NoError(t, err)
	require.NotNil(t, first.Status.LastSyncTime)

	// Set LastSyncTime to a known past time to detect if it gets overwritten
	pastTime := metav1.NewTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	first.Status.LastSyncTime = &pastTime
	err = fakeClient.Status().Update(ctx, first)
	require.NoError(t, err)

	// Second reconcile - same spec, same API state
	_, err = reconciler.Reconcile(ctx, req)
	require.NoError(t, err)

	second := &nextdnsv1alpha1.NextDNSProfile{}
	err = fakeClient.Get(ctx, nn, second)
	require.NoError(t, err)

	// LastSyncTime should NOT have changed from the past time
	require.NotNil(t, second.Status.LastSyncTime, "LastSyncTime should still be set")
	assert.True(t, pastTime.Equal(second.Status.LastSyncTime),
		"LastSyncTime should not change when status is unchanged; expected %v, got %v",
		pastTime.Time, second.Status.LastSyncTime.Time)
}

func TestBuildProfileSetup(t *testing.T) {
	setup := &sdknextdns.Setup{
		IPv4:     []string{"45.90.28.198", "45.90.30.198"},
		IPv6:     []string{"2a07:a8c0::c6", "2a07:a8c1::c6"},
		DNSCrypt: "sdns://test-stamp",
		LinkedIP: &sdknextdns.SetupLinkedIP{
			Servers: []string{"45.90.28.198", "45.90.30.198"},
			IP:      "203.0.113.1",
			DDNS:    new("test.dns1.nextdns.io"),
		},
	}

	result := buildProfileSetup(setup, "abc123")

	require.NotNil(t, result)
	assert.Equal(t, []string{"45.90.28.198", "45.90.30.198"}, result.IPv4)
	assert.Equal(t, []string{"2a07:a8c0::c6", "2a07:a8c1::c6"}, result.IPv6)
	assert.Equal(t, "sdns://test-stamp", result.DNSCrypt)
	assert.Equal(t, "abc123.dns.nextdns.io", result.DoTHostname)
	assert.Equal(t, "https://dns.nextdns.io/abc123", result.DoHURL)
	require.NotNil(t, result.LinkedIP)
	assert.Equal(t, []string{"45.90.28.198", "45.90.30.198"}, result.LinkedIP.Servers)
	assert.Equal(t, "203.0.113.1", result.LinkedIP.IP)
	assert.Equal(t, "test.dns1.nextdns.io", result.LinkedIP.DDNS)
}

func TestBuildProfileSetup_NilInput(t *testing.T) {
	result := buildProfileSetup(nil, "abc123")
	assert.Nil(t, result)
}

func TestBuildProfileSetup_NoLinkedIP(t *testing.T) {
	setup := &sdknextdns.Setup{
		IPv4: []string{"45.90.28.198"},
	}

	result := buildProfileSetup(setup, "abc123")

	require.NotNil(t, result)
	assert.Equal(t, []string{"45.90.28.198"}, result.IPv4)
	assert.Nil(t, result.LinkedIP)
	assert.Equal(t, "abc123.dns.nextdns.io", result.DoTHostname)
	assert.Equal(t, "https://dns.nextdns.io/abc123", result.DoHURL)
}

// TestSyncWithNextDNS_CSAMRoute pins where csam goes: it is configured under
// spec.security but the API takes it through the settings endpoint.
func TestSyncWithNextDNS_CSAMRoute(t *testing.T) {
	tests := []struct {
		name       string
		security   *nextdnsv1alpha1.SecuritySpec
		settings   *nextdnsv1alpha1.SettingsSpec
		wantCall   bool
		wantConfig bool
		wantCSAM   *bool
	}{
		{
			name:       "security csam false, no settings",
			security:   &nextdnsv1alpha1.SecuritySpec{CSAM: new(false)},
			wantCall:   true,
			wantConfig: false,
			wantCSAM:   new(false),
		},
		{
			name:       "security without csam defaults to true, no settings",
			security:   &nextdnsv1alpha1.SecuritySpec{},
			wantCall:   true,
			wantConfig: false,
			wantCSAM:   new(true),
		},
		{
			name:       "settings only sends config and no csam",
			settings:   &nextdnsv1alpha1.SettingsSpec{},
			wantCall:   true,
			wantConfig: true,
			wantCSAM:   nil,
		},
		{
			name:     "neither section makes no settings call",
			wantCall: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := newTestScheme()
			ctx := context.Background()

			profile := &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-csam-route",
					Namespace:  "default",
					Finalizers: []string{FinalizerName},
				},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Name:      "CSAM Route",
					ProfileID: "abc123",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{
						Name: "nextdns-secret",
					},
					Security: tt.security,
					Settings: tt.settings,
				},
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nextdns-secret", Namespace: "default"},
				Data:       map[string][]byte{"api-key": []byte("test-api-key")},
			}

			mockNDS := nextdns.NewMockClient()
			mockNDS.SetProfile("abc123", "CSAM Route", "abc123.dns.nextdns.io")

			fakeClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(profile, secret).
				WithStatusSubresource(profile).
				Build()

			reconciler := &NextDNSProfileReconciler{
				Client:     fakeClient,
				Scheme:     scheme,
				SyncPeriod: 5 * time.Minute,
				ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
					return mockNDS, nil
				},
			}

			_, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: types.NamespacedName{Name: "test-csam-route", Namespace: "default"},
			})
			require.NoError(t, err)

			var last *nextdns.MockCall
			for i := range mockNDS.Calls {
				if mockNDS.Calls[i].Method == "UpdateSettings" {
					last = &mockNDS.Calls[i]
				}
			}
			if !tt.wantCall {
				assert.Nil(t, last, "UpdateSettings must not be called")
				return
			}
			require.NotNil(t, last, "UpdateSettings must be called")
			require.Len(t, last.Args, 3)

			gotConfig, ok := last.Args[1].(*nextdns.SettingsConfig)
			require.True(t, ok)
			assert.Equal(t, tt.wantConfig, gotConfig != nil, "config presence")

			gotCSAM, ok := last.Args[2].(*bool)
			require.True(t, ok)
			assert.Equal(t, tt.wantCSAM, gotCSAM)
		})
	}
}

// TestReadFullProfile_NilPointerReads pins G14: an API answer that leaves every
// optional field out must not panic the observe path.
func TestReadFullProfile_NilPointerReads(t *testing.T) {
	ctx := context.Background()

	mockNDS := nextdns.NewMockClient()
	mockNDS.SetProfile("abc123", "Nil Reads", "fp")
	mockNDS.Settings["abc123"] = &sdknextdns.Settings{Logs: &sdknextdns.SettingsLogs{Drop: &sdknextdns.SettingsLogsDrop{}}}
	mockNDS.Security["abc123"] = &sdknextdns.Security{}
	mockNDS.Privacy["abc123"] = &sdknextdns.Privacy{}

	r := &NextDNSProfileReconciler{}

	var (
		observed *nextdnsv1alpha1.ObservedConfig
		err      error
	)
	require.NotPanics(t, func() {
		observed, _, _, err = r.readFullProfile(ctx, mockNDS, "abc123")
	})
	require.NoError(t, err)

	require.NotNil(t, observed.Settings)
	require.NotNil(t, observed.Settings.Logs)
	logs := observed.Settings.Logs
	assert.True(t, logs.LogClientsIPs)
	assert.True(t, logs.LogDomains)
	assert.False(t, logs.Enabled)
	assert.Zero(t, logs.Retention)
	assert.Empty(t, logs.Location)

	sec := observed.Security
	require.NotNil(t, sec)
	assert.False(t, sec.ThreatIntelligenceFeeds)
	assert.False(t, sec.AIThreatDetection)
	assert.False(t, sec.GoogleSafeBrowsing)
	assert.False(t, sec.Cryptojacking)
	assert.False(t, sec.DNSRebinding)
	assert.False(t, sec.NRD)
	assert.False(t, sec.DDNS)
	assert.False(t, sec.Parking)
	assert.False(t, sec.CSAM)
}

// nilReadClient wraps the mock and lets one top-level getter answer (nil, nil).
type nilReadClient struct {
	*nextdns.MockClient
	nilOn string
}

func (c *nilReadClient) GetProfile(ctx context.Context, id string) (*sdknextdns.Profile, error) {
	if c.nilOn == "profile" {
		return nil, nil
	}
	return c.MockClient.GetProfile(ctx, id)
}

func (c *nilReadClient) GetSecurity(ctx context.Context, id string) (*sdknextdns.Security, error) {
	if c.nilOn == "security" {
		return nil, nil
	}
	return c.MockClient.GetSecurity(ctx, id)
}

func (c *nilReadClient) GetPrivacy(ctx context.Context, id string) (*sdknextdns.Privacy, error) {
	if c.nilOn == "privacy" {
		return nil, nil
	}
	return c.MockClient.GetPrivacy(ctx, id)
}

func (c *nilReadClient) GetParentalControl(ctx context.Context, id string) (*sdknextdns.ParentalControl, error) {
	if c.nilOn == "parental control" {
		return nil, nil
	}
	return c.MockClient.GetParentalControl(ctx, id)
}

func (c *nilReadClient) GetSettings(ctx context.Context, id string) (*sdknextdns.Settings, error) {
	if c.nilOn == "settings" {
		return nil, nil
	}
	return c.MockClient.GetSettings(ctx, id)
}

// TestReadFullProfile_NilTopLevelReads pins G14: a top-level read that answers
// (nil, nil) must surface as an error, not a nil dereference.
func TestReadFullProfile_NilTopLevelReads(t *testing.T) {
	for _, thing := range []string{"profile", "security", "privacy", "parental control", "settings"} {
		t.Run(thing, func(t *testing.T) {
			mockNDS := nextdns.NewMockClient()
			mockNDS.SetProfile("abc123", "Nil Top", "fp")
			c := &nilReadClient{MockClient: mockNDS, nilOn: thing}
			r := &NextDNSProfileReconciler{}

			var err error
			require.NotPanics(t, func() {
				_, _, _, err = r.readFullProfile(t.Context(), c, "abc123")
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "get "+thing+": empty response")
		})
	}
}

// tldFoldFixture is a managed profile whose only TLD source is a NextDNSTLDList
// with one default-active, one explicitly inactive entry.
func tldFoldFixture(t *testing.T) (*NextDNSProfileReconciler, *nextdns.MockClient, client.Client) {
	t.Helper()
	scheme := newTestScheme()

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name: "fold", Namespace: "default", Generation: 1,
			Finalizers: []string{FinalizerName},
		},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:           "Fold",
			ProfileID:      "abc123",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-secret"},
			Denylist:       []nextdnsv1alpha1.DomainEntry{{Domain: "bad.example"}},
			TLDListRefs:    []nextdnsv1alpha1.ListReference{{Name: "risky"}},
		},
	}
	tldList := &nextdnsv1alpha1.NextDNSTLDList{
		ObjectMeta: metav1.ObjectMeta{Name: "risky", Namespace: "default"},
		Spec: nextdnsv1alpha1.NextDNSTLDListSpec{TLDs: []nextdnsv1alpha1.TLDEntry{
			{TLD: "zip"},
			{TLD: "xyz", Active: new(false)},
		}},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-secret", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte("test-api-key")},
	}

	k8s := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, tldList, secret).
		WithStatusSubresource(profile).
		Build()

	mock := nextdns.NewMockClient()
	mock.SetProfile("abc123", "Fold", "fp")

	r := &NextDNSProfileReconciler{
		Client: k8s,
		Scheme: scheme,
		ClientFactory: func(string) (nextdns.ClientInterface, error) {
			return mock, nil
		},
	}
	return r, mock, k8s
}

func TestSyncWithNextDNS_TLDsFoldedIntoDenylist(t *testing.T) {
	r, mock, _ := tldFoldFixture(t)

	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "fold", Namespace: "default"}})
	require.NoError(t, err)

	var got []nextdns.DomainEntry
	for _, e := range mock.Denylists["abc123"] {
		got = append(got, nextdns.DomainEntry{Domain: e.ID, Active: *e.Active})
	}
	assert.Equal(t, []nextdns.DomainEntry{
		{Domain: "bad.example", Active: true},
		{Domain: "zip", Active: true},
		{Domain: "xyz", Active: false},
	}, got)

	for _, call := range mock.Calls {
		assert.NotContains(t, call.Method, "TLD")
	}
}

func TestReconcile_TLDCountsActiveOnly(t *testing.T) {
	r, _, k8s := tldFoldFixture(t)
	key := types.NamespacedName{Name: "fold", Namespace: "default"}

	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)

	got := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, k8s.Get(t.Context(), key, got))
	require.NotNil(t, got.Status.AggregatedCounts)
	assert.Equal(t, 1, got.Status.AggregatedCounts.BlockedTLDs)
	require.NotNil(t, got.Status.ReferencedResources)
	require.Len(t, got.Status.ReferencedResources.TLDLists, 1)
	assert.Equal(t, 1, got.Status.ReferencedResources.TLDLists[0].Count)
}

// TestReadFullProfile_TLDsAndUnsuggestableEntries pins G4/G15: single-label
// denylist entries are the observed blocked TLDs, and entries the spec cannot
// express stay out of suggestedSpec so the status write validates.
func TestReadFullProfile_TLDsAndUnsuggestableEntries(t *testing.T) {
	mock := nextdns.NewMockClient()
	mock.SetProfile("abc123", "Observe", "fp")
	mock.Denylists["abc123"] = []*sdknextdns.DenylistEntry{
		{ID: "zip", Active: new(true)},
		{ID: "bad.example", Active: new(true)},
		{ID: "xyz", Active: new(false)},
		{ID: "example.xn--p1ai", Active: new(true)},
		{ID: "under_score.example", Active: new(true)},
	}
	mock.Allowlists["abc123"] = []*sdknextdns.AllowlistEntry{
		{ID: "under_score.example", Active: new(true)},
		{ID: "ok.example", Active: new(true)},
	}

	r := &NextDNSProfileReconciler{}
	observed, _, _, err := r.readFullProfile(t.Context(), mock, "abc123")
	require.NoError(t, err)

	assert.Equal(t, []nextdnsv1alpha1.ObservedDomainEntry{
		{Domain: "zip", Active: true},
		{Domain: "bad.example", Active: true},
		{Domain: "xyz", Active: false},
		{Domain: "example.xn--p1ai", Active: true},
		{Domain: "under_score.example", Active: true},
	}, observed.Denylist)
	assert.Equal(t, []nextdnsv1alpha1.ObservedDomainEntry{
		{Domain: "under_score.example", Active: true},
		{Domain: "ok.example", Active: true},
	}, observed.Allowlist)
	assert.Equal(t, []string{"zip"}, observed.BlockedTLDs)

	suggested := buildSuggestedSpec(observed)
	assert.Equal(t, []string{"zip"}, suggested.BlockedTLDs)
	assert.Equal(t, []nextdnsv1alpha1.DomainEntry{
		{Domain: "bad.example", Active: new(true)},
		{Domain: "example.xn--p1ai", Active: new(true)},
	}, suggested.Denylist)
	assert.Equal(t, []nextdnsv1alpha1.DomainEntry{{Domain: "ok.example", Active: new(true)}}, suggested.Allowlist)
}

func TestSyncWithNextDNS_RecreationFlagsFromSpec(t *testing.T) {
	scheme := newTestScheme()
	mock := nextdns.NewMockClient()
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "rec", Namespace: "default"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name: "Rec",
			ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{
				Categories: []nextdnsv1alpha1.CategoryEntry{{ID: "gambling", Recreation: new(true)}, {ID: "porn"}},
				Services:   []nextdnsv1alpha1.ServiceEntry{{ID: "tiktok", Recreation: new(true)}, {ID: "fortnite"}},
			},
		},
		Status: nextdnsv1alpha1.NextDNSProfileStatus{ProfileID: "existing-id"},
	}
	mock.SetProfile("existing-id", "Rec", "fp")
	r := &NextDNSProfileReconciler{
		Client:        fake.NewClientBuilder().WithScheme(scheme).WithObjects(profile).Build(),
		Scheme:        scheme,
		ClientFactory: func(string) (nextdns.ClientInterface, error) { return mock, nil },
	}

	require.NoError(t, r.syncWithNextDNS(t.Context(), profile, "k", &ResolvedLists{}))

	var cfg *nextdns.ParentalControlConfig
	for _, c := range mock.Calls {
		if c.Method == "UpdateParentalControl" {
			cfg = c.Args[1].(*nextdns.ParentalControlConfig)
		}
	}
	require.NotNil(t, cfg)
	assert.Equal(t, []nextdns.ParentalControlEntry{{ID: "gambling", Recreation: true}, {ID: "porn"}}, cfg.Categories)
	assert.Equal(t, []nextdns.ParentalControlEntry{{ID: "tiktok", Recreation: true}, {ID: "fortnite"}}, cfg.Services)
	assert.Nil(t, cfg.Recreation)
}

func TestResolveCSAM(t *testing.T) {
	tests := []struct {
		name string
		spec nextdnsv1alpha1.NextDNSProfileSpec
		want *bool
	}{
		{"settings false beats security true", nextdnsv1alpha1.NextDNSProfileSpec{
			Settings: &nextdnsv1alpha1.SettingsSpec{CSAM: new(false)},
			Security: &nextdnsv1alpha1.SecuritySpec{CSAM: new(true)},
		}, new(false)},
		{"security false when settings nil", nextdnsv1alpha1.NextDNSProfileSpec{
			Settings: &nextdnsv1alpha1.SettingsSpec{},
			Security: &nextdnsv1alpha1.SecuritySpec{CSAM: new(false)},
		}, new(false)},
		{"settings true without security", nextdnsv1alpha1.NextDNSProfileSpec{
			Settings: &nextdnsv1alpha1.SettingsSpec{CSAM: new(true)},
		}, new(true)},
		{"empty settings without security", nextdnsv1alpha1.NextDNSProfileSpec{
			Settings: &nextdnsv1alpha1.SettingsSpec{},
		}, nil},
		{"neither", nextdnsv1alpha1.NextDNSProfileSpec{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolveCSAM(&tt.spec))
		})
	}
}

func TestSuggestedRecreation(t *testing.T) {
	iv := func(s, e string) *nextdnsv1alpha1.ObservedRecreationInterval {
		return &nextdnsv1alpha1.ObservedRecreationInterval{Start: s, End: e}
	}
	obs := func(tz string, t *nextdnsv1alpha1.ObservedRecreationTimes) *nextdnsv1alpha1.ObservedRecreation {
		return &nextdnsv1alpha1.ObservedRecreation{Timezone: tz, Times: t}
	}
	tests := []struct {
		name string
		in   *nextdnsv1alpha1.ObservedRecreation
		want *nextdnsv1alpha1.RecreationSpec
	}{
		{"nil", nil, nil},
		{"empty timezone", obs("", &nextdnsv1alpha1.ObservedRecreationTimes{Monday: iv("18:00:00", "20:00:00")}), nil},
		{"no times", obs("Europe/Paris", nil), nil},
		{"no days", obs("Europe/Paris", &nextdnsv1alpha1.ObservedRecreationTimes{}), nil},
		{"no seconds", obs("Europe/Paris", &nextdnsv1alpha1.ObservedRecreationTimes{Monday: iv("18:00", "20:00")}), nil},
		{"hour 24", obs("Europe/Paris", &nextdnsv1alpha1.ObservedRecreationTimes{Monday: iv("24:00:00", "20:00:00")}), nil},
		{"unknown timezone", obs("Mars/Olympus", &nextdnsv1alpha1.ObservedRecreationTimes{Monday: iv("18:00:00", "20:00:00")}), nil},
		{"end of day", obs("Europe/Paris", &nextdnsv1alpha1.ObservedRecreationTimes{Monday: iv("22:00:00", "24:00:00")}),
			&nextdnsv1alpha1.RecreationSpec{
				Timezone: "Europe/Paris",
				Times:    nextdnsv1alpha1.RecreationTimes{Monday: &nextdnsv1alpha1.RecreationInterval{Start: "22:00:00", End: "24:00:00"}},
			}},
		{"valid", obs("Europe/Paris", &nextdnsv1alpha1.ObservedRecreationTimes{
			Monday: iv("18:00:00", "20:00:00"), Saturday: iv("09:00:00", "21:30:00"),
		}), &nextdnsv1alpha1.RecreationSpec{
			Timezone: "Europe/Paris",
			Times: nextdnsv1alpha1.RecreationTimes{
				Monday:   &nextdnsv1alpha1.RecreationInterval{Start: "18:00:00", End: "20:00:00"},
				Saturday: &nextdnsv1alpha1.RecreationInterval{Start: "09:00:00", End: "21:30:00"},
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, suggestedRecreation(tt.in))
		})
	}
}

func TestReadFullProfile_NewFields(t *testing.T) {
	mock := nextdns.NewMockClient()
	mock.SetProfile("abc123", "New", "fp")
	mock.Security["abc123"] = &sdknextdns.Security{HighRiskTLDs: new(true), DNSPayloadDelivery: new(true)}
	mock.Privacy["abc123"] = &sdknextdns.Privacy{RotatingAdDomains: new(true)}
	mock.Settings["abc123"] = &sdknextdns.Settings{CSAM: new(false)}
	mock.ParentalControlServices["abc123"] = []*sdknextdns.ParentalControlServiceEntry{
		{ID: "tiktok", Active: new(true), Recreation: new(true)},
	}
	mock.ParentalControl["abc123"] = &sdknextdns.ParentalControl{Recreation: &sdknextdns.ParentalControlRecreation{
		Timezone: new("Europe/Paris"),
		Times: &sdknextdns.ParentalControlRecreationTimes{
			Monday: &sdknextdns.ParentalControlRecreationInterval{Start: new("18:00:00"), End: new("20:00:00")},
		},
	}}

	r := &NextDNSProfileReconciler{}
	observed, _, _, err := r.readFullProfile(t.Context(), mock, "abc123")
	require.NoError(t, err)

	assert.True(t, observed.Security.HighRiskTLDs)
	assert.True(t, observed.Security.DNSPayloadDelivery)
	assert.False(t, observed.Security.FastFluxNetworks)
	assert.False(t, observed.Security.CSAM)
	assert.False(t, observed.Settings.CSAM)
	assert.True(t, observed.Privacy.RotatingAdDomains)
	require.Len(t, observed.ParentalControl.Services, 1)
	assert.True(t, observed.ParentalControl.Services[0].Recreation)

	s := buildSuggestedSpec(observed)
	assert.Equal(t, new(true), s.Security.HighRiskTLDs)
	assert.Equal(t, new(false), s.Security.FastFluxNetworks)
	assert.Nil(t, s.Security.IDNHomographs)
	assert.Nil(t, s.Security.Typosquatting)
	assert.Nil(t, s.Security.DGA)
	assert.Equal(t, new(false), s.Security.CSAM)
	assert.Equal(t, new(false), s.Settings.CSAM)
	assert.Equal(t, new(true), s.Privacy.RotatingAdDomains)
	assert.Equal(t, new(true), s.ParentalControl.Services[0].Recreation)
	require.NotNil(t, s.ParentalControl.Recreation)
	assert.Equal(t, "Europe/Paris", s.ParentalControl.Recreation.Timezone)
}
