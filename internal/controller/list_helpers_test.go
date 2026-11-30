package controller

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

func TestDenylistWithTLDs(t *testing.T) {
	tests := []struct {
		name     string
		denylist []nextdns.DomainEntry
		tlds     []nextdns.DomainEntry
		want     []nextdns.DomainEntry
	}{
		{
			name:     "mixed",
			denylist: []nextdns.DomainEntry{{Domain: "a.com", Active: true}, {Domain: "b.com", Active: false}},
			tlds:     []nextdns.DomainEntry{{Domain: "zip", Active: true}, {Domain: "mov", Active: false}},
			want: []nextdns.DomainEntry{
				{Domain: "a.com", Active: true}, {Domain: "b.com", Active: false},
				{Domain: "zip", Active: true}, {Domain: "mov", Active: false},
			},
		},
		{
			name:     "TLD also inactive in denylist",
			denylist: []nextdns.DomainEntry{{Domain: "zip", Active: false}},
			tlds:     []nextdns.DomainEntry{{Domain: "zip", Active: true}},
			want:     []nextdns.DomainEntry{{Domain: "zip", Active: true}},
		},
		{
			name:     "TLD list wins with its own active flag",
			denylist: []nextdns.DomainEntry{{Domain: "co.uk", Active: true}},
			tlds:     []nextdns.DomainEntry{{Domain: "co.uk", Active: false}},
			want:     []nextdns.DomainEntry{{Domain: "co.uk", Active: false}},
		},
		{
			name: "duplicate inside the TLD piece",
			tlds: []nextdns.DomainEntry{{Domain: "zip", Active: false}, {Domain: "zip", Active: true}},
			want: []nextdns.DomainEntry{{Domain: "zip", Active: true}},
		},
		{
			name:     "duplicate inside denylist",
			denylist: []nextdns.DomainEntry{{Domain: "x.com", Active: true}, {Domain: "x.com", Active: false}},
			want:     []nextdns.DomainEntry{{Domain: "x.com", Active: true}},
		},
		{
			name:     "first occurrence order",
			denylist: []nextdns.DomainEntry{{Domain: "c.com", Active: true}, {Domain: "a.com", Active: true}},
			tlds:     []nextdns.DomainEntry{{Domain: "b", Active: true}},
			want: []nextdns.DomainEntry{
				{Domain: "c.com", Active: true}, {Domain: "a.com", Active: true}, {Domain: "b", Active: true},
			},
		},
		{
			name: "both nil",
			want: []nextdns.DomainEntry{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := denylistWithTLDs(tt.denylist, tt.tlds)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRemoteDomainPiece(t *testing.T) {
	tests := []struct {
		name    string
		remote  []nextdns.DomainEntry
		applied []string
		tlds    []nextdns.DomainEntry
		want    []nextdns.DomainEntry
	}{
		{
			name:    "drops applied TLDs",
			remote:  []nextdns.DomainEntry{{Domain: "bad.example", Active: true}, {Domain: "zip", Active: true}},
			applied: []string{"zip"},
			tlds:    []nextdns.DomainEntry{{Domain: "tk", Active: true}, {Domain: "xyz", Active: true}},
			want:    []nextdns.DomainEntry{{Domain: "bad.example", Active: true}},
		},
		{
			name:   "drops current TLDs",
			remote: []nextdns.DomainEntry{{Domain: "bad.example", Active: false}, {Domain: "tk", Active: true}},
			tlds:   []nextdns.DomainEntry{{Domain: "tk", Active: true}},
			want:   []nextdns.DomainEntry{{Domain: "bad.example", Active: false}},
		},
		{name: "empty remote", want: []nextdns.DomainEntry{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := remoteDomainPiece(tt.remote, tt.applied, tt.tlds)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTLDIDs(t *testing.T) {
	got := tldIDs([]nextdns.DomainEntry{{Domain: "tk", Active: true}, {Domain: "xyz", Active: false}, {Domain: "tk", Active: true}})
	assert.Equal(t, []string{"tk", "xyz"}, got)
	assert.Nil(t, tldIDs(nil))
}

func TestMergedListToSync(t *testing.T) {
	a := []nextdns.DomainEntry{{Domain: "a", Active: true}}
	tests := []struct {
		name    string
		merged  []nextdns.DomainEntry
		inline  bool
		refs    int
		want    []nextdns.DomainEntry
		wantNil bool
	}{
		{name: "entries win", merged: a, want: a},
		{name: "explicit empty, no refs", merged: []nextdns.DomainEntry{}, inline: true, want: []nextdns.DomainEntry{}},
		{name: "explicit empty, ref present", merged: []nextdns.DomainEntry{}, inline: true, refs: 1, wantNil: true},
		{name: "absent", merged: []nextdns.DomainEntry{}, wantNil: true},
		{name: "nil merged, explicit empty", merged: nil, inline: true, want: []nextdns.DomainEntry{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mergedListToSync(tc.merged, tc.inline, tc.refs)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("got %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("got nil, want non-nil")
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNormalizeDomainID(t *testing.T) {
	tests := []struct{ in, want string }{
		{"*.Ads.Example", "ads.example"},
		{"ads.example", "ads.example"},
		{"Upper.Example.COM", "upper.example.com"},
		{"*.*.x.example", "*.x.example"}, // only one leading "*." is stripped; the CRD pattern forbids a second
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := normalizeDomainID(tc.in); got != tc.want {
				t.Errorf("normalizeDomainID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestValidateRecreationTimezone(t *testing.T) {
	tests := []struct {
		tz      string
		wantErr bool
	}{
		{"Europe/Paris", false},
		{"Mars/Olympus", true},
		{"", true},
		{"Local", true},
	}
	for _, tc := range tests {
		t.Run(tc.tz, func(t *testing.T) {
			if err := validateRecreationTimezone(tc.tz); (err != nil) != tc.wantErr {
				t.Errorf("validateRecreationTimezone(%q) = %v, wantErr %v", tc.tz, err, tc.wantErr)
			}
		})
	}
}

func TestAppliedTLDsDigest(t *testing.T) {
	base := appliedTLDsDigest("key", "abc123", []string{"tk", "xyz"})
	assert.True(t, strings.HasPrefix(base, "v1:"), base)
	assert.Equal(t, base, appliedTLDsDigest("key", "abc123", []string{"tk", "xyz"}), "stable")
	assert.NotEqual(t, base, appliedTLDsDigest("other", "abc123", []string{"tk", "xyz"}), "key")
	assert.NotEqual(t, base, appliedTLDsDigest("key", "def456", []string{"tk", "xyz"}), "profile ID")
	assert.NotEqual(t, base, appliedTLDsDigest("key", "abc123", []string{"tk", "ml"}), "an ID")
	assert.NotEqual(t, base, appliedTLDsDigest("key", "abc123", []string{"xyz", "tk"}), "order")
	assert.NotEqual(t, appliedTLDsDigest("key", "abc123", []string{"ab", "c"}), appliedTLDsDigest("key", "abc123", []string{"a", "bc"}), "boundaries")
	assert.Empty(t, appliedTLDsDigest("key", "abc123", nil))
	// A NUL inside the profile ID cannot shift a field boundary.
	assert.NotEqual(t, appliedTLDsDigest("key", "abc\x00tk", []string{"xyz"}), appliedTLDsDigest("key", "abc", []string{"tk", "xyz"}), "NUL in profile ID")
}

func TestAppliedTLDsDigestValid(t *testing.T) {
	ids := []string{"tk"}
	ok := &nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: ids, AppliedTLDsDigest: appliedTLDsDigest("key", "abc123", ids)}
	assert.True(t, appliedTLDsDigestValid(ok, "key", "abc123"))
	assert.False(t, appliedTLDsDigestValid(ok, "rotated", "abc123"))
	assert.False(t, appliedTLDsDigestValid(&nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: ids}, "key", "abc123"))
}

func TestTrustedAppliedTLDs(t *testing.T) {
	status := func(ids []string, digest string) *nextdnsv1alpha1.NextDNSProfileStatus {
		return &nextdnsv1alpha1.NextDNSProfileStatus{AppliedTLDs: ids, AppliedTLDsDigest: digest}
	}
	tests := []struct {
		name   string
		status *nextdnsv1alpha1.NextDNSProfileStatus
		want   []string
	}{
		{"valid digest", status([]string{"tk", "xyz"}, appliedTLDsDigest("key", "abc123", []string{"tk", "xyz"})), []string{"tk", "xyz"}},
		{"tampered list", status([]string{"ads.example.com"}, appliedTLDsDigest("key", "abc123", []string{"tk"})), nil},
		{"missing digest", status([]string{"tk"}, ""), nil},
		{"digest for another key", status([]string{"tk"}, appliedTLDsDigest("rotated", "abc123", []string{"tk"})), nil},
		{"digest for another profile", status([]string{"tk"}, appliedTLDsDigest("key", "def456", []string{"tk"})), nil},
		{"pattern filter", status([]string{"tk", "Bad_ID"}, appliedTLDsDigest("key", "abc123", []string{"tk", "Bad_ID"})), []string{"tk"}},
		{"no record", status(nil, ""), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, trustedAppliedTLDs(tt.status, "key", "abc123"))
		})
	}
}

func TestSameEntrySet(t *testing.T) {
	tk := nextdns.DomainEntry{Domain: "tk", Active: true}
	xyz := nextdns.DomainEntry{Domain: "xyz", Active: true}
	tests := []struct {
		name string
		a, b []nextdns.DomainEntry
		want bool
	}{
		{"order differs", []nextdns.DomainEntry{tk, xyz}, []nextdns.DomainEntry{xyz, tk}, true},
		{"active differs", []nextdns.DomainEntry{tk}, []nextdns.DomainEntry{{Domain: "tk"}}, false},
		{"size differs", []nextdns.DomainEntry{tk, xyz}, []nextdns.DomainEntry{tk}, false},
		{"same size, different domain", []nextdns.DomainEntry{tk}, []nextdns.DomainEntry{xyz}, false},
		{"duplicates collapse", []nextdns.DomainEntry{tk, tk}, []nextdns.DomainEntry{tk}, true},
		{"both empty", nil, []nextdns.DomainEntry{}, true},
		{"5000 entries, reversed", bigEntries(5000, false), bigEntries(5000, true), true},
		{"5000 entries, one active differs", bigEntries(5000, false), func() []nextdns.DomainEntry { b := bigEntries(5000, true); b[0].Active = false; return b }(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sameEntrySet(tt.a, tt.b))
		})
	}
}

func TestCheckListSize(t *testing.T) {
	require.NoError(t, checkListSize("denylist", nextdnsv1alpha1.MaxListEntries))
	err := checkListSize("denylist", nextdnsv1alpha1.MaxListEntries+1)
	require.Error(t, err)
	assert.Equal(t, "denylist has 5001 entries; NextDNS allows at most 5000 (listLimitExceeded)", err.Error())
}

// bigEntries returns n active entries d0000.example..., optionally reversed.
func bigEntries(n int, reversed bool) []nextdns.DomainEntry {
	out := make([]nextdns.DomainEntry, n)
	for i := range out {
		out[i] = nextdns.DomainEntry{Domain: fmt.Sprintf("d%04d.example", i), Active: true}
	}
	if reversed {
		slices.Reverse(out)
	}
	return out
}
