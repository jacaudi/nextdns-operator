package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/coredns"
)

const (
	// CoreDNSFinalizerName is the finalizer used by the CoreDNS controller
	CoreDNSFinalizerName = "nextdns.io/coredns-finalizer"

	// ConditionTypeProfileResolved indicates the referenced profile is resolved
	ConditionTypeProfileResolved = "ProfileResolved"

	// ConditionTypeMultusIPWarning indicates Multus IP configuration issues
	ConditionTypeMultusIPWarning = "MultusIPWarning" //nolint:gosec // G101: condition type name, not a credential

	// ConditionTypeDeviceNameIgnored warns that deviceName has no effect with plain DNS
	ConditionTypeDeviceNameIgnored = "DeviceNameIgnored"

	// ConditionTypeGatewayReady indicates the Gateway is programmed
	ConditionTypeGatewayReady = "GatewayReady"

	// ConditionTypeTCPRouteReady indicates the TCPRoute is accepted
	ConditionTypeTCPRouteReady = "TCPRouteReady"

	// ConditionTypeUDPRouteReady indicates the UDPRoute is accepted
	ConditionTypeUDPRouteReady = "UDPRouteReady"

	// CorefileKey is the key in the ConfigMap for the Corefile
	CorefileKey = "Corefile"

	// maxResourceNameLength is the maximum length for Kubernetes resource names
	maxResourceNameLength = 63

	// defaultReplicas is the default number of CoreDNS replicas
	defaultReplicas int32 = 2
)

// NextDNSCoreDNSReconciler reconciles a NextDNSCoreDNS object
type NextDNSCoreDNSReconciler struct {
	client.Client
	Scheme              *runtime.Scheme
	SyncPeriod          time.Duration
	GatewayAPIAvailable bool
	GatewayClassName    string
}

// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnscorednses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnscorednses/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnscorednses/finalizers,verbs=update
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsprofiles,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways/status,verbs=get
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=tcproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=udproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gatewayclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=gateway.envoyproxy.io,resources=envoyproxies,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop
func (r *NextDNSCoreDNSReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) { //nolint:gocyclo // reconcile loop is a linear sequence of phases
	logger := log.FromContext(ctx)

	// Fetch the NextDNSCoreDNS instance
	coreDNS := &nextdnsv1alpha1.NextDNSCoreDNS{}
	if err := r.Get(ctx, req.NamespacedName, coreDNS); err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("NextDNSCoreDNS resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get NextDNSCoreDNS")
		return ctrl.Result{}, err
	}

	// Check if the resource is being deleted
	if !coreDNS.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, coreDNS)
	}

	// Add finalizer if not present
	if !controllerutil.ContainsFinalizer(coreDNS, CoreDNSFinalizerName) {
		logger.Info("Adding finalizer to NextDNSCoreDNS")
		controllerutil.AddFinalizer(coreDNS, CoreDNSFinalizerName)
		if err := r.Update(ctx, coreDNS); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}

	// Reject an upstream protocol the operator no longer supports (DoH). The CRD enum
	// blocks it on new writes, but a stored object, or a Helm install whose crds/ were
	// never upgraded, can still carry it. The check is an allowlist so an
	// unknown value is rejected too. Report it and leave the data plane alone.
	if coreDNS.Spec.Corefile != nil &&
		coreDNS.Spec.Corefile.Upstream != nil &&
		coreDNS.Spec.Corefile.Upstream.Primary != nextdnsv1alpha1.DNSProtocolDoT &&
		coreDNS.Spec.Corefile.Upstream.Primary != nextdnsv1alpha1.DNSProtocolDNS {
		protocol := coreDNS.Spec.Corefile.Upstream.Primary
		logger.Info("Unsupported upstream protocol; leaving existing resources untouched", "protocol", protocol)
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "UnsupportedProtocol",
			fmt.Sprintf("upstream protocol %q is not supported (use DoT or DNS): DoH was removed because CoreDNS cannot address a NextDNS profile over it; set spec.corefile.upstream.primary to DoT", protocol))
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{}, nil
	}

	// Resolve the referenced NextDNSProfile
	profile, err := r.resolveProfile(ctx, coreDNS)
	if err != nil {
		logger.Error(err, "Failed to resolve NextDNSProfile reference")
		r.setCondition(coreDNS, ConditionTypeProfileResolved, metav1.ConditionFalse, "ProfileNotFound", err.Error())
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ProfileNotResolved", "Failed to resolve profile reference")
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Check if profile is ready
	if !r.isProfileReady(profile) {
		logger.Info("Referenced NextDNSProfile is not ready", "profile", profile.Name)
		r.setCondition(coreDNS, ConditionTypeProfileResolved, metav1.ConditionFalse, "ProfileNotReady", "Referenced profile is not in Ready state")
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ProfileNotReady", "Waiting for profile to become ready")
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}

	// Profile is resolved and ready
	r.setCondition(coreDNS, ConditionTypeProfileResolved, metav1.ConditionTrue, "ProfileResolved", "Referenced profile found and ready")

	// Verify profile has a ProfileID (may be empty if first sync hasn't completed)
	if profile.Status.ProfileID == "" {
		logger.Info("Referenced NextDNSProfile has no ProfileID yet", "profile", profile.Name)
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ProfileNotReady",
			"Referenced profile does not have a ProfileID yet")
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Validate Multus configuration
	if coreDNS.Spec.Multus != nil && len(coreDNS.Spec.Multus.IPs) > 0 {
		var warnings []string

		// Validate IP formats
		var invalidIPs []string
		for _, ip := range coreDNS.Spec.Multus.IPs {
			parsed := net.ParseIP(ip)
			if parsed == nil || parsed.To4() == nil {
				invalidIPs = append(invalidIPs, ip)
				logger.Info("WARNING: invalid IPv4 address in spec.multus.ips",
					"ip", ip)
			}
		}
		if len(invalidIPs) > 0 {
			warnings = append(warnings, fmt.Sprintf("Invalid IPv4 addresses: %v", invalidIPs))
		}

		// Warn if IPs < replicas
		replicas := defaultReplicas
		if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Replicas != nil {
			replicas = *coreDNS.Spec.Deployment.Replicas
		}
		if len(coreDNS.Spec.Multus.IPs) < int(replicas) {
			logger.Info("WARNING: fewer Multus IPs than replicas; some pods may fail IPAM allocation",
				"multusIPs", len(coreDNS.Spec.Multus.IPs),
				"replicas", replicas)
			warnings = append(warnings, fmt.Sprintf("Fewer IPs (%d) than replicas (%d)", len(coreDNS.Spec.Multus.IPs), replicas))
		}

		if len(warnings) > 0 {
			r.setCondition(coreDNS, ConditionTypeMultusIPWarning, metav1.ConditionTrue, "ValidationWarning",
				strings.Join(warnings, "; "))
		} else {
			r.setCondition(coreDNS, ConditionTypeMultusIPWarning, metav1.ConditionFalse, "ValidationPassed", "All Multus IPs are valid and sufficient for replicas")
		}
	} else {
		// Clear stale warning when Multus is not configured
		r.setCondition(coreDNS, ConditionTypeMultusIPWarning, metav1.ConditionFalse, "MultusNotConfigured", "Multus is not configured")
	}

	// Warn if deviceName is used with plain DNS protocol (device identification not possible)
	if coreDNS.Spec.Corefile != nil &&
		coreDNS.Spec.Corefile.Upstream != nil &&
		coreDNS.Spec.Corefile.Upstream.Primary == nextdnsv1alpha1.DNSProtocolDNS &&
		coreDNS.Spec.Corefile.Upstream.DeviceName != "" {
		logger.Info("WARNING: deviceName is ignored with plain DNS protocol; use DoT for device identification")
		r.setCondition(coreDNS, ConditionTypeDeviceNameIgnored, metav1.ConditionTrue, "ProtocolLimitation",
			"deviceName is ignored with plain DNS protocol; use DoT for device identification")
	} else {
		// Clear stale warning when not applicable
		r.setCondition(coreDNS, ConditionTypeDeviceNameIgnored, metav1.ConditionFalse, "NotApplicable",
			"deviceName is not set or protocol supports device identification")
	}

	// Validate Gateway configuration
	if coreDNS.Spec.Gateway != nil {
		// Check mutual exclusivity with LoadBalancer
		if coreDNS.Spec.Service != nil && coreDNS.Spec.Service.Type == nextdnsv1alpha1.ServiceTypeLoadBalancer {
			logger.Info("Invalid configuration: gateway and LoadBalancer service are mutually exclusive")
			r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "InvalidConfiguration",
				"spec.gateway and spec.service.type=LoadBalancer are mutually exclusive; use one or the other")
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "InvalidConfiguration",
				"Gateway and LoadBalancer service are mutually exclusive")
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{}, nil
		}

		// Check mutual exclusivity: replicas vs parametersRef
		if coreDNS.Spec.Gateway.Replicas != nil &&
			coreDNS.Spec.Gateway.Infrastructure != nil &&
			coreDNS.Spec.Gateway.Infrastructure.ParametersRef != nil {
			logger.Info("Invalid configuration: gateway.replicas and gateway.infrastructure.parametersRef are mutually exclusive")
			r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "InvalidConfiguration",
				"spec.gateway.replicas and spec.gateway.infrastructure.parametersRef are mutually exclusive; use one or the other")
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "InvalidConfiguration",
				"Gateway replicas and parametersRef are mutually exclusive")
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{}, nil
		}

		// Check if Gateway API CRDs are available
		if !r.GatewayAPIAvailable {
			logger.Info("Gateway API CRDs not available but spec.gateway is set")
			r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "GatewayAPICRDsMissing",
				"Gateway API CRDs are not installed in the cluster; install them or remove spec.gateway")
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "GatewayAPICRDsMissing",
				"Gateway API CRDs are not available")
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{}, nil
		}

		// Validate that a GatewayClass name is resolvable
		resolvedClassName := r.GatewayClassName
		if coreDNS.Spec.Gateway.GatewayClassName != nil {
			resolvedClassName = *coreDNS.Spec.Gateway.GatewayClassName
		}
		if resolvedClassName == "" {
			logger.Info("No gatewayClassName specified and no operator default configured")
			r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "NoGatewayClassName",
				"No gatewayClassName specified in spec.gateway and no operator default configured")
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "NoGatewayClassName",
				"No gatewayClassName available")
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{}, nil
		}
	} else if r.GatewayAPIAvailable {
		// spec.gateway was removed -- clean up any orphaned gateway resources
		if err := r.cleanupGatewayResources(ctx, coreDNS); err != nil {
			logger.Error(err, "Failed to clean up gateway resources")
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}
		// Clear gateway-related conditions
		meta.RemoveStatusCondition(&coreDNS.Status.Conditions, ConditionTypeGatewayReady)
		meta.RemoveStatusCondition(&coreDNS.Status.Conditions, ConditionTypeTCPRouteReady)
		meta.RemoveStatusCondition(&coreDNS.Status.Conditions, ConditionTypeUDPRouteReady)
		coreDNS.Status.GatewayReady = false
	}

	// Store profile information in status
	coreDNS.Status.ProfileID = profile.Status.ProfileID
	coreDNS.Status.Fingerprint = profile.Status.Fingerprint

	// Reconcile the ConfigMap with Corefile
	if err := r.reconcileConfigMap(ctx, coreDNS, profile); err != nil {
		logger.Error(err, "Failed to reconcile ConfigMap")
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ConfigMapFailed", err.Error())
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Reconcile the workload (Deployment or DaemonSet)
	if err := r.reconcileWorkload(ctx, coreDNS, profile); err != nil {
		logger.Error(err, "Failed to reconcile workload")
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "WorkloadFailed", err.Error())
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Reconcile the PodDisruptionBudget (only for Deployment mode)
	if err := r.reconcilePDB(ctx, coreDNS, profile); err != nil {
		logger.Error(err, "Failed to reconcile PodDisruptionBudget")
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "PDBFailed", err.Error())
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Reconcile the Service
	if err := r.reconcileService(ctx, coreDNS, profile); err != nil {
		logger.Error(err, "Failed to reconcile Service")
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ServiceFailed", err.Error())
		coreDNS.Status.Ready = false
		if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Reconcile Gateway API resources if configured
	if coreDNS.Spec.Gateway != nil && r.GatewayAPIAvailable {
		serviceName := r.getServiceName(coreDNS, profile)

		// Reconcile proxy replicas if configured
		var proxyParametersRef *nextdnsv1alpha1.GatewayParametersReference
		if coreDNS.Spec.Gateway.Replicas != nil {
			ref, proxyErr := r.reconcileProxyReplicas(ctx, coreDNS)
			if proxyErr != nil {
				logger.Error(proxyErr, "Failed to reconcile proxy replicas")
				r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "ProxyReplicasFailed", proxyErr.Error())
				// Continue — don't block gateway reconciliation for proxy replica errors
			} else {
				proxyParametersRef = ref
			}
		}

		if err := r.reconcileGateway(ctx, coreDNS, proxyParametersRef); err != nil {
			logger.Error(err, "Failed to reconcile Gateway")
			r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionFalse, "GatewayFailed", err.Error())
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "GatewayFailed", err.Error())
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}

		if err := r.reconcileTCPRoute(ctx, coreDNS, serviceName); err != nil {
			logger.Error(err, "Failed to reconcile TCPRoute")
			r.setCondition(coreDNS, ConditionTypeTCPRouteReady, metav1.ConditionFalse, "TCPRouteFailed", err.Error())
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "TCPRouteFailed", err.Error())
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}

		if err := r.reconcileUDPRoute(ctx, coreDNS, serviceName); err != nil {
			logger.Error(err, "Failed to reconcile UDPRoute")
			r.setCondition(coreDNS, ConditionTypeUDPRouteReady, metav1.ConditionFalse, "UDPRouteFailed", err.Error())
			r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "UDPRouteFailed", err.Error())
			coreDNS.Status.Ready = false
			if updateErr := r.Status().Update(ctx, coreDNS); updateErr != nil {
				logger.Error(updateErr, "Failed to update status")
			}
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}

		r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionTrue, "GatewayReconciled", "Gateway and routes reconciled successfully")
		r.setCondition(coreDNS, ConditionTypeTCPRouteReady, metav1.ConditionTrue, "TCPRouteReconciled", "TCPRoute reconciled successfully")
		r.setCondition(coreDNS, ConditionTypeUDPRouteReady, metav1.ConditionTrue, "UDPRouteReconciled", "UDPRoute reconciled successfully")
	}

	// The new set exists; remove what an earlier profile ID left behind.
	cleanupErr := r.removeStaleProfileResources(ctx, coreDNS, profile)
	if cleanupErr != nil {
		logger.Error(cleanupErr, "Failed to remove resources of an earlier profile ID")
	}

	// Update status with current state
	if err := r.updateStatus(ctx, coreDNS, profile); err != nil {
		logger.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}
	if cleanupErr != nil {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	logger.Info("Successfully reconciled NextDNSCoreDNS",
		"profileID", coreDNS.Status.ProfileID,
		"dnsIP", coreDNS.Status.DNSIP,
		"ready", coreDNS.Status.Ready)

	// Schedule next sync with jitter
	syncInterval := CalculateSyncInterval(r.SyncPeriod)
	if syncInterval > 0 {
		logger.V(1).Info("Scheduling next sync", "interval", syncInterval)
	}

	return ctrl.Result{RequeueAfter: syncInterval}, nil
}

