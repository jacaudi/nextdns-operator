package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/log"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/metrics"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// apiAnswer is what the fake NextDNS API sends for every request: the
// status, content type and body the real API uses for that failure.
type apiAnswer struct {
	status      int
	contentType string
	body        string
}

var (
	// NextDNS answers a bad or revoked API key with 403 and a plain-text body.
	answerForbidden = apiAnswer{http.StatusForbidden, "text/plain", "Forbidden"}
	// An unknown profile ID is a 404 with a JSON error body.
	answerNotFound = apiAnswer{http.StatusNotFound, "application/json", `{"errors":[{"code":"notFound"}]}`}
	// The SDK maps only 403 to ErrUnauthorized; a 401 stays a retried error.
	answerUnauthorized401 = apiAnswer{http.StatusUnauthorized, "text/plain", "Unauthorized"}
	// A transient outage.
	answerUnavailable = apiAnswer{http.StatusServiceUnavailable, "text/plain", "Service Unavailable"}
)

// answering returns a handler that sends a for every request.
func answering(a apiAnswer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", a.contentType)
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	})
}

const terminalTestSyncPeriod = time.Hour

// apiErrorRig runs the reconciler with the real client wrapper and SDK
// against an httptest server, so the errors are the ones the SDK builds.
type apiErrorRig struct {
	k8s client.Client
	r   *NextDNSProfileReconciler
	key types.NamespacedName
}

func newAPIErrorRig(t *testing.T, profile *nextdnsv1alpha1.NextDNSProfile, apiKey string, h http.Handler) *apiErrorRig {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nextdns-secret", Namespace: profile.Namespace},
		Data:       map[string][]byte{"api-key": []byte(apiKey)},
	}
	scheme := newTestScheme()
	k8s := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(profile, secret).
		WithStatusSubresource(profile).
		Build()
	return &apiErrorRig{
		k8s: k8s,
		r: &NextDNSProfileReconciler{
			Client:     k8s,
			Scheme:     scheme,
			SyncPeriod: terminalTestSyncPeriod,
			ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
				return nextdns.NewClient(apiKey, nextdns.WithBaseURL(srv.URL))
			},
		},
		key: types.NamespacedName{Name: profile.Name, Namespace: profile.Namespace},
	}
}

func (rig *apiErrorRig) reconcile(t *testing.T) ctrl.Result {
	t.Helper()
	res, err := rig.r.Reconcile(t.Context(), ctrl.Request{NamespacedName: rig.key})
	require.NoError(t, err)
	return res
}

func (rig *apiErrorRig) condition(t *testing.T, condType string) *metav1.Condition {
	t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, rig.k8s.Get(t.Context(), rig.key, p))
	c := apimeta.FindStatusCondition(p.Status.Conditions, condType)
	require.NotNil(t, c, "condition %s not set", condType)
	return c
}

func syncErrors(t *testing.T, p *nextdnsv1alpha1.NextDNSProfile, reason string) float64 {
	t.Helper()
	m := &dto.Metric{}
	require.NoError(t, metrics.ProfilesSyncErrorsTotal.WithLabelValues(p.Name, p.Namespace, reason).Write(m))
	return m.GetCounter().GetValue()
}

// assertSlowRequeue checks the requeue of a terminal error: the drift-sync
// period (±10% jitter), not the 60s retry of a transient error.
func assertSlowRequeue(t *testing.T, res ctrl.Result) {
	t.Helper()
	assert.GreaterOrEqual(t, res.RequeueAfter, terminalTestSyncPeriod*9/10)
	assert.LessOrEqual(t, res.RequeueAfter, terminalTestSyncPeriod*11/10)
}

func managedProfile(name string, spec nextdnsv1alpha1.NextDNSProfileSpec, statusID string) *nextdnsv1alpha1.NextDNSProfile {
	spec.Name = "Test"
	spec.CredentialsRef = nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-secret"}
	return &nextdnsv1alpha1.NextDNSProfile{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Generation: 1, Finalizers: []string{FinalizerName}},
		Spec:       spec,
		Status:     nextdnsv1alpha1.NextDNSProfileStatus{ProfileID: statusID},
	}
}

