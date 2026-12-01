package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ProfileMode defines the operational mode of a NextDNSProfile
// +kubebuilder:validation:Enum=observe;managed
type ProfileMode string

const (
	// ProfileModeObserve reads the remote profile without modifying it
	ProfileModeObserve ProfileMode = "observe"

	// ProfileModeManaged is the default mode that syncs spec to the remote profile
	ProfileModeManaged ProfileMode = "managed"
)

// ConfigMapRef configures the optional ConfigMap containing connection details
type ConfigMapRef struct {
	// Enabled enables creation of the ConfigMap
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Name is the name of the ConfigMap to create
	// If not specified, defaults to "<profile-name>-nextdns"
	// +optional
	Name string `json:"name,omitempty"`
}

// NextDNSProfileSpec defines the desired state of NextDNSProfile
type NextDNSProfileSpec struct {
	// Name is the human-readable name shown in NextDNS dashboard
	// +kubebuilder:validation:MaxLength=100
	// +optional
	Name string `json:"name,omitempty"`

	// Mode controls whether the operator manages or only observes this profile
	// In "observe" mode, the operator reads the remote profile into status without modifying it
	// In "managed" mode (default), the operator syncs spec to the remote profile
	// +kubebuilder:default=managed
	// +optional
	Mode ProfileMode `json:"mode,omitempty"`

	// CredentialsRef references a Secret containing the NextDNS API key
	// +kubebuilder:validation:Required
	CredentialsRef SecretKeySelector `json:"credentialsRef"`

	// ProfileID optionally specifies an existing NextDNS profile to manage
	// If not set, a new profile will be created
	// +optional
	ProfileID string `json:"profileID,omitempty"`

	// ===========================================
	// List References (Multi-CRD Architecture)
	// ===========================================

	// AllowlistRefs references NextDNSAllowlist resources
	// Domains from all referenced allowlists are merged
	// +optional
	AllowlistRefs []ListReference `json:"allowlistRefs,omitempty"`

	// DenylistRefs references NextDNSDenylist resources
	// Domains from all referenced denylists are merged
	// +optional
	DenylistRefs []ListReference `json:"denylistRefs,omitempty"`

	// TLDListRefs references NextDNSTLDList resources.
	// Their entries form the TLD piece of the remote denylist (inactive ones as active: false),
	// managed separately from the domain entries: when the profile sets neither denylist nor denylistRefs,
	// the operator keeps every remote denylist entry it did not apply (see status.appliedTLDs)
	// and replaces only its own TLD entries.
	// Removing every TLD list ref removes the TLD entries the operator applied.
	// An ID in both a TLD list and the domain entries is sent once, with the TLD list's active flag.
	// A remote denylist entry with the same ID as a TLD-list entry is treated as the operator's: it takes the TLD list's active flag and is removed when that ID leaves every TLD list.
	// +optional
	TLDListRefs []ListReference `json:"tldListRefs,omitempty"`

	// ===========================================
	// Inline Lists (for simple cases)
	// ===========================================

	// Denylist specifies inline domains to block (merged with DenylistRefs);
	// together they form the domain piece of the remote denylist.
	// Omitting this field and its refs leaves the remote domain entries unchanged.
	// Setting an empty list with no refs explicitly clears them; TLD-list entries are not affected.
	// +kubebuilder:validation:MaxItems=5000
	// +optional
	Denylist []DomainEntry `json:"denylist,omitempty"`

	// Allowlist specifies inline domains to allow (merged with AllowlistRefs)
	// Omitting this field (and its refs) leaves the remote list unchanged.
	// Setting an empty list with no refs explicitly clears the remote list.
	// +kubebuilder:validation:MaxItems=5000
	// +optional
	Allowlist []DomainEntry `json:"allowlist,omitempty"`

	// ===========================================
	// Other Settings
	// ===========================================

	// Security configures threat protection settings.
	// Omitting this section leaves remote security settings unchanged.
	// +optional
	Security *SecuritySpec `json:"security,omitempty"`

	// Privacy configures tracker and ad blocking.
	// Omitting this section leaves remote privacy settings unchanged.
	// +optional
	Privacy *PrivacySpec `json:"privacy,omitempty"`

	// ParentalControl configures content filtering.
	// Omitting this section leaves remote parental control settings unchanged.
	// +optional
	ParentalControl *ParentalControlSpec `json:"parentalControl,omitempty"`

	// Rewrites specifies DNS rewrites.
	// Omitting this field leaves remote rewrites unchanged.
	// Setting an empty list explicitly clears all remote rewrites.
	// +optional
	Rewrites []RewriteEntry `json:"rewrites,omitempty"`

	// Settings configures logging, performance, and other options.
	// Omitting this section leaves remote settings unchanged.
	// +optional
	Settings *SettingsSpec `json:"settings,omitempty"`

	// ConfigMapRef configures optional ConfigMap creation with connection details
	// +optional
	ConfigMapRef *ConfigMapRef `json:"configMapRef,omitempty"`
}

