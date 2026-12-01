package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	sdknextdns "github.com/jacaudi/nextdns"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/metrics"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

const (
	// FinalizerName is the finalizer used by this controller
	FinalizerName = "nextdns.io/profile-finalizer"

	// ConditionTypeReady indicates the profile is ready
	ConditionTypeReady = "Ready"

	// ConditionTypeSynced indicates the profile is synced with NextDNS
	ConditionTypeSynced = "Synced"

	// ConditionTypeReferencesResolved indicates all references are resolved
	ConditionTypeReferencesResolved = "ReferencesResolved"

	// ConditionTypeObserveOnly indicates the profile is in observe-only mode
	ConditionTypeObserveOnly = "ObserveOnly"
)

const (
	// credentialsRefIndexField is the field index key for looking up profiles by their secret reference
	credentialsRefIndexField = ".spec.credentialsRef" //nolint:gosec // G101: field-index key name, not a credential
)

// credentialsRefIndexFunc extracts the secret reference key (namespace/name) from a NextDNSProfile
// for use with controller-runtime's field indexer. This enables efficient lookups when a Secret changes.
func credentialsRefIndexFunc(obj client.Object) []string {
	profile, ok := obj.(*nextdnsv1alpha1.NextDNSProfile)
	if !ok {
		return nil
	}
	ns := profile.Spec.CredentialsRef.Namespace
	if ns == "" {
		ns = profile.Namespace
	}
	return []string{ns + "/" + profile.Spec.CredentialsRef.Name}
}

// ClientFactory is a function that creates a NextDNS client
type ClientFactory func(apiKey string) (nextdns.ClientInterface, error)

// DefaultClientFactory creates a real NextDNS client
func DefaultClientFactory(apiKey string) (nextdns.ClientInterface, error) {
	return nextdns.NewClient(apiKey)
}

// NextDNSProfileReconciler reconciles a NextDNSProfile object
type NextDNSProfileReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	ClientFactory ClientFactory
	SyncPeriod    time.Duration
	// ReferenceGrantAvailable reports whether the API server serves
	// gateway.networking.k8s.io/v1 ReferenceGrant, detected at startup.
	// Without it every cross-namespace credentialsRef is refused.
	ReferenceGrantAvailable bool
	lastMetricsUpdate       time.Time
}

// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsprofiles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsprofiles/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsprofiles/finalizers,verbs=update
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsallowlists,verbs=get;list;watch
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnsdenylists,verbs=get;list;watch
// +kubebuilder:rbac:groups=nextdns.io,resources=nextdnstldlists,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=referencegrants,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop
func (r *NextDNSProfileReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) { //nolint:gocyclo // reconcile loop is a linear sequence of phases
	logger := log.FromContext(ctx)

	// Update resource count metrics (throttled to once per sync period)
	if time.Since(r.lastMetricsUpdate) > r.SyncPeriod {
		r.updateResourceMetrics(ctx)
		r.lastMetricsUpdate = time.Now()
	}

	// Fetch the NextDNSProfile instance
	profile := &nextdnsv1alpha1.NextDNSProfile{}
	if err := r.Get(ctx, req.NamespacedName, profile); err != nil {
		if apierrors.IsNotFound(err) {
			// Object not found, return. Created objects are automatically garbage collected.
			logger.Info("NextDNSProfile resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get NextDNSProfile")
		return ctrl.Result{}, err
	}

	// Deep copy to avoid mutating the controller-runtime cache
	profile = profile.DeepCopy()

	// Migrate old finalizer name if present
	if migrated, err := migrateFinalizerDomain(ctx, r.Client, profile, "nextdns.io/finalizer", FinalizerName); err != nil {
		return ctrl.Result{}, err
	} else if migrated {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}

	// Check if the resource is being deleted
	if !profile.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, profile)
	}

	// Add finalizer if not present
	if !controllerutil.ContainsFinalizer(profile, FinalizerName) {
		logger.Info("Adding finalizer to NextDNSProfile")
		// A merge patch, not Update: the typed struct omits empty lists, so a
		// full write would erase an explicit `denylist: []`.
		base := profile.DeepCopy()
		controllerutil.AddFinalizer(profile, FinalizerName)
		if err := r.Patch(ctx, profile, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}

	// Get API credentials
	apiKey, err := r.getAPIKey(ctx, profile)
	if err != nil {
		logger.Error(err, "Failed to get API credentials")
		reason, requeue := "CredentialsNotFound", 30*time.Second
		if errors.Is(err, errCredentialsRefNotPermitted) {
			// Retrying cannot fix it; the ReferenceGrant watch reconciles at once.
			reason, requeue = reasonCredentialsRefNotPermitted, terminalRequeue(r.SyncPeriod)
		}
		metrics.RecordProfileSyncError(profile.Name, profile.Namespace, reason)
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, reason, err.Error())
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: requeue}, nil
	}

	// Determine mode (default: managed)
	mode := profile.Spec.Mode
	if mode == "" {
		mode = nextdnsv1alpha1.ProfileModeManaged
	}

	// Observe mode: read-only reconciliation
	if mode == nextdnsv1alpha1.ProfileModeObserve {
		return r.reconcileObserveMode(ctx, profile, apiKey)
	}

	// Managed mode: validate name is set
	if profile.Spec.Name == "" {
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "NameRequired",
			"spec.name is required in managed mode")
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Transition guard: block if switching from observe to managed with empty spec
	if profile.Status.ObservedConfig != nil && !specHasConfig(&profile.Spec) {
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "TransitionBlocked",
			"Cannot switch to managed mode with empty spec. Copy desired config from status.observedConfig into spec first.")
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Clear observedConfig on first successful managed reconciliation
	if profile.Status.ObservedConfig != nil {
		profile.Status.ObservedConfig = nil
		profile.Status.SuggestedSpec = nil
		r.setCondition(profile, ConditionTypeObserveOnly, metav1.ConditionFalse, "ManagedMode",
			"Profile transitioned to managed mode")
	}

	// Resolve list references
	resolvedLists, err := r.resolveListReferences(ctx, profile)
	if err != nil {
		logger.Error(err, "Failed to resolve list references")
		metrics.RecordProfileSyncError(profile.Name, profile.Namespace, "ReferencesNotResolved")
		r.setCondition(profile, ConditionTypeReferencesResolved, metav1.ConditionFalse, "ResolutionFailed", err.Error())
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "ReferencesNotResolved", "Failed to resolve list references")
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Mark references as resolved
	r.setCondition(profile, ConditionTypeReferencesResolved, metav1.ConditionTrue, "AllResolved", "All referenced lists found and valid")

	// syncWithNextDNS rewrites status.appliedTLDs, so the change check below
	// needs the value from before it ran (statusBefore is taken after).
	appliedBefore := slices.Clone(profile.Status.AppliedTLDs)
	digestBefore := profile.Status.AppliedTLDsDigest

	// Sync with NextDNS API
	if err := r.syncWithNextDNS(ctx, profile, apiKey, resolvedLists); err != nil {
		logger.Error(err, "Failed to sync with NextDNS")
		reason, message, terminal := terminalAPIError(err, cmp.Or(profile.Status.ProfileID, profile.Spec.ProfileID))
		requeue := 60 * time.Second
		if terminal {
			requeue = terminalRequeue(r.SyncPeriod)
		} else {
			reason, message = "SyncFailed", "Failed to sync with NextDNS API"
		}
		metrics.RecordProfileSyncError(profile.Name, profile.Namespace, reason)
		r.setCondition(profile, ConditionTypeSynced, metav1.ConditionFalse, reason, err.Error())
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, reason, message)
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: requeue}, nil
	}

	// Capture status snapshot before updates
	statusBefore := profile.Status.DeepCopy()

	// Record successful sync
	metrics.RecordProfileSync(profile.Name, profile.Namespace)

	// Update status fields
	profile.Status.ObservedGeneration = profile.Generation
	profile.Status.AggregatedCounts = &nextdnsv1alpha1.AggregatedCounts{
		AllowlistDomains: len(dedupeEntries(resolvedLists.Allowlist)),
		DenylistDomains:  len(dedupeEntries(resolvedLists.Denylist)),
		BlockedTLDs:      countActiveEntries(dedupeEntries(resolvedLists.TLDs)),
	}
	profile.Status.ReferencedResources = resolvedLists.ResourceStatus

	r.setCondition(profile, ConditionTypeSynced, metav1.ConditionTrue, "Success", "All settings applied")
	r.setCondition(profile, ConditionTypeReady, metav1.ConditionTrue, "Synced", "Profile successfully synced with NextDNS")

	// Reconcile ConfigMap if enabled
	if err := r.reconcileConfigMap(ctx, profile); err != nil {
		logger.Error(err, "Failed to reconcile ConfigMap")
		// Don't fail the reconciliation for ConfigMap errors, just log
	}

	// Populate setup data (informational, non-critical)
	{
		factory := r.ClientFactory
		if factory == nil {
			factory = DefaultClientFactory
		}
		if ndClient, err := factory(apiKey); err != nil {
			logger.V(1).Info("Failed to create client for setup data, skipping", "error", err)
		} else if setupData, err := ndClient.GetSetup(ctx, profile.Status.ProfileID); err != nil {
			logger.V(1).Info("Failed to get setup data, skipping", "error", err)
		} else {
			profile.Status.Setup = buildProfileSetup(setupData, profile.Status.ProfileID)
		}
	}

	// Check if status actually changed (compare without LastSyncTime)
	statusChanged := !apiequality.Semantic.DeepEqual(statusBefore.AggregatedCounts, profile.Status.AggregatedCounts) ||
		!slices.Equal(appliedBefore, profile.Status.AppliedTLDs) ||
		digestBefore != profile.Status.AppliedTLDsDigest ||
		!apiequality.Semantic.DeepEqual(statusBefore.ReferencedResources, profile.Status.ReferencedResources) ||
		!apiequality.Semantic.DeepEqual(statusBefore.Conditions, profile.Status.Conditions) ||
		!apiequality.Semantic.DeepEqual(statusBefore.Setup, profile.Status.Setup) ||
		statusBefore.ProfileID != profile.Status.ProfileID ||
		statusBefore.Fingerprint != profile.Status.Fingerprint ||
		statusBefore.ObservedGeneration != profile.Status.ObservedGeneration

	if statusChanged || profile.Status.LastSyncTime == nil {
		now := metav1.Now()
		profile.Status.LastSyncTime = &now

		if err := r.Status().Update(ctx, profile); err != nil {
			logger.Error(err, "Failed to update status")
			return ctrl.Result{}, err
		}

		logger.Info("Successfully reconciled NextDNSProfile",
			"profileID", profile.Status.ProfileID,
			"allowlistCount", len(dedupeEntries(resolvedLists.Allowlist)),
			"denylistCount", len(dedupeEntries(resolvedLists.Denylist)),
			"tldCount", countActiveEntries(dedupeEntries(resolvedLists.TLDs)))
	} else {
		logger.Info("Managed profile status unchanged, skipping status update",
			"profileID", profile.Status.ProfileID)
	}

	// Schedule next sync with jitter for drift detection
	syncInterval := CalculateSyncInterval(r.SyncPeriod)
	if syncInterval > 0 {
		logger.V(1).Info("Scheduling next drift detection sync", "interval", syncInterval)
	}

	return ctrl.Result{RequeueAfter: syncInterval}, nil
}