// handleDeletion handles the deletion of a NextDNSCoreDNS resource
func (r *NextDNSCoreDNSReconciler) handleDeletion(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	if controllerutil.ContainsFinalizer(coreDNS, CoreDNSFinalizerName) {
		logger.Info("Handling deletion of NextDNSCoreDNS")

		// Resources will be cleaned up automatically via OwnerReferences
		// Just remove the finalizer
		controllerutil.RemoveFinalizer(coreDNS, CoreDNSFinalizerName)
		if err := r.Update(ctx, coreDNS); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// reconcileProxyReplicas looks up the GatewayClass controllerName, finds
// the matching proxy strategy, and reconciles the implementation-specific
// CR. Returns the parametersRef to wire into the Gateway, or nil if the
// implementation is unsupported.
func (r *NextDNSCoreDNSReconciler) reconcileProxyReplicas(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) (*nextdnsv1alpha1.GatewayParametersReference, error) {
	logger := log.FromContext(ctx)

	// Resolve GatewayClass name
	className := r.GatewayClassName
	if coreDNS.Spec.Gateway.GatewayClassName != nil {
		className = *coreDNS.Spec.Gateway.GatewayClassName
	}

	// Look up GatewayClass to get controllerName
	gatewayClass := &gatewayv1.GatewayClass{}
	if err := r.Get(ctx, types.NamespacedName{Name: className}, gatewayClass); err != nil {
		return nil, fmt.Errorf("failed to get GatewayClass %q: %w", className, err)
	}

	controllerName := string(gatewayClass.Spec.ControllerName)
	strategy := findProxyStrategy(controllerName)
	if strategy == nil {
		logger.Info("Gateway controller does not support proxy replicas",
			"controllerName", controllerName,
			"gatewayClassName", className)
		r.setCondition(coreDNS, ConditionTypeGatewayReady, metav1.ConditionTrue, "GatewayReplicasUnsupported",
			fmt.Sprintf("spec.gateway.replicas is not supported for GatewayClass controller %q; create the implementation-specific configuration manually via spec.gateway.infrastructure.parametersRef", controllerName))
		return nil, nil
	}

	return strategy.ReconcileProxyReplicas(ctx, r.Client, r.Scheme, coreDNS, *coreDNS.Spec.Gateway.Replicas)
}

// resolveProfile fetches the referenced NextDNSProfile
func (r *NextDNSCoreDNSReconciler) resolveProfile(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) (*nextdnsv1alpha1.NextDNSProfile, error) {
	profileRef := coreDNS.Spec.ProfileRef
	ns := profileRef.Namespace
	if ns == "" {
		ns = coreDNS.Namespace
	}

	profile := &nextdnsv1alpha1.NextDNSProfile{}
	if err := r.Get(ctx, types.NamespacedName{Name: profileRef.Name, Namespace: ns}, profile); err != nil {
		return nil, fmt.Errorf("failed to get NextDNSProfile %s/%s: %w", ns, profileRef.Name, err)
	}

	return profile, nil
}

// isProfileReady checks if the profile has a Ready condition set to True
func (r *NextDNSCoreDNSReconciler) isProfileReady(profile *nextdnsv1alpha1.NextDNSProfile) bool {
	for _, cond := range profile.Status.Conditions {
		if cond.Type == ConditionTypeReady && cond.Status == metav1.ConditionTrue {
			return true
		}
	}
	return false
}

// reconcileConfigMap creates or updates the ConfigMap containing the Corefile
func (r *NextDNSCoreDNSReconciler) reconcileConfigMap(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	logger := log.FromContext(ctx)
	resourceName := r.getResourceName(coreDNS, profile)

	// Build Corefile configuration
	cfg, err := r.buildCorefileConfig(coreDNS, profile)
	if err != nil {
		return fmt.Errorf("invalid Corefile configuration: %w", err)
	}
	corefileContent, err := coredns.GenerateCorefile(cfg)
	if err != nil {
		return fmt.Errorf("invalid Corefile configuration: %w", err)
	}

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      resourceName,
			Namespace: coreDNS.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, configMap, func() error {
		// Set labels
		configMap.Labels = r.buildLabels(coreDNS, profile)

		// Set data
		configMap.Data = map[string]string{
			CorefileKey: corefileContent,
		}

		// Set owner reference
		return controllerutil.SetControllerReference(coreDNS, configMap, r.Scheme)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile ConfigMap: %w", err)
	}

	if op != controllerutil.OperationResultNone {
		logger.Info("ConfigMap reconciled", "operation", op, "name", resourceName)
	}

	return nil
}

// buildCorefileConfig builds the CorefileConfig from the CR spec
func (r *NextDNSCoreDNSReconciler) buildCorefileConfig(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) (*coredns.CorefileConfig, error) { //nolint:gocyclo // flat mapping of optional CRD plugin fields onto CorefileConfig, each branch an independent nil-check
	cfg := &coredns.CorefileConfig{
		ProfileID:       profile.Status.ProfileID,
		PrimaryProtocol: coredns.ProtocolDoT, // default
		CacheTTL:        3600,                // default
		LoggingEnabled:  false,
		MetricsEnabled:  true,
	}

	cf := coreDNS.Spec.Corefile

	// Override primary protocol if specified
	if cf != nil && cf.Upstream != nil {
		cfg.PrimaryProtocol = string(cf.Upstream.Primary)
		cfg.DeviceName = cf.Upstream.DeviceName

		if cf.Upstream.Forward != nil {
			cfg.ForwardTuning = &coredns.ForwardTuningConfig{
				Policy:        string(cf.Upstream.Forward.Policy),
				HealthCheck:   cf.Upstream.Forward.HealthCheck,
				Expire:        cf.Upstream.Forward.Expire,
				MaxConcurrent: cf.Upstream.Forward.MaxConcurrent,
				MaxFails:      cf.Upstream.Forward.MaxFails,
			}
			if err := coredns.ValidateForwardTuning(cfg.ForwardTuning); err != nil {
				return nil, err
			}
		}
	}

	// Override cache settings if specified
	if cf != nil && cf.Cache != nil {
		if cf.Cache.Enabled != nil && !*cf.Cache.Enabled {
			cfg.CacheTTL = 0
		} else if cf.Cache.SuccessTTL != nil {
			cfg.CacheTTL = *cf.Cache.SuccessTTL
		}
	}

	// Override logging settings if specified
	if cf != nil && cf.Logging != nil && cf.Logging.Enabled != nil {
		cfg.LoggingEnabled = *cf.Logging.Enabled
	}

	// Override metrics settings if specified
	if cf != nil && cf.Metrics != nil && cf.Metrics.Enabled != nil {
		cfg.MetricsEnabled = *cf.Metrics.Enabled
	}

	// Use profile-specific upstream IPs if available
	// Prefer Setup.IPv4, fall back to LinkedIP.Servers (linked-IP profiles
	// expose per-profile IPs there instead of in the top-level IPv4 field)
	if profile.Status.Setup != nil {
		cfg.UpstreamIPv4 = profile.Status.Setup.IPv4
		if len(cfg.UpstreamIPv4) == 0 && profile.Status.Setup.LinkedIP != nil {
			cfg.UpstreamIPv4 = profile.Status.Setup.LinkedIP.Servers
		}
	}

	// Add domain overrides if specified
	if cf != nil && len(cf.DomainOverrides) > 0 {
		cfg.DomainOverrides = make([]coredns.DomainOverrideConfig, len(cf.DomainOverrides))
		for i, override := range cf.DomainOverrides {
			cfg.DomainOverrides[i] = coredns.DomainOverrideConfig{
				Domain:    override.Domain,
				Upstreams: override.Upstreams,
			}
			if override.CacheTTL != nil {
				cfg.DomainOverrides[i].CacheTTL = *override.CacheTTL
			}
		}

		// Validate domain overrides (catch duplicates, empty upstreams)
		if err := coredns.ValidateDomainOverrides(cfg.DomainOverrides); err != nil {
			return nil, err
		}
	}

	// Add rewrite rules if specified
	if cf != nil && len(cf.Rewrite) > 0 {
		cfg.RewriteRules = make([]coredns.RewriteRuleConfig, len(cf.Rewrite))
		for i, r := range cf.Rewrite {
			cfg.RewriteRules[i] = coredns.RewriteRuleConfig{
				Type:        r.Type,
				Match:       r.Match,
				Replacement: r.Replacement,
				Matcher:     r.Matcher,
			}
		}
		if err := coredns.ValidateRewriteRules(cfg.RewriteRules); err != nil {
			return nil, err
		}
	}

	// Add hosts plugin if specified
	if cf != nil && cf.Hosts != nil && len(cf.Hosts.Entries) > 0 {
		hosts := &coredns.HostsPluginConfig{
			Entries: make([]coredns.HostsEntryConfig, len(cf.Hosts.Entries)),
		}
		for i, e := range cf.Hosts.Entries {
			hosts.Entries[i] = coredns.HostsEntryConfig{
				IP:        e.IP,
				Hostnames: e.Hostnames,
			}
		}
		// Default Fallthrough to true (matches kubebuilder default on the API type)
		if cf.Hosts.Fallthrough != nil {
			hosts.Fallthrough = *cf.Hosts.Fallthrough
		} else {
			hosts.Fallthrough = true
		}
		if cf.Hosts.TTL != nil {
			hosts.TTL = *cf.Hosts.TTL
		}
		if err := coredns.ValidateHostsEntries(hosts.Entries); err != nil {
			return nil, err
		}
		cfg.Hosts = hosts
	}

	// Copy health/ready/errors plugin config and metrics.port. The API
	// types default Enabled=true via kubebuilder; we mirror that here so
	// a user setting only Port does not silently disable the plugin.
	if cf != nil && cf.Health != nil {
		hpc := &coredns.HealthPluginConfig{
			Enabled:  boolDefaultTrue(cf.Health.Enabled),
			Lameduck: cf.Health.Lameduck,
		}
		if cf.Health.Port != nil {
			hpc.Port = *cf.Health.Port
		}
		cfg.Health = hpc
	}
	if cf != nil && cf.Ready != nil {
		rpc := &coredns.ReadyPluginConfig{
			Enabled: boolDefaultTrue(cf.Ready.Enabled),
		}
		if cf.Ready.Port != nil {
			rpc.Port = *cf.Ready.Port
		}
		cfg.Ready = rpc
	}
	if cf != nil && cf.Errors != nil {
		epc := &coredns.ErrorsPluginConfig{
			Enabled: boolDefaultTrue(cf.Errors.Enabled),
		}
		for _, c := range cf.Errors.Consolidate {
			epc.Consolidate = append(epc.Consolidate, coredns.ConsolidateRuleConfig{
				Interval: c.Interval,
				Pattern:  c.Pattern,
			})
		}
		cfg.Errors = epc
	}
	if cf != nil && cf.Metrics != nil && cf.Metrics.Port != nil {
		cfg.MetricsPort = *cf.Metrics.Port
	}

	// Validate plugin config (port ranges, collisions, duration parsing).
	if err := coredns.ValidatePluginConfig(cfg.Health, cfg.Ready, cfg.Errors, cfg.MetricsPort); err != nil {
		return nil, err
	}

	return cfg, nil
}

// boolDefaultTrue returns *p if p is non-nil, otherwise true. Used to
// mirror kubebuilder `default=true` semantics for pointer-to-bool API
// fields that control plugin enablement.
func boolDefaultTrue(p *bool) bool {
	return p == nil || *p
}

// defaultLivenessProbePort and defaultReadinessProbePort mirror the
// defaults on the corresponding CoreDNS plugin API types and the
// pre-feature hardcoded probe ports.
const (
	defaultLivenessProbePort  int32 = 8080
	defaultReadinessProbePort int32 = 8181
)

// healthPluginEnabled reports whether the health plugin is enabled for
// the given CoreDNS CR. Returns true by default (matching the kubebuilder
// default on CoreDNSHealthConfig.Enabled).
func healthPluginEnabled(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) bool {
	if cf := coreDNS.Spec.Corefile; cf != nil && cf.Health != nil {
		return boolDefaultTrue(cf.Health.Enabled)
	}
	return true
}

// readyPluginEnabled reports whether the ready plugin is enabled for
// the given CoreDNS CR. Returns true by default.
func readyPluginEnabled(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) bool {
	if cf := coreDNS.Spec.Corefile; cf != nil && cf.Ready != nil {
		return boolDefaultTrue(cf.Ready.Enabled)
	}
	return true
}

// livenessProbePort returns the TCP port the deployment's liveness probe
// should target. This must match the health plugin port (see
// spec.corefile.health.port) or the default 8080.
func livenessProbePort(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) int32 {
	if cf := coreDNS.Spec.Corefile; cf != nil && cf.Health != nil && cf.Health.Port != nil {
		return *cf.Health.Port
	}
	return defaultLivenessProbePort
}

// readinessProbePort returns the TCP port the deployment's readiness
// probe should target. This must match the ready plugin port (see
// spec.corefile.ready.port) or the default 8181.
func readinessProbePort(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) int32 {
	if cf := coreDNS.Spec.Corefile; cf != nil && cf.Ready != nil && cf.Ready.Port != nil {
		return *cf.Ready.Port
	}
	return defaultReadinessProbePort
}

// reconcileWorkload dispatches to Deployment or DaemonSet reconciliation based on mode
func (r *NextDNSCoreDNSReconciler) reconcileWorkload(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	mode := nextdnsv1alpha1.DeploymentModeDeployment // default
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Mode != "" {
		mode = coreDNS.Spec.Deployment.Mode
	}

	switch mode {
	case nextdnsv1alpha1.DeploymentModeDaemonSet:
		// Clean up any existing Deployment before creating DaemonSet
		if err := r.cleanupDeployment(ctx, coreDNS, profile); err != nil {
			return err
		}
		return r.reconcileDaemonSet(ctx, coreDNS, profile)
	default:
		// Clean up any existing DaemonSet before creating Deployment
		if err := r.cleanupDaemonSet(ctx, coreDNS, profile); err != nil {
			return err
		}
		return r.reconcileDeployment(ctx, coreDNS, profile)
	}
}

// reconcilePDB creates, updates, or cleans up the PodDisruptionBudget for CoreDNS HA deployments
func (r *NextDNSCoreDNSReconciler) reconcilePDB(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	logger := log.FromContext(ctx)
	resourceName := r.getResourceName(coreDNS, profile)
	pdbName := pdbNameFor(resourceName)

	// Determine if PDB should exist
	shouldExist := coreDNS.Spec.Deployment != nil &&
		coreDNS.Spec.Deployment.PodDisruptionBudget != nil &&
		coreDNS.Spec.Deployment.Mode != nextdnsv1alpha1.DeploymentModeDaemonSet

	if !shouldExist {
		// Clean up any existing PDB
		existing := &policyv1.PodDisruptionBudget{}
		err := r.Get(ctx, types.NamespacedName{Name: pdbName, Namespace: coreDNS.Namespace}, existing)
		if err == nil {
			logger.Info("Cleaning up stale PodDisruptionBudget", "name", pdbName)
			return r.Delete(ctx, existing)
		}
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	labels := r.buildLabels(coreDNS, profile)
	pdbConfig := coreDNS.Spec.Deployment.PodDisruptionBudget

	pdb := &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pdbName,
			Namespace: coreDNS.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, pdb, func() error {
		pdb.Labels = labels
		pdb.Spec.Selector = &metav1.LabelSelector{
			MatchLabels: labels,
		}

		// Set MinAvailable or MaxUnavailable (mutually exclusive)
		switch {
		case pdbConfig.MinAvailable != nil:
			pdb.Spec.MinAvailable = pdbConfig.MinAvailable
			pdb.Spec.MaxUnavailable = nil
		case pdbConfig.MaxUnavailable != nil:
			pdb.Spec.MaxUnavailable = pdbConfig.MaxUnavailable
			pdb.Spec.MinAvailable = nil
		default:
			// Default to maxUnavailable: 1 if neither is specified
			defaultMaxUnavailable := intstr.FromInt32(1)
			pdb.Spec.MaxUnavailable = &defaultMaxUnavailable
			pdb.Spec.MinAvailable = nil
		}

		return controllerutil.SetControllerReference(coreDNS, pdb, r.Scheme)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile PodDisruptionBudget: %w", err)
	}

	if op != controllerutil.OperationResultNone {
		logger.Info("PodDisruptionBudget reconciled", "operation", op, "name", pdbName)
	}

	return nil
}

// pdbNameFor is the PodDisruptionBudget name for a workload name.
func pdbNameFor(resourceName string) string { return resourceName + "-pdb" }

// cleanupDeployment removes any existing Deployment when switching to DaemonSet mode
func (r *NextDNSCoreDNSReconciler) cleanupDeployment(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	resourceName := r.getResourceName(coreDNS, profile)
	deployment := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Name: resourceName, Namespace: coreDNS.Namespace}, deployment)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.Delete(ctx, deployment)
}

// cleanupDaemonSet removes any existing DaemonSet when switching to Deployment mode
func (r *NextDNSCoreDNSReconciler) cleanupDaemonSet(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	resourceName := r.getResourceName(coreDNS, profile)
	daemonSet := &appsv1.DaemonSet{}
	err := r.Get(ctx, types.NamespacedName{Name: resourceName, Namespace: coreDNS.Namespace}, daemonSet)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.Delete(ctx, daemonSet)
}

// reconcileDeployment creates or updates the CoreDNS Deployment
func (r *NextDNSCoreDNSReconciler) reconcileDeployment(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	logger := log.FromContext(ctx)

	resourceName := r.getResourceName(coreDNS, profile)
	labels := r.buildLabels(coreDNS, profile)

	// Determine replicas
	replicas := defaultReplicas
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Replicas != nil {
		replicas = *coreDNS.Spec.Deployment.Replicas
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      resourceName,
			Namespace: coreDNS.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, deployment, func() error {
		deployment.Labels = labels
		deployment.Spec = appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: r.buildPodAnnotations(ctx, coreDNS),
				},
				Spec: r.buildPodSpec(coreDNS, resourceName),
			},
		}

		return controllerutil.SetControllerReference(coreDNS, deployment, r.Scheme)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile Deployment: %w", err)
	}

	if op != controllerutil.OperationResultNone {
		logger.Info("Deployment reconciled", "operation", op, "name", resourceName)
	}

	return nil
}

