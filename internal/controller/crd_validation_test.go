package controller

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kube-openapi/pkg/validation/spec"
	"k8s.io/kube-openapi/pkg/validation/strfmt"
	"k8s.io/kube-openapi/pkg/validation/validate"
	"sigs.k8s.io/yaml"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
)

// validateProfileAgainstCRD validates p against the generated CRD schema and
// returns every violation. It uses the OpenAPI validator directly, so the
// apiextensions-apiserver dependency tree stays out of go.mod.
func validateProfileAgainstCRD(t *testing.T, p *nextdnsv1alpha1.NextDNSProfile) []error {
	t.Helper()

	raw, err := os.ReadFile("../../config/crd/bases/nextdns.io_nextdnsprofiles.yaml")
	require.NoError(t, err)
	crdJSON, err := yaml.YAMLToJSON(raw)
	require.NoError(t, err)

	var crd map[string]any
	require.NoError(t, json.Unmarshal(crdJSON, &crd))
	versions := crd["spec"].(map[string]any)["versions"].([]any)
	schemaJSON, err := json.Marshal(versions[0].(map[string]any)["schema"].(map[string]any)["openAPIV3Schema"])
	require.NoError(t, err)

	var schema spec.Schema
	require.NoError(t, json.Unmarshal(schemaJSON, &schema))
	validator := validate.NewSchemaValidator(&schema, nil, "", strfmt.Default)

	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(p)
	require.NoError(t, err)
	u["apiVersion"] = "nextdns.io/v1alpha1"
	u["kind"] = "NextDNSProfile"
	delete(u["metadata"].(map[string]any), "creationTimestamp")

	return validator.Validate(u).Errors
}

func validationObserved() *nextdnsv1alpha1.ObservedConfig {
	return &nextdnsv1alpha1.ObservedConfig{
		Name: "Obs",
		Security: &nextdnsv1alpha1.ObservedSecurity{
			HighRiskTLDs: true, NewlyActiveDomains: true, AlgorithmicallyGeneratedDomains: true,
			FreeHostingDomains: true, TunnelingEndpoints: true, DataDropServices: true,
			ResidentialHosting: true, UntrustedCertificates: true, FastFluxNetworks: true,
			DNSDataExfiltration: true, DNSPayloadDelivery: true, DecentralizedWebGateways: true,
			CSAM: true,
		},
		Privacy:  &nextdnsv1alpha1.ObservedPrivacy{RotatingAdDomains: true},
		Settings: &nextdnsv1alpha1.ObservedSettings{CSAM: true},
		ParentalControl: &nextdnsv1alpha1.ObservedParentalControl{
			Services: []nextdnsv1alpha1.ObservedServiceEntry{{ID: "tiktok", Active: true, Recreation: true}},
			Recreation: &nextdnsv1alpha1.ObservedRecreation{
				Timezone: "Europe/Paris",
				Times: &nextdnsv1alpha1.ObservedRecreationTimes{
					Monday: &nextdnsv1alpha1.ObservedRecreationInterval{Start: "18:00:00", End: "20:00:00"},
				},
			},
		},
		Denylist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "zip", Active: true},
			{Domain: "bad.example", Active: true},
			{Domain: "xyz", Active: false},
			{Domain: "example.xn--p1ai", Active: true},
			{Domain: "under_score.example", Active: true},
		},
		BlockedTLDs: []string{"zip"},
		Allowlist: []nextdnsv1alpha1.ObservedDomainEntry{
			{Domain: "under_score.example", Active: true},
			{Domain: "ok.example", Active: true},
		},
	}
}

func validationProfile(t *testing.T) *nextdnsv1alpha1.NextDNSProfile {
	t.Helper()
	p := &nextdnsv1alpha1.NextDNSProfile{Spec: fullSpec()}
	p.Name = "p"
	p.Namespace = "default"
	p.Status.SuggestedSpec = buildSuggestedSpec(validationObserved())
	return p
}

func TestStatusValidatesAgainstCRD(t *testing.T) {
	assert.Empty(t, validateProfileAgainstCRD(t, validationProfile(t)))
}

func TestStatusValidationCatchesInvalidSuggestion(t *testing.T) {
	p := validationProfile(t)
	p.Status.SuggestedSpec.Denylist = []nextdnsv1alpha1.DomainEntry{{Domain: "zip"}}

	errs := validateProfileAgainstCRD(t, p)

	require.NotEmpty(t, errs)
	found := false
	for _, e := range errs {
		if strings.Contains(e.Error(), "suggestedSpec.denylist") {
			found = true
		}
	}
	assert.True(t, found, "no error mentions suggestedSpec.denylist: %v", errs)
}

// TestRecreationEndOfDayValidatesAgainstCRD: NextDNS accepts an end of 24:00:00
// and an overnight window, but never a start of 24:00:00.
func TestRecreationEndOfDayValidatesAgainstCRD(t *testing.T) {
	tests := []struct {
		name       string
		start, end string
		wantErr    string
	}{
		{"end of day", "22:00:00", "24:00:00", ""},
		{"start 24:00:00", "24:00:00", "23:00:00", "start"},
		{"overnight", "22:00:00", "02:00:00", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &nextdnsv1alpha1.NextDNSProfile{Spec: nextdnsv1alpha1.NextDNSProfileSpec{
				Name:           "p",
				CredentialsRef: nextdnsv1alpha1.SecretKeySelector{Name: "creds"},
				ParentalControl: &nextdnsv1alpha1.ParentalControlSpec{Recreation: &nextdnsv1alpha1.RecreationSpec{
					Timezone: "Europe/Paris",
					Times: nextdnsv1alpha1.RecreationTimes{
						Monday: &nextdnsv1alpha1.RecreationInterval{Start: tc.start, End: tc.end},
					},
				}},
			}}
			p.Name, p.Namespace = "p", "default"

			errs := validateProfileAgainstCRD(t, p)

			if tc.wantErr == "" {
				assert.Empty(t, errs)
				return
			}
			require.NotEmpty(t, errs)
			assert.Contains(t, errs[0].Error(), tc.wantErr)
		})
	}
}