// handleDeletion handles the deletion of a NextDNSProfile
func (r *NextDNSProfileReconciler) handleDeletion(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	if controllerutil.ContainsFinalizer(profile, FinalizerName) {
		logger.Info("Handling deletion of NextDNSProfile")

		// Only delete the profile from NextDNS if we created it (no profileID was specified in spec)
		// and we have a profile ID in status
		switch {
		case profile.Spec.Mode == nextdnsv1alpha1.ProfileModeObserve:
			logger.Info("Skipping NextDNS profile deletion (observe mode, profile not owned)", "profileID", profile.Status.ProfileID)
		case profile.Spec.ProfileID == "" && profile.Status.ProfileID != "":
			// Get API credentials
			apiKey, err := r.getAPIKey(ctx, profile)
			if err != nil {
				logger.Error(err, "Failed to get API credentials for deletion, proceeding with finalizer removal")
			} else {
				// Create NextDNS client using factory
				factory := r.ClientFactory
				if factory == nil {
					factory = DefaultClientFactory
				}
				ndClient, err := factory(apiKey)
				if err != nil {
					logger.Error(err, "Failed to create NextDNS client for deletion")
				} else {
					err := ndClient.DeleteProfile(ctx, profile.Status.ProfileID)
					switch {
					case errors.Is(err, sdknextdns.ErrNotFound):
						logger.Info("NextDNS profile already deleted", "profileID", profile.Status.ProfileID)
					case err != nil:
						logger.Error(err, "Failed to delete profile from NextDNS", "profileID", profile.Status.ProfileID)
						// Continue with finalizer removal even if deletion fails
					default:
						logger.Info("Deleted NextDNS profile", "profileID", profile.Status.ProfileID)
					}
				}
			}
		case profile.Spec.ProfileID != "":
			logger.Info("Skipping NextDNS profile deletion (profile was adopted, not created)", "profileID", profile.Status.ProfileID)
		}

		// Remove finalizer. Update is safe here: the object is being deleted.
		controllerutil.RemoveFinalizer(profile, FinalizerName)
		if err := r.Update(ctx, profile); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// getAPIKey retrieves the NextDNS API key from the referenced Secret
func (r *NextDNSProfileReconciler) getAPIKey(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile) (string, error) {
	secretName := profile.Spec.CredentialsRef.Name
	secretKey := profile.Spec.CredentialsRef.Key
	if secretKey == "" {
		secretKey = "api-key"
	}

	// Use credentialsRef.namespace if set, otherwise default to the profile's namespace
	secretNamespace := profile.Spec.CredentialsRef.Namespace
	if secretNamespace == "" {
		secretNamespace = profile.Namespace
	}
	if secretNamespace != profile.Namespace {
		if err := r.checkCredentialsGrant(ctx, profile, secretNamespace, secretName); err != nil {
			return "", err
		}
	}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      secretName,
		Namespace: secretNamespace,
	}, secret); err != nil {
		return "", fmt.Errorf("failed to get secret %s/%s: %w", secretNamespace, secretName, err)
	}

	apiKey, ok := secret.Data[secretKey]
	if !ok {
		return "", fmt.Errorf("key %s not found in secret %s/%s", secretKey, secretNamespace, secretName)
	}

	return string(apiKey), nil
}

// ResolvedLists contains the merged lists from all sources
type ResolvedLists struct {
	Allowlist      []nextdns.DomainEntry
	Denylist       []nextdns.DomainEntry
	TLDs           []nextdns.DomainEntry // every TLD entry; inactive ones have Active=false
	ResourceStatus *nextdnsv1alpha1.ReferencedResources
}

var (
	domainRe = regexp.MustCompile(nextdnsv1alpha1.DomainPattern)
	tldRe    = regexp.MustCompile(nextdnsv1alpha1.TLDPattern)
)

// isSuggestableDomain reports whether id passes the CRD pattern for
// spec.allowlist/denylist domains.
func isSuggestableDomain(id string) bool { return domainRe.MatchString(id) }

// isSingleLabelTLD reports whether id is a bare TLD that spec.blockedTLDs
// (the NextDNSTLDList pattern) can express.
func isSingleLabelTLD(id string) bool { return !strings.Contains(id, ".") && tldRe.MatchString(id) }

// countActiveEntries counts the entries with Active set.
func countActiveEntries(entries []nextdns.DomainEntry) int {
	n := 0
	for _, e := range entries {
		if e.Active {
			n++
		}
	}
	return n
}

// domainEntries maps spec entries to API entries, normalising each ID; an
// entry without active is active.
func domainEntries(in []nextdnsv1alpha1.DomainEntry) []nextdns.DomainEntry {
	out := make([]nextdns.DomainEntry, 0, len(in))
	for _, e := range in {
		out = append(out, nextdns.DomainEntry{Domain: normalizeDomainID(e.Domain), Active: boolValue(e.Active, true)})
	}
	return out
}

// resolveListReferences resolves all list references and merges with inline lists
func (r *NextDNSProfileReconciler) resolveListReferences(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile) (*ResolvedLists, error) {
	resolved := &ResolvedLists{
		Allowlist: make([]nextdns.DomainEntry, 0),
		Denylist:  make([]nextdns.DomainEntry, 0),
		TLDs:      make([]nextdns.DomainEntry, 0),
		ResourceStatus: &nextdnsv1alpha1.ReferencedResources{
			Allowlists: make([]nextdnsv1alpha1.ReferencedResourceStatus, 0),
			Denylists:  make([]nextdnsv1alpha1.ReferencedResourceStatus, 0),
			TLDLists:   make([]nextdnsv1alpha1.ReferencedResourceStatus, 0),
		},
	}

	// Resolve allowlist references
	for _, ref := range profile.Spec.AllowlistRefs {
		ns := ref.Namespace
		if ns == "" {
			ns = profile.Namespace
		}

		allowlist := &nextdnsv1alpha1.NextDNSAllowlist{}
		if err := r.Get(ctx, types.NamespacedName{Name: ref.Name, Namespace: ns}, allowlist); err != nil {
			return nil, fmt.Errorf("failed to get allowlist %s/%s: %w", ns, ref.Name, err)
		}

		entries := domainEntries(allowlist.Spec.Domains)
		resolved.Allowlist = append(resolved.Allowlist, entries...)
		count := countActiveEntries(entries)

		resolved.ResourceStatus.Allowlists = append(resolved.ResourceStatus.Allowlists, nextdnsv1alpha1.ReferencedResourceStatus{
			Name:      ref.Name,
			Namespace: ns,
			Ready:     true,
			Count:     count,
		})
	}

	// Add inline allowlist entries
	resolved.Allowlist = append(resolved.Allowlist, domainEntries(profile.Spec.Allowlist)...)

	// Resolve denylist references
	for _, ref := range profile.Spec.DenylistRefs {
		ns := ref.Namespace
		if ns == "" {
			ns = profile.Namespace
		}

		denylist := &nextdnsv1alpha1.NextDNSDenylist{}
		if err := r.Get(ctx, types.NamespacedName{Name: ref.Name, Namespace: ns}, denylist); err != nil {
			return nil, fmt.Errorf("failed to get denylist %s/%s: %w", ns, ref.Name, err)
		}

		entries := domainEntries(denylist.Spec.Domains)
		resolved.Denylist = append(resolved.Denylist, entries...)
		count := countActiveEntries(entries)

		resolved.ResourceStatus.Denylists = append(resolved.ResourceStatus.Denylists, nextdnsv1alpha1.ReferencedResourceStatus{
			Name:      ref.Name,
			Namespace: ns,
			Ready:     true,
			Count:     count,
		})
	}

	// Add inline denylist entries
	resolved.Denylist = append(resolved.Denylist, domainEntries(profile.Spec.Denylist)...)

	// Resolve TLD list references
	for _, ref := range profile.Spec.TLDListRefs {
		ns := ref.Namespace
		if ns == "" {
			ns = profile.Namespace
		}

		tldList := &nextdnsv1alpha1.NextDNSTLDList{}
		if err := r.Get(ctx, types.NamespacedName{Name: ref.Name, Namespace: ns}, tldList); err != nil {
			return nil, fmt.Errorf("failed to get TLD list %s/%s: %w", ns, ref.Name, err)
		}

		count := 0
		for _, entry := range tldList.Spec.TLDs {
			active := entry.Active == nil || *entry.Active
			// TLDPattern already forbids uppercase and wildcards; normalising here keeps every list ID on one rule.
			resolved.TLDs = append(resolved.TLDs, nextdns.DomainEntry{Domain: normalizeDomainID(entry.TLD), Active: active})
			if active {
				count++
			}
		}

		resolved.ResourceStatus.TLDLists = append(resolved.ResourceStatus.TLDLists, nextdnsv1alpha1.ReferencedResourceStatus{
			Name:      ref.Name,
			Namespace: ns,
			Ready:     true,
			Count:     count,
		})
	}

	return resolved, nil
}

