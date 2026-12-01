package main

import (
	"errors"
	"go/parser"
	"go/token"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestSetupLogger_DefaultLevel(t *testing.T) {
	logger := setupLogger("info", "json")
	require.NotNil(t, logger)

	handler := logger.Handler()
	_, ok := handler.(*slog.JSONHandler)
	assert.True(t, ok, "expected JSONHandler for format=json")
}

func TestSetupLogger_DebugLevel(t *testing.T) {
	logger := setupLogger("debug", "json")
	require.NotNil(t, logger)

	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelDebug))
}

func TestSetupLogger_WarnLevel(t *testing.T) {
	logger := setupLogger("warn", "json")
	require.NotNil(t, logger)

	assert.False(t, logger.Handler().Enabled(t.Context(), slog.LevelInfo))
	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelWarn))
}

func TestSetupLogger_ErrorLevel(t *testing.T) {
	logger := setupLogger("error", "json")
	require.NotNil(t, logger)

	assert.False(t, logger.Handler().Enabled(t.Context(), slog.LevelWarn))
	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelError))
}

func TestSetupLogger_UnknownLevelDefaultsToInfo(t *testing.T) {
	logger := setupLogger("garbage", "json")
	require.NotNil(t, logger)

	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelInfo))
	assert.False(t, logger.Handler().Enabled(t.Context(), slog.LevelDebug))
}

func TestSetupLogger_TextFormat(t *testing.T) {
	logger := setupLogger("info", "text")
	require.NotNil(t, logger)

	handler := logger.Handler()
	_, ok := handler.(*slog.TextHandler)
	assert.True(t, ok, "expected TextHandler for format=text")
}

func TestSetupLogger_UnknownFormatDefaultsToJSON(t *testing.T) {
	logger := setupLogger("info", "garbage")
	require.NotNil(t, logger)

	handler := logger.Handler()
	_, ok := handler.(*slog.JSONHandler)
	assert.True(t, ok, "expected JSONHandler for unknown format")
}

func TestSetupLogger_CaseInsensitiveLevel(t *testing.T) {
	logger := setupLogger("DEBUG", "json")
	require.NotNil(t, logger)

	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelDebug))
}

func TestSetupLogger_CaseInsensitiveFormat(t *testing.T) {
	logger := setupLogger("info", "TEXT")
	require.NotNil(t, logger)

	handler := logger.Handler()
	_, ok := handler.(*slog.TextHandler)
	assert.True(t, ok, "expected TextHandler for format=TEXT (uppercase)")
}

func gatewayList(groupVersion string, kinds ...string) *metav1.APIResourceList {
	list := &metav1.APIResourceList{GroupVersion: groupVersion}
	for _, kind := range kinds {
		list.APIResources = append(list.APIResources, metav1.APIResource{Kind: kind})
	}
	return list
}

func TestDetectGatewayAPI(t *testing.T) {
	tests := []struct {
		name        string
		lists       []*metav1.APIResourceList
		wantOK      bool
		wantMissing []string
	}{
		{
			name: "all three kinds served in v1",
			lists: []*metav1.APIResourceList{
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "Gateway", "TCPRoute", "UDPRoute"),
			},
			wantOK: true,
		},
		{
			name: "only GatewayClass served in v1",
			lists: []*metav1.APIResourceList{
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "Gateway"),
			},
			wantMissing: []string{"TCPRoute", "UDPRoute"},
		},
		{
			name: "routes served only in v1alpha2",
			lists: []*metav1.APIResourceList{
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "Gateway"),
				gatewayList("gateway.networking.k8s.io/v1alpha2", "TCPRoute", "UDPRoute"),
			},
			wantMissing: []string{"TCPRoute", "UDPRoute"},
		},
		{
			name:        "empty discovery",
			wantMissing: []string{"GatewayClass", "TCPRoute", "UDPRoute"},
		},
		{
			name: "partial discovery keeps a complete gateway group",
			lists: []*metav1.APIResourceList{
				gatewayList("apps/v1", "Deployment"),
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "TCPRoute", "UDPRoute"),
			},
			wantOK: true,
		},
		{
			name: "partial discovery lost the gateway group",
			lists: []*metav1.APIResourceList{
				gatewayList("apps/v1", "Deployment"),
			},
			wantMissing: []string{"GatewayClass", "TCPRoute", "UDPRoute"},
		},
		{
			name: "kinds split across the group are not combined from other versions",
			lists: []*metav1.APIResourceList{
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "TCPRoute"),
				gatewayList("gateway.networking.k8s.io/v1alpha2", "UDPRoute"),
			},
			wantMissing: []string{"UDPRoute"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotOK, gotMissing := detectGatewayAPI(tt.lists)
			assert.Equal(t, tt.wantOK, gotOK)
			assert.Equal(t, tt.wantMissing, gotMissing)
		})
	}
}

