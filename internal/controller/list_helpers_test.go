package controller

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