// SecuritySpec defines security/threat protection settings
type SecuritySpec struct {
	// AIThreatDetection enables AI-based threat detection
	// +kubebuilder:default=true
	// +optional
	AIThreatDetection *bool `json:"aiThreatDetection,omitempty"`

	// ThreatIntelligenceFeeds enables threat intelligence feeds
	// +kubebuilder:default=true
	// +optional
	ThreatIntelligenceFeeds *bool `json:"threatIntelligenceFeeds,omitempty"`

	// GoogleSafeBrowsing enables Google Safe Browsing protection
	// +kubebuilder:default=true
	// +optional
	GoogleSafeBrowsing *bool `json:"googleSafeBrowsing,omitempty"`

	// Cryptojacking blocks cryptomining scripts
	// +kubebuilder:default=true
	// +optional
	Cryptojacking *bool `json:"cryptojacking,omitempty"`

	// DNSRebinding protects against DNS rebinding attacks
	// +kubebuilder:default=true
	// +optional
	DNSRebinding *bool `json:"dnsRebinding,omitempty"`

	// IDNHomographs is deprecated: ignored by NextDNS (the API always returns false and ignores writes). The operator no longer sends it.
	// +optional
	IDNHomographs *bool `json:"idnHomographs,omitempty"`

	// Typosquatting is deprecated: ignored by NextDNS (the API always returns false and ignores writes). The operator no longer sends it.
	// +optional
	Typosquatting *bool `json:"typosquatting,omitempty"`

	// DGA is deprecated: ignored by NextDNS (the API always returns false and ignores writes). The operator no longer sends it.
	// +optional
	DGA *bool `json:"dga,omitempty"`

	// NRD blocks newly registered domains
	// +kubebuilder:default=false
	// +optional
	NRD *bool `json:"nrd,omitempty"`

	// DDNS blocks dynamic DNS hostnames
	// +kubebuilder:default=false
	// +optional
	DDNS *bool `json:"ddns,omitempty"`

	// Parking blocks parked domains
	// +kubebuilder:default=true
	// +optional
	Parking *bool `json:"parking,omitempty"`

	// CSAM blocks child sexual abuse material. Alias of settings.csam; settings.csam takes precedence when set.
	// +kubebuilder:default=true
	// +optional
	CSAM *bool `json:"csam,omitempty"`

	// HighRiskTLDs blocks domains under top-level domains NextDNS rates as high risk. Unset leaves the NextDNS value unchanged.
	// +optional
	HighRiskTLDs *bool `json:"highRiskTlds,omitempty"`

	// NewlyActiveDomains blocks domains that only recently started resolving. Unset leaves the NextDNS value unchanged.
	// +optional
	NewlyActiveDomains *bool `json:"newlyActiveDomains,omitempty"`

	// AlgorithmicallyGeneratedDomains blocks algorithmically generated domains, as used by malware. Unset leaves the NextDNS value unchanged.
	// +optional
	AlgorithmicallyGeneratedDomains *bool `json:"algorithmicallyGeneratedDomains,omitempty"`

	// FreeHostingDomains blocks sites on free hosting services, which are often abused for phishing. Unset leaves the NextDNS value unchanged.
	// +optional
	FreeHostingDomains *bool `json:"freeHostingDomains,omitempty"`

	// TunnelingEndpoints blocks endpoints of DNS and VPN tunneling services. Unset leaves the NextDNS value unchanged.
	// +optional
	TunnelingEndpoints *bool `json:"tunnelingEndpoints,omitempty"`

	// DataDropServices blocks file-drop and paste services often used to exfiltrate data. Unset leaves the NextDNS value unchanged.
	// +optional
	DataDropServices *bool `json:"dataDropServices,omitempty"`

	// ResidentialHosting blocks domains hosted on residential IP addresses. Unset leaves the NextDNS value unchanged.
	// +optional
	ResidentialHosting *bool `json:"residentialHosting,omitempty"`

	// UntrustedCertificates blocks domains that serve untrusted TLS certificates. Unset leaves the NextDNS value unchanged.
	// +optional
	UntrustedCertificates *bool `json:"untrustedCertificates,omitempty"`

	// FastFluxNetworks blocks domains on fast-flux networks, whose IP addresses change rapidly. Unset leaves the NextDNS value unchanged.
	// +optional
	FastFluxNetworks *bool `json:"fastFluxNetworks,omitempty"`

	// DNSDataExfiltration blocks DNS queries that look like data exfiltration. Unset leaves the NextDNS value unchanged.
	// +optional
	DNSDataExfiltration *bool `json:"dnsDataExfiltration,omitempty"`

	// DNSPayloadDelivery blocks DNS responses used to deliver malicious payloads. Unset leaves the NextDNS value unchanged.
	// +optional
	DNSPayloadDelivery *bool `json:"dnsPayloadDelivery,omitempty"`

	// DecentralizedWebGateways blocks gateways to decentralized web content. Unset leaves the NextDNS value unchanged.
	// +optional
	DecentralizedWebGateways *bool `json:"decentralizedWebGateways,omitempty"`
}

