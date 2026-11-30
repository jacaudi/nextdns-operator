package controller

import (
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
