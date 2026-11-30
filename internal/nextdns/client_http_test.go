package nextdns

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// httpCall is one request the fake API received.
type httpCall struct {
	Method string
	Path   string
	Body   string
}

// newRecordingClient returns a Client pointed at an httptest server that
// records every request. getBodies maps "GET <path>" to a canned JSON answer;
// anything else answers 204.
func newRecordingClient(t *testing.T, getBodies map[string]string) (*Client, func() []httpCall) {
	t.Helper()

	var (
		mu    sync.Mutex
		calls []httpCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		mu.Lock()
		calls = append(calls, httpCall{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		mu.Unlock()

		if canned, ok := getBodies[r.Method+" "+r.URL.Path]; ok {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, canned)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient("k", WithBaseURL(srv.URL))
	require.NoError(t, err)

	return c, func() []httpCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]httpCall(nil), calls...)
	}
}

func TestClientUpdateSettings_CSAMOnly(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateSettings(t.Context(), "p1", nil, new(true)))

	got := requests()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPatch, got[0].Method)
	assert.Equal(t, "/profiles/p1/settings", got[0].Path)
	assert.JSONEq(t, `{"csam":true}`, got[0].Body)
}

func TestClientUpdateSettings_NothingToSend(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateSettings(t.Context(), "p1", nil, nil))

	assert.Empty(t, requests())
}

func TestClientUpdateSettings_ZeroRetentionAndLocationOmitted(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	cfg := &SettingsConfig{LogsEnabled: true, LogRetention: 0, Location: ""}
	require.NoError(t, c.UpdateSettings(t.Context(), "p1", cfg, nil))

	got := requests()
	require.Len(t, got, 1)
	assert.JSONEq(t, `{
		"logs":{"enabled":true,"drop":{"ip":true,"domain":true}},
		"blockPage":{"enabled":false},
		"performance":{"ecs":false,"cacheBoost":false,"cnameFlattening":false},
		"web3":false,
		"bav":false
	}`, got[0].Body)
}

func TestClientUpdateSecurity_SendsEveryResolvedValue(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateSecurity(t.Context(), "p1", &SecurityConfig{ThreatIntelligenceFeeds: true}))

	got := requests()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPatch, got[0].Method)
	assert.Equal(t, "/profiles/p1/security", got[0].Path)
	assert.JSONEq(t, `{
		"threatIntelligenceFeeds":true,
		"aiThreatDetection":false,
		"googleSafeBrowsing":false,
		"cryptojacking":false,
		"dnsRebinding":false,
		"nrd":false,
		"ddns":false,
		"parking":false
	}`, got[0].Body)
}

func TestClientSyncRewrites_NilFieldsNoPanic(t *testing.T) {
	c, requests := newRecordingClient(t, map[string]string{
		"GET /profiles/p1/rewrites": `{"data":[{"id":"r1"}]}`,
	})

	require.NoError(t, c.SyncRewrites(t.Context(), "p1", nil))

	got := requests()
	require.Len(t, got, 2)
	assert.Equal(t, httpCall{Method: http.MethodGet, Path: "/profiles/p1/rewrites"}, got[0])
	assert.Equal(t, httpCall{Method: http.MethodDelete, Path: "/profiles/p1/rewrites/r1"}, got[1])
}

func TestClientUpdateParentalControl_Recreation(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	cfg := &ParentalControlConfig{
		Categories: []ParentalControlEntry{{ID: "gambling", Recreation: true}},
		Services:   []ParentalControlEntry{{ID: "tiktok", Recreation: false}},
		Recreation: &RecreationConfig{
			Timezone: "Europe/Paris",
			Monday:   &RecreationInterval{Start: "18:00:00", End: "20:00:00"},
		},
	}
	require.NoError(t, c.UpdateParentalControl(t.Context(), "p1", cfg))

	got := requests()
	require.Len(t, got, 3)
	assert.Equal(t, http.MethodPatch, got[0].Method)
	assert.Equal(t, "/profiles/p1/parentalControl", got[0].Path)
	assert.JSONEq(t, `{"recreation":{"times":{"monday":{"start":"18:00:00","end":"20:00:00"}},"timezone":"Europe/Paris"},"safeSearch":false,"youtubeRestrictedMode":false,"blockBypass":false}`, got[0].Body)
	assert.Equal(t, http.MethodPut, got[1].Method)
	assert.Equal(t, "/profiles/p1/parentalControl/categories", got[1].Path)
	assert.JSONEq(t, `[{"id":"gambling","active":true,"recreation":true}]`, got[1].Body)
	assert.Equal(t, http.MethodPut, got[2].Method)
	assert.Equal(t, "/profiles/p1/parentalControl/services", got[2].Path)
	assert.JSONEq(t, `[{"id":"tiktok","active":true,"recreation":false}]`, got[2].Body)
}

