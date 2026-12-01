package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// reasonCredentialsRefNotPermitted is the Ready reason (and sync-error metric
// label) for a credentialsRef that names a Secret in another namespace without
// a ReferenceGrant allowing it. It lasts until a grant or the spec changes.
const reasonCredentialsRefNotPermitted = "CredentialsRefNotPermitted"

// errCredentialsRefNotPermitted marks a refused cross-namespace credentialsRef.
// Its message is built only from the spec, never from the Secret, so it does
// not reveal whether the Secret or its key exists.
var errCredentialsRefNotPermitted = errors.New("cross-namespace credentialsRef not permitted")

// crossNamespaceCredentialsIndexField indexes profiles by the namespace of a
// credentialsRef Secret outside their own namespace, so a ReferenceGrant change
// in that namespace finds them.
const crossNamespaceCredentialsIndexField = ".spec.credentialsRef.crossNamespace" //nolint:gosec // G101: field-index key name, not a credential

func crossNamespaceCredentialsIndexFunc(obj client.Object) []string {
	profile, ok := obj.(*nextdnsv1alpha1.NextDNSProfile)
	if !ok {
		return nil
	}
	ns := profile.Spec.CredentialsRef.Namespace
	if ns == "" || ns == profile.Namespace {
		return nil
	}
	return []string{ns}
}

// checkCredentialsGrant allows a credentialsRef Secret in secretNamespace,
// outside the profile's namespace, only when a ReferenceGrant there allows
// NextDNSProfiles from the profile's namespace to that Secret. It runs before
// the Secret is read.
func (r *NextDNSProfileReconciler) checkCredentialsGrant(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile, secretNamespace, secretName string) error {
	if !r.ReferenceGrantAvailable {
		return fmt.Errorf("%w: credentialsRef names Secret %s/%s outside namespace %s, which needs a ReferenceGrant "+
			"(gateway.networking.k8s.io/v1), but that API was not detected at operator startup; "+
			"install the ReferenceGrant CRD and restart the operator",
			errCredentialsRefNotPermitted, secretNamespace, secretName, profile.Namespace)
	}

	var grants gatewayv1.ReferenceGrantList
	if err := r.List(ctx, &grants, client.InNamespace(secretNamespace)); err != nil {
		return fmt.Errorf("list ReferenceGrants in namespace %s: %w", secretNamespace, err)
	}
	if referenceGrantsAllow(grants.Items, profile.Namespace, secretName) {
		return nil
	}
	return fmt.Errorf("%w: credentialsRef names Secret %s/%s outside namespace %s; create a ReferenceGrant "+
		"(gateway.networking.k8s.io/v1) in namespace %s that allows NextDNSProfile from namespace %s to that Secret",
		errCredentialsRefNotPermitted, secretNamespace, secretName, profile.Namespace, secretNamespace, profile.Namespace)
}

// referenceGrantsAllow reports whether any grant has a from entry for
// NextDNSProfiles in fromNamespace and a to entry for core Secrets that is
// unnamed or names secretName.
func referenceGrantsAllow(grants []gatewayv1.ReferenceGrant, fromNamespace, secretName string) bool {
	fromProfiles := func(f gatewayv1.ReferenceGrantFrom) bool {
		return string(f.Group) == nextdnsv1alpha1.GroupVersion.Group &&
			f.Kind == "NextDNSProfile" && string(f.Namespace) == fromNamespace
	}
	toSecret := func(to gatewayv1.ReferenceGrantTo) bool {
		return to.Group == "" && to.Kind == "Secret" && (to.Name == nil || string(*to.Name) == secretName)
	}
	return slices.ContainsFunc(grants, func(g gatewayv1.ReferenceGrant) bool {
		return slices.ContainsFunc(g.Spec.From, fromProfiles) && slices.ContainsFunc(g.Spec.To, toSecret)
	})
}

// findProfilesForReferenceGrant enqueues the profiles whose credentialsRef
// names a Secret in the grant's namespace from another namespace, so creating,
// changing or deleting a grant takes effect at once.
func (r *NextDNSProfileReconciler) findProfilesForReferenceGrant(ctx context.Context, obj client.Object) []reconcile.Request {
	grant, ok := obj.(*gatewayv1.ReferenceGrant)
	if !ok {
		return nil
	}
	var profiles nextdnsv1alpha1.NextDNSProfileList
	if err := r.List(ctx, &profiles, client.MatchingFields{crossNamespaceCredentialsIndexField: grant.Namespace}); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list profiles for ReferenceGrant watch")
		return nil
	}
	requests := make([]reconcile.Request, 0, len(profiles.Items))
	for _, p := range profiles.Items {
		requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Name: p.Name, Namespace: p.Namespace}})
	}
	return requests
}
