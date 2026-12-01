package controller

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// goneID is the NextDNS profile that was deleted in the dashboard.
const goneID = "gone99"

// goneAPI answers like NextDNS after the dashboard deleted goneID: every
// request about it is a 404. Anything else goes to the recording fake, whose
// POST /profiles creates fakeProfileID. getGone overrides the answer to
// GET /profiles/goneID, the operator's confirming read.
func goneAPI(t *testing.T, getGone http.Handler) (*fakeNextDNS, http.Handler) {
	t.Helper()
	api, _ := newFakeNextDNS(t, `[]`, "")
	return api, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/profiles/"+goneID) {
			api.ServeHTTP(w, r)
			return
		}
		if getGone != nil && r.Method == http.MethodGet && r.URL.Path == "/profiles/"+goneID {
			getGone.ServeHTTP(w, r)
			return
		}
		answering(answerNotFound).ServeHTTP(w, r)
	})
}

// syncedProfile is a managed profile that synced goneID successfully before.
func syncedProfile(name string, spec nextdnsv1alpha1.NextDNSProfileSpec) *nextdnsv1alpha1.NextDNSProfile {
	p := managedProfile(name, spec, goneID)
	p.Status.Fingerprint = "fp-" + goneID
	p.Status.LastSyncTime = &metav1.Time{Time: time.Now().Add(-time.Hour)}
	p.Status.Setup = &nextdnsv1alpha1.ProfileSetup{}
	p.Status.AppliedTLDs = []string{"tk"}
	p.Status.AppliedTLDsDigest = "digest-of-" + goneID
	p.Status.LastSyncKeyDigest = syncKeyDigest("test-api-key", goneID) // the key the rig uses
	return p
}

func newRecreateRig(t *testing.T, p *nextdnsv1alpha1.NextDNSProfile, h http.Handler) (*apiErrorRig, *events.FakeRecorder) {
	t.Helper()
	rig := newAPIErrorRig(t, p, "test-api-key", h)
	rec := events.NewFakeRecorder(10)
	rig.r.Recorder = rec
	return rig, rec
}

func (rig *apiErrorRig) profile(t *testing.T) *nextdnsv1alpha1.NextDNSProfile {
	t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{}
	require.NoError(t, rig.k8s.Get(t.Context(), rig.key, p))
	return p
}

func drain(rec *events.FakeRecorder) []string {
	var out []string
	for {
		select {
		case e := <-rec.Events:
			out = append(out, e)
		default:
			return out
		}
	}
}

func posts(api *fakeNextDNS) int {
	n := 0
	for _, r := range api.Requests() {
		if r.Method == http.MethodPost && r.Path == "/profiles" {
			n++
		}
	}
	return n
}

func TestRecreate_CreatedProfileDeletedInNextDNS(t *testing.T) {
	api, h := goneAPI(t, nil)
	spec := nextdnsv1alpha1.NextDNSProfileSpec{ConfigMapRef: &nextdnsv1alpha1.ConfigMapRef{Enabled: true}}
	rig, rec := newRecreateRig(t, syncedProfile("recreate", spec), h)

	res := rig.reconcile(t)

	assert.Equal(t, ctrl.Result{}, res, "the status write enqueues the create; a timer could run it twice")
	p := rig.profile(t)
	assert.Empty(t, p.Status.ProfileID)
	assert.Empty(t, p.Status.Fingerprint)
	assert.Nil(t, p.Status.LastSyncTime)
	assert.Nil(t, p.Status.Setup)
	assert.Nil(t, p.Status.AppliedTLDs)
	assert.Empty(t, p.Status.AppliedTLDsDigest)
	assert.Empty(t, p.Status.LastSyncKeyDigest)
	recreated := apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeProfileRecreated)
	require.NotNil(t, recreated)
	assert.Equal(t, metav1.ConditionTrue, recreated.Status)
	assert.Equal(t, "DeletedInNextDNS", recreated.Reason)
	assert.Contains(t, recreated.Message, "Replaced NextDNS profile "+goneID)
	ready := apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeReady)
	require.NotNil(t, ready)
	assert.Equal(t, "ProfileRecreating", ready.Reason)
	evs := drain(rec)
	require.Len(t, evs, 1)
	assert.True(t, strings.HasPrefix(evs[0], "Warning ProfileRecreated "), evs[0])
	assert.Contains(t, evs[0], goneID)
	assert.Zero(t, posts(api), "no create in the reconcile that resets the status")

	rig.reconcile(t)

	p = rig.profile(t)
	assert.Equal(t, fakeProfileID, p.Status.ProfileID)
	assert.Equal(t, "Synced", rig.condition(t, ConditionTypeReady).Reason)
	assert.Equal(t, syncKeyDigest("test-api-key", fakeProfileID), p.Status.LastSyncKeyDigest, "the replacement's good sync records its key")
	assert.Equal(t, 1, posts(api))
	cm := &corev1.ConfigMap{}
	require.NoError(t, rig.k8s.Get(t.Context(), types.NamespacedName{Name: "recreate-nextdns", Namespace: "default"}, cm))
	assert.Equal(t, fakeProfileID, cm.Data["NEXTDNS_PROFILE_ID"])
	assert.Equal(t, metav1.ConditionTrue, rig.condition(t, ConditionTypeProfileRecreated).Status, "the condition records the replacement")
}