// PrivacySpec defines privacy and ad-blocking settings
type PrivacySpec struct {
	// Blocklists specifies which ad/tracker blocklists to enable.
	// Omitting this field leaves the remote list unchanged. When it is set, only its active entries are sent and they replace the remote list, so an empty list, or one whose entries are all inactive, clears it.
	// +optional
	Blocklists []BlocklistEntry `json:"blocklists,omitempty"`

	// Natives specifies native tracking protection (per-vendor).
	// Omitting this field leaves the remote list unchanged. When it is set, only its active entries are sent and they replace the remote list, so an empty list, or one whose entries are all inactive, clears it.
	// +optional
	Natives []NativeEntry `json:"natives,omitempty"`

	// DisguisedTrackers blocks trackers using CNAME cloaking
	// +kubebuilder:default=true
	// +optional
	DisguisedTrackers *bool `json:"disguisedTrackers,omitempty"`

	// AllowAffiliate allows affiliate & tracking links
	// +kubebuilder:default=false
	// +optional
	AllowAffiliate *bool `json:"allowAffiliate,omitempty"`

	// RotatingAdDomains blocks ad domains that rotate frequently. Unset leaves the NextDNS value unchanged.
	// +optional
	RotatingAdDomains *bool `json:"rotatingAdDomains,omitempty"`
}

// BlocklistEntry references a privacy blocklist
type BlocklistEntry struct {
	// ID is the blocklist identifier (e.g., "nextdns-recommended", "oisd")
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// Active indicates if this blocklist is enabled
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`
}

// NativeEntry configures native tracker blocking for a vendor
type NativeEntry struct {
	// ID is the vendor identifier (e.g., "apple", "windows", "samsung")
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// Active indicates if blocking is enabled for this vendor
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`
}