func TestReconcile_ManagedAPIErrors(t *testing.T) {
	tests := []struct {
		name        string
		answer      apiAnswer
		spec        nextdnsv1alpha1.NextDNSProfileSpec
		statusID    string
		wantReason  string
		wantMessage string // substring of the Ready message
		terminal    bool
	}{
		{
			name: "forbidden-existing", answer: answerForbidden, statusID: "abc123",
			wantReason: "Unauthorized", wantMessage: "NextDNS refused the API key", terminal: true,
		},
		{
			name: "not-found-existing", answer: answerNotFound, statusID: "abc123",
			wantReason: "ProfileNotFound", wantMessage: `NextDNS profile "abc123" does not exist`, terminal: true,
		},
		{
			name: "not-found-adopt", answer: answerNotFound, spec: nextdnsv1alpha1.NextDNSProfileSpec{ProfileID: "zzz999"},
			wantReason: "ProfileNotFound", wantMessage: `NextDNS profile "zzz999" does not exist`, terminal: true,
		},
		{
			name: "status-401-existing", answer: answerUnauthorized401, statusID: "abc123",
			wantReason: "SyncFailed", wantMessage: "Failed to sync with NextDNS API",
		},
		{
			name: "unavailable-existing", answer: answerUnavailable, statusID: "abc123",
			wantReason: "SyncFailed", wantMessage: "Failed to sync with NextDNS API",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := managedProfile("managed-"+tc.name, tc.spec, tc.statusID)
			rig := newAPIErrorRig(t, p, "test-api-key", answering(tc.answer))
			before := syncErrors(t, p, tc.wantReason)

			res := rig.reconcile(t)

			ready := rig.condition(t, ConditionTypeReady)
			assert.Equal(t, metav1.ConditionFalse, ready.Status)
			assert.Equal(t, tc.wantReason, ready.Reason)
			assert.Contains(t, ready.Message, tc.wantMessage)
			synced := rig.condition(t, ConditionTypeSynced)
			assert.Equal(t, metav1.ConditionFalse, synced.Status)
			assert.Equal(t, tc.wantReason, synced.Reason)
			assert.Equal(t, before+1, syncErrors(t, p, tc.wantReason), "sync error metric reason")
			if tc.terminal {
				assertSlowRequeue(t, res)
				assert.NotContains(t, ready.Message, "/profiles/", "the raw API error belongs in the Synced message")
			} else {
				assert.Equal(t, 60*time.Second, res.RequeueAfter)
			}
		})
	}
}

func TestReconcile_ObserveAPIErrors(t *testing.T) {
	tests := []struct {
		name        string
		answer      apiAnswer
		wantReason  string
		wantMessage string
		terminal    bool
	}{
		{name: "forbidden", answer: answerForbidden, wantReason: "Unauthorized", wantMessage: "NextDNS refused the API key", terminal: true},
		{name: "not-found", answer: answerNotFound, wantReason: "ProfileNotFound", wantMessage: `NextDNS profile "abc123" does not exist`, terminal: true},
		{name: "unavailable", answer: answerUnavailable, wantReason: "ObserveFailed", wantMessage: "failed to get profile"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{Name: "observe-" + tc.name, Namespace: "default", Finalizers: []string{FinalizerName}},
				Spec: nextdnsv1alpha1.NextDNSProfileSpec{
					Mode:           nextdnsv1alpha1.ProfileModeObserve,
					ProfileID:      "abc123",
					CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-secret"},
				},
			}
			rig := newAPIErrorRig(t, p, "test-api-key", answering(tc.answer))
			before := syncErrors(t, p, tc.wantReason)

			res := rig.reconcile(t)

			ready := rig.condition(t, ConditionTypeReady)
			assert.Equal(t, metav1.ConditionFalse, ready.Status)
			assert.Equal(t, tc.wantReason, ready.Reason)
			assert.Contains(t, ready.Message, tc.wantMessage)
			assert.Equal(t, before+1, syncErrors(t, p, tc.wantReason), "sync error metric reason")
			if tc.terminal {
				assertSlowRequeue(t, res)
				assert.Contains(t, ready.Message, "GET /profiles/abc123", "observe has no Synced condition, so Ready keeps the raw error")
			} else {
				assert.Equal(t, 60*time.Second, res.RequeueAfter)
			}
		})
	}
}