// assertNotRecreated checks the #191 handling ran instead: status keeps the
// ID, no Event, no ProfileRecreated condition.
func assertNotRecreated(t *testing.T, rig *apiErrorRig, rec *events.FakeRecorder, api *fakeNextDNS, wantReason string) {
	t.Helper()
	p := rig.profile(t)
	assert.Equal(t, goneID, p.Status.ProfileID)
	assert.Nil(t, apimeta.FindStatusCondition(p.Status.Conditions, ConditionTypeProfileRecreated))
	assert.Equal(t, wantReason, rig.condition(t, ConditionTypeReady).Reason)
	assert.Empty(t, drain(rec))
	assert.Zero(t, posts(api))
}

func TestRecreate_AdoptedProfileStaysNotFound(t *testing.T) {
	api, h := goneAPI(t, nil)
	rig, rec := newRecreateRig(t, syncedProfile("adopted", nextdnsv1alpha1.NextDNSProfileSpec{ProfileID: goneID}), h)

	res := rig.reconcile(t)

	assertSlowRequeue(t, res)
	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
}

func TestRecreate_NeverSyncedProfileIsNotRecreated(t *testing.T) {
	api, h := goneAPI(t, nil)
	p := syncedProfile("never-synced", nextdnsv1alpha1.NextDNSProfileSpec{})
	p.Status.LastSyncTime = nil
	rig, rec := newRecreateRig(t, p, h)

	res := rig.reconcile(t)

	assertSlowRequeue(t, res)
	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
}

