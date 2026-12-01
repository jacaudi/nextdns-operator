package v1alpha1

// MaxListEntries is the largest list NextDNS accepts: it refuses a denylist or
// allowlist above 5000 entries (HTTP 400 listLimitExceeded).
const MaxListEntries = 5000

// ResourceReference identifies a Kubernetes resource
type ResourceReference struct {
	// Name of the resource
	Name string `json:"name"`

	// Namespace of the resource (optional, defaults to same namespace)
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ListReference references a list CRD (allowlist, denylist, or TLD list)
type ListReference struct {
	// Name of the list resource
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Namespace of the list resource (defaults to profile's namespace)
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// SecretKeySelector references a key in a Secret
type SecretKeySelector struct {
	// Name is the name of the Secret
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Namespace is the namespace of the Secret
	// If not set, defaults to the namespace of the referencing resource.
	// Another namespace is used only when a ReferenceGrant
	// (gateway.networking.k8s.io/v1) in it allows NextDNSProfile from the
	// referencing resource's namespace to this Secret; otherwise the profile
	// reports Ready=False with reason CredentialsRefNotPermitted.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// Key is the key within the Secret
	// +kubebuilder:default=api-key
	// +optional
	Key string `json:"key,omitempty"`
}

// DomainPattern must equal the Pattern marker on DomainEntry.Domain;
// TestPatternConstantsMatchCRDs enforces it.
const DomainPattern = `^(\*\.)?([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+([a-zA-Z]{2,}|[xX][nN]--[a-zA-Z0-9]([a-zA-Z0-9-]{0,57}[a-zA-Z0-9])?)$`

// DomainEntry represents a domain in allow/deny lists
type DomainEntry struct {
	// Domain is the domain name; Punycode (xn--) labels are accepted, the last one included, and Unicode must be written in Punycode. NextDNS entries cover the domain and all its subdomains, so "*.example.com" and "example.com" are the same entry (both block or allow example.com too). A leading "*." is accepted but stripped before sending, and IDs are lowercased (NextDNS rejects uppercase). When both forms appear, one entry is sent, active if either is.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^(\*\.)?([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+([a-zA-Z]{2,}|[xX][nN]--[a-zA-Z0-9]([a-zA-Z0-9-]{0,57}[a-zA-Z0-9])?)$`
	Domain string `json:"domain"`

	// Active indicates if this entry is enabled
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`

	// Reason documents why this domain is in the list
	// +optional
	Reason string `json:"reason,omitempty"`
}

// RewriteEntry defines a DNS rewrite rule
type RewriteEntry struct {
	// From is the source domain
	// +kubebuilder:validation:Required
	From string `json:"from"`

	// To is the target (IP or domain)
	// +kubebuilder:validation:Required
	To string `json:"to"`

	// Active indicates if this rewrite is enabled
	// +kubebuilder:default=true
	// +optional
	Active *bool `json:"active,omitempty"`
}

// ReferencedResourceStatus tracks the status of a referenced resource
type ReferencedResourceStatus struct {
	// Name of the resource
	Name string `json:"name"`

	// Namespace of the resource
	Namespace string `json:"namespace"`

	// Ready indicates if the resource is ready
	Ready bool `json:"ready"`

	// Count of items (domains or TLDs)
	// +optional
	Count int `json:"count,omitempty"`
}