// ParentalControlSpec defines parental control settings
type ParentalControlSpec struct {
	// Categories specifies content categories to block.
	// Omitting this field leaves the remote list unchanged. When it is set, only its active entries are sent and they replace the remote list, so an empty list, or one whose entries are all inactive, clears it.
	// +optional
	Categories []CategoryEntry `json:"categories,omitempty"`

	// Services specifies specific services to block.
	// Omitting this field leaves the remote list unchanged. When it is set, only its active entries are sent and they replace the remote list, so an empty list, or one whose entries are all inactive, clears it.
	// +optional
	Services []ServiceEntry `json:"services,omitempty"`

	// SafeSearch enforces safe search on search engines
	// +kubebuilder:default=false
	// +optional
	SafeSearch *bool `json:"safeSearch,omitempty"`

	// YouTubeRestrictedMode enforces YouTube restricted mode
	// +kubebuilder:default=false
	// +optional
	YouTubeRestrictedMode *bool `json:"youtubeRestrictedMode,omitempty"`

	// BlockBypass prevents bypassing parental controls
	// +kubebuilder:default=false
	// +optional
	BlockBypass *bool `json:"blockBypass,omitempty"`

	// Recreation is the weekly recreation schedule. Omitting it leaves the remote schedule unchanged.
	// When set, it replaces the remote schedule: a day left out here is removed remotely, while the
	// category and service recreation flags are kept.
	// The schedule cannot be cleared through the CRD; an unknown timezone fails the sync before any change is sent.
	// +optional
	Recreation *RecreationSpec `json:"recreation,omitempty"`
}

// RecreationSpec is the weekly recreation schedule.
type RecreationSpec struct {
	// Timezone is an IANA time zone name, such as Europe/Paris. The operator validates it and fails the sync with a clear message if it is unknown (NextDNS accepts any string). Names are case-sensitive.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Timezone string `json:"timezone"`

	// Times lists the recreation interval for each day of the week.
	// +kubebuilder:validation:Required
	Times RecreationTimes `json:"times"`
}

// RecreationTimes holds the recreation interval of each day; omitted days have none.
// The MinProperties marker sits on the type because controller-gen cannot apply
// it to a field whose type is a named struct.
// +kubebuilder:validation:MinProperties=1
type RecreationTimes struct {
	// +optional
	Monday *RecreationInterval `json:"monday,omitempty"`
	// +optional
	Tuesday *RecreationInterval `json:"tuesday,omitempty"`
	// +optional
	Wednesday *RecreationInterval `json:"wednesday,omitempty"`
	// +optional
	Thursday *RecreationInterval `json:"thursday,omitempty"`
	// +optional
	Friday *RecreationInterval `json:"friday,omitempty"`
	// +optional
	Saturday *RecreationInterval `json:"saturday,omitempty"`
	// +optional
	Sunday *RecreationInterval `json:"sunday,omitempty"`
}

// RecreationTimePattern must equal the Pattern marker on RecreationInterval;
// TestRecreationTimePatternMatchesCRD enforces it.
const RecreationTimePattern = `^([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]$`

// RecreationEndTimePattern must equal the Pattern marker on RecreationInterval.End.
// It also allows 24:00:00, midnight at the end of the day.
const RecreationEndTimePattern = `^(([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]|24:00:00)$`

// RecreationInterval is a start and end time of day.
type RecreationInterval struct {
	// Start is a time of day as HH:MM:SS (24-hour).
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]$`
	Start string `json:"start"`

	// End is a time of day as HH:MM:SS (24-hour), or 24:00:00 for midnight at the end of the day. An end earlier than start runs past midnight.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^(([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]|24:00:00)$`
	End string `json:"end"`
}

// CategoryEntry references a content category
type CategoryEntry struct {
	// ID is the category identifier (e.g., "gambling", "adult", "violence")
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// Active indicates if this category is blocked
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`

	// Recreation lets this category through during the recreation schedule.
	// +kubebuilder:default=false
	// +optional
	Recreation *bool `json:"recreation,omitempty"`
}

// ServiceEntry references a specific service
type ServiceEntry struct {
	// ID is the service identifier (e.g., "tiktok", "youtube", "facebook")
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// Active indicates if this service is blocked
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`

	// Recreation lets this service through during the recreation schedule.
	// +kubebuilder:default=false
	// +optional
	Recreation *bool `json:"recreation,omitempty"`
}

