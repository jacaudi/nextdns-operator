package nextdns

import (
	"context"

	"github.com/jacaudi/nextdns"
)

// ClientInterface defines the interface for NextDNS operations
// This allows for mocking in tests
type ClientInterface interface {
	// Profile operations
	CreateProfile(ctx context.Context, name string) (string, error)
	GetProfile(ctx context.Context, profileID string) (*nextdns.Profile, error)
	UpdateProfile(ctx context.Context, profileID, name string) error
	DeleteProfile(ctx context.Context, profileID string) error

	// Security operations
	UpdateSecurity(ctx context.Context, profileID string, config *SecurityConfig) error
	GetSecurity(ctx context.Context, profileID string) (*nextdns.Security, error)

	// Privacy operations
	UpdatePrivacy(ctx context.Context, profileID string, config *PrivacyConfig) error
	GetPrivacy(ctx context.Context, profileID string) (*nextdns.Privacy, error)
	SyncPrivacyBlocklists(ctx context.Context, profileID string, blocklists []string) error
	SyncPrivacyNatives(ctx context.Context, profileID string, natives []string) error

	// Parental control operations
	UpdateParentalControl(ctx context.Context, profileID string, config *ParentalControlConfig) error
	GetParentalControl(ctx context.Context, profileID string) (*nextdns.ParentalControl, error)

	// List operations
	SyncDenylist(ctx context.Context, profileID string, entries []DomainEntry) error
	SyncAllowlist(ctx context.Context, profileID string, entries []DomainEntry) error
	SyncSecurityTLDs(ctx context.Context, profileID string, tlds []string) error
	GetDenylist(ctx context.Context, profileID string) ([]*nextdns.DenylistEntry, error)
	GetAllowlist(ctx context.Context, profileID string) ([]*nextdns.AllowlistEntry, error)
	GetSecurityTLDs(ctx context.Context, profileID string) ([]*nextdns.SecurityTLD, error)

	// Rewrite operations
	SyncRewrites(ctx context.Context, profileID string, entries []RewriteEntry) error
	GetRewrites(ctx context.Context, profileID string) ([]*nextdns.Rewrite, error)

	// Settings operations
	UpdateSettings(ctx context.Context, profileID string, config *SettingsConfig, csam *bool) error

	// Setup operations
	GetSetup(ctx context.Context, profileID string) (*nextdns.Setup, error)

	// Read-only operations for observe mode
	GetSettings(ctx context.Context, profileID string) (*nextdns.Settings, error)
	GetPrivacyBlocklists(ctx context.Context, profileID string) ([]*nextdns.PrivacyBlocklist, error)
	GetPrivacyNatives(ctx context.Context, profileID string) ([]*nextdns.PrivacyNative, error)
	GetParentalControlCategories(ctx context.Context, profileID string) ([]*nextdns.ParentalControlCategoryEntry, error)
	GetParentalControlServices(ctx context.Context, profileID string) ([]*nextdns.ParentalControlServiceEntry, error)
}

// Ensure Client implements ClientInterface
var _ ClientInterface = (*Client)(nil)
