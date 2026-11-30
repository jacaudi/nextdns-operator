package controller

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// updateGolden rewrites the request-log golden files instead of comparing.
// Accept a deliberate change with:
//
//	go test ./internal/controller -run TestReconcileRequestBodies -update
//	git diff internal/controller/testdata/nextdns_requests
var updateGolden = flag.Bool("update", false, "rewrite testdata golden files instead of comparing")

const (
	fakeProfileID = "abc123"
	fakeAPIKey    = "test-api-key"
)

// recordedRequest is one HTTP request the operator sent to the fake NextDNS API.
// Body is the request body as RFC 8785 canonical JSON; it is absent when the
// request had no body, and the JSON literal null when the body was null.
type recordedRequest struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   jsontext.Value `json:"body,omitzero"`
}

// fakeNextDNS is an httptest stand-in for api.nextdns.io. It records every
// request in arrival order and answers in the NextDNS wire format, so the
// operator's real client wrapper and SDK run unmodified against it.
type fakeNextDNS struct {
	t *testing.T

	// remoteRewrites is the JSON array GET /profiles/{id}/rewrites returns.
	remoteRewrites string
	// remoteDenylist is the JSON array GET /profiles/{id}/denylist returns; empty means [].
	remoteDenylist string

	mu       sync.Mutex
	requests []recordedRequest
}

func newFakeNextDNS(t *testing.T, remoteRewrites, remoteDenylist string) (*fakeNextDNS, *httptest.Server) {
	t.Helper()
	f := &fakeNextDNS{t: t, remoteRewrites: remoteRewrites, remoteDenylist: remoteDenylist}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

// Requests returns the recorded requests in arrival order.
func (f *fakeNextDNS) Requests() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeNextDNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("read request body: %v", err)
	}

	rec := recordedRequest{Method: r.Method, Path: r.URL.Path}
	if r.URL.RawQuery != "" {
		rec.Path += "?" + r.URL.Query().Encode() // Encode sorts by key
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		body := jsontext.Value(bytes.Clone(raw))
		if err := body.Canonicalize(); err != nil {
			f.t.Errorf("%s %s: body is not valid JSON: %v\n%s", r.Method, r.URL.Path, err, raw)
		}
		rec.Body = body
	}

	f.mu.Lock()
	f.requests = append(f.requests, rec)
	f.mu.Unlock()

	segments := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	writeJSON := func(data string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":%s}`, data)
	}

	switch {
	case r.Method == http.MethodPut && len(segments) == 3 && (segments[2] == "denylist" || segments[2] == "allowlist") && f.rejectListBody(w, raw):
		// answered by rejectListBody
	case r.Method == http.MethodPost && len(segments) == 1 && segments[0] == "profiles":
		writeJSON(fmt.Sprintf(`{"id":%q}`, fakeProfileID))
	case r.Method == http.MethodGet && len(segments) == 2 && segments[0] == "profiles":
		writeJSON(fmt.Sprintf(`{"id":%q,"name":"Baseline Profile","fingerprint":"fp-%s"}`, segments[1], segments[1]))
	case r.Method == http.MethodGet && len(segments) == 3 && segments[2] == "rewrites":
		writeJSON(f.remoteRewrites)
	case r.Method == http.MethodGet && len(segments) == 3 && segments[2] == "denylist":
		writeJSON(cmp.Or(f.remoteDenylist, `[]`))
	case r.Method == http.MethodPost && len(segments) == 3 && segments[2] == "rewrites":
		writeJSON(`{"id":"rw-created"}`)
	case r.Method == http.MethodGet && len(segments) == 3 && segments[2] == "setup":
		writeJSON(`{"ipv4":["45.90.28.0","45.90.30.0"],"ipv6":["2a07:a8c0::ab:c123","2a07:a8c1::ab:c123"],` +
			`"linkedIp":{"servers":["45.90.28.0"],"ip":"203.0.113.7","ddns":"home.example.net"},"dnscrypt":"sdns://fake"}`)
	case r.Method == http.MethodGet:
		// An unexpected read is recorded above and answered like the real API
		// answers an unknown resource, so the golden shows it.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"code":"notFound"}]}`)
	default:
		// NextDNS answers successful PATCH/PUT/DELETE with 204 No Content.
		w.WriteHeader(http.StatusNoContent)
	}
}