// SettingsSpec defines general profile settings
type SettingsSpec struct {
	// Logs configures query logging
	// +optional
	Logs *LogsSpec `json:"logs,omitempty"`

	// BlockPage configures the block page
	// +optional
	BlockPage *BlockPageSpec `json:"blockPage,omitempty"`

	// Performance configures performance optimizations
	// +optional
	Performance *PerformanceSpec `json:"performance,omitempty"`

	// Web3 enables Web3 domain resolution
	// +kubebuilder:default=false
	// +optional
	Web3 *bool `json:"web3,omitempty"`

	// BAV enables Bypass Age Verification
	// +kubebuilder:default=false
	// +optional
	BAV *bool `json:"bav,omitempty"`

	// CSAM blocks child sexual abuse material. Takes precedence over security.csam.
	// Unset falls back to security.csam when the security section is set.
	// +optional
	CSAM *bool `json:"csam,omitempty"`
}

// LogsSpec configures logging settings
type LogsSpec struct {
	// Enabled turns logging on/off
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// LogClientsIPs logs client IP addresses
	// +kubebuilder:default=false
	// +optional
	LogClientsIPs *bool `json:"logClientsIPs,omitempty"`

	// LogDomains logs queried domains
	// +kubebuilder:default=true
	// +optional
	LogDomains *bool `json:"logDomains,omitempty"`

	// Retention specifies log retention period
	// +kubebuilder:validation:Enum="1h";"6h";"1d";"7d";"30d";"90d";"1y";"2y"
	// +kubebuilder:default="7d"
	// +optional
	Retention string `json:"retention,omitempty"`

	// Location specifies the log storage location (e.g., "eu", "us", "ch").
	// Valid values depend on the NextDNS plan and may change over time.
	// +optional
	Location string `json:"location,omitempty"`
}

