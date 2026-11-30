// Package nextdns wraps the NextDNS API client with the operator's sync operations and metrics.
package nextdns

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jacaudi/nextdns"
	"github.com/jacaudi/nextdns-operator/internal/metrics"
)

// Client wraps the NextDNS API client
type Client struct {
	client *nextdns.Client
}

// Option configures a Client built by NewClient.
type Option struct {
	sdk nextdns.ClientOption
}

// WithBaseURL points the client at another API root instead of api.nextdns.io,
// such as an httptest server in tests.
func WithBaseURL(baseURL string) Option {
	return Option{sdk: nextdns.WithBaseURL(baseURL)}
}

// NewClient creates a new NextDNS API client
func NewClient(apiKey string, opts ...Option) (*Client, error) {
	sdkOpts := make([]nextdns.ClientOption, 0, len(opts))
	for _, o := range opts {
		sdkOpts = append(sdkOpts, o.sdk)
	}
	client, err := nextdns.New(nextdns.Secret(apiKey), sdkOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create NextDNS client: %w", err)
	}

	return &Client{client: client}, nil
}

// SecurityConfig represents security settings
type SecurityConfig struct {
	ThreatIntelligenceFeeds bool
	AIThreatDetection       bool
	GoogleSafeBrowsing      bool
	Cryptojacking           bool
	DNSRebinding            bool
	NRD                     bool
	DDNS                    bool
	Parking                 bool
	// The toggles below are nil when the spec leaves them unset: nil is not
	// sent, so NextDNS keeps its value.
	HighRiskTLDs                    *bool
	NewlyActiveDomains              *bool
	AlgorithmicallyGeneratedDomains *bool
	FreeHostingDomains              *bool
	TunnelingEndpoints              *bool
	DataDropServices                *bool
	ResidentialHosting              *bool
	UntrustedCertificates           *bool
	FastFluxNetworks                *bool
	DNSDataExfiltration             *bool
	DNSPayloadDelivery              *bool
	DecentralizedWebGateways        *bool
}

// PrivacyConfig represents privacy settings
type PrivacyConfig struct {
	DisguisedTrackers bool
	AllowAffiliate    bool
	// RotatingAdDomains is nil when unset and then not sent.
	RotatingAdDomains *bool
}

// ParentalControlConfig represents parental control settings
type ParentalControlConfig struct {
	Categories            []ParentalControlEntry
	Services              []ParentalControlEntry
	SafeSearch            bool
	YouTubeRestrictedMode bool
	BlockBypass           bool
	// Recreation is nil when the spec has no schedule; nil is not sent.
	Recreation *RecreationConfig
}

// ParentalControlEntry is an active category or service and whether it is let
// through during the recreation schedule.
type ParentalControlEntry struct {
	ID         string
	Recreation bool
}

// RecreationInterval is a start and end time of day (HH:MM:SS).
type RecreationInterval struct {
	Start, End string
}

// RecreationConfig is the weekly recreation schedule; nil days have no interval.
type RecreationConfig struct {
	Timezone                                                       string
	Monday, Tuesday, Wednesday, Thursday, Friday, Saturday, Sunday *RecreationInterval
}

// sdkRecreation maps the schedule to the SDK type.
func (r *RecreationConfig) sdkRecreation() *nextdns.ParentalControlRecreation {
	interval := func(i *RecreationInterval) *nextdns.ParentalControlRecreationInterval {
		if i == nil {
			return nil
		}
		return &nextdns.ParentalControlRecreationInterval{Start: new(i.Start), End: new(i.End)}
	}
	return &nextdns.ParentalControlRecreation{
		Timezone: new(r.Timezone),
		Times: &nextdns.ParentalControlRecreationTimes{
			Monday:    interval(r.Monday),
			Tuesday:   interval(r.Tuesday),
			Wednesday: interval(r.Wednesday),
			Thursday:  interval(r.Thursday),
			Friday:    interval(r.Friday),
			Saturday:  interval(r.Saturday),
			Sunday:    interval(r.Sunday),
		},
	}
}

// SettingsConfig represents general settings
type SettingsConfig struct {
	LogsEnabled     bool
	LogClientsIPs   bool
	LogDomains      bool
	LogRetention    int
	Location        string
	BlockPageEnable bool
	Web3            bool
	BAV             bool
	// Performance settings
	Ecs             bool
	CacheBoost      bool
	CnameFlattening bool
}