// rejectListBody answers like the live API when a denylist or allowlist PUT
// carries an ID it refuses (probe 3, R1), and reports whether it did. An ID
// starting with "*" answers 200 with a top-level errors array and the PUT is
// not applied; an ID with an uppercase ASCII letter answers 400 format "domain".
func (f *fakeNextDNS) rejectListBody(w http.ResponseWriter, raw []byte) bool {
	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return false
	}
	for _, e := range entries {
		switch {
		case strings.HasPrefix(e.ID, "*"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"errors":[{"code":"invalid"}]}`)
			return true
		case strings.ContainsFunc(e.ID, func(r rune) bool { return r >= 'A' && r <= 'Z' }):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"errors":[{"code":"format","source":{"pointer":"/0/id"}}]}`)
			return true
		}
	}
	return false
}

// fullSpec sets every field the operator writes to NextDNS. Booleans differ
// from their operator defaults where they can, and every list carries an
// inactive entry, so each mapping and each filter shows up in the body.
// settings.csam is the opposite of security.csam, to show precedence.
func fullSpec() nextdnsv1alpha1.NextDNSProfileSpec {
	return nextdnsv1alpha1.NextDNSProfileSpec{
		Name:           "Baseline Profile",
		CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-credentials"},
		AllowlistRefs:  []nextdnsv1alpha1.ListReference{{Name: "shared-allow"}},
		DenylistRefs:   []nextdnsv1alpha1.ListReference{{Name: "shared-deny"}},
		TLDListRefs:    []nextdnsv1alpha1.ListReference{{Name: "risky-tlds"}},
		Allowlist: []nextdnsv1alpha1.DomainEntry{
			{Domain: "inline-allow.example.com"},
			{Domain: "inline-allow-off.example.com", Active: new(false)},
		},
		Denylist: []nextdnsv1alpha1.DomainEntry{
			{Domain: "inline-deny.example.com", Active: new(true)},
			{Domain: "inline-deny-off.example.com", Active: new(false)},
		},
		Security: &nextdnsv1alpha1.SecuritySpec{
			ThreatIntelligenceFeeds: new(false),
			AIThreatDetection:       new(true),
			GoogleSafeBrowsing:      new(false),
			Cryptojacking:           new(true),
			DNSRebinding:            new(false),
			IDNHomographs:           new(true),
			Typosquatting:           new(false),
			DGA:                     new(true),
			NRD:                     new(true),
			DDNS:                    new(true),
			Parking:                 new(false),
			CSAM:                    new(true),

			HighRiskTLDs:                    new(true),
			NewlyActiveDomains:              new(false),
			AlgorithmicallyGeneratedDomains: new(true),
			FreeHostingDomains:              new(false),
			TunnelingEndpoints:              new(true),
			DataDropServices:                new(false),
			ResidentialHosting:              new(true),
			UntrustedCertificates:           new(false),
			FastFluxNetworks:                new(true),
			DNSDataExfiltration:             new(false),
			DNSPayloadDelivery:              new(true),
			DecentralizedWebGateways:        new(false),
		},
		Privacy: &nextdnsv1alpha1.PrivacySpec{
			Blocklists: []nextdnsv1alpha1.BlocklistEntry{
				{ID: "nextdns-recommended"},
				{ID: "oisd", Active: new(true)},
				{ID: "energized", Active: new(false)},
			},
			Natives: []nextdnsv1alpha1.NativeEntry{
				{ID: "apple"},
				{ID: "windows", Active: new(false)},
				{ID: "samsung", Active: new(true)},
			},
			DisguisedTrackers: new(false),
			AllowAffiliate:    new(true),
			RotatingAdDomains: new(true),
		},
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{
			Categories: []nextdnsv1alpha1.CategoryEntry{
				{ID: "porn"},
				{ID: "gambling", Active: new(true), Recreation: new(true)},
				{ID: "dating", Active: new(false)},
			},
			Services: []nextdnsv1alpha1.ServiceEntry{
				{ID: "tiktok"},
				{ID: "fortnite", Active: new(false)},
				{ID: "instagram", Active: new(true), Recreation: new(true)},
			},
			SafeSearch:            new(true),
			YouTubeRestrictedMode: new(true),
			BlockBypass:           new(true),
			Recreation: &nextdnsv1alpha1.RecreationSpec{
				Timezone: "Europe/Paris",
				Times: nextdnsv1alpha1.RecreationTimes{
					Monday:   &nextdnsv1alpha1.RecreationInterval{Start: "18:00:00", End: "20:00:00"},
					Saturday: &nextdnsv1alpha1.RecreationInterval{Start: "09:00:00", End: "21:30:00"},
				},
			},
		},
		Rewrites: []nextdnsv1alpha1.RewriteEntry{
			{From: "router.lan", To: "192.168.1.1"},
			{From: "nas.lan", To: "192.168.1.10", Active: new(true)},
			{From: "old.lan", To: "10.0.0.9", Active: new(false)},
		},
		Settings: &nextdnsv1alpha1.SettingsSpec{
			Logs: &nextdnsv1alpha1.LogsSpec{
				Enabled:       new(true),
				LogClientsIPs: new(true),
				LogDomains:    new(false),
				Retention:     "30d",
				Location:      "eu",
			},
			BlockPage: &nextdnsv1alpha1.BlockPageSpec{Enabled: new(false)},
			Performance: &nextdnsv1alpha1.PerformanceSpec{
				ECS:             new(false),
				CacheBoost:      new(true),
				CNAMEFlattening: new(false),
			},
			Web3: new(true),
			BAV:  new(true),
			CSAM: new(false),
		},
	}
}