func TestDetectReferenceGrant(t *testing.T) {
	tests := []struct {
		name  string
		lists []*metav1.APIResourceList
		want  bool
	}{
		{
			name:  "served in v1 alone",
			lists: []*metav1.APIResourceList{gatewayList("gateway.networking.k8s.io/v1", "ReferenceGrant")},
			want:  true,
		},
		{
			name: "served in v1 with the rest of Gateway API",
			lists: []*metav1.APIResourceList{
				gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "Gateway", "ReferenceGrant"),
				gatewayList("gateway.networking.k8s.io/v1beta1", "ReferenceGrant"),
			},
			want: true,
		},
		{
			name:  "served only in v1beta1",
			lists: []*metav1.APIResourceList{gatewayList("gateway.networking.k8s.io/v1beta1", "ReferenceGrant")},
		},
		{
			name:  "Gateway API without ReferenceGrant",
			lists: []*metav1.APIResourceList{gatewayList("gateway.networking.k8s.io/v1", "GatewayClass", "TCPRoute", "UDPRoute")},
		},
		{name: "empty discovery"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, detectReferenceGrant(tt.lists))
		})
	}
}

// TestMainEmbedsTZData pins the time/tzdata import: the image is FROM scratch
// and has no zoneinfo, and recreation timezones are checked with time.LoadLocation.
func TestMainEmbedsTZData(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ImportsOnly)
	require.NoError(t, err)

	var paths []string
	for _, imp := range f.Imports {
		paths = append(paths, imp.Path.Value)
	}
	assert.Contains(t, paths, `"time/tzdata"`)
}

// A discovery error is fatal unless it is a partial failure of groups other
// than Gateway API v1: missing that group would silently refuse every granted
// cross-namespace credentialsRef and disable gateway support until restart.
func TestDiscoveryErrorIsFatal(t *testing.T) {
	failed := func(gvs ...schema.GroupVersion) error {
		groups := map[schema.GroupVersion]error{}
		for _, gv := range gvs {
			groups[gv] = errors.New("unavailable")
		}
		return &discovery.ErrGroupDiscoveryFailed{Groups: groups}
	}
	gatewayV1 := schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1"}

	assert.False(t, discoveryErrorIsFatal(nil))
	assert.False(t, discoveryErrorIsFatal(failed(schema.GroupVersion{Group: "metrics.k8s.io", Version: "v1beta1"})))
	assert.True(t, discoveryErrorIsFatal(failed(gatewayV1)))
	assert.True(t, discoveryErrorIsFatal(failed(schema.GroupVersion{Group: "metrics.k8s.io", Version: "v1beta1"}, gatewayV1)))
	assert.True(t, discoveryErrorIsFatal(errors.New("connection refused")))
}

// The manager must read Secrets live: the ClusterRole grants only get on
// Secrets, so a cached read would start an informer that can never sync.
func TestManagerOptions_SecretsUncached(t *testing.T) {
	opts := managerOptions(":8080", ":8081", false)
	require.NotNil(t, opts.Client.Cache)
	assert.True(t, slices.ContainsFunc(opts.Client.Cache.DisableFor, func(o client.Object) bool {
		_, ok := o.(*corev1.Secret)
		return ok
	}), "Secrets are read from the cache")
	assert.Equal(t, scheme, opts.Scheme)
}