// syncWithNextDNS syncs the profile with the NextDNS API
func (r *NextDNSProfileReconciler) syncWithNextDNS(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile, apiKey string, lists *ResolvedLists) error { //nolint:gocyclo // sequential per-setting sync with independent guards
	logger := log.FromContext(ctx)

	// An unknown timezone is accepted silently by NextDNS, so refuse it before any call.
	if rec := recreationOf(profile); rec != nil {
		if err := validateRecreationTimezone(rec.Timezone); err != nil {
			return fmt.Errorf("invalid spec.parentalControl.recreation.timezone %q: %w", rec.Timezone, err)
		}
	}

	// NextDNS refuses a list above the cap, so refuse a spec that is too big
	// before any call: nothing changes remotely.
	domainReplace := len(lists.Denylist) > 0 || (profile.Spec.Denylist != nil && len(profile.Spec.DenylistRefs) == 0)
	if domainReplace {
		if err := checkListSize("denylist", len(denylistWithTLDs(lists.Denylist, lists.TLDs))); err != nil {
			return err
		}
	}
	if err := checkListSize("TLD list", len(dedupeEntries(lists.TLDs))); err != nil {
		return err
	}
	if err := checkListSize("allowlist", len(dedupeEntries(lists.Allowlist))); err != nil {
		return err
	}

	// Create NextDNS client using factory
	factory := r.ClientFactory
	if factory == nil {
		factory = DefaultClientFactory
	}
	ndClient, err := factory(apiKey)
	if err != nil {
		return fmt.Errorf("failed to create NextDNS client: %w", err)
	}

	logger.Info("Syncing with NextDNS API",
		"profileName", profile.Spec.Name,
		"profileID", profile.Spec.ProfileID)

	// If no profile ID is set, create a new profile or adopt existing one
	if profile.Status.ProfileID == "" {
		var existingProfile, newProfile *sdknextdns.Profile
		if profile.Spec.ProfileID != "" {
			// Adopt existing profile - verify it exists
			existingProfile, err = ndClient.GetProfile(ctx, profile.Spec.ProfileID)
			if err != nil {
				return fmt.Errorf("failed to get existing profile %s: %w", profile.Spec.ProfileID, err)
			}
			profile.Status.ProfileID = profile.Spec.ProfileID
		} else {
			// Create new profile via API
			newProfileID, err := ndClient.CreateProfile(ctx, profile.Spec.Name)
			if err != nil {
				return fmt.Errorf("failed to create profile: %w", err)
			}
			profile.Status.ProfileID = newProfileID
			logger.Info("Created new NextDNS profile", "profileID", newProfileID)
			newProfile, err = ndClient.GetProfile(ctx, newProfileID)
			if err != nil {
				logger.Error(err, "Failed to get fingerprint for new profile", "profileID", newProfileID)
			}
		}
		// Set fingerprint from API response
		switch {
		case existingProfile != nil:
			profile.Status.Fingerprint = existingProfile.Fingerprint
		case newProfile != nil:
			profile.Status.Fingerprint = newProfile.Fingerprint
		default:
			logger.Info("WARNING: could not retrieve fingerprint from API, fingerprint will be empty")
		}
	}

	profileID := profile.Status.ProfileID

	// Update profile name if needed
	if err := ndClient.UpdateProfile(ctx, profileID, profile.Spec.Name); err != nil {
		return fmt.Errorf("failed to update profile name: %w", err)
	}

	// Sync security settings
	if profile.Spec.Security != nil {
		securityConfig := &nextdns.SecurityConfig{
			ThreatIntelligenceFeeds: boolValue(profile.Spec.Security.ThreatIntelligenceFeeds, true),
			AIThreatDetection:       boolValue(profile.Spec.Security.AIThreatDetection, true),
			GoogleSafeBrowsing:      boolValue(profile.Spec.Security.GoogleSafeBrowsing, true),
			Cryptojacking:           boolValue(profile.Spec.Security.Cryptojacking, true),
			DNSRebinding:            boolValue(profile.Spec.Security.DNSRebinding, true),
			NRD:                     boolValue(profile.Spec.Security.NRD, false),
			DDNS:                    boolValue(profile.Spec.Security.DDNS, false),
			Parking:                 boolValue(profile.Spec.Security.Parking, true),

			HighRiskTLDs:                    profile.Spec.Security.HighRiskTLDs,
			NewlyActiveDomains:              profile.Spec.Security.NewlyActiveDomains,
			AlgorithmicallyGeneratedDomains: profile.Spec.Security.AlgorithmicallyGeneratedDomains,
			FreeHostingDomains:              profile.Spec.Security.FreeHostingDomains,
			TunnelingEndpoints:              profile.Spec.Security.TunnelingEndpoints,
			DataDropServices:                profile.Spec.Security.DataDropServices,
			ResidentialHosting:              profile.Spec.Security.ResidentialHosting,
			UntrustedCertificates:           profile.Spec.Security.UntrustedCertificates,
			FastFluxNetworks:                profile.Spec.Security.FastFluxNetworks,
			DNSDataExfiltration:             profile.Spec.Security.DNSDataExfiltration,
			DNSPayloadDelivery:              profile.Spec.Security.DNSPayloadDelivery,
			DecentralizedWebGateways:        profile.Spec.Security.DecentralizedWebGateways,
		}
		if err := ndClient.UpdateSecurity(ctx, profileID, securityConfig); err != nil {
			return fmt.Errorf("failed to update security settings: %w", err)
		}
	}

	// Sync privacy settings
	if profile.Spec.Privacy != nil {
		privacyConfig := &nextdns.PrivacyConfig{
			DisguisedTrackers: boolValue(profile.Spec.Privacy.DisguisedTrackers, true),
			AllowAffiliate:    boolValue(profile.Spec.Privacy.AllowAffiliate, false),
			RotatingAdDomains: profile.Spec.Privacy.RotatingAdDomains,
		}
		if err := ndClient.UpdatePrivacy(ctx, profileID, privacyConfig); err != nil {
			return fmt.Errorf("failed to update privacy settings: %w", err)
		}

		// Sync blocklists
		if profile.Spec.Privacy.Blocklists != nil {
			blocklists := make([]string, 0, len(profile.Spec.Privacy.Blocklists))
			for _, bl := range profile.Spec.Privacy.Blocklists {
				if bl.Active == nil || *bl.Active {
					blocklists = append(blocklists, bl.ID)
				}
			}
			if err := ndClient.SyncPrivacyBlocklists(ctx, profileID, blocklists); err != nil {
				return fmt.Errorf("failed to sync privacy blocklists: %w", err)
			}
		}

		// Sync native tracking protection
		if profile.Spec.Privacy.Natives != nil {
			natives := make([]string, 0, len(profile.Spec.Privacy.Natives))
			for _, n := range profile.Spec.Privacy.Natives {
				if n.Active == nil || *n.Active {
					natives = append(natives, n.ID)
				}
			}
			if err := ndClient.SyncPrivacyNatives(ctx, profileID, natives); err != nil {
				return fmt.Errorf("failed to sync privacy natives: %w", err)
			}
		}
	}

	// Sync parental control settings
	if profile.Spec.ParentalControl != nil {
		// nil means "not sent"; a non-nil empty slice clears the remote list.
		var categories, services []nextdns.ParentalControlEntry
		if profile.Spec.ParentalControl.Categories != nil {
			categories = make([]nextdns.ParentalControlEntry, 0, len(profile.Spec.ParentalControl.Categories))
			for _, c := range profile.Spec.ParentalControl.Categories {
				if c.Active == nil || *c.Active {
					categories = append(categories, nextdns.ParentalControlEntry{ID: c.ID, Recreation: boolValue(c.Recreation, false)})
				}
			}
		}
		if profile.Spec.ParentalControl.Services != nil {
			services = make([]nextdns.ParentalControlEntry, 0, len(profile.Spec.ParentalControl.Services))
			for _, s := range profile.Spec.ParentalControl.Services {
				if s.Active == nil || *s.Active {
					services = append(services, nextdns.ParentalControlEntry{ID: s.ID, Recreation: boolValue(s.Recreation, false)})
				}
			}
		}

		pcConfig := &nextdns.ParentalControlConfig{
			Categories:            categories,
			Services:              services,
			SafeSearch:            boolValue(profile.Spec.ParentalControl.SafeSearch, false),
			YouTubeRestrictedMode: boolValue(profile.Spec.ParentalControl.YouTubeRestrictedMode, false),
			BlockBypass:           boolValue(profile.Spec.ParentalControl.BlockBypass, false),
			Recreation:            recreationConfig(profile.Spec.ParentalControl.Recreation),
		}
		if err := ndClient.UpdateParentalControl(ctx, profileID, pcConfig); err != nil {
			return fmt.Errorf("failed to update parental control settings: %w", err)
		}
	}

	// Sync settings (logs, block page, performance, web3, csam)
	var settingsConfig *nextdns.SettingsConfig
	if profile.Spec.Settings != nil {
		settingsConfig = &nextdns.SettingsConfig{
			// Log defaults
			LogsEnabled:   true,
			LogClientsIPs: false,
			LogDomains:    true,
			// Block page default
			BlockPageEnable: true,
			// Performance defaults
			Ecs:             true,
			CacheBoost:      true,
			CnameFlattening: true,
			// Web3 default
			Web3: false,
			BAV:  false,
		}
		if profile.Spec.Settings.Logs != nil {
			settingsConfig.LogsEnabled = boolValue(profile.Spec.Settings.Logs.Enabled, true)
			settingsConfig.LogClientsIPs = boolValue(profile.Spec.Settings.Logs.LogClientsIPs, false)
			settingsConfig.LogDomains = boolValue(profile.Spec.Settings.Logs.LogDomains, true)
			settingsConfig.LogRetention = parseRetentionSeconds(profile.Spec.Settings.Logs.Retention)
			settingsConfig.Location = profile.Spec.Settings.Logs.Location
		}
		if profile.Spec.Settings.BlockPage != nil {
			settingsConfig.BlockPageEnable = boolValue(profile.Spec.Settings.BlockPage.Enabled, true)
		}
		if profile.Spec.Settings.Performance != nil {
			settingsConfig.Ecs = boolValue(profile.Spec.Settings.Performance.ECS, true)
			settingsConfig.CacheBoost = boolValue(profile.Spec.Settings.Performance.CacheBoost, true)
			settingsConfig.CnameFlattening = boolValue(profile.Spec.Settings.Performance.CNAMEFlattening, true)
		}
		settingsConfig.Web3 = boolValue(profile.Spec.Settings.Web3, false)
		settingsConfig.BAV = boolValue(profile.Spec.Settings.BAV, false)
	}
	// csam is configured under settings or security (settings wins) and is sent through the settings PATCH.
	if csam := resolveCSAM(&profile.Spec); settingsConfig != nil || csam != nil {
		if err := ndClient.UpdateSettings(ctx, profileID, settingsConfig, csam); err != nil {
			return fmt.Errorf("failed to update settings: %w", err)
		}
	}

	// Sync rewrites (nil = field omitted, don't touch remote; empty = explicit clear)
	if profile.Spec.Rewrites != nil {
		rewriteEntries := make([]nextdns.RewriteEntry, 0, len(profile.Spec.Rewrites))
		for _, rw := range profile.Spec.Rewrites {
			if rw.Active == nil || *rw.Active {
				rewriteEntries = append(rewriteEntries, nextdns.RewriteEntry{
					Name:    rw.From,
					Content: rw.To,
				})
			}
		}
		if err := ndClient.SyncRewrites(ctx, profileID, rewriteEntries); err != nil {
			return fmt.Errorf("failed to sync rewrites: %w", err)
		}
	}

	// Sync denylist: a domain piece (denylist + denylistRefs) and a TLD piece
	// (tldListRefs), each managed on its own. An unmanaged domain piece is read
	// back so the PUT keeps it.
	// status.appliedTLDs is honoured only with a valid digest: anyone who can
	// edit the status could otherwise name a dashboard entry as the operator's.
	applied := trustedAppliedTLDs(&profile.Status, apiKey, profileID)
	if applied == nil && len(profile.Status.AppliedTLDs) > 0 {
		reason := "no valid digest"
		if appliedTLDsDigestValid(&profile.Status, apiKey, profileID) {
			reason = "no entry matches the TLD pattern"
		}
		logger.Info("ignoring and clearing status.appliedTLDs: " + reason)
		profile.Status.AppliedTLDs = nil
		profile.Status.AppliedTLDsDigest = ""
	}
	tldManaged := len(profile.Spec.TLDListRefs) > 0 || len(applied) > 0
	if domainReplace || tldManaged {
		var tldPiece []nextdns.DomainEntry
		if tldManaged {
			tldPiece = lists.TLDs
		}
		domainPiece := lists.Denylist
		var remoteBody []nextdns.DomainEntry // what the keep-remote read found; nil when replacing
		if !domainReplace {
			remote, err := ndClient.GetDenylist(ctx, profileID)
			if err != nil {
				return fmt.Errorf("failed to read denylist: %w", err)
			}
			// The client returns a non-nil slice for a successful read; nil means a
			// missing or empty response, and replacing from it would wipe the remote list.
			if remote == nil {
				return errors.New("failed to read denylist: empty response")
			}
			entries := make([]nextdns.DomainEntry, 0, len(remote))
			for _, e := range remote {
				if e == nil {
					continue
				}
				// An entry without the active key is on at NextDNS: fail toward blocking.
				entries = append(entries, nextdns.DomainEntry{Domain: e.ID, Active: boolValue(e.Active, true)})
			}
			remoteBody = entries
			domainPiece = remoteDomainPiece(entries, applied, lists.TLDs)
		}
		body := denylistWithTLDs(domainPiece, tldPiece)
		if err := checkListSize("denylist", len(body)); err != nil {
			return err
		}
		// A kept remote list that already equals the body needs no PUT.
		if remoteBody == nil || !sameEntrySet(body, remoteBody) {
			if err := ndClient.SyncDenylist(ctx, profileID, body); err != nil {
				return fmt.Errorf("failed to sync denylist: %w", err)
			}
		}
		if tldManaged {
			profile.Status.AppliedTLDs = tldIDs(lists.TLDs)
		} else {
			profile.Status.AppliedTLDs = nil
		}
		profile.Status.AppliedTLDsDigest = appliedTLDsDigest(apiKey, profileID, profile.Status.AppliedTLDs)
	}

	// Sync allowlist
	if allowlist := mergedListToSync(dedupeEntries(lists.Allowlist), profile.Spec.Allowlist != nil, len(profile.Spec.AllowlistRefs)); allowlist != nil {
		if err := checkListSize("allowlist", len(allowlist)); err != nil {
			return err
		}
		if err := ndClient.SyncAllowlist(ctx, profileID, allowlist); err != nil {
			return fmt.Errorf("failed to sync allowlist: %w", err)
		}
	}

	logger.Info("Successfully synced with NextDNS API", "profileID", profileID)
	return nil
}