// defaultsSpec leaves every optional value unset or inactive: it records the
// operator defaults, the all-inactive list bodies, and an explicit rewrite clear.
func defaultsSpec() nextdnsv1alpha1.NextDNSProfileSpec {
	return nextdnsv1alpha1.NextDNSProfileSpec{
		Name:           "Baseline Profile",
		CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-credentials"},
		Security:       &nextdnsv1alpha1.SecuritySpec{},
		Privacy: &nextdnsv1alpha1.PrivacySpec{
			Blocklists: []nextdnsv1alpha1.BlocklistEntry{{ID: "oisd", Active: new(false)}},
			Natives:    []nextdnsv1alpha1.NativeEntry{{ID: "apple", Active: new(false)}},
		},
		ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{
			Categories: []nextdnsv1alpha1.CategoryEntry{{ID: "porn", Active: new(false)}},
			Services:   []nextdnsv1alpha1.ServiceEntry{{ID: "tiktok", Active: new(false)}},
		},
		Settings:  &nextdnsv1alpha1.SettingsSpec{},
		Rewrites:  []nextdnsv1alpha1.RewriteEntry{},
		Denylist:  []nextdnsv1alpha1.DomainEntry{},
		Allowlist: []nextdnsv1alpha1.DomainEntry{},
	}
}

// referencedLists are the list CRs fullSpec points at.
func referencedLists() []client.Object {
	return []client.Object{
		&nextdnsv1alpha1.NextDNSAllowlist{
			ObjectMeta: metav1.ObjectMeta{Name: "shared-allow", Namespace: "default"},
			Spec: nextdnsv1alpha1.NextDNSAllowlistSpec{Domains: []nextdnsv1alpha1.DomainEntry{
				{Domain: "ref-allow.example.com"},
				{Domain: "ref-allow-off.example.com", Active: new(false)},
			}},
		},
		&nextdnsv1alpha1.NextDNSDenylist{
			ObjectMeta: metav1.ObjectMeta{Name: "shared-deny", Namespace: "default"},
			Spec: nextdnsv1alpha1.NextDNSDenylistSpec{Domains: []nextdnsv1alpha1.DomainEntry{
				{Domain: "ref-deny.example.com"},
				{Domain: "ref-deny-off.example.com", Active: new(false)},
			}},
		},
		&nextdnsv1alpha1.NextDNSTLDList{
			ObjectMeta: metav1.ObjectMeta{Name: "risky-tlds", Namespace: "default"},
			Spec: nextdnsv1alpha1.NextDNSTLDListSpec{TLDs: []nextdnsv1alpha1.TLDEntry{
				{TLD: "zip"},
				{TLD: "mov", Active: new(true)},
				{TLD: "xyz", Active: new(false)},
			}},
		},
		&nextdnsv1alpha1.NextDNSTLDList{
			ObjectMeta: metav1.ObjectMeta{Name: "owner-tlds", Namespace: "default"},
			Spec: nextdnsv1alpha1.NextDNSTLDListSpec{TLDs: []nextdnsv1alpha1.TLDEntry{
				{TLD: "tk"},
				{TLD: "xyz"},
			}},
		},
	}
}

// appliedStatus is a status whose appliedTLDs record carries a valid digest.
func appliedStatus(ids ...string) nextdnsv1alpha1.NextDNSProfileStatus {
	return nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: ids, AppliedTLDsDigest: appliedTLDsDigest(fakeAPIKey, fakeProfileID, ids)}
}

// tldOnlySpec has a TLD list as its only denylist source.
func tldOnlySpec() nextdnsv1alpha1.NextDNSProfileSpec {
	return nextdnsv1alpha1.NextDNSProfileSpec{
		Name:           "Baseline Profile",
		CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-credentials"},
		TLDListRefs:    []nextdnsv1alpha1.ListReference{{Name: "owner-tlds"}},
	}
}