func TestClientUpdateParentalControl_NoRecreationKey(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateParentalControl(t.Context(), "p1", &ParentalControlConfig{}))

	got := requests()
	require.Len(t, got, 1)
	assert.NotContains(t, got[0].Body, "recreation")
}

func TestClientUpdateSecurity_OptionalTogglesPassThrough(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	cfg := &SecurityConfig{HighRiskTLDs: new(true), FastFluxNetworks: new(false)}
	require.NoError(t, c.UpdateSecurity(t.Context(), "p1", cfg))

	got := requests()
	require.Len(t, got, 1)
	assert.JSONEq(t, `{
		"threatIntelligenceFeeds":false,
		"aiThreatDetection":false,
		"googleSafeBrowsing":false,
		"cryptojacking":false,
		"dnsRebinding":false,
		"nrd":false,
		"ddns":false,
		"parking":false,
		"highRiskTlds":true,
		"fastFluxNetworks":false
	}`, got[0].Body)
}

func TestClientSyncPrivacyBlocklists_EmptySendsArray(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.SyncPrivacyBlocklists(t.Context(), "p1", []string{}))

	got := requests()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPut, got[0].Method)
	assert.Equal(t, "/profiles/p1/privacy/blocklists", got[0].Path)
	assert.JSONEq(t, "[]", got[0].Body)
}

func TestClientSyncPrivacyNatives_EmptySendsArray(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.SyncPrivacyNatives(t.Context(), "p1", []string{}))

	got := requests()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPut, got[0].Method)
	assert.Equal(t, "/profiles/p1/privacy/natives", got[0].Path)
	assert.JSONEq(t, "[]", got[0].Body)
}

func TestClientUpdateParentalControl_NilListsNotSent(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateParentalControl(t.Context(), "p1", &ParentalControlConfig{Categories: nil, Services: nil}))

	got := requests()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPatch, got[0].Method)
}

func TestClientUpdateParentalControl_EmptyListsSent(t *testing.T) {
	c, requests := newRecordingClient(t, nil)

	require.NoError(t, c.UpdateParentalControl(t.Context(), "p1", &ParentalControlConfig{Categories: []ParentalControlEntry{}}))

	got := requests()
	require.Len(t, got, 2)
	assert.Equal(t, http.MethodPut, got[1].Method)
	assert.Equal(t, "/profiles/p1/parentalControl/categories", got[1].Path)
	assert.JSONEq(t, "[]", got[1].Body)
}

// TestClientSyncDenylist_HTTP200ErrorsIsAnError pins the SDK behaviour the
// operator relies on: NextDNS answers a refused PUT (for example an ID like
// "*.wild.example") with HTTP 200 and a top-level errors array, and the SDK
// turns that into an error rather than a success.
func TestClientSyncDenylist_HTTP200ErrorsIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"errors":[{"code":"invalid"}]}`)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient("k", WithBaseURL(srv.URL))
	require.NoError(t, err)

	err = c.SyncDenylist(t.Context(), "p1", []DomainEntry{{Domain: "*.wild.example", Active: true}})

	require.Error(t, err)
}

func TestClientSyncRewrites_NilElementSkipped(t *testing.T) {
	c, requests := newRecordingClient(t, map[string]string{
		"GET /profiles/p1/rewrites": `{"data":[null,{"id":"r1"}]}`,
	})

	require.NotPanics(t, func() {
		require.NoError(t, c.SyncRewrites(t.Context(), "p1", nil))
	})

	got := requests()
	require.Len(t, got, 2)
	assert.Equal(t, httpCall{Method: http.MethodDelete, Path: "/profiles/p1/rewrites/r1"}, got[1])
}

// A rewrite removed in the dashboard between the list and the delete is
// already gone: the 404 on its delete is not a failure.
func TestClientSyncRewrites_DeleteOfVanishedRewriteSucceeds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"id":"r1","name":"old.example","content":"1.2.3.4"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"code":"notFound"}]}`)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient("k", WithBaseURL(srv.URL))
	require.NoError(t, err)

	assert.NoError(t, c.SyncRewrites(t.Context(), "p1", nil))
}