// TestReconcile_UnauthorizedRecoversOnKeyChange shows the next reconcile after
// the Secret gets a key NextDNS accepts leaves the terminal state. (There is no
// Secret watch: the next reconcile is the slow retry or another event; see
// TestRotation_SyncOffRevokedKeyRetriesHourly.)
func TestReconcile_UnauthorizedRecoversOnKeyChange(t *testing.T) {
	api, _ := newFakeNextDNS(t, `[]`, "")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "good-key" {
			answering(answerForbidden).ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
	p := managedProfile("managed-recovers", nextdnsv1alpha1.NextDNSProfileSpec{}, fakeProfileID)
	rig := newAPIErrorRig(t, p, "revoked-key", h)

	rig.reconcile(t)
	require.Equal(t, "Unauthorized", rig.condition(t, ConditionTypeReady).Reason)

	secret := &corev1.Secret{}
	require.NoError(t, rig.k8s.Get(t.Context(), types.NamespacedName{Name: "nextdns-secret", Namespace: "default"}, secret))
	secret.Data["api-key"] = []byte("good-key")
	require.NoError(t, rig.k8s.Update(t.Context(), secret))

	res := rig.reconcile(t)

	ready := rig.condition(t, ConditionTypeReady)
	assert.Equal(t, metav1.ConditionTrue, ready.Status)
	assert.Equal(t, "Synced", ready.Reason)
	assertSlowRequeue(t, res)
}

// logCapture records every log line a reconcile writes.
type logCapture struct {
	mu    sync.Mutex
	lines []string
}

func (c *logCapture) add(prefix, args string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, args)
}

func (c *logCapture) errorLines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, l := range c.lines {
		if strings.Contains(l, `"error"=`) {
			out = append(out, l)
		}
	}
	return out
}

func deletingProfile(name string) *nextdnsv1alpha1.NextDNSProfile {
	p := managedProfile(name, nextdnsv1alpha1.NextDNSProfileSpec{}, "abc123")
	p.DeletionTimestamp = new(metav1.Now())
	return p
}

// TestHandleDeletion_ProfileAlreadyGone: a 404 from DeleteProfile means the
// profile is already gone, which is what deletion wanted.
func TestHandleDeletion_ProfileAlreadyGone(t *testing.T) {
	p := deletingProfile("deleting-gone")
	rig := newAPIErrorRig(t, p, "test-api-key", answering(answerNotFound))
	logs := &logCapture{}
	ctx := log.IntoContext(t.Context(), funcr.New(logs.add, funcr.Options{}))

	res, err := rig.r.Reconcile(ctx, ctrl.Request{NamespacedName: rig.key})

	require.NoError(t, err)
	assert.Equal(t, ctrl.Result{}, res)
	err = rig.k8s.Get(t.Context(), rig.key, &nextdnsv1alpha1.NextDNSProfile{})
	assert.True(t, apierrors.IsNotFound(err), "finalizer removed, object gone: %v", err)
	assert.Empty(t, logs.errorLines(), "a profile that is already gone is not an error")
}

// TestHandleDeletion_DeleteFailureStillRemovesFinalizer pins the unchanged
// behaviour for every other DeleteProfile error: logged as an error, and the
// finalizer is removed so the object does not hang.
func TestHandleDeletion_DeleteFailureStillRemovesFinalizer(t *testing.T) {
	for name, a := range map[string]apiAnswer{"forbidden": answerForbidden, "unavailable": answerUnavailable} {
		t.Run(name, func(t *testing.T) {
			p := deletingProfile("deleting-" + name)
			rig := newAPIErrorRig(t, p, "test-api-key", answering(a))
			logs := &logCapture{}
			ctx := log.IntoContext(t.Context(), funcr.New(logs.add, funcr.Options{}))

			_, err := rig.r.Reconcile(ctx, ctrl.Request{NamespacedName: rig.key})

			require.NoError(t, err)
			err = rig.k8s.Get(t.Context(), rig.key, &nextdnsv1alpha1.NextDNSProfile{})
			assert.True(t, apierrors.IsNotFound(err), "finalizer removed, object gone: %v", err)
			assert.NotEmpty(t, logs.errorLines())
		})
	}
}

// TestReconcile_TerminalErrorRequeuesWithoutSyncPeriod: with periodic sync
// off (--sync-period=0) a terminal error still retries hourly, so a fix made
// only in the NextDNS dashboard is picked up.
func TestReconcile_TerminalErrorRequeuesWithoutSyncPeriod(t *testing.T) {
	p := managedProfile("managed-no-sync-period", nextdnsv1alpha1.NextDNSProfileSpec{}, "abc123")
	rig := newAPIErrorRig(t, p, "test-api-key", answering(answerForbidden))
	rig.r.SyncPeriod = 0

	res := rig.reconcile(t)

	require.Equal(t, "Unauthorized", rig.condition(t, ConditionTypeReady).Reason)
	assert.Equal(t, time.Hour, res.RequeueAfter)
}