// reconcileObserveMode handles reconciliation when mode is "observe"
func (r *NextDNSProfileReconciler) reconcileObserveMode(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile, apiKey string) (ctrl.Result, error) { //nolint:gocyclo // linear sequence of observe-mode steps with per-step error handling
	logger := log.FromContext(ctx)

	// Validate profileID is set
	if profile.Spec.ProfileID == "" {
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "ProfileIDRequired",
			"spec.profileID is required in observe mode")
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Create NextDNS client
	factory := r.ClientFactory
	if factory == nil {
		factory = DefaultClientFactory
	}
	ndClient, err := factory(apiKey)
	if err != nil {
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, "ObserveFailed",
			fmt.Sprintf("Failed to create API client: %v", err))
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 60 * time.Second}, nil
	}

	// Read full profile from NextDNS
	observed, fingerprint, rawSetup, err := r.readFullProfile(ctx, ndClient, profile.Spec.ProfileID)
	if err != nil {
		logger.Error(err, "Failed to read full profile from NextDNS")
		reason, message, terminal := terminalAPIError(err, profile.Spec.ProfileID)
		requeue := 60 * time.Second
		if terminal {
			requeue = terminalRequeue(r.SyncPeriod)
			message += ": " + err.Error() // observe mode has no Synced condition to hold it
		} else {
			reason, message = "ObserveFailed", err.Error()
		}
		metrics.RecordProfileSyncError(profile.Name, profile.Namespace, reason)
		r.setCondition(profile, ConditionTypeReady, metav1.ConditionFalse, reason, message)
		if updateErr := r.Status().Update(ctx, profile); updateErr != nil {
			logger.Error(updateErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: requeue}, nil
	}

	// Capture status snapshot before updates
	statusBefore := profile.Status.DeepCopy()

	// Update status fields
	profile.Status.ProfileID = profile.Spec.ProfileID
	profile.Status.Fingerprint = fingerprint
	profile.Status.ObservedConfig = observed
	profile.Status.SuggestedSpec = buildSuggestedSpec(observed)
	profile.Status.Setup = buildProfileSetup(rawSetup, profile.Spec.ProfileID)
	profile.Status.ObservedGeneration = profile.Generation

	r.setCondition(profile, ConditionTypeObserveOnly, metav1.ConditionTrue, "ObserveMode", "Profile is in observe-only mode")
	r.setCondition(profile, ConditionTypeSynced, metav1.ConditionTrue, "ObserveSuccess", "Remote profile read successfully")
	r.setCondition(profile, ConditionTypeReady, metav1.ConditionTrue, "Observed", "Profile observed successfully")

	// Check if status actually changed (compare all meaningful fields including conditions)
	statusChanged := !apiequality.Semantic.DeepEqual(statusBefore.ObservedConfig, profile.Status.ObservedConfig) ||
		!apiequality.Semantic.DeepEqual(statusBefore.SuggestedSpec, profile.Status.SuggestedSpec) ||
		!apiequality.Semantic.DeepEqual(statusBefore.Setup, profile.Status.Setup) ||
		!apiequality.Semantic.DeepEqual(statusBefore.Conditions, profile.Status.Conditions) ||
		statusBefore.ProfileID != profile.Status.ProfileID ||
		statusBefore.Fingerprint != profile.Status.Fingerprint ||
		statusBefore.ObservedGeneration != profile.Status.ObservedGeneration

	// Only update LastSyncTime and write status if data actually changed
	if statusChanged || profile.Status.LastSyncTime == nil {
		now := metav1.Now()
		profile.Status.LastSyncTime = &now

		metrics.RecordProfileSync(profile.Name, profile.Namespace)

		if err := r.Status().Update(ctx, profile); err != nil {
			logger.Error(err, "Failed to update status")
			return ctrl.Result{}, err
		}

		logger.Info("Successfully observed NextDNS profile",
			"profileID", profile.Spec.ProfileID,
			"profileName", observed.Name)
	} else {
		logger.Info("Observed profile unchanged, skipping status update",
			"profileID", profile.Spec.ProfileID)
	}

	syncInterval := CalculateSyncInterval(r.SyncPeriod)
	return ctrl.Result{RequeueAfter: syncInterval}, nil
}