// reconcileDaemonSet creates or updates the CoreDNS DaemonSet
func (r *NextDNSCoreDNSReconciler) reconcileDaemonSet(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	logger := log.FromContext(ctx)

	resourceName := r.getResourceName(coreDNS, profile)
	labels := r.buildLabels(coreDNS, profile)

	daemonSet := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      resourceName,
			Namespace: coreDNS.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, daemonSet, func() error {
		daemonSet.Labels = labels
		daemonSet.Spec = appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: r.buildPodAnnotations(ctx, coreDNS),
				},
				Spec: r.buildPodSpec(coreDNS, resourceName),
			},
		}

		return controllerutil.SetControllerReference(coreDNS, daemonSet, r.Scheme)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile DaemonSet: %w", err)
	}

	if op != controllerutil.OperationResultNone {
		logger.Info("DaemonSet reconciled", "operation", op, "name", resourceName)
	}

	return nil
}

// buildPodSpec builds the pod spec for CoreDNS containers
func (r *NextDNSCoreDNSReconciler) buildPodSpec(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, configMapName string) corev1.PodSpec {
	// Determine image
	image := coredns.DefaultCoreDNSImage
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Image != "" {
		image = coreDNS.Spec.Deployment.Image
	}

	// Build security context
	allowPrivilegeEscalation := false
	readOnlyRootFilesystem := true
	runAsNonRoot := true
	runAsUser := int64(65534) // nobody user

	podSpec := corev1.PodSpec{
		// ServiceAccountName is intentionally left empty to use the namespace default
		// ServiceAccount. The controller does not create a dedicated ServiceAccount,
		// so hardcoding one would cause pods to fail scheduling. Users can configure
		// a dedicated ServiceAccount via pod security policies if needed.
		Containers: []corev1.Container{
			{
				Name:  "coredns",
				Image: image,
				Args:  []string{"-conf", "/etc/coredns/Corefile"},
				Ports: []corev1.ContainerPort{
					{
						Name:          "dns",
						ContainerPort: 53,
						Protocol:      corev1.ProtocolUDP,
					},
					{
						Name:          "dns-tcp",
						ContainerPort: 53,
						Protocol:      corev1.ProtocolTCP,
					},
					{
						Name:          "metrics",
						ContainerPort: 9153,
						Protocol:      corev1.ProtocolTCP,
					},
				},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &allowPrivilegeEscalation,
					ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
					Capabilities: &corev1.Capabilities{
						Add:  []corev1.Capability{"NET_BIND_SERVICE"},
						Drop: []corev1.Capability{"ALL"},
					},
				},
				VolumeMounts: []corev1.VolumeMount{
					{
						Name:      "config-volume",
						MountPath: "/etc/coredns",
						ReadOnly:  true,
					},
				},
			},
		},
		Volumes: []corev1.Volume{
			{
				Name: "config-volume",
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: configMapName,
						},
						Items: []corev1.KeyToPath{
							{
								Key:  CorefileKey,
								Path: "Corefile",
							},
						},
					},
				},
			},
		},
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot: &runAsNonRoot,
			RunAsUser:    &runAsUser,
		},
	}

	// Attach liveness / readiness probes conditionally. When the
	// corresponding CoreDNS plugin is disabled via spec.corefile the
	// probe is omitted entirely — a probe pointing at a disabled
	// endpoint would crash-loop the pod. When the plugin is enabled
	// the probe port MUST match the configured health.port / ready.port
	// (see livenessProbePort / readinessProbePort).
	if healthPluginEnabled(coreDNS) {
		podSpec.Containers[0].LivenessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path:   "/health",
					Port:   intstr.FromInt(int(livenessProbePort(coreDNS))),
					Scheme: corev1.URISchemeHTTP,
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       10,
			TimeoutSeconds:      5,
			SuccessThreshold:    1,
			FailureThreshold:    3,
		}
	}
	if readyPluginEnabled(coreDNS) {
		podSpec.Containers[0].ReadinessProbe = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path:   "/ready",
					Port:   intstr.FromInt(int(readinessProbePort(coreDNS))),
					Scheme: corev1.URISchemeHTTP,
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       10,
			TimeoutSeconds:      5,
			SuccessThreshold:    1,
			FailureThreshold:    3,
		}
	}

	// Apply deployment-specific settings
	if coreDNS.Spec.Deployment != nil {
		if coreDNS.Spec.Deployment.NodeSelector != nil {
			podSpec.NodeSelector = coreDNS.Spec.Deployment.NodeSelector
		}
		if coreDNS.Spec.Deployment.Affinity != nil {
			podSpec.Affinity = coreDNS.Spec.Deployment.Affinity
		}
		if coreDNS.Spec.Deployment.Tolerations != nil {
			podSpec.Tolerations = coreDNS.Spec.Deployment.Tolerations
		}
		if coreDNS.Spec.Deployment.Resources != nil {
			podSpec.Containers[0].Resources = *coreDNS.Spec.Deployment.Resources
		}
	}

	return podSpec
}