// TestReconcileRequestBodies runs one reconcile per path through the real
// NextDNS client wrapper against a recording fake API, and compares the
// ordered request log (method, path, canonical body) with a golden file.
// The golden is the SDK-migration baseline: any change in what the operator
// sends to NextDNS shows up as a diff in testdata/nextdns_requests.
func TestReconcileRequestBodies(t *testing.T) {
	const stale = `[{"id":"rw-keep","name":"router.lan","type":"A","content":"192.168.1.1"},` +
		`{"id":"rw-stale","name":"stale.lan","type":"A","content":"10.0.0.5"}]`
	const remoteWithZip = `[{"id":"bad.example","active":true},{"id":"zip","active":true}]`

	tests := []struct {
		name           string
		spec           nextdnsv1alpha1.NextDNSProfileSpec
		statusID       string // status.profileID before the reconcile
		deleting       bool
		remoteRewrites string
		remoteDenylist string
		status         nextdnsv1alpha1.NextDNSProfileStatus // overrides; ProfileID comes from statusID
		wantApplied    []string                             // status.appliedTLDs after the reconcile
	}{
		// No profile ID anywhere: POST /profiles, then the full sync.
		{name: "create", spec: fullSpec(), remoteRewrites: `[]`, wantApplied: []string{"zip", "mov", "xyz"}},
		// spec.profileID set: adopt the existing profile, then the full sync.
		{name: "adopt", spec: func() nextdnsv1alpha1.NextDNSProfileSpec {
			s := fullSpec()
			s.ProfileID = fakeProfileID
			return s
		}(), remoteRewrites: `[]`, wantApplied: []string{"zip", "mov", "xyz"}},
		// status.profileID set: steady-state resync; one rewrite kept, one stale.
		{name: "update", spec: fullSpec(), statusID: fakeProfileID, remoteRewrites: stale, wantApplied: []string{"zip", "mov", "xyz"}},
		// Defaults, all-inactive lists and an explicit rewrite clear.
		{name: "defaults", spec: defaultsSpec(), statusID: fakeProfileID, remoteRewrites: stale},
		// Deleting a profile the operator created: DELETE /profiles/{id}.
		{name: "delete", spec: fullSpec(), statusID: fakeProfileID, deleting: true, remoteRewrites: `[]`},
		// A TLD list is the only denylist source: the remote domain entries are kept,
		// the entries the operator applied before (zip) are replaced.
		{
			name: "tld-only", spec: tldOnlySpec(), statusID: fakeProfileID,
			status:         appliedStatus("zip"),
			remoteDenylist: remoteWithZip, wantApplied: []string{"tk", "xyz"},
		},
		// First sync of a TLD-only profile against an empty remote denylist: the
		// real SDK decodes {"data":[]} as an empty list, which must pass the
		// empty-response guard and lead to a PUT of the TLD piece.
		{
			name: "tld-only-empty-remote", spec: tldOnlySpec(), statusID: fakeProfileID,
			remoteDenylist: `[]`, wantApplied: []string{"tk", "xyz"},
		},
		// The remote already holds exactly what the sync would write (any order):
		// no PUT, and the applied record stays.
		{
			name: "tld-only-unchanged", spec: tldOnlySpec(), statusID: fakeProfileID,
			status:         appliedStatus("tk", "xyz"),
			remoteDenylist: `[{"id":"xyz","active":true},{"id":"tk","active":true},{"id":"bad.example","active":true}]`,
			wantApplied:    []string{"tk", "xyz"},
		},
		// Inline domains manage the domain piece: no read, the remote domains are replaced.
		{
			name: "tld-and-domains", statusID: fakeProfileID,
			spec: func() nextdnsv1alpha1.NextDNSProfileSpec {
				s := tldOnlySpec()
				s.Denylist = []nextdnsv1alpha1.DomainEntry{{Domain: "ads.example"}}
				return s
			}(),
			status:         nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: []string{"zip"}},
			remoteDenylist: remoteWithZip, wantApplied: []string{"tk", "xyz"},
		},
		// An explicit empty denylist clears the domain piece; the TLD piece stays.
		{
			name: "tld-and-empty-denylist", statusID: fakeProfileID,
			spec: func() nextdnsv1alpha1.NextDNSProfileSpec {
				s := tldOnlySpec()
				s.Denylist = []nextdnsv1alpha1.DomainEntry{}
				return s
			}(),
			status:         nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: []string{"zip"}},
			remoteDenylist: remoteWithZip, wantApplied: []string{"tk", "xyz"},
		},
		// Every TLD list ref removed: only the entries the operator applied go.
		{
			name: "tld-refs-removed", statusID: fakeProfileID,
			spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Name:           "Baseline Profile",
				CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "nextdns-credentials"},
			},
			status:         appliedStatus("tk", "xyz"),
			remoteDenylist: `[{"id":"bad.example","active":true},{"id":"tk","active":true},{"id":"xyz","active":true}]`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api, srv := newFakeNextDNS(t, tc.remoteRewrites, tc.remoteDenylist)

			status := tc.status
			status.ProfileID = tc.statusID
			profile := &nextdnsv1alpha1.NextDNSProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "baseline",
					Namespace:  "default",
					Generation: 1,
					Finalizers: []string{FinalizerName},
				},
				Spec:   tc.spec,
				Status: status,
			}
			if tc.deleting {
				profile.DeletionTimestamp = new(metav1.Now())
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nextdns-credentials", Namespace: "default"},
				Data:       map[string][]byte{"api-key": []byte(fakeAPIKey)},
			}

			scheme := newTestScheme()
			k8s := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(append(referencedLists(), profile, secret)...).
				WithStatusSubresource(profile).
				WithInterceptorFuncs(interceptor.Funcs{Get: keepEmptyLists(tc.spec)}).
				Build()

			reconciler := &NextDNSProfileReconciler{
				Client: k8s,
				Scheme: scheme,
				ClientFactory: func(apiKey string) (nextdns.ClientInterface, error) {
					return nextdns.NewClient(apiKey, nextdns.WithBaseURL(srv.URL))
				},
			}

			key := types.NamespacedName{Name: profile.Name, Namespace: profile.Namespace}
			if _, err := reconciler.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatalf("Reconcile: %v", err)
			}

			if !tc.deleting {
				got := &nextdnsv1alpha1.NextDNSProfile{}
				if err := k8s.Get(t.Context(), key, got); err != nil {
					t.Fatalf("get profile: %v", err)
				}
				synced := apimeta.FindStatusCondition(got.Status.Conditions, ConditionTypeSynced)
				if synced == nil || synced.Status != metav1.ConditionTrue {
					t.Fatalf("profile not synced: %+v", synced)
				}
				if !slices.Equal(got.Status.AppliedTLDs, tc.wantApplied) {
					t.Fatalf("status.appliedTLDs = %v, want %v", got.Status.AppliedTLDs, tc.wantApplied)
				}
				if want := appliedTLDsDigest(fakeAPIKey, fakeProfileID, tc.wantApplied); got.Status.AppliedTLDsDigest != want {
					t.Fatalf("status.appliedTLDsDigest = %q, want %q", got.Status.AppliedTLDsDigest, want)
				}
			}

			assertGolden(t, filepath.Join("testdata", "nextdns_requests", tc.name+".json"), api.Requests())
		})
	}
}

