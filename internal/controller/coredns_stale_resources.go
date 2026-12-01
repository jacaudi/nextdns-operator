package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// ConditionTypeProfileSwitchPending is True while resources of an earlier
// profile ID wait for the new workload to become available.
const ConditionTypeProfileSwitchPending = "ProfileSwitchPending"

// profileIDLabel names the profile ID on every CoreDNS object named after it.
const profileIDLabel = "nextdns.io/profile-id"

// serviceSelector selects this NextDNSCoreDNS's pods whatever their profile
// ID, so while the ID changes the Service routes to old and new pods alike
// and only Ready pods receive traffic.
func serviceSelector(podLabels map[string]string) map[string]string {
	sel := maps.Clone(podLabels)
	delete(sel, profileIDLabel)
	return sel
}

// workloadAvailable reports whether the workload of the current profile ID
// has rolled out: every desired pod is available.
func (r *NextDNSCoreDNSReconciler) workloadAvailable(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) (bool, error) {
	key := types.NamespacedName{Name: r.getResourceName(coreDNS, profile), Namespace: coreDNS.Namespace}
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Mode == nextdnsv1alpha1.DeploymentModeDaemonSet {
		ds := &appsv1.DaemonSet{}
		if err := r.Get(ctx, key, ds); err != nil {
			return false, client.IgnoreNotFound(err) // not in the cache yet
		}
		return daemonSetAvailable(ds), nil
	}
	d := &appsv1.Deployment{}
	if err := r.Get(ctx, key, d); err != nil {
		return false, client.IgnoreNotFound(err) // not in the cache yet
	}
	return deploymentAvailable(d), nil
}

// deploymentAvailable reports whether d has rolled out its spec and every
// desired pod is available.
func deploymentAvailable(d *appsv1.Deployment) bool {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	return rolledOut(d.Generation, d.Status.ObservedGeneration) && d.Status.AvailableReplicas >= want
}

// daemonSetAvailable reports whether ds has rolled out its spec and a pod is
// available on every node that should run one.
func daemonSetAvailable(ds *appsv1.DaemonSet) bool {
	return rolledOut(ds.Generation, ds.Status.ObservedGeneration) &&
		ds.Status.NumberAvailable >= ds.Status.DesiredNumberScheduled
}

// rolledOut reports whether the workload controller has seen the current spec.
// A DaemonSet it has never seen reports 0 of 0 pods, which must not count.
func rolledOut(generation, observed int64) bool {
	return observed > 0 && observed >= generation
}

// removeStaleProfileResources deletes the objects this NextDNSCoreDNS created
// for an earlier profile ID, once the workload of the current ID is
// available. While they wait, ProfileSwitchPending says so.
func (r *NextDNSCoreDNSReconciler) removeStaleProfileResources(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	currentID := profile.Status.ProfileID
	if currentID == "" {
		return nil // never treat everything as stale
	}
	stale, err := r.staleProfileResources(ctx, coreDNS, profile)
	if err != nil {
		return err
	}
	if len(stale) == 0 {
		meta.RemoveStatusCondition(&coreDNS.Status.Conditions, ConditionTypeProfileSwitchPending)
		return nil
	}

	logger := log.FromContext(ctx)
	available, err := r.workloadAvailable(ctx, coreDNS, profile)
	if err != nil {
		return fmt.Errorf("check workload of profile %s: %w", currentID, err)
	}
	if !available {
		oldIDs := map[string]bool{}
		for _, obj := range stale {
			oldIDs[obj.GetLabels()[profileIDLabel]] = true
		}
		r.setCondition(coreDNS, ConditionTypeProfileSwitchPending, metav1.ConditionTrue, "WaitingForNewWorkload",
			fmt.Sprintf("resources of profile %s are kept until every pod of the profile %s workload is available",
				strings.Join(slices.Sorted(maps.Keys(oldIDs)), ", "), currentID))
		logger.Info("Waiting for the new workload before removing resources of an earlier profile ID", "profileID", currentID)
		return nil
	}

	for _, obj := range stale {
		// The preconditions turn a delete based on a stale read into a conflict.
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		err := r.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground),
			client.Preconditions{UID: &uid, ResourceVersion: &rv})
		switch {
		case err == nil:
			logger.Info("Deleted resource of an earlier profile ID", "kind", fmt.Sprintf("%T", obj), "name", obj.GetName(),
				"staleProfileID", obj.GetLabels()[profileIDLabel], "profileID", currentID)
		case apierrors.IsNotFound(err), apierrors.IsConflict(err):
			// Gone already, or changed since the read (that change re-enqueues
			// the reconcile through Owns): the next reconcile looks again.
			logger.V(1).Info("Skipped deleting resource of an earlier profile ID", "name", obj.GetName(), "reason", apierrors.ReasonForError(err))
		default:
			return fmt.Errorf("delete %T %s: %w", obj, obj.GetName(), err)
		}
	}
	meta.RemoveStatusCondition(&coreDNS.Status.Conditions, ConditionTypeProfileSwitchPending)
	return nil
}

// staleProfileResources lists the objects whose labels name a profile ID of
// this instance other than the current one AND whose controller is this
// NextDNSCoreDNS, workloads first and the ConfigMap they mount last. The
// objects reconciled under the current names are never stale: a cached read
// can still show them with the old label.
func (r *NextDNSCoreDNSReconciler) staleProfileResources(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) ([]client.Object, error) {
	// "!=" alone also matches objects without the label, hence Exists.
	hasID, err := labels.NewRequirement(profileIDLabel, selection.Exists, nil)
	if err != nil {
		return nil, err
	}
	otherID, err := labels.NewRequirement(profileIDLabel, selection.NotEquals, []string{profile.Status.ProfileID})
	if err != nil {
		return nil, err
	}
	sel := labels.SelectorFromSet(serviceSelector(r.buildLabels(coreDNS, profile))).Add(*hasID, *otherID)
	resourceName := r.getResourceName(coreDNS, profile)
	// The current name of each kind; a nameOverride can equal an old
	// default name, so the skip is per kind.
	current := func(obj client.Object) bool {
		switch obj.(type) {
		case *corev1.Service:
			return obj.GetName() == r.getServiceName(coreDNS, profile)
		case *policyv1.PodDisruptionBudget:
			return obj.GetName() == pdbNameFor(resourceName)
		default:
			return obj.GetName() == resourceName
		}
	}

	var stale []client.Object
	for _, list := range []client.ObjectList{
		&appsv1.DeploymentList{}, &appsv1.DaemonSetList{}, &policyv1.PodDisruptionBudgetList{},
		&corev1.ServiceList{}, &corev1.ConfigMapList{},
	} {
		if err := r.List(ctx, list, client.InNamespace(coreDNS.Namespace), client.MatchingLabelsSelector{Selector: sel}); err != nil {
			return nil, fmt.Errorf("list stale resources: %w", err)
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if obj, ok := item.(client.Object); ok && !current(obj) && metav1.IsControlledBy(obj, coreDNS) {
				stale = append(stale, obj)
			}
		}
	}
	return stale, nil
}