// reconcileService creates or updates the CoreDNS Service
func (r *NextDNSCoreDNSReconciler) reconcileService(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error {
	logger := log.FromContext(ctx)

	serviceName := r.getServiceName(coreDNS, profile)
	labels := r.buildLabels(coreDNS, profile)

	// Determine service type
	serviceType := corev1.ServiceTypeClusterIP // default
	if coreDNS.Spec.Gateway == nil && coreDNS.Spec.Service != nil && coreDNS.Spec.Service.Type != "" {
		if coreDNS.Spec.Service.Type == nextdnsv1alpha1.ServiceTypeLoadBalancer {
			serviceType = corev1.ServiceTypeLoadBalancer
		}
	}

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      serviceName,
			Namespace: coreDNS.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, service, func() error {
		service.Labels = labels

		// Apply additional annotations if specified
		if coreDNS.Spec.Service != nil && coreDNS.Spec.Service.Annotations != nil {
			if service.Annotations == nil {
				service.Annotations = make(map[string]string)
			}
			maps.Copy(service.Annotations, coreDNS.Spec.Service.Annotations)
		}

		service.Spec = corev1.ServiceSpec{
			Type:     serviceType,
			Selector: serviceSelector(labels),
			Ports: []corev1.ServicePort{
				{
					Name:       "dns",
					Port:       53,
					TargetPort: intstr.FromInt(53),
					Protocol:   corev1.ProtocolUDP,
				},
				{
					Name:       "dns-tcp",
					Port:       53,
					TargetPort: intstr.FromInt(53),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "metrics",
					Port:       9153,
					TargetPort: intstr.FromInt(9153),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		}

		// Apply LoadBalancer IP if specified.
		// NOTE: service.Spec.LoadBalancerIP is deprecated since Kubernetes v1.24
		// but is still honored by most cloud providers. We continue to set it for
		// backward compatibility.
		if coreDNS.Spec.Gateway == nil && serviceType == corev1.ServiceTypeLoadBalancer && coreDNS.Spec.Service != nil && coreDNS.Spec.Service.LoadBalancerIP != "" { //nolint:staticcheck // SA1019: the operator must keep honoring the deprecated field until it is removed
			service.Spec.LoadBalancerIP = coreDNS.Spec.Service.LoadBalancerIP //nolint:staticcheck // SA1019: same — copying the deprecated field through to the Service
		}

		return controllerutil.SetControllerReference(coreDNS, service, r.Scheme)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile Service: %w", err)
	}

	if op != controllerutil.OperationResultNone {
		logger.Info("Service reconciled", "operation", op, "name", serviceName)
	}

	return nil
}

// buildLabels returns standard Kubernetes labels for the CoreDNS resources
func (r *NextDNSCoreDNSReconciler) buildLabels(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "coredns",
		"app.kubernetes.io/instance":   coreDNS.Name,
		"app.kubernetes.io/component":  "dns",
		"app.kubernetes.io/managed-by": "nextdns-operator",
		profileIDLabel:                 profile.Status.ProfileID,
	}
}

// buildPodAnnotations returns annotations for CoreDNS pods
func (r *NextDNSCoreDNSReconciler) buildPodAnnotations(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) map[string]string {
	var annotations map[string]string

	// Copy user-specified podAnnotations
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.PodAnnotations != nil {
		annotations = make(map[string]string, len(coreDNS.Spec.Deployment.PodAnnotations))
		maps.Copy(annotations, coreDNS.Spec.Deployment.PodAnnotations)
	}

	// Generate Multus annotation if configured (takes precedence over manual podAnnotations)
	if coreDNS.Spec.Multus != nil {
		if annotations == nil {
			annotations = make(map[string]string)
		}
		const multusAnnotationKey = "k8s.v1.cni.cncf.io/networks"
		if _, exists := annotations[multusAnnotationKey]; exists {
			logger := log.FromContext(ctx)
			logger.Info("WARNING: spec.deployment.podAnnotations contains k8s.v1.cni.cncf.io/networks which conflicts with spec.multus; operator-managed value takes precedence")
		}
		annotations[multusAnnotationKey] = r.buildMultusAnnotation(coreDNS.Spec.Multus, coreDNS.Namespace)
	}

	return annotations
}

// multusNetworkEntry represents a single entry in the Multus network annotation JSON array.
type multusNetworkEntry struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"`
	IPs       []string `json:"ips,omitempty"`
}

// buildMultusAnnotation generates the Multus network annotation JSON value
func (r *NextDNSCoreDNSReconciler) buildMultusAnnotation(multus *nextdnsv1alpha1.MultusConfig, crNamespace string) string {
	ns := multus.Namespace
	if ns == "" {
		ns = crNamespace
	}

	entry := multusNetworkEntry{
		Name:      multus.NetworkAttachmentDefinition,
		Namespace: ns,
		IPs:       multus.IPs,
	}

	data, err := json.Marshal([]multusNetworkEntry{entry})
	if err != nil {
		// Should never happen with simple string fields, but log defensively
		return fmt.Sprintf(`[{"name":%q,"namespace":%q}]`, multus.NetworkAttachmentDefinition, ns)
	}
	return string(data)
}

// multusNetworkStatus represents one entry in the k8s.v1.cni.cncf.io/network-status annotation
type multusNetworkStatus struct {
	Name      string   `json:"name"`
	Interface string   `json:"interface"`
	IPs       []string `json:"ips"`
}

// extractMultusIPs reads Multus-assigned IPs from pod annotations
func (r *NextDNSCoreDNSReconciler) extractMultusIPs(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS) []string {
	logger := log.FromContext(ctx)

	podList := &corev1.PodList{}
	labels := map[string]string{
		"app.kubernetes.io/name":     "coredns",
		"app.kubernetes.io/instance": coreDNS.Name,
	}
	if err := r.List(ctx, podList, client.InNamespace(coreDNS.Namespace), client.MatchingLabels(labels)); err != nil {
		logger.Error(err, "Failed to list pods for Multus IP extraction")
		return nil
	}

	seen := make(map[string]bool)
	var multusIPs []string
	for _, pod := range podList.Items {
		networkStatusAnnotation, ok := pod.Annotations["k8s.v1.cni.cncf.io/network-status"]
		if !ok {
			continue
		}

		var statuses []multusNetworkStatus
		if err := json.Unmarshal([]byte(networkStatusAnnotation), &statuses); err != nil {
			logger.Error(err, "Failed to parse Multus network-status annotation", "pod", pod.Name)
			continue
		}

		for _, status := range statuses {
			// Skip the default network (eth0)
			if status.Interface == "eth0" {
				continue
			}
			for _, ip := range status.IPs {
				if !seen[ip] {
					seen[ip] = true
					multusIPs = append(multusIPs, ip)
				}
			}
		}
	}

	sort.Strings(multusIPs)
	return multusIPs
}

// getResourceName returns the name for managed resources.
// Names are truncated with a hash suffix if they exceed 63 characters.
func (r *NextDNSCoreDNSReconciler) getResourceName(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) string {
	name := fmt.Sprintf("%s-%s-coredns", coreDNS.Name, profile.Status.ProfileID)
	if len(name) <= maxResourceNameLength {
		return name
	}
	// Truncate and add hash for uniqueness
	hash := sha256.Sum256([]byte(name))
	hashSuffix := hex.EncodeToString(hash[:3]) // 6 hex chars
	// Leave room for dash and hash: 63 - 1 - 6 = 56
	return name[:56] + "-" + hashSuffix
}

// getServiceName returns the service name, respecting nameOverride
func (r *NextDNSCoreDNSReconciler) getServiceName(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) string {
	if coreDNS.Spec.Service != nil && coreDNS.Spec.Service.NameOverride != "" {
		return coreDNS.Spec.Service.NameOverride
	}
	return r.getResourceName(coreDNS, profile)
}

// updateStatus updates the status of the NextDNSCoreDNS resource
func (r *NextDNSCoreDNSReconciler) updateStatus(ctx context.Context, coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, profile *nextdnsv1alpha1.NextDNSProfile) error { //nolint:gocyclo // status assembly from independent optional-field checks
	// Get upstream endpoint URL
	primaryProtocol := coredns.ProtocolDoT
	deviceName := ""
	if coreDNS.Spec.Corefile != nil && coreDNS.Spec.Corefile.Upstream != nil {
		primaryProtocol = string(coreDNS.Spec.Corefile.Upstream.Primary)
		deviceName = coreDNS.Spec.Corefile.Upstream.DeviceName
	}
	var upstreamIPs []string
	if profile.Status.Setup != nil {
		upstreamIPs = profile.Status.Setup.IPv4
		if len(upstreamIPs) == 0 && profile.Status.Setup.LinkedIP != nil {
			upstreamIPs = profile.Status.Setup.LinkedIP.Servers
		}
	}
	upstreamURL := coredns.GetUpstreamEndpoint(profile.Status.ProfileID, primaryProtocol, deviceName, upstreamIPs)

	// Update upstream status
	coreDNS.Status.Upstream = &nextdnsv1alpha1.UpstreamStatus{
		URL: upstreamURL,
	}

	// Get endpoints from Gateway or Service
	if coreDNS.Spec.Gateway != nil && r.GatewayAPIAvailable {
		r.updateGatewayStatus(ctx, coreDNS)
	} else {
		// Get service to determine DNS IP
		serviceName := r.getServiceName(coreDNS, profile)
		service := &corev1.Service{}
		if err := r.Get(ctx, types.NamespacedName{Name: serviceName, Namespace: coreDNS.Namespace}, service); err == nil {
			var endpoints []nextdnsv1alpha1.DNSEndpoint

			switch service.Spec.Type {
			case corev1.ServiceTypeLoadBalancer:
				for _, ingress := range service.Status.LoadBalancer.Ingress {
					ip := ingress.IP
					if ip == "" {
						ip = ingress.Hostname
					}
					if ip != "" {
						endpoints = append(endpoints,
							nextdnsv1alpha1.DNSEndpoint{IP: ip, Port: 53, Protocol: "UDP"},
							nextdnsv1alpha1.DNSEndpoint{IP: ip, Port: 53, Protocol: "TCP"},
						)
						coreDNS.Status.DNSIP = ip
					}
				}
			default:
				if service.Spec.ClusterIP != "" && service.Spec.ClusterIP != "None" {
					endpoints = append(endpoints,
						nextdnsv1alpha1.DNSEndpoint{IP: service.Spec.ClusterIP, Port: 53, Protocol: "UDP"},
						nextdnsv1alpha1.DNSEndpoint{IP: service.Spec.ClusterIP, Port: 53, Protocol: "TCP"},
					)
					coreDNS.Status.DNSIP = service.Spec.ClusterIP
				}
			}

			coreDNS.Status.Endpoints = endpoints
		}
	}

	// Extract Multus IPs from pod annotations if Multus is configured
	if coreDNS.Spec.Multus != nil {
		multusIPs := r.extractMultusIPs(ctx, coreDNS)
		coreDNS.Status.MultusIPs = multusIPs

		for _, ip := range multusIPs {
			coreDNS.Status.Endpoints = append(coreDNS.Status.Endpoints,
				nextdnsv1alpha1.DNSEndpoint{IP: ip, Port: 53, Protocol: "UDP"},
				nextdnsv1alpha1.DNSEndpoint{IP: ip, Port: 53, Protocol: "TCP"},
			)
		}
	}

	// Get replica status
	mode := nextdnsv1alpha1.DeploymentModeDeployment
	if coreDNS.Spec.Deployment != nil && coreDNS.Spec.Deployment.Mode != "" {
		mode = coreDNS.Spec.Deployment.Mode
	}

	resourceName := r.getResourceName(coreDNS, profile)
	var ready bool

	switch mode {
	case nextdnsv1alpha1.DeploymentModeDaemonSet:
		daemonSet := &appsv1.DaemonSet{}
		if err := r.Get(ctx, types.NamespacedName{Name: resourceName, Namespace: coreDNS.Namespace}, daemonSet); err == nil {
			coreDNS.Status.Replicas = &nextdnsv1alpha1.ReplicaStatus{
				Desired:   daemonSet.Status.DesiredNumberScheduled,
				Ready:     daemonSet.Status.NumberReady,
				Available: daemonSet.Status.NumberAvailable,
			}
			ready = daemonSet.Status.NumberReady > 0 && daemonSet.Status.NumberReady == daemonSet.Status.DesiredNumberScheduled
		}
	default:
		deployment := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Name: resourceName, Namespace: coreDNS.Namespace}, deployment); err == nil {
			desired := int32(1)
			if deployment.Spec.Replicas != nil {
				desired = *deployment.Spec.Replicas
			}
			coreDNS.Status.Replicas = &nextdnsv1alpha1.ReplicaStatus{
				Desired:   desired,
				Ready:     deployment.Status.ReadyReplicas,
				Available: deployment.Status.AvailableReplicas,
			}
			ready = deployment.Status.ReadyReplicas > 0 && deployment.Status.ReadyReplicas >= desired
		}
	}

	// Update ready status
	coreDNS.Status.Ready = ready
	if ready {
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionTrue, "AllResourcesReady", "All CoreDNS resources are ready")
	} else {
		r.setCondition(coreDNS, ConditionTypeReady, metav1.ConditionFalse, "ResourcesNotReady", "Waiting for workload to become ready")
	}

	// Update metadata
	now := metav1.Now()
	coreDNS.Status.LastUpdated = &now
	coreDNS.Status.ObservedGeneration = coreDNS.Generation

	return r.Status().Update(ctx, coreDNS)
}