// DomainEntry represents a domain with its active state for syncing to NextDNS
type DomainEntry struct {
	Domain string
	Active bool
}

// RewriteEntry represents a DNS rewrite for syncing to NextDNS
type RewriteEntry struct {
	Name    string
	Content string
}

// valueOr returns *p, or def when p is nil. The SDK returns pointers for
// fields the API may omit, so every read goes through it.
func valueOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

// CreateProfile creates a new NextDNS profile and returns the profile ID
func (c *Client) CreateProfile(ctx context.Context, name string) (string, error) {
	start := time.Now()
	request := &nextdns.CreateProfileRequest{
		Name: new(name),
	}

	profileID, err := c.client.Profiles.Create(ctx, request)
	duration := time.Since(start).Seconds()
	metrics.RecordAPIRequest("CreateProfile", duration, err == nil)

	if err != nil {
		return "", fmt.Errorf("failed to create profile: %w", err)
	}

	return profileID, nil
}

// GetProfile retrieves a NextDNS profile by ID
func (c *Client) GetProfile(ctx context.Context, profileID string) (*nextdns.Profile, error) {
	start := time.Now()
	request := &nextdns.GetProfileRequest{
		ProfileID: profileID,
	}

	profile, err := c.client.Profiles.Get(ctx, request)
	metrics.RecordAPIRequest("GetProfile", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get profile: %w", err)
	}

	return profile, nil
}

// UpdateProfile updates a NextDNS profile name
func (c *Client) UpdateProfile(ctx context.Context, profileID, name string) error {
	start := time.Now()
	request := &nextdns.UpdateProfileRequest{
		ProfileID: profileID,
		Profile: &nextdns.Profile{
			Name: new(name),
		},
	}

	err := c.client.Profiles.Update(ctx, request)
	metrics.RecordAPIRequest("UpdateProfile", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return fmt.Errorf("failed to update profile: %w", err)
	}

	return nil
}

// DeleteProfile deletes a NextDNS profile
func (c *Client) DeleteProfile(ctx context.Context, profileID string) error {
	start := time.Now()
	request := &nextdns.DeleteProfileRequest{
		ProfileID: profileID,
	}

	err := c.client.Profiles.Delete(ctx, request)
	metrics.RecordAPIRequest("DeleteProfile", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return fmt.Errorf("failed to delete profile: %w", err)
	}

	return nil
}

// UpdateSecurity updates security settings for a profile
func (c *Client) UpdateSecurity(ctx context.Context, profileID string, config *SecurityConfig) error {
	if config == nil {
		return nil
	}

	start := time.Now()
	request := &nextdns.UpdateSecurityRequest{
		ProfileID: profileID,
		Security: &nextdns.Security{
			ThreatIntelligenceFeeds: new(config.ThreatIntelligenceFeeds),
			AIThreatDetection:       new(config.AIThreatDetection),
			GoogleSafeBrowsing:      new(config.GoogleSafeBrowsing),
			Cryptojacking:           new(config.Cryptojacking),
			DNSRebinding:            new(config.DNSRebinding),
			NRD:                     new(config.NRD),
			DDNS:                    new(config.DDNS),
			Parking:                 new(config.Parking),

			HighRiskTLDs:                    config.HighRiskTLDs,
			NewlyActiveDomains:              config.NewlyActiveDomains,
			AlgorithmicallyGeneratedDomains: config.AlgorithmicallyGeneratedDomains,
			FreeHostingDomains:              config.FreeHostingDomains,
			TunnelingEndpoints:              config.TunnelingEndpoints,
			DataDropServices:                config.DataDropServices,
			ResidentialHosting:              config.ResidentialHosting,
			UntrustedCertificates:           config.UntrustedCertificates,
			FastFluxNetworks:                config.FastFluxNetworks,
			DNSDataExfiltration:             config.DNSDataExfiltration,
			DNSPayloadDelivery:              config.DNSPayloadDelivery,
			DecentralizedWebGateways:        config.DecentralizedWebGateways,
		},
	}

	err := c.client.Security.Update(ctx, request)
	metrics.RecordAPIRequest("UpdateSecurity", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return fmt.Errorf("failed to update security settings: %w", err)
	}

	return nil
}

