package nextdns

import (
	"context"
	"fmt"
	"sync"

	"github.com/jacaudi/nextdns"
)

// MockClient is a mock implementation of ClientInterface for testing
type MockClient struct {
	mu sync.RWMutex

	// Profiles stores mock profiles
	Profiles map[string]*nextdns.Profile

	// Security stores mock security settings per profile
	Security map[string]*nextdns.Security

	// Privacy stores mock privacy settings per profile
	Privacy map[string]*nextdns.Privacy

	// ParentalControl stores mock parental control settings per profile
	ParentalControl map[string]*nextdns.ParentalControl

	// Denylists stores mock denylists per profile
	Denylists map[string][]*nextdns.DenylistEntry

	// Allowlists stores mock allowlists per profile
	Allowlists map[string][]*nextdns.AllowlistEntry

	// PrivacyBlocklists stores mock privacy blocklists per profile
	PrivacyBlocklists map[string][]*nextdns.PrivacyBlocklist

	// PrivacyNatives stores mock privacy natives per profile
	PrivacyNatives map[string][]*nextdns.PrivacyNative

	// Settings stores mock settings per profile (full Settings struct)
	Settings map[string]*nextdns.Settings

	// SettingsLogs stores mock settings logs per profile
	SettingsLogs map[string]*nextdns.SettingsLogs

	// SettingsBlockPage stores mock block page settings per profile
	SettingsBlockPage map[string]*nextdns.SettingsBlockPage

	// ParentalControlCategories stores categories per profile
	ParentalControlCategories map[string][]*nextdns.ParentalControlCategoryEntry

	// ParentalControlServices stores services per profile
	ParentalControlServices map[string][]*nextdns.ParentalControlServiceEntry

	// Rewrites stores mock rewrites per profile
	Rewrites map[string][]*nextdns.Rewrite

	// SetupData stores mock setup data per profile
	SetupData map[string]*nextdns.Setup

	// Error injection for testing error paths
	CreateProfileError                error
	GetProfileError                   error
	UpdateProfileError                error
	DeleteProfileError                error
	UpdateSecurityError               error
	GetSecurityError                  error
	UpdatePrivacyError                error
	GetPrivacyError                   error
	SyncPrivacyBlocklistsError        error
	SyncPrivacyNativesError           error
	UpdateParentalControlError        error
	GetParentalControlError           error
	SyncDenylistError                 error
	SyncAllowlistError                error
	GetDenylistError                  error
	GetAllowlistError                 error
	UpdateSettingsError               error
	SyncRewritesError                 error
	GetSettingsError                  error
	GetPrivacyBlocklistsError         error
	GetPrivacyNativesError            error
	GetParentalControlCategoriesError error
	GetParentalControlServicesError   error
	GetRewritesError                  error
	GetSetupError                     error

	// Call tracking
	Calls []MockCall

	// NextProfileID for auto-generating profile IDs
	NextProfileID int
}

// MockCall records a method call for verification
type MockCall struct {
	Method string
	Args   []any
}

// NewMockClient creates a new mock client with initialized maps
func NewMockClient() *MockClient {
	return &MockClient{
		Profiles:                  make(map[string]*nextdns.Profile),
		Security:                  make(map[string]*nextdns.Security),
		Privacy:                   make(map[string]*nextdns.Privacy),
		ParentalControl:           make(map[string]*nextdns.ParentalControl),
		Denylists:                 make(map[string][]*nextdns.DenylistEntry),
		Allowlists:                make(map[string][]*nextdns.AllowlistEntry),
		PrivacyBlocklists:         make(map[string][]*nextdns.PrivacyBlocklist),
		PrivacyNatives:            make(map[string][]*nextdns.PrivacyNative),
		Settings:                  make(map[string]*nextdns.Settings),
		SettingsLogs:              make(map[string]*nextdns.SettingsLogs),
		SettingsBlockPage:         make(map[string]*nextdns.SettingsBlockPage),
		ParentalControlCategories: make(map[string][]*nextdns.ParentalControlCategoryEntry),
		ParentalControlServices:   make(map[string][]*nextdns.ParentalControlServiceEntry),
		Rewrites:                  make(map[string][]*nextdns.Rewrite),
		SetupData:                 make(map[string]*nextdns.Setup),
		Calls:                     make([]MockCall, 0),
		NextProfileID:             1,
	}
}

func (m *MockClient) recordCall(method string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, MockCall{Method: method, Args: args})
}