// readFullProfile reads all sections of a NextDNS profile
func (r *NextDNSProfileReconciler) readFullProfile(ctx context.Context, ndClient nextdns.ClientInterface, profileID string) (*nextdnsv1alpha1.ObservedConfig, string, *sdknextdns.Setup, error) { //nolint:gocyclo // sequential API reads, each with its own error handling
	observed := &nextdnsv1alpha1.ObservedConfig{}

	// Get profile name and fingerprint
	profile, err := ndClient.GetProfile(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get profile: %w", err)
	}
	if profile == nil {
		return nil, "", nil, fmt.Errorf("get profile: empty response")
	}
	apiFingerprint := profile.Fingerprint
	observed.Name = valueOr(profile.Name, "")

	// Get security settings
	security, err := ndClient.GetSecurity(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get security: %w", err)
	}
	if security == nil {
		return nil, "", nil, fmt.Errorf("get security: empty response")
	}
	observed.Security = &nextdnsv1alpha1.ObservedSecurity{
		AIThreatDetection:       boolValue(security.AIThreatDetection, false),
		ThreatIntelligenceFeeds: boolValue(security.ThreatIntelligenceFeeds, false),
		GoogleSafeBrowsing:      boolValue(security.GoogleSafeBrowsing, false),
		Cryptojacking:           boolValue(security.Cryptojacking, false),
		DNSRebinding:            boolValue(security.DNSRebinding, false),
		// IDNHomographs, Typosquatting and DGA are gone from the API; they stay false.
		NRD:     boolValue(security.NRD, false),
		DDNS:    boolValue(security.DDNS, false),
		Parking: boolValue(security.Parking, false),
		// CSAM moved to settings; it is filled in after the settings read.
		HighRiskTLDs:                    boolValue(security.HighRiskTLDs, false),
		NewlyActiveDomains:              boolValue(security.NewlyActiveDomains, false),
		AlgorithmicallyGeneratedDomains: boolValue(security.AlgorithmicallyGeneratedDomains, false),
		FreeHostingDomains:              boolValue(security.FreeHostingDomains, false),
		TunnelingEndpoints:              boolValue(security.TunnelingEndpoints, false),
		DataDropServices:                boolValue(security.DataDropServices, false),
		ResidentialHosting:              boolValue(security.ResidentialHosting, false),
		UntrustedCertificates:           boolValue(security.UntrustedCertificates, false),
		FastFluxNetworks:                boolValue(security.FastFluxNetworks, false),
		DNSDataExfiltration:             boolValue(security.DNSDataExfiltration, false),
		DNSPayloadDelivery:              boolValue(security.DNSPayloadDelivery, false),
		DecentralizedWebGateways:        boolValue(security.DecentralizedWebGateways, false),
	}

	// Get privacy settings
	privacy, err := ndClient.GetPrivacy(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get privacy: %w", err)
	}
	if privacy == nil {
		return nil, "", nil, fmt.Errorf("get privacy: empty response")
	}
	observed.Privacy = &nextdnsv1alpha1.ObservedPrivacy{
		DisguisedTrackers: boolValue(privacy.DisguisedTrackers, false),
		AllowAffiliate:    boolValue(privacy.AllowAffiliate, false),
		RotatingAdDomains: boolValue(privacy.RotatingAdDomains, false),
	}

	// Get privacy blocklists
	blocklists, err := ndClient.GetPrivacyBlocklists(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get privacy blocklists: %w", err)
	}
	for _, bl := range blocklists {
		if bl == nil {
			continue
		}
		observed.Privacy.Blocklists = append(observed.Privacy.Blocklists, nextdnsv1alpha1.ObservedBlocklistEntry{ID: bl.ID})
	}

	// Get privacy natives
	natives, err := ndClient.GetPrivacyNatives(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get privacy natives: %w", err)
	}
	for _, n := range natives {
		if n == nil {
			continue
		}
		observed.Privacy.Natives = append(observed.Privacy.Natives, nextdnsv1alpha1.ObservedNativeEntry{ID: n.ID})
	}

	// Get parental control settings
	pc, err := ndClient.GetParentalControl(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get parental control: %w", err)
	}
	if pc == nil {
		return nil, "", nil, fmt.Errorf("get parental control: empty response")
	}
	observed.ParentalControl = &nextdnsv1alpha1.ObservedParentalControl{
		SafeSearch:            boolValue(pc.SafeSearch, false),
		YouTubeRestrictedMode: boolValue(pc.YoutubeRestrictedMode, false),
		BlockBypass:           boolValue(pc.BlockBypass, false),
	}

	// Map recreation schedule if present
	if pc.Recreation != nil {
		observed.ParentalControl.Recreation = &nextdnsv1alpha1.ObservedRecreation{
			Timezone: valueOr(pc.Recreation.Timezone, ""),
		}
		if pc.Recreation.Times != nil {
			observed.ParentalControl.Recreation.Times = &nextdnsv1alpha1.ObservedRecreationTimes{}
			t := pc.Recreation.Times
			rt := observed.ParentalControl.Recreation.Times
			rt.Monday = observedInterval(t.Monday)
			rt.Tuesday = observedInterval(t.Tuesday)
			rt.Wednesday = observedInterval(t.Wednesday)
			rt.Thursday = observedInterval(t.Thursday)
			rt.Friday = observedInterval(t.Friday)
			rt.Saturday = observedInterval(t.Saturday)
			rt.Sunday = observedInterval(t.Sunday)
		}
	}

	// Get parental control categories
	categories, err := ndClient.GetParentalControlCategories(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get parental control categories: %w", err)
	}
	for _, cat := range categories {
		if cat == nil {
			continue
		}
		observed.ParentalControl.Categories = append(observed.ParentalControl.Categories, nextdnsv1alpha1.ObservedCategoryEntry{
			ID:         cat.ID,
			Active:     boolValue(cat.Active, false),
			Recreation: boolValue(cat.Recreation, false),
		})
	}

	// Get parental control services
	services, err := ndClient.GetParentalControlServices(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get parental control services: %w", err)
	}
	for _, svc := range services {
		if svc == nil {
			continue
		}
		observed.ParentalControl.Services = append(observed.ParentalControl.Services, nextdnsv1alpha1.ObservedServiceEntry{
			ID:         svc.ID,
			Active:     boolValue(svc.Active, false),
			Recreation: boolValue(svc.Recreation, false),
		})
	}

	// Get denylist
	denylist, err := ndClient.GetDenylist(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get denylist: %w", err)
	}
	for _, d := range denylist {
		if d == nil {
			continue
		}
		// An entry without the active key is on at NextDNS, as on the managed path.
		active := boolValue(d.Active, true)
		observed.Denylist = append(observed.Denylist, nextdnsv1alpha1.ObservedDomainEntry{
			Domain: d.ID,
			Active: active,
		})
		// TLD blocks live in the denylist as bare labels.
		if active && isSingleLabelTLD(d.ID) {
			observed.BlockedTLDs = append(observed.BlockedTLDs, d.ID)
		}
	}

	// Get allowlist
	allowlist, err := ndClient.GetAllowlist(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get allowlist: %w", err)
	}
	for _, a := range allowlist {
		if a == nil {
			continue
		}
		observed.Allowlist = append(observed.Allowlist, nextdnsv1alpha1.ObservedDomainEntry{
			Domain: a.ID,
			Active: boolValue(a.Active, true),
		})
	}

	// Get settings
	settings, err := ndClient.GetSettings(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get settings: %w", err)
	}
	if settings == nil {
		return nil, "", nil, fmt.Errorf("get settings: empty response")
	}
	observed.Settings = &nextdnsv1alpha1.ObservedSettings{
		Web3: boolValue(settings.Web3, false),
		BAV:  boolValue(settings.BAV, false),
		CSAM: boolValue(settings.CSAM, false),
	}
	// csam moved from security to settings in the API; observe mirrors it under both.
	observed.Security.CSAM = observed.Settings.CSAM
	if settings.Logs != nil {
		observed.Settings.Logs = &nextdnsv1alpha1.ObservedLogs{
			Enabled:   boolValue(settings.Logs.Enabled, false),
			Retention: int(valueOr(settings.Logs.Retention, 0)),
			Location:  string(valueOr(settings.Logs.Location, "")),
		}
		// Invert Drop fields to user-friendly positive semantics:
		// API Drop.IP=true means "don't log IPs" -> LogClientsIPs=false
		if settings.Logs.Drop != nil {
			observed.Settings.Logs.LogClientsIPs = !boolValue(settings.Logs.Drop.IP, false)
			observed.Settings.Logs.LogDomains = !boolValue(settings.Logs.Drop.Domain, false)
		} else {
			// Default: log both when Drop is not set
			observed.Settings.Logs.LogClientsIPs = true
			observed.Settings.Logs.LogDomains = true
		}
	}
	if settings.BlockPage != nil {
		observed.Settings.BlockPage = &nextdnsv1alpha1.ObservedBlockPage{
			Enabled: boolValue(settings.BlockPage.Enabled, false),
		}
	}
	if settings.Performance != nil {
		observed.Settings.Performance = &nextdnsv1alpha1.ObservedPerformance{
			ECS:             boolValue(settings.Performance.ECS, false),
			CacheBoost:      boolValue(settings.Performance.CacheBoost, false),
			CNAMEFlattening: boolValue(settings.Performance.CNAMEFlattening, false),
		}
	}

	// Get rewrites
	rewrites, err := ndClient.GetRewrites(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get rewrites: %w", err)
	}
	for _, rw := range rewrites {
		if rw == nil {
			continue
		}
		observed.Rewrites = append(observed.Rewrites, nextdnsv1alpha1.ObservedRewriteEntry{
			Name:    valueOr(rw.Name, ""),
			Content: valueOr(rw.Content, ""),
		})
	}

	// Get setup (read-only endpoint data)
	setup, err := ndClient.GetSetup(ctx, profileID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get setup: %w", err)
	}
	return observed, apiFingerprint, setup, nil
}