// BlockPageSpec configures the block page
type BlockPageSpec struct {
	// Enabled shows a block page instead of failing silently
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// PerformanceSpec configures performance settings
type PerformanceSpec struct {
	// ECS enables EDNS Client Subnet
	// +kubebuilder:default=true
	// +optional
	ECS *bool `json:"ecs,omitempty"`

	// CacheBoost enables extended caching
	// +kubebuilder:default=true
	// +optional
	CacheBoost *bool `json:"cacheBoost,omitempty"`

	// CNAMEFlattening enables CNAME flattening
	// +kubebuilder:default=true
	// +optional
	CNAMEFlattening *bool `json:"cnameFlattening,omitempty"`
}

// AggregatedCounts tracks total counts from all sources
type AggregatedCounts struct {
	// AllowlistDomains is the total count of allowlisted domains
	AllowlistDomains int `json:"allowlistDomains,omitempty"`

	// DenylistDomains is the total count of denylisted domains
	DenylistDomains int `json:"denylistDomains,omitempty"`

	// BlockedTLDs is the total count of blocked TLDs
	BlockedTLDs int `json:"blockedTLDs,omitempty"`
}

// ReferencedResources tracks the status of all referenced resources
type ReferencedResources struct {
	// Allowlists lists the status of referenced allowlists
	// +optional
	Allowlists []ReferencedResourceStatus `json:"allowlists,omitempty"`

	// Denylists lists the status of referenced denylists
	// +optional
	Denylists []ReferencedResourceStatus `json:"denylists,omitempty"`

	// TLDLists lists the status of referenced TLD lists
	// +optional
	TLDLists []ReferencedResourceStatus `json:"tldLists,omitempty"`
}

// SetupLinkedIP contains linked IP DNS configuration from the NextDNS API
type SetupLinkedIP struct {
	// Servers contains the linked IP DNS server addresses
	// +optional
	Servers []string `json:"servers,omitempty"`
	// IP is the currently linked IP address
	// +optional
	IP string `json:"ip,omitempty"`
	// DDNS is the dynamic DNS hostname
	// +optional
	DDNS string `json:"ddns,omitempty"`
}

// ProfileSetup contains the profile's DNS endpoint configuration from the NextDNS API.
// Always populated after successful reconciliation in any mode.
type ProfileSetup struct {
	// IPv4 contains profile-specific DNS IPv4 addresses
	// +optional
	IPv4 []string `json:"ipv4,omitempty"`
	// IPv6 contains profile-specific DNS IPv6 addresses
	// +optional
	IPv6 []string `json:"ipv6,omitempty"`
	// LinkedIP contains linked IP DNS configuration
	// +optional
	LinkedIP *SetupLinkedIP `json:"linkedIP,omitempty"`
	// DNSCrypt contains the DNSCrypt protocol stamp
	// +optional
	DNSCrypt string `json:"dnscrypt,omitempty"`
	// DoTHostname is the constructed DoT server name (e.g., "abc123.dns.nextdns.io")
	// +optional
	DoTHostname string `json:"dotHostname,omitempty"`
	// DoHURL is the constructed DoH URL (e.g., "https://dns.nextdns.io/abc123")
	// +optional
	DoHURL string `json:"dohURL,omitempty"`
}

// NextDNSProfileStatus defines the observed state of NextDNSProfile
type NextDNSProfileStatus struct {
	// ProfileID is the NextDNS-assigned profile identifier
	// +optional
	ProfileID string `json:"profileID,omitempty"`

	// Fingerprint is the unique profile configuration fingerprint from the NextDNS API
	// +optional
	Fingerprint string `json:"fingerprint,omitempty"`

	// AggregatedCounts tracks totals from all sources
	// +optional
	AggregatedCounts *AggregatedCounts `json:"aggregatedCounts,omitempty"`

	// AppliedTLDs lists the NextDNSTLDList entries the operator wrote to the remote denylist in its last sync.
	// When the profile does not manage its domain entries (no denylist field and no denylistRefs),
	// the operator replaces exactly these entries and keeps every other remote denylist entry.
	// A remote denylist entry with the same ID as a TLD-list entry is treated as the operator's: it takes the TLD list's active flag and is removed when that ID leaves every TLD list.
	// +kubebuilder:validation:MaxItems=5000
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`
	// +optional
	AppliedTLDs []string `json:"appliedTLDs,omitempty"`

	// AppliedTLDsDigest authenticates appliedTLDs: an HMAC-SHA256 keyed with the profile's API key.
	// The operator ignores appliedTLDs when it does not match, for example after a status edit or a key rotation.
	// +optional
	AppliedTLDsDigest string `json:"appliedTLDsDigest,omitempty"`

	// ReferencedResources tracks the status of referenced resources
	// +optional
	ReferencedResources *ReferencedResources `json:"referencedResources,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// LastSyncTime is the last time the profile was synced with NextDNS
	// +optional
	LastSyncTime *metav1.Time `json:"lastSyncTime,omitempty"`

	// LastSyncKeyDigest records which API key made the last successful sync:
	// an HMAC-SHA256 over the profile ID keyed with the API key ("v1:" +
	// base64url), never the key or a plain hash of it. The operator recreates
	// a deleted profile only while the current key matches it.
	// +optional
	LastSyncKeyDigest string `json:"lastSyncKeyDigest,omitempty"`

	// ObservedGeneration is the generation last processed by the controller
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// ObservedConfig contains the full observed state of the remote profile
	// Populated in observe mode; cleared after first successful managed sync
	// +optional
	ObservedConfig *ObservedConfig `json:"observedConfig,omitempty"`

	// SuggestedSpec contains a spec-compatible translation of the observed config
	// Copy fields from this into spec when transitioning from observe to managed mode
	// Populated in observe mode; cleared after first successful managed sync
	// +optional
	SuggestedSpec *SuggestedSpec `json:"suggestedSpec,omitempty"`

	// Setup contains the profile's DNS endpoint configuration
	// Always populated after successful reconciliation in any mode
	// +optional
	Setup *ProfileSetup `json:"setup,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Mode",type=string,JSONPath=`.spec.mode`
// +kubebuilder:printcolumn:name="Profile ID",type=string,JSONPath=`.status.profileID`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// NextDNSProfile is the Schema for the nextdnsprofiles API
type NextDNSProfile struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   NextDNSProfileSpec   `json:"spec,omitempty"`
	Status NextDNSProfileStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// NextDNSProfileList contains a list of NextDNSProfile
type NextDNSProfileList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NextDNSProfile `json:"items"`
}
