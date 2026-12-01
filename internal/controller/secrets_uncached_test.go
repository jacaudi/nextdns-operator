package controller

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// generatedClusterRole is the operator's ClusterRole as generated from the
// kubebuilder markers (the chart template is generated from the same file).
func generatedClusterRole(t *testing.T) *rbacv1.ClusterRole {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "rbac", "role.yaml"))
	require.NoError(t, err)
	role := &rbacv1.ClusterRole{}
	require.NoError(t, yaml.Unmarshal(data, role))
	return role
}

// The operator may only get Secrets: list and watch on Secrets reveal every
// Secret in the cluster to whoever holds the operator's token.
func TestGeneratedRBAC_SecretsAreGetOnly(t *testing.T) {
	var verbs []string
	for _, rule := range generatedClusterRole(t).Rules {
		if slices.Contains(rule.APIGroups, "") && slices.Contains(rule.Resources, "secrets") {
			verbs = append(verbs, rule.Verbs...)
		}
	}
	assert.Equal(t, []string{"get"}, verbs)
}

// keyRecorder is a ClientFactory that records the API keys it is given.
type keyRecorder struct {
	mu   sync.Mutex
	keys []string
}

func (k *keyRecorder) factory(apiKey string) (nextdns.ClientInterface, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys = append(k.keys, apiKey)
	return newMockNextDNSClient(), nil
}

func (k *keyRecorder) saw(apiKey string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Contains(k.keys, apiKey)
}

// TestEnvtest_RunsWithGeneratedRBAC runs the profile controller as a user
// bound only to the generated ClusterRole, with the manager's client options.
// The profile syncs (so get on Secrets is enough and no Secret informer
// starts), and a rotated key is read live at the next reconcile.
func TestEnvtest_RunsWithGeneratedRBAC(t *testing.T) {
	env := startEnvtestEnv(t, referenceGrantCRDPath(t))
	scheme := newTestScheme()
	admin, err := client.New(env.Config, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := t.Context()

	role := generatedClusterRole(t)
	role.Name = "nextdns-operator-envtest"
	require.NoError(t, admin.Create(ctx, role))
	require.NoError(t, admin.Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-operator-envtest"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role.Name},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "nextdns-operator"}},
	}))
	operator, err := env.AddUser(envtest.User{Name: "nextdns-operator"}, nil)
	require.NoError(t, err)

	mgr, err := ctrl.NewManager(operator.Config(), ctrl.Options{
		Scheme:                 scheme,
		Client:                 ManagerClientOptions(),
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Controller:             config.Controller{SkipNameValidation: new(true)},
	})
	require.NoError(t, err)
	keys := &keyRecorder{}
	r := &NextDNSProfileReconciler{
		Client:                  mgr.GetClient(),
		Scheme:                  scheme,
		SyncPeriod:              time.Hour,
		ReferenceGrantAvailable: true,
		ClientFactory:           keys.factory,
	}
	require.NoError(t, r.SetupWithManager(mgr))

	mgrCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := mgr.Start(mgrCtx); err != nil {
			t.Errorf("manager: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte("old-key")},
	}
	require.NoError(t, admin.Create(ctx, secret))
	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default"},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:           "P",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "creds"},
		},
	}
	require.NoError(t, admin.Create(ctx, profile))

	key := types.NamespacedName{Name: "p", Namespace: "default"}
	ready := func() bool {
		got := &nextdnsv1alpha1.NextDNSProfile{}
		if err := admin.Get(ctx, key, got); err != nil {
			return false
		}
		return meta.IsStatusConditionTrue(got.Status.Conditions, ConditionTypeReady)
	}
	require.Eventually(t, func() bool { return keys.saw("old-key") && ready() },
		30*time.Second, 100*time.Millisecond, "the profile did not sync with get-only Secret RBAC")

	// Wait until the profile stops changing, so no reconcile from its own
	// status write is still queued: only the annotation below can trigger the
	// next one (the 1h sync period is out of reach).
	require.Eventually(t, func() bool {
		before := &nextdnsv1alpha1.NextDNSProfile{}
		if err := admin.Get(ctx, key, before); err != nil {
			return false
		}
		time.Sleep(time.Second)
		after := &nextdnsv1alpha1.NextDNSProfile{}
		return admin.Get(ctx, key, after) == nil && before.ResourceVersion == after.ResourceVersion
	}, 30*time.Second, 10*time.Millisecond, "the profile kept changing")

	// Rotate the key, then trigger a reconcile the way an annotation edit does.
	secret.Data["api-key"] = []byte("new-key")
	require.NoError(t, admin.Update(ctx, secret))
	require.Never(t, func() bool { return keys.saw("new-key") }, 2*time.Second, 100*time.Millisecond,
		"the rotated key was used before any reconcile was triggered")
	touch := []byte(`{"metadata":{"annotations":{"test/touch":"1"}}}`)
	require.NoError(t, admin.Patch(ctx, &nextdnsv1alpha1.NextDNSProfile{ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default"}},
		client.RawPatch(types.MergePatchType, touch)))
	require.Eventually(t, func() bool { return keys.saw("new-key") },
		30*time.Second, 100*time.Millisecond, "the rotated key was not read at the next reconcile")
}