// buildSuggestedSpec translates an ObservedConfig into spec-compatible types
// that users can copy directly into their NextDNSProfile spec.
// Fields not available from the API are omitted.
func buildSuggestedSpec(observed *nextdnsv1alpha1.ObservedConfig) *nextdnsv1alpha1.SuggestedSpec { //nolint:gocyclo // flat mapping of observed config to spec with optional-field guards
	if observed == nil {
		return nil
	}

	suggested := &nextdnsv1alpha1.SuggestedSpec{
		Name:        observed.Name,
		BlockedTLDs: observed.BlockedTLDs,
	}

	// Security: bool -> *bool
	if observed.Security != nil {
		suggested.Security = &nextdnsv1alpha1.SecuritySpec{
			ThreatIntelligenceFeeds: new(observed.Security.ThreatIntelligenceFeeds),
			AIThreatDetection:       new(observed.Security.AIThreatDetection),
			GoogleSafeBrowsing:      new(observed.Security.GoogleSafeBrowsing),
			Cryptojacking:           new(observed.Security.Cryptojacking),
			DNSRebinding:            new(observed.Security.DNSRebinding),
			NRD:                     new(observed.Security.NRD),
			DDNS:                    new(observed.Security.DDNS),
			Parking:                 new(observed.Security.Parking),
			CSAM:                    new(observed.Security.CSAM),
			// IDNHomographs, Typosquatting and DGA are deprecated and stay nil.
			HighRiskTLDs:                    new(observed.Security.HighRiskTLDs),
			NewlyActiveDomains:              new(observed.Security.NewlyActiveDomains),
			AlgorithmicallyGeneratedDomains: new(observed.Security.AlgorithmicallyGeneratedDomains),
			FreeHostingDomains:              new(observed.Security.FreeHostingDomains),
			TunnelingEndpoints:              new(observed.Security.TunnelingEndpoints),
			DataDropServices:                new(observed.Security.DataDropServices),
			ResidentialHosting:              new(observed.Security.ResidentialHosting),
			UntrustedCertificates:           new(observed.Security.UntrustedCertificates),
			FastFluxNetworks:                new(observed.Security.FastFluxNetworks),
			DNSDataExfiltration:             new(observed.Security.DNSDataExfiltration),
			DNSPayloadDelivery:              new(observed.Security.DNSPayloadDelivery),
			DecentralizedWebGateways:        new(observed.Security.DecentralizedWebGateways),
		}
	}

	// Privacy: bool -> *bool, blocklists/natives default Active to true
	if observed.Privacy != nil {
		suggested.Privacy = &nextdnsv1alpha1.PrivacySpec{
			DisguisedTrackers: new(observed.Privacy.DisguisedTrackers),
			AllowAffiliate:    new(observed.Privacy.AllowAffiliate),
			RotatingAdDomains: new(observed.Privacy.RotatingAdDomains),
		}
		for _, bl := range observed.Privacy.Blocklists {
			suggested.Privacy.Blocklists = append(suggested.Privacy.Blocklists, nextdnsv1alpha1.BlocklistEntry{
				ID:     bl.ID,
				Active: new(true),
			})
		}
		for _, n := range observed.Privacy.Natives {
			suggested.Privacy.Natives = append(suggested.Privacy.Natives, nextdnsv1alpha1.NativeEntry{
				ID:     n.ID,
				Active: new(true),
			})
		}
	}

	// ParentalControl: bool -> *bool, categories/services preserve Active as *bool
	if observed.ParentalControl != nil {
		suggested.ParentalControl = &nextdnsv1alpha1.ParentalControlSpec{
			SafeSearch:            new(observed.ParentalControl.SafeSearch),
			YouTubeRestrictedMode: new(observed.ParentalControl.YouTubeRestrictedMode),
			BlockBypass:           new(observed.ParentalControl.BlockBypass),
		}
		for _, cat := range observed.ParentalControl.Categories {
			suggested.ParentalControl.Categories = append(suggested.ParentalControl.Categories, nextdnsv1alpha1.CategoryEntry{
				ID:         cat.ID,
				Active:     new(cat.Active),
				Recreation: new(cat.Recreation),
			})
		}
		for _, svc := range observed.ParentalControl.Services {
			suggested.ParentalControl.Services = append(suggested.ParentalControl.Services, nextdnsv1alpha1.ServiceEntry{
				ID:         svc.ID,
				Active:     new(svc.Active),
				Recreation: new(svc.Recreation),
			})
		}
		suggested.ParentalControl.Recreation = suggestedRecreation(observed.ParentalControl.Recreation)
	}

	// Denylist/Allowlist: Active bool -> *bool. Entries the spec's domain
	// pattern rejects (bare TLDs, punycode TLDs, underscores) are left out so
	// the suggested spec always passes CRD validation; denylisted TLDs are
	// surfaced through BlockedTLDs instead.
	for _, d := range observed.Denylist {
		if isSuggestableDomain(d.Domain) {
			suggested.Denylist = append(suggested.Denylist, nextdnsv1alpha1.DomainEntry{
				Domain: d.Domain,
				Active: new(d.Active),
			})
		}
	}
	for _, a := range observed.Allowlist {
		if isSuggestableDomain(a.Domain) {
			suggested.Allowlist = append(suggested.Allowlist, nextdnsv1alpha1.DomainEntry{
				Domain: a.Domain,
				Active: new(a.Active),
			})
		}
	}

	// Rewrites: ObservedRewriteEntry (Name/Content) -> RewriteEntry (From/To)
	for _, rw := range observed.Rewrites {
		suggested.Rewrites = append(suggested.Rewrites, nextdnsv1alpha1.RewriteEntry{
			From:   rw.Name,
			To:     rw.Content,
			Active: new(true),
		})
	}

	// Settings: bool -> *bool, retention int -> string
	if observed.Settings != nil {
		suggested.Settings = &nextdnsv1alpha1.SettingsSpec{
			Web3: new(observed.Settings.Web3),
			BAV:  new(observed.Settings.BAV),
			CSAM: new(observed.Settings.CSAM),
		}
		if observed.Settings.Logs != nil {
			suggested.Settings.Logs = &nextdnsv1alpha1.LogsSpec{
				Enabled:       new(observed.Settings.Logs.Enabled),
				Retention:     formatRetentionString(observed.Settings.Logs.Retention),
				Location:      observed.Settings.Logs.Location,
				LogClientsIPs: new(observed.Settings.Logs.LogClientsIPs),
				LogDomains:    new(observed.Settings.Logs.LogDomains),
			}
		}
		if observed.Settings.BlockPage != nil {
			suggested.Settings.BlockPage = &nextdnsv1alpha1.BlockPageSpec{
				Enabled: new(observed.Settings.BlockPage.Enabled),
			}
		}
		if observed.Settings.Performance != nil {
			suggested.Settings.Performance = &nextdnsv1alpha1.PerformanceSpec{
				ECS:             new(observed.Settings.Performance.ECS),
				CacheBoost:      new(observed.Settings.Performance.CacheBoost),
				CNAMEFlattening: new(observed.Settings.Performance.CNAMEFlattening),
			}
		}
	}

	return suggested
}

// buildProfileSetup constructs a ProfileSetup from the NextDNS API setup response.
// Includes convenience fields DoTHostname and DoHURL constructed from the profileID.
func buildProfileSetup(setup *sdknextdns.Setup, profileID string) *nextdnsv1alpha1.ProfileSetup {
	if setup == nil {
		return nil
	}

	result := &nextdnsv1alpha1.ProfileSetup{
		IPv4:        setup.IPv4,
		IPv6:        setup.IPv6,
		DNSCrypt:    setup.DNSCrypt,
		DoTHostname: fmt.Sprintf("%s.dns.nextdns.io", profileID),
		DoHURL:      fmt.Sprintf("https://dns.nextdns.io/%s", profileID),
	}

	if setup.LinkedIP != nil {
		result.LinkedIP = &nextdnsv1alpha1.SetupLinkedIP{
			Servers: setup.LinkedIP.Servers,
			IP:      setup.LinkedIP.IP,
			DDNS:    valueOr(setup.LinkedIP.DDNS, ""),
		}
	}

	return result
}

