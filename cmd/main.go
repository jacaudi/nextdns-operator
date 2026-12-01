// Command main is the nextdns-operator manager entry point.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	// The image is FROM scratch and has no zoneinfo; recreation timezones are validated with time.LoadLocation.
	_ "time/tzdata"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/discovery"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/controller"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

// version, commit, date are injected via -ldflags at build time
// (-X main.version=... etc.); the defaults apply for `go run` / plain
// `go build`.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// versionString is the single formatter for --version and the startup log.
func versionString() string {
	return fmt.Sprintf("nextdns-operator %s (commit %s, built %s)", version, commit, date)
}

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(nextdnsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(gatewayv1.Install(scheme))
}

// lookupEnvOrString looks up an environment variable or returns a default string
func lookupEnvOrString(key, defaultVal string) string {
	if val, ok := os.LookupEnv(key); ok {
		return val
	}
	return defaultVal
}

func main() {
	var metricsAddr string
	var enableLeaderElection bool
	var probeAddr string
	var syncPeriod string

	flag.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "The address the metric endpoint binds to.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.StringVar(&syncPeriod, "sync-period", lookupEnvOrString("SYNC_PERIOD", "1h"),
		"The period at which resources are resynced for drift detection. "+
			"Set to 0 to disable periodic syncing. Can also be set via SYNC_PERIOD environment variable.")

	var gatewayClassName string
	flag.StringVar(&gatewayClassName, "gateway-class-name", lookupEnvOrString("GATEWAY_CLASS_NAME", ""),
		"Default GatewayClass name to reference for Gateway API resources. "+
			"Can be overridden per-CR via spec.gateway.gatewayClassName. "+
			"Can also be set via GATEWAY_CLASS_NAME environment variable.")

	var logLevel string
	var logFormat string
	flag.StringVar(&logLevel, "log-level", lookupEnvOrString("LOG_LEVEL", "info"),
		"Log level (debug, info, warn, error). Can also be set via LOG_LEVEL environment variable.")
	flag.StringVar(&logFormat, "log-format", lookupEnvOrString("LOG_FORMAT", "json"),
		"Log format (json, text). Can also be set via LOG_FORMAT environment variable.")

	var showVersion bool
	flag.BoolVar(&showVersion, "version", false, "Print build version and exit.")

	flag.Parse()

	// --version short-circuits before any setup so it works unconditionally.
	if showVersion {
		fmt.Println(versionString())
		os.Exit(0)
	}

	slogLogger := setupLogger(logLevel, logFormat)
	slog.SetDefault(slogLogger)
	ctrl.SetLogger(logr.FromSlogHandler(slogLogger.Handler()))
	klog.SetSlogLogger(slogLogger)
	setupLog.Info("starting nextdns-operator", "version", version, "commit", commit, "date", date)

	// Parse sync period
	syncDuration, err := time.ParseDuration(syncPeriod)
	if err != nil {
		setupLog.Error(err, "invalid sync period", "syncPeriod", syncPeriod)
		os.Exit(1)
	}

	setupLog.Info("drift detection configuration", "syncPeriod", syncDuration)

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), managerOptions(metricsAddr, probeAddr, enableLeaderElection))
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	gatewayAPIAvailable, referenceGrantAvailable := discoverOptionalAPIs(mgr.GetConfig())

	if err = (&controller.NextDNSProfileReconciler{
		Client:                  mgr.GetClient(),
		Scheme:                  mgr.GetScheme(),
		Recorder:                mgr.GetEventRecorder("nextdns-operator"),
		SyncPeriod:              syncDuration,
		ReferenceGrantAvailable: referenceGrantAvailable,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NextDNSProfile")
		os.Exit(1)
	}

	if err = (&controller.NextDNSAllowlistReconciler{
		Client:     mgr.GetClient(),
		Scheme:     mgr.GetScheme(),
		SyncPeriod: syncDuration,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NextDNSAllowlist")
		os.Exit(1)
	}

	if err = (&controller.NextDNSDenylistReconciler{
		Client:     mgr.GetClient(),
		Scheme:     mgr.GetScheme(),
		SyncPeriod: syncDuration,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NextDNSDenylist")
		os.Exit(1)
	}

	if err = (&controller.NextDNSTLDListReconciler{
		Client:     mgr.GetClient(),
		Scheme:     mgr.GetScheme(),
		SyncPeriod: syncDuration,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NextDNSTLDList")
		os.Exit(1)
	}

	if err = (&controller.NextDNSCoreDNSReconciler{
		Client:              mgr.GetClient(),
		Scheme:              mgr.GetScheme(),
		SyncPeriod:          syncDuration,
		GatewayAPIAvailable: gatewayAPIAvailable,
		GatewayClassName:    gatewayClassName,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NextDNSCoreDNS")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

// gatewayGroupVersion is the Gateway API version the operator's routes use.
// TCPRoute and UDPRoute are served at v1 from Gateway API v1.6.
const gatewayGroupVersion = "gateway.networking.k8s.io/v1"

// detectGatewayAPI reports whether gatewayGroupVersion serves every kind the
// operator needs (GatewayClass, TCPRoute, UDPRoute). When it does not, missing
// lists the absent kinds in a fixed order. Routes served only in v1alpha2 do
// not count: the operator no longer registers that version.
func detectGatewayAPI(lists []*metav1.APIResourceList) (available bool, missing []string) {
	served := map[string]bool{}
	for _, list := range lists {
		if list.GroupVersion != gatewayGroupVersion {
			continue
		}
		for _, resource := range list.APIResources {
			served[resource.Kind] = true
		}
	}
	for _, kind := range []string{"GatewayClass", "TCPRoute", "UDPRoute"} {
		if !served[kind] {
			missing = append(missing, kind)
		}
	}
	return len(missing) == 0, missing
}

// setupLogger creates a slog.Logger with the specified level and format.
func setupLogger(level, format string) *slog.Logger {
	var slogLevel slog.Level
	switch strings.ToLower(level) {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}

	var handler slog.Handler
	if strings.ToLower(format) == "text" {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slogLevel})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slogLevel})
	}
	return slog.New(handler)
}

// detectReferenceGrant reports whether gatewayGroupVersion serves
// ReferenceGrant (Gateway API v1.5+). It is checked on its own: a cluster may
// install the ReferenceGrant CRD without the rest of Gateway API. Without it
// every cross-namespace credentialsRef is refused.
func detectReferenceGrant(lists []*metav1.APIResourceList) bool {
	for _, list := range lists {
		if list.GroupVersion != gatewayGroupVersion {
			continue
		}
		for _, resource := range list.APIResources {
			if resource.Kind == "ReferenceGrant" {
				return true
			}
		}
	}
	return false
}

// discoveryErrorIsFatal reports whether a ServerGroupsAndResources error must
// stop startup: any error other than a partial group failure, or a partial
// failure that includes gatewayGroupVersion. Detection runs only at startup,
// so carrying on would refuse every granted cross-namespace credentialsRef and
// disable gateway support until the next restart; exiting lets the pod retry.
func discoveryErrorIsFatal(err error) bool {
	if err == nil {
		return false
	}
	failed, ok := discovery.GroupDiscoveryFailedErrorGroups(err)
	if !ok {
		return true
	}
	_, gatewayFailed := failed[schema.GroupVersion(gatewayv1.GroupVersion)]
	return gatewayFailed
}

// discoverOptionalAPIs detects, once at startup, whether the API server serves
// the Gateway API kinds the gateway support needs and ReferenceGrant, which
// cross-namespace credentialsRef needs. It exits when discovery fails in a way
// that could hide either.
func discoverOptionalAPIs(cfg *rest.Config) (gatewayAPIAvailable, referenceGrantAvailable bool) {
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		setupLog.Error(err, "unable to create discovery client")
		os.Exit(1)
	}

	_, apiResourceList, err := discoveryClient.ServerGroupsAndResources()
	if discoveryErrorIsFatal(err) {
		setupLog.Error(err, "API discovery failed; Gateway API and ReferenceGrant support cannot be detected", "group", gatewayGroupVersion)
		os.Exit(1)
	}
	if err != nil {
		setupLog.Info("Warning: could not fully discover API resources", "error", err)
	}

	gatewayAPIAvailable, missingGatewayKinds := detectGatewayAPI(apiResourceList)
	if gatewayAPIAvailable {
		setupLog.Info("Gateway API CRDs detected, enabling gateway support")
	} else {
		setupLog.Info("Gateway API support disabled: Gateway API CRDs v1.6+ with v1 TCPRoute/UDPRoute are required",
			"group", gatewayGroupVersion, "missingKinds", missingGatewayKinds)
	}

	referenceGrantAvailable = detectReferenceGrant(apiResourceList)
	if referenceGrantAvailable {
		setupLog.Info("ReferenceGrant detected, cross-namespace credentialsRef needs a ReferenceGrant in the Secret's namespace")
	} else {
		setupLog.Info("ReferenceGrant not detected, every cross-namespace credentialsRef is refused; "+
			"install the ReferenceGrant CRD (Gateway API v1.5+) and restart to allow them", "group", gatewayGroupVersion)
	}
	return gatewayAPIAvailable, referenceGrantAvailable
}

// managerOptions are the manager's options. The client never caches Secrets
// (controller.ManagerClientOptions): the ClusterRole grants only get on them.
func managerOptions(metricsAddr, probeAddr string, leaderElection bool) ctrl.Options {
	return ctrl.Options{
		Scheme: scheme,
		Client: controller.ManagerClientOptions(),
		Metrics: metricsserver.Options{
			BindAddress: metricsAddr,
		},
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         leaderElection,
		LeaderElectionID:       "nextdns-operator.nextdns.io",
	}
}