// TestRotation_SyncOffRevokedKeyRetriesHourly pins rotation with periodic sync
// off and no Secret watch: a successful sync schedules nothing; once NextDNS
// refuses the old key (403) the profile is Unauthorized and retried hourly,
// and that retry reads the Secret again and uses the new key.
func TestRotation_SyncOffRevokedKeyRetriesHourly(t *testing.T) {
	forbidden := newAPIErrorRig(t, &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "default"},
	}, "unused", answering(answerForbidden))

	profile := &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default", Finalizers: []string{FinalizerName}},
		Spec: nextdnsv1alpha1.NextDNSProfileSpec{
			Name:           "P",
			CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "creds"},
		},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "default"},
		Data:       map[string][]byte{"api-key": []byte("old-key")},
	}
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).
		WithObjects(profile, secret).WithStatusSubresource(profile).Build()

	oldKeyRevoked := false
	var keys []string
	r := &NextDNSProfileReconciler{
		Client: c, Scheme: newTestScheme(), SyncPeriod: 0,
		ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
			keys = append(keys, apiKey)
			if apiKey == "old-key" && oldKeyRevoked {
				return forbidden.r.ClientFactory(apiKey) // the real SDK against a 403 API
			}
			return newMockNextDNSClient(), nil
		},
	}
	key := types.NamespacedName{Name: "p", Namespace: "default"}
	reconcile := func() ctrl.Result {
		res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
		require.NoError(t, err)
		return res
	}
	readyReason := func() string {
		got := &nextdnsv1alpha1.NextDNSProfile{}
		require.NoError(t, c.Get(t.Context(), key, got))
		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
		require.NotNil(t, cond)
		return cond.Reason
	}

	res := reconcile()
	assert.Zero(t, res.RequeueAfter, "a successful sync must schedule nothing when sync is off")
	assert.NotEmpty(t, keys)
	for _, k := range keys {
		assert.Equal(t, "old-key", k)
	}

	// The key is rotated in NextDNS and in the Secret, but nothing reconciles
	// until the next event; meanwhile the old key is revoked.
	oldKeyRevoked = true
	res = reconcile()
	assert.Equal(t, reasonUnauthorized, readyReason())
	assert.Equal(t, time.Hour, res.RequeueAfter)

	secret.Data["api-key"] = []byte("new-key")
	require.NoError(t, c.Update(t.Context(), secret))
	res = reconcile() // the hourly retry
	assert.Equal(t, "new-key", keys[len(keys)-1], "the retry did not read the Secret again")
	assert.NotEqual(t, reasonUnauthorized, readyReason())
	assert.Zero(t, res.RequeueAfter)
}
