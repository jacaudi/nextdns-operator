package controller

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// referenceGrantCRDPath is the standard-channel ReferenceGrant CRD of the
// gateway-api module the operator builds against, from the module cache.
func referenceGrantCRDPath(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "sigs.k8s.io/gateway-api").Output()
	require.NoError(t, err, "locate the gateway-api module")
	path := filepath.Join(strings.TrimSpace(string(out)),
		"config", "crd", "standard", "gateway.networking.k8s.io_referencegrants.yaml")
	require.FileExists(t, path)
	return path
}

// TestEnvtest_ReferenceGrantGatesCrossNamespaceCredentials runs the profile
// controller in a manager against a real API server: an ungranted
// cross-namespace credentialsRef is refused, creating the grant lets it
// through, and deleting the grant refuses it again. The refusal requeues only
// after the sync period, and the test waits for the profile to stop changing
// before each grant change, so within the timeout only the ReferenceGrant
// watch can change the result.
func TestEnvtest_ReferenceGrantGatesCrossNamespaceCredentials(t *testing.T) {
	cfg := startEnvtestConfig(t, referenceGrantCRDPath(t))
	scheme := newTestScheme()
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)

	// The module's CRD serves ReferenceGrant at v1, which the operator reads.
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	require.NoError(t, err)
	resources, err := dc.ServerResourcesForGroupVersion("gateway.networking.k8s.io/v1")
	require.NoError(t, err)
	require.True(t, func() bool {
		for _, r := range resources.APIResources {
			if r.Kind == "ReferenceGrant" {
				return true
			}
		}
		return false
	}(), "ReferenceGrant is not served at gateway.networking.k8s.io/v1")

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 scheme,
		Client:                 ManagerClientOptions(),
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Controller:             config.Controller{SkipNameValidation: new(true)},
	})
	require.NoError(t, err)
	var clients atomic.Int32
	r := &NextDNSProfileReconciler{
		Client:                  mgr.GetClient(),
		Scheme:                  scheme,
		SyncPeriod:              time.Hour,
		ReferenceGrantAvailable: true,
		ClientFactory: func(string) (nextdns.ClientInterface, error) {
			clients.Add(1)
			return newMockNextDNSClient(), nil
		},
	}
	require.NoError(t, r.SetupWithManager(mgr))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := mgr.Start(ctx); err != nil {
			t.Errorf("manager: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	for _, ns := range []string{"app", "platform"} {
		require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	require.NoError(t, c.Create(ctx, sharedCredsSecret()))
	require.NoError(t, c.Create(ctx, crossNSProfile()))

	key := types.NamespacedName{Name: "p", Namespace: "app"}
	// settled waits until the profile has not changed for a second, so no
	// reconcile from its own status write is still on the way.
	settled := func() {
		t.Helper()
		resourceVersion := func() string {
			got := &nextdnsv1alpha1.NextDNSProfile{}
			if err := c.Get(ctx, key, got); err != nil {
				return ""
			}
			return got.ResourceVersion
		}
		require.Eventually(t, func() bool {
			before := resourceVersion()
			time.Sleep(time.Second)
			return before != "" && before == resourceVersion()
		}, 30*time.Second, 10*time.Millisecond, "the profile kept changing")
	}
	readyReason := func() string {
		got := &nextdnsv1alpha1.NextDNSProfile{}
		if err := c.Get(ctx, key, got); err != nil {
			return ""
		}
		if cond := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady); cond != nil {
			return cond.Reason
		}
		return ""
	}

	require.Eventually(t, func() bool { return readyReason() == reasonCredentialsRefNotPermitted },
		30*time.Second, 100*time.Millisecond, "an ungranted cross-namespace credentialsRef was not refused")
	settled()
	require.Zero(t, clients.Load(), "a NextDNS client was created for an ungranted credentialsRef")

	g := grant("platform", profilesFrom("app"), toSecret("shared-creds"))
	require.NoError(t, c.Create(ctx, g))
	require.Eventually(t, func() bool {
		reason := readyReason()
		return reason != "" && reason != reasonCredentialsRefNotPermitted && clients.Load() > 0
	}, 30*time.Second, 100*time.Millisecond, "creating the ReferenceGrant did not let the credentialsRef through")
	settled()

	require.NoError(t, c.Delete(ctx, g))
	require.Eventually(t, func() bool { return readyReason() == reasonCredentialsRefNotPermitted },
		30*time.Second, 100*time.Millisecond, "deleting the ReferenceGrant did not revoke the credentialsRef")
}