// keepEmptyLists restores an explicit `rewrites: []`, `denylist: []` or
// `allowlist: []` on Get. The fake client round-trips objects through
// encoding/json, whose omitempty turns [] into nil; a real API server returns
// the [] the user wrote, which the operator treats as "clear every remote
// entry".
func keepEmptyLists(spec nextdnsv1alpha1.NextDNSProfileSpec) func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
	return func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
		if err := c.Get(ctx, key, obj, opts...); err != nil {
			return err
		}
		p, ok := obj.(*nextdnsv1alpha1.NextDNSProfile)
		if !ok {
			return nil
		}
		if spec.Rewrites != nil && len(spec.Rewrites) == 0 {
			p.Spec.Rewrites = []nextdnsv1alpha1.RewriteEntry{}
		}
		if spec.Denylist != nil && len(spec.Denylist) == 0 {
			p.Spec.Denylist = []nextdnsv1alpha1.DomainEntry{}
		}
		if spec.Allowlist != nil && len(spec.Allowlist) == 0 {
			p.Spec.Allowlist = []nextdnsv1alpha1.DomainEntry{}
		}
		if spec.Privacy != nil && spec.Privacy.Natives != nil && len(spec.Privacy.Natives) == 0 && p.Spec.Privacy != nil {
			p.Spec.Privacy.Natives = []nextdnsv1alpha1.NativeEntry{}
		}
		return nil
	}
}

func assertGolden(t *testing.T, path string, requests []recordedRequest) {
	t.Helper()

	got, err := json.Marshal(requests, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatalf("marshal request log: %v", err)
	}
	got = append(got, '\n')

	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if bytes.Equal(got, want) {
		return
	}

	gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("NextDNS request log differs from %s at line %d:\n  want: %s\n  got:  %s\n"+
				"if the change is deliberate, run with -update and review git diff\nfull log:\n%s",
				path, i+1, w, g, got)
		}
	}
}
