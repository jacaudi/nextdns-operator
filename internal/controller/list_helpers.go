package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	nextdnsv1alpha1 "github.com/jacaudi/nextdns-operator/api/v1alpha1"
	"github.com/jacaudi/nextdns-operator/internal/nextdns"
)

// formatProfileRefs formats profile references for display in status messages.
func formatProfileRefs(refs []nextdnsv1alpha1.ResourceReference) string {
	var names []string
	for _, ref := range refs {
		if ref.Namespace != "" {
			names = append(names, fmt.Sprintf("%s/%s", ref.Namespace, ref.Name))
		} else {
			names = append(names, ref.Name)
		}
	}
	return fmt.Sprintf("[%s]", strings.Join(names, ", "))
}

// setListConditions sets the standard Valid, InUse, and DeletionBlocked conditions
// on a list resource's status conditions. The itemLabel describes what is being
// counted (e.g. "domains" or "TLDs") for human-readable messages.
func setListConditions(conditions *[]metav1.Condition, count, refCount int, itemLabel string) {
	// Valid condition
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:    "Valid",
		Status:  metav1.ConditionTrue,
		Reason:  "AllDomainsValid",
		Message: fmt.Sprintf("All %d %s are valid", count, itemLabel),
	})

	// InUse condition
	if refCount > 0 {
		meta.SetStatusCondition(conditions, metav1.Condition{
			Type:    "InUse",
			Status:  metav1.ConditionTrue,
			Reason:  "ReferencedByProfiles",
			Message: fmt.Sprintf("Used by %d profile(s)", refCount),
		})
	} else {
		meta.SetStatusCondition(conditions, metav1.Condition{
			Type:    "InUse",
			Status:  metav1.ConditionFalse,
			Reason:  "NotReferenced",
			Message: "Not used by any profiles",
		})
	}

	// Clear DeletionBlocked if it was set
	if refCount == 0 {
		meta.RemoveStatusCondition(conditions, "DeletionBlocked")
	}
}

// countActiveDomains counts the number of DomainEntry items where Active is nil or true.
func countActiveDomains(domains []nextdnsv1alpha1.DomainEntry) int {
	count := 0
	for _, domain := range domains {
		if domain.Active == nil || *domain.Active {
			count++
		}
	}
	return count
}

// countActiveTLDs counts the number of TLDEntry items where Active is nil or true.
func countActiveTLDs(tlds []nextdnsv1alpha1.TLDEntry) int {
	count := 0
	for _, tld := range tlds {
		if tld.Active == nil || *tld.Active {
			count++
		}
	}
	return count
}

// normalizeDomainID turns a spec domain into the ID NextDNS accepts. NextDNS
// entries already cover subdomains, so a single leading "*." is dropped
// (*.example.com is sent as example.com), and the ID is lowercased because
// NextDNS rejects uppercase. Normalising at the source makes dedupeEntries and
// denylistWithTLDs case-insensitive.
func normalizeDomainID(id string) string {
	return strings.ToLower(strings.TrimPrefix(id, "*."))
}

// dedupeEntries collapses a repeated Domain into its first position, active if
// any occurrence is.
func dedupeEntries(entries []nextdns.DomainEntry) []nextdns.DomainEntry {
	out := make([]nextdns.DomainEntry, 0, len(entries))
	pos := make(map[string]int, len(entries))
	for _, e := range entries {
		if i, ok := pos[e.Domain]; ok {
			out[i].Active = out[i].Active || e.Active
			continue
		}
		pos[e.Domain] = len(out)
		out = append(out, e)
	}
	return out
}

// denylistWithTLDs builds the remote denylist from its two pieces. NextDNS
// stores TLD blocks in the denylist; the separate /security/tlds endpoint is
// deprecated, and a denylist PUT would overwrite anything written through it.
// Within each piece a repeated ID collapses into its first position, active if
// any occurrence is. A domain-piece entry whose ID is also in the TLD piece is
// dropped: the TLD list wins. The result is the domain piece, then the TLD
// piece, and is never nil.
func denylistWithTLDs(domain, tlds []nextdns.DomainEntry) []nextdns.DomainEntry {
	tlds = dedupeEntries(tlds)
	isTLD := make(map[string]bool, len(tlds))
	for _, e := range tlds {
		isTLD[e.Domain] = true
	}
	domain = slices.DeleteFunc(dedupeEntries(domain), func(e nextdns.DomainEntry) bool { return isTLD[e.Domain] })
	return append(domain, tlds...) // domain is a fresh non-nil slice from dedupeEntries
}

