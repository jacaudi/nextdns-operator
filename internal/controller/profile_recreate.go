package controller

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	sdknextdns "github.com/jacaudi/nextdns"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// ConditionTypeProfileRecreated is True once the operator has replaced a
// profile it created that was deleted outside the operator.
const ConditionTypeProfileRecreated = "ProfileRecreated"

const reasonProfileRecreating = "ProfileRecreating"

// mayRecreate reports whether syncErr allows replacing the profile: NextDNS
// answered 404, the operator created the profile (no spec.profileID, the
// same ownership rule handleDeletion uses), and it synced successfully at
// least once. The last guard stops a loop: a replacement that 404s before
// its first good sync is not replaced again.
func mayRecreate(profile *nextdnsv1alpha1.NextDNSProfile, syncErr error) bool {
	return errors.Is(syncErr, sdknextdns.ErrNotFound) &&
		profile.Spec.ProfileID == "" &&
		profile.Status.ProfileID != "" &&
		profile.Status.LastSyncTime != nil
}

// keyChangedSinceGoodSync returns why the profile must not be recreated
// under apiKey, or "" when apiKey made the last good sync. A 404 under
// another key may mean "not in this account" rather than "deleted", and the
// operator must not create a profile in another account on that guess.
func keyChangedSinceGoodSync(status *nextdnsv1alpha1.NextDNSProfileStatus, apiKey string) string {
	switch {
	case status.LastSyncKeyDigest == "":
		return "The status has no record of the API key that made the last good sync (or the installed CRD predates status.lastSyncKeyDigest: apply chart/crds), so the operator will not recreate the profile; delete and recreate the NextDNSProfile to get a new one"
	case !hmac.Equal([]byte(status.LastSyncKeyDigest), []byte(syncKeyDigest(apiKey, status.ProfileID))):
		return "The API key changed since the last good sync, so the operator will not recreate the profile: it may still exist in the old key's NextDNS account. Delete and recreate the NextDNSProfile to create one with the current key"
	}
	return ""
}

// confirmProfileGone reads the profile once more, so a stray 404 cannot mint
// a new profile. It is gone only when the read is a 404 too; any other
// failure is returned, as the error to report instead of the sync's.
func (r *NextDNSProfileReconciler) confirmProfileGone(ctx context.Context, apiKey, profileID string) (bool, error) {
	factory := r.ClientFactory
	if factory == nil {
		factory = DefaultClientFactory
	}
	ndClient, err := factory(apiKey)
	if err != nil {
		return false, fmt.Errorf("failed to create NextDNS client: %w", err)
	}
	_, err = ndClient.GetProfile(ctx, profileID)
	switch {
	case errors.Is(err, sdknextdns.ErrNotFound):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("confirm NextDNS profile %s is gone: %w", profileID, err)
	}
	return false, nil
}

// resetForRecreation clears what belongs to the deleted profile and records
// the replacement. The status write enqueues the next reconcile, which takes
// the create path; no extra requeue, which could run that create twice. Nothing
// is created here: if the status write fails, nothing has changed.
func (r *NextDNSProfileReconciler) resetForRecreation(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile) error {
	old := profile.Status.ProfileID
	message := fmt.Sprintf("NextDNS profile %s was deleted outside the operator; the operator is creating a replacement. "+
		"Devices and DoH/DoT URLs that use %s must move to the new status.profileID", old, old)
	// The condition stays True after the replacement exists, so it is worded in the past.
	record := fmt.Sprintf("Replaced NextDNS profile %s, which was deleted outside the operator. "+
		"Devices and DoH/DoT URLs that use %s must move to status.profileID", old, old)

	// appliedTLDs is bound to the old ID by its digest; the new profile starts empty.
	profile.Status.ProfileID = ""
	profile.Status.Fingerprint = ""
	profile.Status.Setup = nil
	profile.Status.AppliedTLDs = nil
	profile.Status.AppliedTLDsDigest = ""
	profile.Status.LastSyncTime = nil
	profile.Status.LastSyncKeyDigest = ""
	r.setCondition(profile, ConditionTypeProfileRecreated, metav1.ConditionTrue, "DeletedInNextDNS", record)
	r.setCondition(profile, ConditionTypeSynced, metav1.ConditionFalse, reasonProfileRecreating, message)
	r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, reasonProfileRecreating, message)
	if err := r.Status().Update(ctx, profile); err != nil {
		return fmt.Errorf("reset status to recreate profile %s: %w", old, err)
	}

	log.FromContext(ctx).Info("NextDNS profile was deleted outside the operator; creating a replacement", "oldProfileID", old)
	r.Recorder.Eventf(profile, nil, corev1.EventTypeWarning, "ProfileRecreated", "Recreate", "%s", message)
	return nil
}