// UpdatePrivacy updates privacy settings for a profile
func (c *Client) UpdatePrivacy(ctx context.Context, profileID string, config *PrivacyConfig) error {
	if config == nil {
		return nil
	}

	start := time.Now()
	request := &nextdns.UpdatePrivacyRequest{
		ProfileID: profileID,
		Privacy: &nextdns.Privacy{
			DisguisedTrackers: new(config.DisguisedTrackers),
			AllowAffiliate:    new(config.AllowAffiliate),
			RotatingAdDomains: config.RotatingAdDomains,
		},
	}

	err := c.client.Privacy.Update(ctx, request)
	metrics.RecordAPIRequest("UpdatePrivacy", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return fmt.Errorf("failed to update privacy settings: %w", err)
	}

	return nil
}

// SyncRewrites synchronizes DNS rewrites for a profile using diff-based create/delete.
// The NextDNS API does not support update for rewrites, so we delete removed entries
// and create new ones.
func (c *Client) SyncRewrites(ctx context.Context, profileID string, entries []RewriteEntry) error {
	start := time.Now()

	// Get current rewrites
	listRequest := &nextdns.ListRewritesRequest{ProfileID: profileID}
	current, err := c.client.Rewrites.List(ctx, listRequest)
	if err != nil {
		metrics.RecordAPIRequest("SyncRewrites", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to list rewrites: %w", err)
	}

	// Build desired set keyed by name+content
	type rewriteKey struct{ Name, Content string }
	desired := make(map[rewriteKey]bool, len(entries))
	for _, e := range entries {
		desired[rewriteKey(e)] = true
	}

	// Find entries to delete (in current but not in desired)
	currentSet := make(map[rewriteKey]bool, len(current))
	for _, rw := range current {
		if rw == nil {
			continue
		}
		key := rewriteKey{valueOr(rw.Name, ""), valueOr(rw.Content, "")}
		currentSet[key] = true
		if !desired[key] {
			deleteReq := &nextdns.DeleteRewritesRequest{ProfileID: profileID, ID: rw.ID}
			// A 404 means the rewrite was removed since the list: already gone.
			if err := c.client.Rewrites.Delete(ctx, deleteReq); err != nil && !errors.Is(err, nextdns.ErrNotFound) {
				metrics.RecordAPIRequest("SyncRewrites", time.Since(start).Seconds(), false)
				return fmt.Errorf("failed to delete rewrite %s: %w", valueOr(rw.Name, ""), err)
			}
		}
	}

	// Create entries not in current state
	for _, e := range entries {
		key := rewriteKey(e)
		if !currentSet[key] {
			createReq := &nextdns.CreateRewritesRequest{
				ProfileID: profileID,
				Rewrites:  &nextdns.Rewrite{Name: new(e.Name), Content: new(e.Content)},
			}
			if _, err := c.client.Rewrites.Create(ctx, createReq); err != nil {
				metrics.RecordAPIRequest("SyncRewrites", time.Since(start).Seconds(), false)
				return fmt.Errorf("failed to create rewrite %s: %w", e.Name, err)
			}
		}
	}

	metrics.RecordAPIRequest("SyncRewrites", time.Since(start).Seconds(), true)
	return nil
}

// GetRewrites retrieves the current rewrites for a profile
func (c *Client) GetRewrites(ctx context.Context, profileID string) ([]*nextdns.Rewrite, error) {
	start := time.Now()
	request := &nextdns.ListRewritesRequest{
		ProfileID: profileID,
	}

	list, err := c.client.Rewrites.List(ctx, request)
	metrics.RecordAPIRequest("GetRewrites", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get rewrites: %w", err)
	}

	return list, nil
}

// SyncDenylist synchronizes the denylist for a profile
func (c *Client) SyncDenylist(ctx context.Context, profileID string, entries []DomainEntry) error {
	start := time.Now()

	// Build the desired denylist
	denylist := make([]*nextdns.DenylistEntry, 0, len(entries))
	for _, entry := range entries {
		denylist = append(denylist, &nextdns.DenylistEntry{
			ID:     entry.Domain,
			Active: new(entry.Active),
		})
	}

	// PUT replaces the entire list
	createRequest := &nextdns.CreateDenylistRequest{
		ProfileID: profileID,
		Denylist:  denylist,
	}
	if err := c.client.Denylist.Create(ctx, createRequest); err != nil {
		metrics.RecordAPIRequest("SyncDenylist", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to sync denylist: %w", err)
	}

	metrics.RecordAPIRequest("SyncDenylist", time.Since(start).Seconds(), true)
	return nil
}

// SyncAllowlist synchronizes the allowlist for a profile
func (c *Client) SyncAllowlist(ctx context.Context, profileID string, entries []DomainEntry) error {
	start := time.Now()

	// Build the desired allowlist
	allowlist := make([]*nextdns.AllowlistEntry, 0, len(entries))
	for _, entry := range entries {
		allowlist = append(allowlist, &nextdns.AllowlistEntry{
			ID:     entry.Domain,
			Active: new(entry.Active),
		})
	}

	// Create/update the allowlist (PUT replaces the entire list)
	createRequest := &nextdns.CreateAllowlistRequest{
		ProfileID: profileID,
		Allowlist: allowlist,
	}
	if err := c.client.Allowlist.Create(ctx, createRequest); err != nil {
		metrics.RecordAPIRequest("SyncAllowlist", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to sync allowlist: %w", err)
	}

	metrics.RecordAPIRequest("SyncAllowlist", time.Since(start).Seconds(), true)
	return nil
}

// UpdateSettings updates general settings for a profile in one PATCH.
// A nil config sends no logs, block page, performance, web3 or bav; a nil csam
// sends no csam. With both nil no request is made.
func (c *Client) UpdateSettings(ctx context.Context, profileID string, config *SettingsConfig, csam *bool) error {
	if config == nil && csam == nil {
		return nil
	}

	start := time.Now()

	settings := &nextdns.Settings{CSAM: csam}
	if config != nil {
		// Note: LogClientsIPs and LogDomains use positive logic in the operator spec
		// (true = log them), but the NextDNS API uses inverted logic via the Drop struct
		// (true = don't log them). We invert here at the client boundary.
		logs := &nextdns.SettingsLogs{
			Enabled: new(config.LogsEnabled),
			Drop: &nextdns.SettingsLogsDrop{
				IP:     new(!config.LogClientsIPs),
				Domain: new(!config.LogDomains),
			},
		}
		// 0 and "" mean "not set": leave them out so the API keeps its value.
		if config.LogRetention != 0 {
			logs.Retention = new(nextdns.LogRetention(config.LogRetention))
		}
		if config.Location != "" {
			logs.Location = new(nextdns.LogLocation(config.Location))
		}
		settings.Logs = logs
		settings.BlockPage = &nextdns.SettingsBlockPage{Enabled: new(config.BlockPageEnable)}
		settings.Performance = &nextdns.SettingsPerformance{
			ECS:             new(config.Ecs),
			CacheBoost:      new(config.CacheBoost),
			CNAMEFlattening: new(config.CnameFlattening),
		}
		settings.Web3 = new(config.Web3)
		settings.BAV = new(config.BAV)
	}

	request := &nextdns.UpdateSettingsRequest{
		ProfileID: profileID,
		Settings:  settings,
	}

	err := c.client.Settings.Update(ctx, request)
	metrics.RecordAPIRequest("UpdateSettings", time.Since(start).Seconds(), err == nil)
	if err != nil {
		return fmt.Errorf("failed to update settings: %w", err)
	}

	return nil
}

// UpdateParentalControl updates parental control settings for a profile
func (c *Client) UpdateParentalControl(ctx context.Context, profileID string, config *ParentalControlConfig) error {
	if config == nil {
		return nil
	}

	start := time.Now()
	request := &nextdns.UpdateParentalControlRequest{
		ProfileID: profileID,
		ParentalControl: &nextdns.ParentalControl{
			SafeSearch:            new(config.SafeSearch),
			YoutubeRestrictedMode: new(config.YouTubeRestrictedMode),
			BlockBypass:           new(config.BlockBypass),
		},
	}
	if config.Recreation != nil {
		request.ParentalControl.Recreation = config.Recreation.sdkRecreation()
	}

	err := c.client.ParentalControl.Update(ctx, request)
	if err != nil {
		metrics.RecordAPIRequest("UpdateParentalControl", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to update parental control settings: %w", err)
	}

	// Sync blocked categories
	if config.Categories != nil {
		categories := make([]*nextdns.ParentalControlCategoryEntry, 0, len(config.Categories))
		for _, category := range config.Categories {
			categories = append(categories, &nextdns.ParentalControlCategoryEntry{
				ID:         category.ID,
				Active:     new(true),
				Recreation: new(category.Recreation),
			})
		}
		catRequest := &nextdns.CreateParentalControlCategoriesRequest{
			ProfileID:                 profileID,
			ParentalControlCategories: categories,
		}
		if err := c.client.ParentalControlCategories.Create(ctx, catRequest); err != nil {
			metrics.RecordAPIRequest("UpdateParentalControl", time.Since(start).Seconds(), false)
			return fmt.Errorf("failed to sync parental control categories: %w", err)
		}
	}

	// Sync blocked services
	if config.Services != nil {
		services := make([]*nextdns.ParentalControlServiceEntry, 0, len(config.Services))
		for _, service := range config.Services {
			services = append(services, &nextdns.ParentalControlServiceEntry{
				ID:         service.ID,
				Active:     new(true),
				Recreation: new(service.Recreation),
			})
		}
		svcRequest := &nextdns.CreateParentalControlServicesRequest{
			ProfileID:               profileID,
			ParentalControlServices: services,
		}
		if err := c.client.ParentalControlServices.Create(ctx, svcRequest); err != nil {
			metrics.RecordAPIRequest("UpdateParentalControl", time.Since(start).Seconds(), false)
			return fmt.Errorf("failed to sync parental control services: %w", err)
		}
	}

	metrics.RecordAPIRequest("UpdateParentalControl", time.Since(start).Seconds(), true)
	return nil
}

// SyncPrivacyBlocklists synchronizes privacy blocklists for a profile
func (c *Client) SyncPrivacyBlocklists(ctx context.Context, profileID string, blocklists []string) error {
	start := time.Now()
	privacyBlocklists := make([]*nextdns.PrivacyBlocklist, 0, len(blocklists))
	for _, blocklist := range blocklists {
		privacyBlocklists = append(privacyBlocklists, &nextdns.PrivacyBlocklist{
			ID: blocklist,
		})
	}

	request := &nextdns.CreatePrivacyBlocklistsRequest{
		ProfileID:         profileID,
		PrivacyBlocklists: privacyBlocklists,
	}
	if err := c.client.PrivacyBlocklists.Create(ctx, request); err != nil {
		metrics.RecordAPIRequest("SyncPrivacyBlocklists", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to sync privacy blocklists: %w", err)
	}

	metrics.RecordAPIRequest("SyncPrivacyBlocklists", time.Since(start).Seconds(), true)
	return nil
}

// SyncPrivacyNatives synchronizes native tracker blocking for a profile
func (c *Client) SyncPrivacyNatives(ctx context.Context, profileID string, natives []string) error {
	start := time.Now()
	privacyNatives := make([]*nextdns.PrivacyNative, 0, len(natives))
	for _, native := range natives {
		privacyNatives = append(privacyNatives, &nextdns.PrivacyNative{
			ID: native,
		})
	}

	request := &nextdns.CreatePrivacyNativesRequest{
		ProfileID:      profileID,
		PrivacyNatives: privacyNatives,
	}
	if err := c.client.PrivacyNatives.Create(ctx, request); err != nil {
		metrics.RecordAPIRequest("SyncPrivacyNatives", time.Since(start).Seconds(), false)
		return fmt.Errorf("failed to sync privacy natives: %w", err)
	}

	metrics.RecordAPIRequest("SyncPrivacyNatives", time.Since(start).Seconds(), true)
	return nil
}

// GetDenylist retrieves the current denylist for a profile
func (c *Client) GetDenylist(ctx context.Context, profileID string) ([]*nextdns.DenylistEntry, error) {
	start := time.Now()
	request := &nextdns.ListDenylistRequest{
		ProfileID: profileID,
	}

	list, err := c.client.Denylist.List(ctx, request)
	metrics.RecordAPIRequest("GetDenylist", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get denylist: %w", err)
	}

	return list, nil
}

// GetAllowlist retrieves the current allowlist for a profile
func (c *Client) GetAllowlist(ctx context.Context, profileID string) ([]*nextdns.AllowlistEntry, error) {
	start := time.Now()
	request := &nextdns.ListAllowlistRequest{
		ProfileID: profileID,
	}

	list, err := c.client.Allowlist.List(ctx, request)
	metrics.RecordAPIRequest("GetAllowlist", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get allowlist: %w", err)
	}

	return list, nil
}

// GetSecurity retrieves the current security settings for a profile
func (c *Client) GetSecurity(ctx context.Context, profileID string) (*nextdns.Security, error) {
	start := time.Now()
	request := &nextdns.GetSecurityRequest{
		ProfileID: profileID,
	}

	security, err := c.client.Security.Get(ctx, request)
	metrics.RecordAPIRequest("GetSecurity", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get security settings: %w", err)
	}

	return security, nil
}

// GetPrivacy retrieves the current privacy settings for a profile
func (c *Client) GetPrivacy(ctx context.Context, profileID string) (*nextdns.Privacy, error) {
	start := time.Now()
	request := &nextdns.GetPrivacyRequest{
		ProfileID: profileID,
	}

	privacy, err := c.client.Privacy.Get(ctx, request)
	metrics.RecordAPIRequest("GetPrivacy", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get privacy settings: %w", err)
	}

	return privacy, nil
}

// GetParentalControl retrieves the current parental control settings for a profile
func (c *Client) GetParentalControl(ctx context.Context, profileID string) (*nextdns.ParentalControl, error) {
	start := time.Now()
	request := &nextdns.GetParentalControlRequest{
		ProfileID: profileID,
	}

	pc, err := c.client.ParentalControl.Get(ctx, request)
	metrics.RecordAPIRequest("GetParentalControl", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get parental control settings: %w", err)
	}

	return pc, nil
}

// GetSetup retrieves the current setup/endpoint data for a profile
func (c *Client) GetSetup(ctx context.Context, profileID string) (*nextdns.Setup, error) {
	start := time.Now()
	request := &nextdns.GetSetupRequest{
		ProfileID: profileID,
	}

	setup, err := c.client.Setup.Get(ctx, request)
	metrics.RecordAPIRequest("GetSetup", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get setup: %w", err)
	}

	return setup, nil
}

// GetSettings retrieves the current settings for a profile
func (c *Client) GetSettings(ctx context.Context, profileID string) (*nextdns.Settings, error) {
	start := time.Now()
	request := &nextdns.GetSettingsRequest{
		ProfileID: profileID,
	}

	settings, err := c.client.Settings.Get(ctx, request)
	metrics.RecordAPIRequest("GetSettings", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get settings: %w", err)
	}

	return settings, nil
}

// GetPrivacyBlocklists retrieves the current privacy blocklists for a profile
func (c *Client) GetPrivacyBlocklists(ctx context.Context, profileID string) ([]*nextdns.PrivacyBlocklist, error) {
	start := time.Now()
	request := &nextdns.ListPrivacyBlocklistsRequest{
		ProfileID: profileID,
	}

	list, err := c.client.PrivacyBlocklists.List(ctx, request)
	metrics.RecordAPIRequest("GetPrivacyBlocklists", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get privacy blocklists: %w", err)
	}

	return list, nil
}

// GetPrivacyNatives retrieves the current privacy natives for a profile
func (c *Client) GetPrivacyNatives(ctx context.Context, profileID string) ([]*nextdns.PrivacyNative, error) {
	start := time.Now()
	request := &nextdns.ListPrivacyNativesRequest{
		ProfileID: profileID,
	}

	list, err := c.client.PrivacyNatives.List(ctx, request)
	metrics.RecordAPIRequest("GetPrivacyNatives", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get privacy natives: %w", err)
	}

	return list, nil
}

// GetParentalControlCategories retrieves the current parental control categories for a profile
func (c *Client) GetParentalControlCategories(ctx context.Context, profileID string) ([]*nextdns.ParentalControlCategoryEntry, error) {
	start := time.Now()
	request := &nextdns.ListParentalControlCategoriesRequest{
		ProfileID: profileID,
	}

	list, err := c.client.ParentalControlCategories.List(ctx, request)
	metrics.RecordAPIRequest("GetParentalControlCategories", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get parental control categories: %w", err)
	}

	return list, nil
}

// GetParentalControlServices retrieves the current parental control services for a profile
func (c *Client) GetParentalControlServices(ctx context.Context, profileID string) ([]*nextdns.ParentalControlServiceEntry, error) {
	start := time.Now()
	request := &nextdns.ListParentalControlServicesRequest{
		ProfileID: profileID,
	}

	list, err := c.client.ParentalControlServices.List(ctx, request)
	metrics.RecordAPIRequest("GetParentalControlServices", time.Since(start).Seconds(), err == nil)

	if err != nil {
		return nil, fmt.Errorf("failed to get parental control services: %w", err)
	}

	return list, nil
}