func TestRecreate_ConfirmingReadFindsTheProfile(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"` + goneID + `","name":"Test","fingerprint":"fp"}}`))
	})
	api, h := goneAPI(t, ok)
	rig, rec := newRecreateRig(t, syncedProfile("still-there", nextdnsv1alpha1.NextDNSProfileSpec{}), h)

	rig.reconcile(t)

	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
}

// TestRecreate_ConfirmingReadFails: an unknown answer is not a confirmation;
// it is retried soon like any transient error.
func TestRecreate_ConfirmingReadFails(t *testing.T) {
	api, h := goneAPI(t, answering(answerUnavailable))
	rig, rec := newRecreateRig(t, syncedProfile("unsure", nextdnsv1alpha1.NextDNSProfileSpec{}), h)

	res := rig.reconcile(t)

	assert.Equal(t, 60*time.Second, res.RequeueAfter)
	assertNotRecreated(t, rig, rec, api, "SyncFailed")
}

func TestRecreate_ObserveModeUntouched(t *testing.T) {
	api, h := goneAPI(t, nil)
	p := syncedProfile("observe", nextdnsv1alpha1.NextDNSProfileSpec{ProfileID: goneID})
	p.Spec.Mode = nextdnsv1alpha1.ProfileModeObserve
	rig, rec := newRecreateRig(t, p, h)

	rig.reconcile(t)

	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
}

// TestRecreate_NoLoop: a replacement that 404s before its first good sync is
// not replaced again.
func TestRecreate_NoLoop(t *testing.T) {
	api, _ := newFakeNextDNS(t, `[]`, "")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/profiles" {
			api.ServeHTTP(w, r)
			return
		}
		answering(answerNotFound).ServeHTTP(w, r) // the old one and the new one
	})
	rig, rec := newRecreateRig(t, syncedProfile("no-loop", nextdnsv1alpha1.NextDNSProfileSpec{}), h)

	rig.reconcile(t) // reset
	rig.reconcile(t) // create, then 404
	res := rig.reconcile(t)

	assert.Equal(t, 1, posts(api), "exactly one replacement")
	assert.Equal(t, fakeProfileID, rig.profile(t).Status.ProfileID)
	assert.Equal(t, "ProfileNotFound", rig.condition(t, ConditionTypeReady).Reason)
	assertSlowRequeue(t, res)
	assert.Len(t, drain(rec), 1)
}

// TestRecreate_OnlyOn404: a sync that fails for another reason does not even
// read the profile again.
func TestRecreate_OnlyOn404(t *testing.T) {
	api, _ := newFakeNextDNS(t, `[]`, "")
	var confirms int
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/profiles/"+goneID {
			confirms++
		}
		answering(answerUnavailable).ServeHTTP(w, r)
	})
	rig, rec := newRecreateRig(t, syncedProfile("only-404", nextdnsv1alpha1.NextDNSProfileSpec{}), h)

	rig.reconcile(t)

	assert.Zero(t, confirms, "no confirming read after a 503")
	assertNotRecreated(t, rig, rec, api, "SyncFailed")
}

// TestRecreate_StatusWriteFails: the reset is written before anything else
// happens; if the write fails, no Event and no create.
func TestRecreate_StatusWriteFails(t *testing.T) {
	api, h := goneAPI(t, nil)
	rig, rec := newRecreateRig(t, syncedProfile("write-fails", nextdnsv1alpha1.NextDNSProfileSpec{}), h)
	rig.r.Client = interceptor.NewClient(rig.k8s.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "nextdns.io", Resource: "nextdnsprofiles"}, "write-fails", nil)
		},
	})

	_, err := rig.r.Reconcile(t.Context(), ctrl.Request{NamespacedName: rig.key})

	require.Error(t, err)
	assert.Equal(t, goneID, rig.profile(t).Status.ProfileID)
	assert.Empty(t, drain(rec))
	assert.Zero(t, posts(api))
}

// TestRecreate_KeyChangedSinceLastGoodSync: a 404 under another API key may
// mean "not in this account", not "deleted"; the operator must not create a
// profile there.
func TestRecreate_KeyChangedSinceLastGoodSync(t *testing.T) {
	api, h := goneAPI(t, nil)
	p := syncedProfile("key-changed", nextdnsv1alpha1.NextDNSProfileSpec{})
	p.Status.LastSyncKeyDigest = syncKeyDigest("previous-api-key", goneID)
	rig, rec := newRecreateRig(t, p, h)

	res := rig.reconcile(t)

	assertSlowRequeue(t, res)
	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
	assert.Contains(t, rig.condition(t, ConditionTypeReady).Message, "API key changed since the last good sync")
}

// TestRecreate_NoKeyRecord: a status written before this field existed has
// no record of the key, so it cannot prove the key is the same.
func TestRecreate_NoKeyRecord(t *testing.T) {
	api, h := goneAPI(t, nil)
	p := syncedProfile("no-key-record", nextdnsv1alpha1.NextDNSProfileSpec{})
	p.Status.LastSyncKeyDigest = ""
	rig, rec := newRecreateRig(t, p, h)

	rig.reconcile(t)

	assertNotRecreated(t, rig, rec, api, "ProfileNotFound")
	assert.Contains(t, rig.condition(t, ConditionTypeReady).Message, "no record of the API key")
}

// TestSyncKeyDigest_UpdatedByGoodSyncAfterRotation: a rotated key that syncs
// successfully becomes the key recreation trusts, even when nothing else in
// the status changes.
func TestSyncKeyDigest_UpdatedByGoodSyncAfterRotation(t *testing.T) {
	api, _ := newFakeNextDNS(t, `[]`, "")
	rig := newAPIErrorRig(t, managedProfile("rotated", nextdnsv1alpha1.NextDNSProfileSpec{}, fakeProfileID), "previous-api-key", api)
	rig.reconcile(t)
	require.Equal(t, syncKeyDigest("previous-api-key", fakeProfileID), rig.profile(t).Status.LastSyncKeyDigest, "a good sync records its key")

	secret := &corev1.Secret{}
	require.NoError(t, rig.k8s.Get(t.Context(), types.NamespacedName{Name: "nextdns-secret", Namespace: "default"}, secret))
	secret.Data["api-key"] = []byte("rotated-api-key")
	require.NoError(t, rig.k8s.Update(t.Context(), secret))
	rig.reconcile(t)

	assert.Equal(t, "Synced", rig.condition(t, ConditionTypeReady).Reason)
	assert.Equal(t, syncKeyDigest("rotated-api-key", fakeProfileID), rig.profile(t).Status.LastSyncKeyDigest)
}

func TestSyncKeyDigest(t *testing.T) {
	d := syncKeyDigest("k1", "p1")
	assert.True(t, strings.HasPrefix(d, "v1:"))
	assert.NotContains(t, d, "k1", "never the key itself")
	assert.Equal(t, d, syncKeyDigest("k1", "p1"))
	assert.NotEqual(t, d, syncKeyDigest("k2", "p1"), "another key")
	assert.NotEqual(t, d, syncKeyDigest("k1", "p2"), "another profile")
	assert.NotEqual(t, keyedDigest("k1", "tag-a", "p1"), keyedDigest("k1", "tag-b", "p1"), "the domain tag separates digests")
}
