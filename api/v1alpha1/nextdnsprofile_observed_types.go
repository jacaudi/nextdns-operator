package v1alpha1

// ObservedConfig represents the full observed state of a remote NextDNS profile.
// This is populated by the controller in observe mode and is read-only for users.
type ObservedConfig struct {
	// Name is the profile name as shown in NextDNS dashboard
	// +optional
	Name string `json:"name,omitempty"`

	// Security contains observed security settings
	// +optional
	Security *ObservedSecurity `json:"security,omitempty"`

	// Privacy contains observed privacy settings
	// +optional
	Privacy *ObservedPrivacy `json:"privacy,omitempty"`

	// ParentalControl contains observed parental control settings
	// +optional
	ParentalControl *ObservedParentalControl `json:"parentalControl,omitempty"`

	// Denylist contains observed denied domains
	// +optional
	Denylist []ObservedDomainEntry `json:"denylist,omitempty"`

	// Allowlist contains observed allowed domains
	// +optional
	Allowlist []ObservedDomainEntry `json:"allowlist,omitempty"`

	// Settings contains observed general settings
	// +optional
	Settings *ObservedSettings `json:"settings,omitempty"`

	// Rewrites contains observed DNS rewrites
	// +optional
	Rewrites []ObservedRewriteEntry `json:"rewrites,omitempty"`

	// BlockedTLDs lists the active single-label entries of the remote denylist (TLD blocks).
	// NextDNS stores TLD blocks in the denylist, so they also appear in denylist.
	// +optional
	BlockedTLDs []string `json:"blockedTLDs,omitempty"`
}

// ObservedSecurity represents observed security settings
type ObservedSecurity struct {
	AIThreatDetection       bool `json:"aiThreatDetection"`
	ThreatIntelligenceFeeds bool `json:"threatIntelligenceFeeds"`
	GoogleSafeBrowsing      bool `json:"googleSafeBrowsing"`
	Cryptojacking           bool `json:"cryptojacking"`
	DNSRebinding            bool `json:"dnsRebinding"`
	// Deprecated: always false; NextDNS ignores this setting.
	IDNHomographs bool `json:"idnHomographs"`
	// Deprecated: always false; NextDNS ignores this setting.
	Typosquatting bool `json:"typosquatting"`
	// Deprecated: always false; NextDNS ignores this setting.
	DGA     bool `json:"dga"`
	NRD     bool `json:"nrd"`
	DDNS    bool `json:"ddns"`
	Parking bool `json:"parking"`
	// CSAM is read from settings.csam (the two are aliases)
	CSAM                            bool `json:"csam"`
	HighRiskTLDs                    bool `json:"highRiskTlds"`
	NewlyActiveDomains              bool `json:"newlyActiveDomains"`
	AlgorithmicallyGeneratedDomains bool `json:"algorithmicallyGeneratedDomains"`
	FreeHostingDomains              bool `json:"freeHostingDomains"`
	TunnelingEndpoints              bool `json:"tunnelingEndpoints"`
	DataDropServices                bool `json:"dataDropServices"`
	ResidentialHosting              bool `json:"residentialHosting"`
	UntrustedCertificates           bool `json:"untrustedCertificates"`
	FastFluxNetworks                bool `json:"fastFluxNetworks"`
	DNSDataExfiltration             bool `json:"dnsDataExfiltration"`
	DNSPayloadDelivery              bool `json:"dnsPayloadDelivery"`
	DecentralizedWebGateways        bool `json:"decentralizedWebGateways"`
}

// ObservedPrivacy represents observed privacy settings
type ObservedPrivacy struct {
	DisguisedTrackers bool                     `json:"disguisedTrackers"`
	AllowAffiliate    bool                     `json:"allowAffiliate"`
	RotatingAdDomains bool                     `json:"rotatingAdDomains"`
	Blocklists        []ObservedBlocklistEntry `json:"blocklists,omitempty"`
	Natives           []ObservedNativeEntry    `json:"natives,omitempty"`
}

// ObservedBlocklistEntry represents an observed privacy blocklist
type ObservedBlocklistEntry struct {
	ID string `json:"id"`
}

// ObservedNativeEntry represents an observed native tracker protection
type ObservedNativeEntry struct {
	ID string `json:"id"`
}

// ObservedParentalControl represents observed parental control settings
type ObservedParentalControl struct {
	SafeSearch            bool                    `json:"safeSearch"`
	YouTubeRestrictedMode bool                    `json:"youtubeRestrictedMode"`
	BlockBypass           bool                    `json:"blockBypass"`
	Categories            []ObservedCategoryEntry `json:"categories,omitempty"`
	Services              []ObservedServiceEntry  `json:"services,omitempty"`
	Recreation            *ObservedRecreation     `json:"recreation,omitempty"`
}