// CreateProfile creates a mock profile
func (m *MockClient) CreateProfile(ctx context.Context, name string) (string, error) {
	m.recordCall("CreateProfile", name)
	if m.CreateProfileError != nil {
		return "", m.CreateProfileError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	profileID := fmt.Sprintf("mock-%d", m.NextProfileID)
	m.NextProfileID++

	m.Profiles[profileID] = &nextdns.Profile{
		Name: new(name),
	}

	return profileID, nil
}

// GetProfile retrieves a mock profile
func (m *MockClient) GetProfile(ctx context.Context, profileID string) (*nextdns.Profile, error) {
	m.recordCall("GetProfile", profileID)
	if m.GetProfileError != nil {
		return nil, m.GetProfileError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	profile, exists := m.Profiles[profileID]
	if !exists {
		return nil, fmt.Errorf("profile %s: %w", profileID, nextdns.ErrNotFound)
	}

	return profile, nil
}

// UpdateProfile updates a mock profile
func (m *MockClient) UpdateProfile(ctx context.Context, profileID, name string) error {
	m.recordCall("UpdateProfile", profileID, name)
	if m.UpdateProfileError != nil {
		return m.UpdateProfileError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	profile, exists := m.Profiles[profileID]
	if !exists {
		m.Profiles[profileID] = &nextdns.Profile{Name: new(name)}
	} else {
		profile.Name = new(name)
	}

	return nil
}

// DeleteProfile deletes a mock profile
func (m *MockClient) DeleteProfile(ctx context.Context, profileID string) error {
	m.recordCall("DeleteProfile", profileID)
	if m.DeleteProfileError != nil {
		return m.DeleteProfileError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.Profiles, profileID)
	return nil
}

// UpdateSecurity updates mock security settings
func (m *MockClient) UpdateSecurity(ctx context.Context, profileID string, config *SecurityConfig) error {
	m.recordCall("UpdateSecurity", profileID, config)
	if m.UpdateSecurityError != nil {
		return m.UpdateSecurityError
	}
	if config == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.Security[profileID] = &nextdns.Security{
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
	}

	return nil
}

// GetSecurity retrieves mock security settings
func (m *MockClient) GetSecurity(ctx context.Context, profileID string) (*nextdns.Security, error) {
	m.recordCall("GetSecurity", profileID)
	if m.GetSecurityError != nil {
		return nil, m.GetSecurityError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	security, exists := m.Security[profileID]
	if !exists {
		return &nextdns.Security{}, nil
	}

	return security, nil
}

// UpdatePrivacy updates mock privacy settings
func (m *MockClient) UpdatePrivacy(ctx context.Context, profileID string, config *PrivacyConfig) error {
	m.recordCall("UpdatePrivacy", profileID, config)
	if m.UpdatePrivacyError != nil {
		return m.UpdatePrivacyError
	}
	if config == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.Privacy[profileID] = &nextdns.Privacy{
		DisguisedTrackers: new(config.DisguisedTrackers),
		AllowAffiliate:    new(config.AllowAffiliate),
		RotatingAdDomains: config.RotatingAdDomains,
	}

	return nil
}

// GetPrivacy retrieves mock privacy settings
func (m *MockClient) GetPrivacy(ctx context.Context, profileID string) (*nextdns.Privacy, error) {
	m.recordCall("GetPrivacy", profileID)
	if m.GetPrivacyError != nil {
		return nil, m.GetPrivacyError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	privacy, exists := m.Privacy[profileID]
	if !exists {
		return &nextdns.Privacy{}, nil
	}

	return privacy, nil
}

// SyncPrivacyBlocklists syncs mock privacy blocklists
func (m *MockClient) SyncPrivacyBlocklists(ctx context.Context, profileID string, blocklists []string) error {
	m.recordCall("SyncPrivacyBlocklists", profileID, blocklists)
	if m.SyncPrivacyBlocklistsError != nil {
		return m.SyncPrivacyBlocklistsError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var pbls []*nextdns.PrivacyBlocklist
	for _, bl := range blocklists {
		pbls = append(pbls, &nextdns.PrivacyBlocklist{ID: bl})
	}
	m.PrivacyBlocklists[profileID] = pbls

	return nil
}

// SyncPrivacyNatives syncs mock privacy natives
func (m *MockClient) SyncPrivacyNatives(ctx context.Context, profileID string, natives []string) error {
	m.recordCall("SyncPrivacyNatives", profileID, natives)
	if m.SyncPrivacyNativesError != nil {
		return m.SyncPrivacyNativesError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var pns []*nextdns.PrivacyNative
	for _, n := range natives {
		pns = append(pns, &nextdns.PrivacyNative{ID: n})
	}
	m.PrivacyNatives[profileID] = pns

	return nil
}

// UpdateParentalControl updates mock parental control settings
func (m *MockClient) UpdateParentalControl(ctx context.Context, profileID string, config *ParentalControlConfig) error {
	m.recordCall("UpdateParentalControl", profileID, config)
	if m.UpdateParentalControlError != nil {
		return m.UpdateParentalControlError
	}
	if config == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.ParentalControl[profileID] = &nextdns.ParentalControl{
		SafeSearch:            new(config.SafeSearch),
		YoutubeRestrictedMode: new(config.YouTubeRestrictedMode),
		BlockBypass:           new(config.BlockBypass),
	}
	if config.Recreation != nil {
		m.ParentalControl[profileID].Recreation = config.Recreation.sdkRecreation()
	}

	// Store categories and services only when the config carries them (nil = not sent).
	if config.Categories != nil {
		cats := make([]*nextdns.ParentalControlCategoryEntry, 0, len(config.Categories))
		for _, c := range config.Categories {
			cats = append(cats, &nextdns.ParentalControlCategoryEntry{ID: c.ID, Active: new(true), Recreation: new(c.Recreation)})
		}
		m.ParentalControlCategories[profileID] = cats
	}
	if config.Services != nil {
		svcs := make([]*nextdns.ParentalControlServiceEntry, 0, len(config.Services))
		for _, s := range config.Services {
			svcs = append(svcs, &nextdns.ParentalControlServiceEntry{ID: s.ID, Active: new(true), Recreation: new(s.Recreation)})
		}
		m.ParentalControlServices[profileID] = svcs
	}

	return nil
}

// GetParentalControl retrieves mock parental control settings
func (m *MockClient) GetParentalControl(ctx context.Context, profileID string) (*nextdns.ParentalControl, error) {
	m.recordCall("GetParentalControl", profileID)
	if m.GetParentalControlError != nil {
		return nil, m.GetParentalControlError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	pc, exists := m.ParentalControl[profileID]
	if !exists {
		return &nextdns.ParentalControl{}, nil
	}

	return pc, nil
}

// SyncDenylist syncs mock denylist
func (m *MockClient) SyncDenylist(ctx context.Context, profileID string, entries []DomainEntry) error {
	m.recordCall("SyncDenylist", profileID, entries)
	if m.SyncDenylistError != nil {
		return m.SyncDenylistError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var denylist []*nextdns.DenylistEntry
	for _, entry := range entries {
		denylist = append(denylist, &nextdns.DenylistEntry{ID: entry.Domain, Active: new(entry.Active)})
	}
	m.Denylists[profileID] = denylist

	return nil
}

// SyncAllowlist syncs mock allowlist
func (m *MockClient) SyncAllowlist(ctx context.Context, profileID string, entries []DomainEntry) error {
	m.recordCall("SyncAllowlist", profileID, entries)
	if m.SyncAllowlistError != nil {
		return m.SyncAllowlistError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var allowlist []*nextdns.AllowlistEntry
	for _, entry := range entries {
		allowlist = append(allowlist, &nextdns.AllowlistEntry{ID: entry.Domain, Active: new(entry.Active)})
	}
	m.Allowlists[profileID] = allowlist

	return nil
}

// GetDenylist retrieves mock denylist
func (m *MockClient) GetDenylist(ctx context.Context, profileID string) ([]*nextdns.DenylistEntry, error) {
	m.recordCall("GetDenylist", profileID)
	if m.GetDenylistError != nil {
		return nil, m.GetDenylistError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if d := m.Denylists[profileID]; d != nil {
		return d, nil
	}
	return []*nextdns.DenylistEntry{}, nil
}

// GetAllowlist retrieves mock allowlist
func (m *MockClient) GetAllowlist(ctx context.Context, profileID string) ([]*nextdns.AllowlistEntry, error) {
	m.recordCall("GetAllowlist", profileID)
	if m.GetAllowlistError != nil {
		return nil, m.GetAllowlistError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.Allowlists[profileID], nil
}

// UpdateSettings updates mock settings. A non-nil config replaces the stored
// settings; a non-nil csam then sets the stored CSAM flag.
func (m *MockClient) UpdateSettings(ctx context.Context, profileID string, config *SettingsConfig, csam *bool) error {
	m.recordCall("UpdateSettings", profileID, config, csam)
	if m.UpdateSettingsError != nil {
		return m.UpdateSettingsError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if config != nil {
		// Mirror the real client's inversion of LogClientsIPs/LogDomains to Drop fields
		logs := &nextdns.SettingsLogs{
			Enabled: new(config.LogsEnabled),
			Drop: &nextdns.SettingsLogsDrop{
				IP:     new(!config.LogClientsIPs),
				Domain: new(!config.LogDomains),
			},
		}
		if config.LogRetention != 0 {
			logs.Retention = new(nextdns.LogRetention(config.LogRetention))
		}
		if config.Location != "" {
			logs.Location = new(nextdns.LogLocation(config.Location))
		}
		m.Settings[profileID] = &nextdns.Settings{
			Logs:      logs,
			BlockPage: &nextdns.SettingsBlockPage{Enabled: new(config.BlockPageEnable)},
			Performance: &nextdns.SettingsPerformance{
				ECS:             new(config.Ecs),
				CacheBoost:      new(config.CacheBoost),
				CNAMEFlattening: new(config.CnameFlattening),
			},
			Web3: new(config.Web3),
			BAV:  new(config.BAV),
		}

		// Also update legacy per-sub-service maps for backward compatibility with existing tests
		m.SettingsLogs[profileID] = m.Settings[profileID].Logs
		m.SettingsBlockPage[profileID] = m.Settings[profileID].BlockPage
	}

	if csam != nil {
		if m.Settings[profileID] == nil {
			m.Settings[profileID] = &nextdns.Settings{}
		}
		m.Settings[profileID].CSAM = new(*csam)
	}

	return nil
}

// GetSettings retrieves mock settings
func (m *MockClient) GetSettings(ctx context.Context, profileID string) (*nextdns.Settings, error) {
	m.recordCall("GetSettings", profileID)
	if m.GetSettingsError != nil {
		return nil, m.GetSettingsError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	settings, exists := m.Settings[profileID]
	if !exists {
		return &nextdns.Settings{}, nil
	}

	return settings, nil
}

// GetPrivacyBlocklists retrieves mock privacy blocklists
func (m *MockClient) GetPrivacyBlocklists(ctx context.Context, profileID string) ([]*nextdns.PrivacyBlocklist, error) {
	m.recordCall("GetPrivacyBlocklists", profileID)
	if m.GetPrivacyBlocklistsError != nil {
		return nil, m.GetPrivacyBlocklistsError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.PrivacyBlocklists[profileID], nil
}

// GetPrivacyNatives retrieves mock privacy natives
func (m *MockClient) GetPrivacyNatives(ctx context.Context, profileID string) ([]*nextdns.PrivacyNative, error) {
	m.recordCall("GetPrivacyNatives", profileID)
	if m.GetPrivacyNativesError != nil {
		return nil, m.GetPrivacyNativesError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.PrivacyNatives[profileID], nil
}

// GetParentalControlCategories retrieves mock parental control categories
func (m *MockClient) GetParentalControlCategories(ctx context.Context, profileID string) ([]*nextdns.ParentalControlCategoryEntry, error) {
	m.recordCall("GetParentalControlCategories", profileID)
	if m.GetParentalControlCategoriesError != nil {
		return nil, m.GetParentalControlCategoriesError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.ParentalControlCategories[profileID], nil
}

// GetParentalControlServices retrieves mock parental control services
func (m *MockClient) GetParentalControlServices(ctx context.Context, profileID string) ([]*nextdns.ParentalControlServiceEntry, error) {
	m.recordCall("GetParentalControlServices", profileID)
	if m.GetParentalControlServicesError != nil {
		return nil, m.GetParentalControlServicesError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.ParentalControlServices[profileID], nil
}

// SyncRewrites syncs mock rewrites using diff-based create/delete
func (m *MockClient) SyncRewrites(ctx context.Context, profileID string, entries []RewriteEntry) error {
	m.recordCall("SyncRewrites", profileID, entries)
	if m.SyncRewritesError != nil {
		return m.SyncRewritesError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	type rewriteKey struct{ Name, Content string }
	desired := make(map[rewriteKey]bool, len(entries))
	for _, e := range entries {
		desired[rewriteKey(e)] = true
	}

	currentSet := make(map[rewriteKey]bool)
	var kept []*nextdns.Rewrite
	for _, rw := range m.Rewrites[profileID] {
		key := rewriteKey{valueOr(rw.Name, ""), valueOr(rw.Content, "")}
		if desired[key] {
			kept = append(kept, rw)
			currentSet[key] = true
		}
	}

	for _, e := range entries {
		key := rewriteKey(e)
		if !currentSet[key] {
			kept = append(kept, &nextdns.Rewrite{
				ID:      fmt.Sprintf("rw-%s", e.Name),
				Name:    new(e.Name),
				Content: new(e.Content),
			})
		}
	}

	m.Rewrites[profileID] = kept
	return nil
}

// GetRewrites retrieves mock rewrites
func (m *MockClient) GetRewrites(ctx context.Context, profileID string) ([]*nextdns.Rewrite, error) {
	m.recordCall("GetRewrites", profileID)
	if m.GetRewritesError != nil {
		return nil, m.GetRewritesError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.Rewrites[profileID], nil
}

// GetSetup retrieves mock setup data
func (m *MockClient) GetSetup(ctx context.Context, profileID string) (*nextdns.Setup, error) {
	m.recordCall("GetSetup", profileID)
	if m.GetSetupError != nil {
		return nil, m.GetSetupError
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	setup, exists := m.SetupData[profileID]
	if !exists {
		return &nextdns.Setup{}, nil
	}

	return setup, nil
}

// GetCallCount returns the number of calls to a specific method
func (m *MockClient) GetCallCount(method string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	count := 0
	for _, call := range m.Calls {
		if call.Method == method {
			count++
		}
	}
	return count
}

// WasMethodCalled checks if a method was called
func (m *MockClient) WasMethodCalled(method string) bool {
	return m.GetCallCount(method) > 0
}

// SetProfile pre-configures a profile in the mock with specific ID, name and fingerprint
// The fingerprint parameter is stored separately for tests to verify
// This is useful for tests that need a specific profile to already exist
func (m *MockClient) SetProfile(profileID, name, fingerprint string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Profiles[profileID] = &nextdns.Profile{
		Name:        new(name),
		Fingerprint: fingerprint,
	}
}

// Reset clears all mock data and calls
func (m *MockClient) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Profiles = make(map[string]*nextdns.Profile)
	m.Security = make(map[string]*nextdns.Security)
	m.Privacy = make(map[string]*nextdns.Privacy)
	m.ParentalControl = make(map[string]*nextdns.ParentalControl)
	m.Denylists = make(map[string][]*nextdns.DenylistEntry)
	m.Allowlists = make(map[string][]*nextdns.AllowlistEntry)
	m.PrivacyBlocklists = make(map[string][]*nextdns.PrivacyBlocklist)
	m.PrivacyNatives = make(map[string][]*nextdns.PrivacyNative)
	m.Settings = make(map[string]*nextdns.Settings)
	m.SettingsLogs = make(map[string]*nextdns.SettingsLogs)
	m.SettingsBlockPage = make(map[string]*nextdns.SettingsBlockPage)
	m.ParentalControlCategories = make(map[string][]*nextdns.ParentalControlCategoryEntry)
	m.ParentalControlServices = make(map[string][]*nextdns.ParentalControlServiceEntry)
	m.Rewrites = make(map[string][]*nextdns.Rewrite)
	m.SetupData = make(map[string]*nextdns.Setup)
	m.Calls = make([]MockCall, 0)
	m.NextProfileID = 1

	// Reset errors
	m.CreateProfileError = nil
	m.GetProfileError = nil
	m.UpdateProfileError = nil
	m.DeleteProfileError = nil
	m.UpdateSecurityError = nil
	m.GetSecurityError = nil
	m.UpdatePrivacyError = nil
	m.GetPrivacyError = nil
	m.SyncPrivacyBlocklistsError = nil
	m.SyncPrivacyNativesError = nil
	m.UpdateParentalControlError = nil
	m.GetParentalControlError = nil
	m.SyncDenylistError = nil
	m.SyncAllowlistError = nil
	m.GetDenylistError = nil
	m.GetAllowlistError = nil
	m.UpdateSettingsError = nil
	m.SyncRewritesError = nil
	m.GetSettingsError = nil
	m.GetPrivacyBlocklistsError = nil
	m.GetPrivacyNativesError = nil
	m.GetParentalControlCategoriesError = nil
	m.GetParentalControlServicesError = nil
	m.GetRewritesError = nil
	m.GetSetupError = nil
}

// Ensure MockClient implements ClientInterface
var _ ClientInterface = (*MockClient)(nil)