// specHasConfig checks if the spec has any configuration sections populated
func specHasConfig(spec *nextdnsv1alpha1.NextDNSProfileSpec) bool {
	return spec.Security != nil ||
		spec.Privacy != nil ||
		spec.ParentalControl != nil ||
		spec.Settings != nil ||
		len(spec.Denylist) > 0 ||
		len(spec.Allowlist) > 0 ||
		len(spec.Rewrites) > 0 ||
		len(spec.DenylistRefs) > 0 ||
		len(spec.AllowlistRefs) > 0 ||
		len(spec.TLDListRefs) > 0
}

// reconcileConfigMap creates or updates the ConfigMap with connection details
func (r *NextDNSProfileReconciler) reconcileConfigMap(ctx context.Context, profile *nextdnsv1alpha1.NextDNSProfile) error {
	// Skip if ConfigMapRef is not enabled
	if profile.Spec.ConfigMapRef == nil || !profile.Spec.ConfigMapRef.Enabled {
		return nil
	}

	// Skip if we don't have a profile ID yet
	if profile.Status.ProfileID == "" {
		return nil
	}

	logger := log.FromContext(ctx)

	// Determine ConfigMap name
	configMapName := profile.Spec.ConfigMapRef.Name
	if configMapName == "" {
		configMapName = profile.Name + "-nextdns"
	}

	profileID := profile.Status.ProfileID

	// Build ConfigMap data with DNS protocol endpoints.
	// Note: These use {profileID}.dns.nextdns.io which is the DNS server hostname,
	// NOT the API fingerprint (status.fingerprint). These are different concepts.
	data := map[string]string{
		"NEXTDNS_PROFILE_ID": profileID,
		"NEXTDNS_DOT":        fmt.Sprintf("%s.dns.nextdns.io", profileID),
		"NEXTDNS_DOH":        fmt.Sprintf("https://dns.nextdns.io/%s", profileID),
		"NEXTDNS_DOQ":        fmt.Sprintf("quic://%s.dns.nextdns.io", profileID),
		"NEXTDNS_IPV4_1":     "45.90.28.0",
		"NEXTDNS_IPV4_2":     "45.90.30.0",
		"NEXTDNS_IPV6_1":     "2a07:a8c0::",
		"NEXTDNS_IPV6_2":     "2a07:a8c1::",
	}

	// Check if ConfigMap already exists
	existingConfigMap := &corev1.ConfigMap{}
	err := r.Get(ctx, types.NamespacedName{
		Name:      configMapName,
		Namespace: profile.Namespace,
	}, existingConfigMap)

	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("failed to get ConfigMap: %w", err)
		}

		// Create new ConfigMap
		configMap := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      configMapName,
				Namespace: profile.Namespace,
				OwnerReferences: []metav1.OwnerReference{
					*metav1.NewControllerRef(profile, nextdnsv1alpha1.GroupVersion.WithKind("NextDNSProfile")),
				},
			},
			Data: data,
		}

		if err := r.Create(ctx, configMap); err != nil {
			return fmt.Errorf("failed to create ConfigMap: %w", err)
		}
		logger.Info("Created ConfigMap with connection details", "configMap", configMapName)
		return nil
	}

	// Update existing ConfigMap
	existingConfigMap.Data = data
	// Ensure owner reference is set
	if len(existingConfigMap.OwnerReferences) == 0 {
		existingConfigMap.OwnerReferences = []metav1.OwnerReference{
			*metav1.NewControllerRef(profile, nextdnsv1alpha1.GroupVersion.WithKind("NextDNSProfile")),
		}
	}

	if err := r.Update(ctx, existingConfigMap); err != nil {
		return fmt.Errorf("failed to update ConfigMap: %w", err)
	}
	logger.V(1).Info("Updated ConfigMap with connection details", "configMap", configMapName)
	return nil
}

// valueOr returns *p, or def when p is nil. SDK reads go through it so a field
// the API leaves out never panics.
func valueOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

// observedInterval maps an SDK recreation interval to its observed form; a nil
// interval stays nil.
func observedInterval(i *sdknextdns.ParentalControlRecreationInterval) *nextdnsv1alpha1.ObservedRecreationInterval {
	if i == nil {
		return nil
	}
	return &nextdnsv1alpha1.ObservedRecreationInterval{Start: valueOr(i.Start, ""), End: valueOr(i.End, "")}
}

// resolveCSAM returns the csam value to send, or nil when the spec has no
// opinion. csam is configured under settings or security (settings wins) and is
// sent through the settings PATCH.
func resolveCSAM(spec *nextdnsv1alpha1.NextDNSProfileSpec) *bool {
	if spec.Settings != nil && spec.Settings.CSAM != nil {
		return new(*spec.Settings.CSAM)
	}
	if spec.Security == nil {
		return nil
	}
	return new(boolValue(spec.Security.CSAM, true))
}

// recreationTimeRe is the CRD's HH:MM:SS start pattern, compiled once.
var recreationTimeRe = regexp.MustCompile(nextdnsv1alpha1.RecreationTimePattern)

// recreationEndRe is the CRD's end pattern: HH:MM:SS, or 24:00:00.
var recreationEndRe = regexp.MustCompile(nextdnsv1alpha1.RecreationEndTimePattern)

// recreationOf returns the profile's recreation schedule, or nil.
func recreationOf(p *nextdnsv1alpha1.NextDNSProfile) *nextdnsv1alpha1.RecreationSpec {
	if p.Spec.ParentalControl == nil {
		return nil
	}
	return p.Spec.ParentalControl.Recreation
}

// validateRecreationTimezone reports whether tz is an IANA zone the operator
// can load. NextDNS accepts any string, and "Local" is the host's zone, which
// means nothing to NextDNS.
func validateRecreationTimezone(tz string) error {
	if tz == "" {
		return errors.New("timezone is empty")
	}
	if tz == "Local" {
		return errors.New(`"Local" is not an IANA time zone name`)
	}
	_, err := time.LoadLocation(tz)
	return err
}

// suggestedInterval maps an observed day to a spec interval. A nil day gives
// (nil, true); a time outside HH:MM:SS gives (nil, false).
func suggestedInterval(in *nextdnsv1alpha1.ObservedRecreationInterval) (*nextdnsv1alpha1.RecreationInterval, bool) {
	if in == nil {
		return nil, true
	}
	if !recreationTimeRe.MatchString(in.Start) || !recreationEndRe.MatchString(in.End) {
		return nil, false
	}
	return &nextdnsv1alpha1.RecreationInterval{Start: in.Start, End: in.End}, true
}

// dayPair links an observed day to the spec day it fills.
type dayPair struct {
	in  *nextdnsv1alpha1.ObservedRecreationInterval
	out **nextdnsv1alpha1.RecreationInterval
}

// suggestedRecreation maps the observed schedule to a spec schedule. It
// returns nil unless the result would pass CRD validation: a timezone and at
// least one day, with every time in HH:MM:SS (G7).
func suggestedRecreation(r *nextdnsv1alpha1.ObservedRecreation) *nextdnsv1alpha1.RecreationSpec {
	if r == nil || r.Times == nil || validateRecreationTimezone(r.Timezone) != nil {
		return nil
	}
	out := &nextdnsv1alpha1.RecreationSpec{Timezone: r.Timezone}
	t, o := r.Times, &out.Times
	days := []dayPair{
		{t.Monday, &o.Monday}, {t.Tuesday, &o.Tuesday}, {t.Wednesday, &o.Wednesday},
		{t.Thursday, &o.Thursday}, {t.Friday, &o.Friday}, {t.Saturday, &o.Saturday},
		{t.Sunday, &o.Sunday},
	}
	set := 0
	for _, d := range days {
		iv, ok := suggestedInterval(d.in)
		if !ok {
			return nil
		}
		if iv != nil {
			*d.out = iv
			set++
		}
	}
	if set == 0 {
		return nil
	}
	return out
}

// recreationConfig maps the spec schedule to the wrapper's; nil stays nil.
func recreationConfig(r *nextdnsv1alpha1.RecreationSpec) *nextdns.RecreationConfig {
	if r == nil {
		return nil
	}
	conv := func(i *nextdnsv1alpha1.RecreationInterval) *nextdns.RecreationInterval {
		if i == nil {
			return nil
		}
		return &nextdns.RecreationInterval{Start: i.Start, End: i.End}
	}
	t := r.Times
	return &nextdns.RecreationConfig{
		Timezone: r.Timezone,
		Monday:   conv(t.Monday), Tuesday: conv(t.Tuesday), Wednesday: conv(t.Wednesday),
		Thursday: conv(t.Thursday), Friday: conv(t.Friday), Saturday: conv(t.Saturday),
		Sunday: conv(t.Sunday),
	}
}

// boolValue returns the value of a bool pointer, or the default if nil
func boolValue(ptr *bool, defaultValue bool) bool {
	if ptr == nil {
		return defaultValue
	}
	return *ptr
}

// parseRetentionSeconds parses a retention string (e.g., "7d", "1h") and returns seconds
// as expected by the NextDNS API. The API uses seconds for retention values.
func parseRetentionSeconds(retention string) int {
	if retention == "" {
		return 604800 // default 7 days in seconds
	}

	retention = strings.TrimSpace(strings.ToLower(retention))

	switch retention {
	case "1h":
		return 3600
	case "6h":
		return 21600
	case "1d":
		return 86400
	case "7d":
		return 604800
	case "30d":
		return 2592000
	case "90d":
		return 7776000
	case "1y":
		return 31536000
	case "2y":
		return 63072000
	}

	// Parse numeric values with 'd' suffix
	if before, ok := strings.CutSuffix(retention, "d"); ok {
		days, err := strconv.Atoi(before)
		if err == nil {
			return days * 86400
		}
	}

	return 604800 // default 7 days in seconds
}