// ObservedCategoryEntry represents an observed content category
type ObservedCategoryEntry struct {
	ID         string `json:"id"`
	Active     bool   `json:"active"`
	Recreation bool   `json:"recreation"`
}

// ObservedServiceEntry represents an observed blocked service
type ObservedServiceEntry struct {
	ID         string `json:"id"`
	Active     bool   `json:"active"`
	Recreation bool   `json:"recreation"`
}

// ObservedRecreation represents observed recreation schedule settings
type ObservedRecreation struct {
	Times    *ObservedRecreationTimes `json:"times,omitempty"`
	Timezone string                   `json:"timezone,omitempty"`
}

// ObservedRecreationTimes represents the days of the week with recreation intervals
type ObservedRecreationTimes struct {
	Monday    *ObservedRecreationInterval `json:"monday,omitempty"`
	Tuesday   *ObservedRecreationInterval `json:"tuesday,omitempty"`
	Wednesday *ObservedRecreationInterval `json:"wednesday,omitempty"`
	Thursday  *ObservedRecreationInterval `json:"thursday,omitempty"`
	Friday    *ObservedRecreationInterval `json:"friday,omitempty"`
	Saturday  *ObservedRecreationInterval `json:"saturday,omitempty"`
	Sunday    *ObservedRecreationInterval `json:"sunday,omitempty"`
}

// ObservedRecreationInterval represents a start and end time for recreation
type ObservedRecreationInterval struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// ObservedDomainEntry represents an observed domain with active state
type ObservedDomainEntry struct {
	Domain string `json:"domain"`
	Active bool   `json:"active"`
}

// ObservedSettings represents observed general settings
type ObservedSettings struct {
	Logs        *ObservedLogs        `json:"logs,omitempty"`
	BlockPage   *ObservedBlockPage   `json:"blockPage,omitempty"`
	Performance *ObservedPerformance `json:"performance,omitempty"`
	Web3        bool                 `json:"web3"`
	BAV         bool                 `json:"bav"`
	CSAM        bool                 `json:"csam"`
}

// ObservedLogs represents observed logging settings
type ObservedLogs struct {
	Enabled bool `json:"enabled"`
	// Retention is the log retention period in seconds as returned by the NextDNS API
	// (e.g., 604800 for 7 days). Use formatRetentionString() to convert to spec enum values.
	Retention int `json:"retention,omitempty"`
	// Location is the log storage location (e.g., "eu", "us", "ch")
	Location string `json:"location,omitempty"`
	// LogClientsIPs indicates whether client IPs are logged.
	// Derived from the API's Drop.IP field (inverted: LogClientsIPs = !Drop.IP).
	LogClientsIPs bool `json:"logClientsIPs"`
	// LogDomains indicates whether queried domains are logged.
	// Derived from the API's Drop.Domain field (inverted: LogDomains = !Drop.Domain).
	LogDomains bool `json:"logDomains"`
}

// ObservedBlockPage represents observed block page settings
type ObservedBlockPage struct {
	Enabled bool `json:"enabled"`
}

// ObservedPerformance represents observed performance settings
type ObservedPerformance struct {
	ECS             bool `json:"ecs"`
	CacheBoost      bool `json:"cacheBoost"`
	CNAMEFlattening bool `json:"cnameFlattening"`
}

// ObservedRewriteEntry represents an observed DNS rewrite
type ObservedRewriteEntry struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// SuggestedSpec provides a spec-compatible translation of observed remote config.
// Users can copy fields from this into their spec when transitioning to managed mode.
// Fields that cannot be derived from the API are omitted.
type SuggestedSpec struct {
	// Name is the profile name
	// +optional
	Name string `json:"name,omitempty"`

	// Security contains suggested security settings
	// +optional
	Security *SecuritySpec `json:"security,omitempty"`

	// Privacy contains suggested privacy settings
	// +optional
	Privacy *PrivacySpec `json:"privacy,omitempty"`

	// ParentalControl contains suggested parental control settings
	// +optional
	ParentalControl *ParentalControlSpec `json:"parentalControl,omitempty"`

	// Denylist contains suggested denied domains
	// +optional
	Denylist []DomainEntry `json:"denylist,omitempty"`

	// Allowlist contains suggested allowed domains
	// +optional
	Allowlist []DomainEntry `json:"allowlist,omitempty"`

	// Rewrites contains suggested DNS rewrites
	// +optional
	Rewrites []RewriteEntry `json:"rewrites,omitempty"`

	// Settings contains suggested general settings
	// +optional
	Settings *SettingsSpec `json:"settings,omitempty"`

	// BlockedTLDs lists the remote TLD blocks.
	// Place them in a NextDNSTLDList CR and reference it via spec.tldListRefs; they are not repeated in denylist.
	// +optional
	BlockedTLDs []string `json:"blockedTLDs,omitempty"`
}
