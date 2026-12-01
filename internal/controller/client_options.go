package controller

import (
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ManagerClientOptions are the manager's client options. Secrets are never
// cached: every read is a live get, so the operator needs only get on Secrets
// and never lists or watches them cluster-wide. A rotated key is read at the
// profile's next reconcile.
func ManagerClientOptions() client.Options {
	return client.Options{Cache: &client.CacheOptions{DisableFor: []client.Object{&corev1.Secret{}}}}
}