// setCondition sets a condition on the NextDNSCoreDNS resource
func (r *NextDNSCoreDNSReconciler) setCondition(coreDNS *nextdnsv1alpha1.NextDNSCoreDNS, conditionType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&coreDNS.Status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		ObservedGeneration: coreDNS.Generation,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            message,
	})
}

// findCoreDNSForProfile returns reconcile requests for NextDNSCoreDNS resources referencing the profile
func (r *NextDNSCoreDNSReconciler) findCoreDNSForProfile(ctx context.Context, obj client.Object) []reconcile.Request {
	profile, ok := obj.(*nextdnsv1alpha1.NextDNSProfile)
	if !ok {
		return nil
	}

	var coreDNSList nextdnsv1alpha1.NextDNSCoreDNSList
	if err := r.List(ctx, &coreDNSList); err != nil {
		return nil
	}

	var requests []reconcile.Request
	for _, coreDNS := range coreDNSList.Items {
		refNs := coreDNS.Spec.ProfileRef.Namespace
		if refNs == "" {
			refNs = coreDNS.Namespace
		}
		if coreDNS.Spec.ProfileRef.Name == profile.Name && refNs == profile.Namespace {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{
					Name:      coreDNS.Name,
					Namespace: coreDNS.Namespace,
				},
			})
		}
	}
	return requests
}

// SetupWithManager sets up the controller with the Manager
func (r *NextDNSCoreDNSReconciler) SetupWithManager(mgr ctrl.Manager) error {
	builder := ctrl.NewControllerManagedBy(mgr).
		For(&nextdnsv1alpha1.NextDNSCoreDNS{}).
		Owns(&appsv1.Deployment{}).
		Owns(&appsv1.DaemonSet{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&policyv1.PodDisruptionBudget{}).
		Watches(
			&nextdnsv1alpha1.NextDNSProfile{},
			handler.EnqueueRequestsFromMapFunc(r.findCoreDNSForProfile),
		)

	if r.GatewayAPIAvailable {
		builder = builder.
			Owns(&gatewayv1.Gateway{}).
			Owns(&gatewayv1.TCPRoute{}).
			Owns(&gatewayv1.UDPRoute{})
	}

	return builder.Complete(r)
}