// formatRetentionString converts a retention value in seconds (as returned by the
// NextDNS API) to the nearest valid CRD enum value.
// Valid values: 1h, 6h, 1d, 7d, 30d, 90d, 1y, 2y
func formatRetentionString(seconds int) string {
	switch {
	case seconds <= 3600: // <= 1h
		return "1h"
	case seconds <= 21600: // <= 6h
		return "6h"
	case seconds <= 86400: // <= 1d
		return "1d"
	case seconds <= 604800: // <= 7d
		return "7d"
	case seconds <= 2592000: // <= 30d
		return "30d"
	case seconds <= 7776000: // <= 90d
		return "90d"
	case seconds <= 31536000: // <= 1y
		return "1y"
	default:
		return "2y"
	}
}

// setCondition sets a condition on the profile
func (r *NextDNSProfileReconciler) setCondition(profile *nextdnsv1alpha1.NextDNSProfile, conditionType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&profile.Status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		ObservedGeneration: profile.Generation,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            message,
	})
}

// findProfilesForAllowlist returns reconcile requests for profiles referencing the allowlist
func (r *NextDNSProfileReconciler) findProfilesForAllowlist(ctx context.Context, obj client.Object) []reconcile.Request { //nolint:dupl // per-CRD mapper funcs (allowlist/denylist/TLD list) are intentionally parallel; generic extraction deferred
	allowlist, ok := obj.(*nextdnsv1alpha1.NextDNSAllowlist)
	if !ok {
		return nil
	}

	var profiles nextdnsv1alpha1.NextDNSProfileList
	if err := r.List(ctx, &profiles); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list profiles for allowlist watch")
		return nil
	}

	var requests []reconcile.Request
	for _, profile := range profiles.Items {
		for _, ref := range profile.Spec.AllowlistRefs {
			refNs := ref.Namespace
			if refNs == "" {
				refNs = profile.Namespace
			}
			if ref.Name == allowlist.Name && refNs == allowlist.Namespace {
				requests = append(requests, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      profile.Name,
						Namespace: profile.Namespace,
					},
				})
				break
			}
		}
	}
	return requests
}

// findProfilesForDenylist returns reconcile requests for profiles referencing the denylist
func (r *NextDNSProfileReconciler) findProfilesForDenylist(ctx context.Context, obj client.Object) []reconcile.Request { //nolint:dupl // per-CRD mapper funcs (allowlist/denylist/TLD list) are intentionally parallel; generic extraction deferred
	denylist, ok := obj.(*nextdnsv1alpha1.NextDNSDenylist)
	if !ok {
		return nil
	}

	var profiles nextdnsv1alpha1.NextDNSProfileList
	if err := r.List(ctx, &profiles); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list profiles for denylist watch")
		return nil
	}

	var requests []reconcile.Request
	for _, profile := range profiles.Items {
		for _, ref := range profile.Spec.DenylistRefs {
			refNs := ref.Namespace
			if refNs == "" {
				refNs = profile.Namespace
			}
			if ref.Name == denylist.Name && refNs == denylist.Namespace {
				requests = append(requests, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      profile.Name,
						Namespace: profile.Namespace,
					},
				})
				break
			}
		}
	}
	return requests
}

// findProfilesForTLDList returns reconcile requests for profiles referencing the TLD list
func (r *NextDNSProfileReconciler) findProfilesForTLDList(ctx context.Context, obj client.Object) []reconcile.Request { //nolint:dupl // per-CRD mapper funcs (allowlist/denylist/TLD list) are intentionally parallel; generic extraction deferred
	tldList, ok := obj.(*nextdnsv1alpha1.NextDNSTLDList)
	if !ok {
		return nil
	}

	var profiles nextdnsv1alpha1.NextDNSProfileList
	if err := r.List(ctx, &profiles); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list profiles for TLD list watch")
		return nil
	}

	var requests []reconcile.Request
	for _, profile := range profiles.Items {
		for _, ref := range profile.Spec.TLDListRefs {
			refNs := ref.Namespace
			if refNs == "" {
				refNs = profile.Namespace
			}
			if ref.Name == tldList.Name && refNs == tldList.Namespace {
				requests = append(requests, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      profile.Name,
						Namespace: profile.Namespace,
					},
				})
				break
			}
		}
	}
	return requests
}

// findProfilesForSecret returns reconcile requests for profiles referencing the secret.
// Uses a field index on credentialsRef for efficient lookups instead of listing all profiles.
// Matches same-namespace references and granted cross-namespace references.
// An ungranted cross-namespace profile is skipped: reconciling it on another
// namespace's Secret events would reveal those events through its status and
// metrics. The ReferenceGrant watch enqueues it once a grant allows it.
func (r *NextDNSProfileReconciler) findProfilesForSecret(ctx context.Context, obj client.Object) []reconcile.Request {
	secret, ok := obj.(*corev1.Secret)
	if !ok {
		return nil
	}

	// Use field index to efficiently find profiles referencing this secret
	var profiles nextdnsv1alpha1.NextDNSProfileList
	indexKey := secret.Namespace + "/" + secret.Name
	if err := r.List(ctx, &profiles, client.MatchingFields{credentialsRefIndexField: indexKey}); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list profiles for secret watch")
		return nil
	}

	var requests []reconcile.Request
	for _, profile := range profiles.Items {
		if profile.Namespace != secret.Namespace {
			if err := r.checkCredentialsGrant(ctx, &profile, secret.Namespace, secret.Name); err != nil {
				if !errors.Is(err, errCredentialsRefNotPermitted) {
					log.FromContext(ctx).Error(err, "Failed to check the ReferenceGrant for secret watch",
						"profile", profile.Namespace+"/"+profile.Name)
				}
				continue
			}
		}
		requests = append(requests, reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      profile.Name,
				Namespace: profile.Namespace,
			},
		})
	}
	return requests
}

// findProfilesForConfigMap returns reconcile requests for profiles that
// reference the given ConfigMap via owner references (output ConfigMap from configMapRef)
func (r *NextDNSProfileReconciler) findProfilesForConfigMap(ctx context.Context, obj client.Object) []reconcile.Request {
	configMap, ok := obj.(*corev1.ConfigMap)
	if !ok {
		return nil
	}

	var requests []reconcile.Request

	// Check owner references (output ConfigMap from configMapRef)
	for _, ref := range configMap.OwnerReferences {
		if ref.Kind == "NextDNSProfile" && ref.APIVersion == nextdnsv1alpha1.GroupVersion.String() {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{
					Name:      ref.Name,
					Namespace: configMap.Namespace,
				},
			})
		}
	}

	return requests
}

// updateResourceMetrics updates the gauge metrics for resource counts
func (r *NextDNSProfileReconciler) updateResourceMetrics(ctx context.Context) {
	// Count profiles
	var profiles nextdnsv1alpha1.NextDNSProfileList
	if err := r.List(ctx, &profiles); err == nil {
		metrics.ProfilesTotal.Set(float64(len(profiles.Items)))
	}

	// Count allowlists
	var allowlists nextdnsv1alpha1.NextDNSAllowlistList
	if err := r.List(ctx, &allowlists); err == nil {
		metrics.AllowlistsTotal.Set(float64(len(allowlists.Items)))
	}

	// Count denylists
	var denylists nextdnsv1alpha1.NextDNSDenylistList
	if err := r.List(ctx, &denylists); err == nil {
		metrics.DenylistsTotal.Set(float64(len(denylists.Items)))
	}

	// Count TLD lists
	var tldlists nextdnsv1alpha1.NextDNSTLDListList
	if err := r.List(ctx, &tldlists); err == nil {
		metrics.TLDListsTotal.Set(float64(len(tldlists.Items)))
	}
}

// SetupWithManager sets up the controller with the Manager
func (r *NextDNSProfileReconciler) SetupWithManager(mgr ctrl.Manager) error {
	// Register field index for efficient secret reference lookups
	if err := mgr.GetFieldIndexer().IndexField(
		context.Background(),
		&nextdnsv1alpha1.NextDNSProfile{},
		credentialsRefIndexField,
		credentialsRefIndexFunc,
	); err != nil {
		return fmt.Errorf("failed to create field index for credentialsRef: %w", err)
	}
	if err := mgr.GetFieldIndexer().IndexField(
		context.Background(),
		&nextdnsv1alpha1.NextDNSProfile{},
		crossNamespaceCredentialsIndexField,
		crossNamespaceCredentialsIndexFunc,
	); err != nil {
		return fmt.Errorf("failed to create field index for cross-namespace credentialsRef: %w", err)
	}

	b := ctrl.NewControllerManagedBy(mgr).
		For(&nextdnsv1alpha1.NextDNSProfile{}).
		Watches(
			&nextdnsv1alpha1.NextDNSAllowlist{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForAllowlist),
		).
		Watches(
			&nextdnsv1alpha1.NextDNSDenylist{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForDenylist),
		).
		Watches(
			&nextdnsv1alpha1.NextDNSTLDList{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForTLDList),
		).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForSecret),
		).
		Watches(
			&corev1.ConfigMap{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForConfigMap),
		)
	if r.ReferenceGrantAvailable {
		b = b.Watches(
			&gatewayv1.ReferenceGrant{},
			handler.EnqueueRequestsFromMapFunc(r.findProfilesForReferenceGrant),
		)
	}
	return b.Complete(r)
}
