package controller

import (
	"context"
	"fmt"
	"maps"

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
			return false, err
		}
		return rolledOut(ds.Generation, ds.Status.ObservedGeneration) &&
			ds.Status.NumberAvailable >= ds.Status.DesiredNumberScheduled, nil
	}
	d := &appsv1.Deployment{}
	if err := r.Get(ctx, key, d); err != nil {
		return false, err
	}
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	return rolledOut(d.Generation, d.Status.ObservedGeneration) && d.Status.AvailableReplicas >= want, nil
}

// rolledOut reports whether the workload controller has seen the current spec.
// A DaemonSet it has never seen reports 0 of 0 pods, which must not count.
func rolledOut(generation, observed int64) bool {
	return observed > 0 && observed >= generation
}

// removeStaleProfileResources deletes the objects this NextDNSCoreDNS created
// for an earlier profile ID, once the workload of the current ID is
// available.
func (r *NextDNSCoreDNSReconciler) removeStaleProfileResources(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	currentID := profile.Status.ProfileID
	if currentID == "" {
		return nil // never treat everything as stale
	}
	stale, err := r.staleProfileResources(ctx, coreDNS, currentID)
	if err != nil || len(stale) == 0 {
		return err
	}

	logger := log.FromContext(ctx)
	available, err := r.workloadAvailable(ctx, coreDNS, profile)
	if err != nil {
		return fmt.Errorf("check workload of profile %s: %w", currentID, err)
	}
	if !available {
		logger.Info("Waiting for the new workload before removing resources of an earlier profile ID", "profileID", currentID)
		return nil
	}

	for _, obj := range stale {
		if err := r.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete %T %s: %w", obj, obj.GetName(), err)
		}
		logger.Info("Deleted resource of an earlier profile ID", "kind", fmt.Sprintf("%T", obj), "name", obj.GetName(),
			"staleProfileID", obj.GetLabels()[profileIDLabel], "profileID", currentID)
	}
	return nil
}

// staleProfileResources lists the objects whose labels name a profile ID of
// this instance other than currentID AND whose controller is this
// NextDNSCoreDNS, workloads first and the ConfigMap they mount last.
func (r *NextDNSCoreDNSReconciler) staleProfileResources(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, currentID string) ([]client.Object, error) {
	// "!=" alone also matches objects without the label, hence Exists.
	hasID, err := labels.NewRequirement(profileIDLabel, selection.Exists, nil)
	if err != nil {
		return nil, err
	}
	otherID, err := labels.NewRequirement(profileIDLabel, selection.NotEquals, []string{currentID})
	if err != nil {
		return nil, err
	}
	sel := labels.SelectorFromSet(labels.Set{
		"app.kubernetes.io/managed-by": "nextdns-operator",
		"app.kubernetes.io/instance":   coreDNS.Name,
	}).Add(*hasID, *otherID)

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
			if obj, ok := item.(client.Object); ok && metav1.IsControlledBy(obj, coreDNS) {
				stale = append(stale, obj)
			}
		}
	}
	return stale, nil
}