// remoteDomainPiece returns the remote denylist entries that are not TLD
// entries: those whose ID is neither in applied (what the operator wrote last
// time) nor in tlds (what it writes now), in remote order. Never nil.
func remoteDomainPiece(remote []nextdns.DomainEntry, applied []string, tlds []nextdns.DomainEntry) []nextdns.DomainEntry {
	out := make([]nextdns.DomainEntry, 0, len(remote))
	for _, e := range remote {
		if slices.Contains(applied, e.Domain) || slices.ContainsFunc(tlds, func(t nextdns.DomainEntry) bool { return t.Domain == e.Domain }) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// tldIDs returns the IDs of tlds in order, without repeats. Nil for none.
func tldIDs(tlds []nextdns.DomainEntry) []string {
	var ids []string
	for _, e := range tlds {
		if !slices.Contains(ids, e.Domain) {
			ids = append(ids, e.Domain)
		}
	}
	return ids
}

// appliedTLDsDigest authenticates a record of applied TLD IDs: an HMAC-SHA256
// over the profile ID and the IDs, keyed with the profile's API key, so only a
// holder of the key can forge a record the operator will honour. It is empty
// for no IDs. Never log it or the key.
//
// The digest proves the operator wrote the record for this profile and key, not
// that it is the latest one: restoring an older record the operator wrote can
// make it remove a TLD it applied earlier. The status.profileID trust issue is
// out of scope here.
//
// The message is a domain tag, then the profile ID and each ID as a big-endian
// uint32 length followed by the bytes, so no field can shift a boundary.
func appliedTLDsDigest(apiKey, profileID string, ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return keyedDigest(apiKey, "nextdns-operator/appliedTLDs/v1", append([]string{profileID}, ids...)...)
}

// syncKeyDigest records which API key made a successful sync of profileID,
// for status.lastSyncKeyDigest. Never log it or the key.
func syncKeyDigest(apiKey, profileID string) string {
	return keyedDigest(apiKey, "nextdns-operator/lastSyncKey/v1", profileID)
}

// keyedDigest is an HMAC-SHA256 keyed with the API key over a domain tag, then
// each field as a big-endian uint32 length followed by the bytes, so no field
// can shift a boundary and no digest stands in for another kind.
func keyedDigest(apiKey, tag string, fields ...string) string {
	mac := hmac.New(sha256.New, []byte(apiKey))
	mac.Write([]byte(tag + "\x00"))
	for _, field := range fields {
		mac.Write(binary.BigEndian.AppendUint32(nil, uint32(len(field)))) //nolint:gosec // G115: a profile or TLD ID is far below 4 GiB
		mac.Write([]byte(field))
	}
	return "v1:" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// appliedTLDsDigestValid reports whether status.appliedTLDsDigest authenticates
// status.appliedTLDs under apiKey and profileID.
func appliedTLDsDigestValid(status *nextdnsv1alpha1.NextDNSProfileStatus, apiKey, profileID string) bool {
	want := appliedTLDsDigest(apiKey, profileID, status.AppliedTLDs)
	return hmac.Equal([]byte(want), []byte(status.AppliedTLDsDigest))
}

// trustedAppliedTLDs returns the applied TLD IDs in status when their digest
// is valid, keeping only entries that look like a TLD-list ID. It returns nil
// otherwise: a status edited by anyone without the API key, or written under a
// rotated key, is not a record of what the operator wrote.
func trustedAppliedTLDs(status *nextdnsv1alpha1.NextDNSProfileStatus, apiKey, profileID string) []string {
	if !appliedTLDsDigestValid(status, apiKey, profileID) {
		return nil
	}
	var ids []string
	for _, id := range status.AppliedTLDs {
		if tldRe.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// checkListSize refuses a list NextDNS would reject with listLimitExceeded.
func checkListSize(name string, n int) error {
	if n > nextdnsv1alpha1.MaxListEntries {
		return fmt.Errorf("%s has %d entries; NextDNS allows at most %d (listLimitExceeded)", name, n, nextdnsv1alpha1.MaxListEntries)
	}
	return nil
}

// sameEntrySet reports whether a and b hold the same (Domain, Active) pairs,
// whatever their order, repeats collapsed.
func sameEntrySet(a, b []nextdns.DomainEntry) bool {
	a, b = dedupeEntries(a), dedupeEntries(b)
	if len(a) != len(b) {
		return false
	}
	active := make(map[string]bool, len(b))
	for _, e := range b {
		active[e.Domain] = e.Active
	}
	for _, e := range a {
		if got, ok := active[e.Domain]; !ok || got != e.Active {
			return false
		}
	}
	return true
}

// setDeletionBlockedCondition sets the DeletionBlocked condition on a list resource.
func setDeletionBlockedCondition(conditions *[]metav1.Condition, profileRefs []nextdnsv1alpha1.ResourceReference) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:    "DeletionBlocked",
		Status:  metav1.ConditionTrue,
		Reason:  "InUseByProfiles",
		Message: fmt.Sprintf("Cannot delete: used by profiles %s. Remove references first.", formatProfileRefs(profileRefs)),
	})
}

// findRefsForList iterates over all profiles and returns those that reference a given
// list resource. The extractRefs function should return the relevant ListReference
// slice from a profile's spec (e.g. AllowlistRefs, DenylistRefs, or TLDListRefs).
func findRefsForList(
	profiles []nextdnsv1alpha1.NextDNSProfile,
	listName, listNamespace string,
	extractRefs func(*nextdnsv1alpha1.NextDNSProfileSpec) []nextdnsv1alpha1.ListReference,
) []nextdnsv1alpha1.ResourceReference {
	var refs []nextdnsv1alpha1.ResourceReference

	for _, profile := range profiles {
		for _, ref := range extractRefs(&profile.Spec) {
			namespace := ref.Namespace
			if namespace == "" {
				namespace = profile.Namespace
			}

			if ref.Name == listName && namespace == listNamespace {
				refs = append(refs, nextdnsv1alpha1.ResourceReference{
					Name:      profile.Name,
					Namespace: profile.Namespace,
				})
				break
			}
		}
	}

	return refs
}

// mergedListToSync decides what a list sync sends. Entries win. With none,
// an explicit empty inline list (inline) and no refs of any kind (refs == 0)
// is a deliberate clear, so it returns a non-nil empty slice. Otherwise it
// returns nil, which the caller treats as "leave the remote list alone".
func mergedListToSync(merged []nextdns.DomainEntry, inline bool, refs int) []nextdns.DomainEntry {
	if len(merged) > 0 {
		return merged
	}
	if inline && refs == 0 {
		return []nextdns.DomainEntry{}
	}
	return nil
}
