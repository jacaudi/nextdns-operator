# CRD Reference

Complete field reference for all 5 NextDNS Operator custom resources, including spec fields, status fields, and conditions.

> For the full documentation index, see the [main docs page](README.md).

---

## Upgrading

### Secrets are read live, not watched

The operator no longer lists or watches Secrets; its RBAC on Secrets is `get` only. A change to a credentials Secret no longer reconciles the profile at once: the new key is used at the profile's next reconcile (see [Rotating the API key](#rotating-the-api-key)). Annotate the profile to apply it at once. Roll back the chart (its RBAC) and the image together: an older image under the new ClusterRole cannot start its Secret watch and exits.

### A cross-namespace `credentialsRef` needs a ReferenceGrant

A `NextDNSProfile` whose `credentialsRef.namespace` names another namespace now uses that Secret only when a `ReferenceGrant` (`gateway.networking.k8s.io/v1`, Gateway API v1.5+) in the Secret's namespace allows it. Without one the profile reports `Ready=False` with reason `CredentialsRefNotPermitted` and stops syncing; the remote NextDNS profile is left as is. A `NextDNSCoreDNS` using it keeps its running CoreDNS pods, but reports `Ready=False` with reason `ProfileNotReady` and applies no spec change until the profile is ready again. Same-namespace references are unaffected.

Find the affected profiles before upgrading:

```bash
kubectl get nextdnsprofiles -A -o json | jq -r '.items[]
  | select((.spec.credentialsRef.namespace // "") as $n | $n != "" and $n != .metadata.namespace)
  | "\(.metadata.namespace)/\(.metadata.name) -> \(.spec.credentialsRef.namespace)/\(.spec.credentialsRef.name)"'
```

For each one, create a grant in the Secret's namespace (see [Cross-namespace credentials](#cross-namespace-credentials)), or move the profile next to its Secret.

**Do not delete and recreate an affected profile to move it.** Deleting a profile whose credentials are refused removes it from the cluster without deleting the remote profile, and the new `NextDNSProfile` creates another remote profile with a new ID, so clients and `NextDNSCoreDNS` resources still pointing at the old ID stop matching. To move one, set `spec.profileID` on the new `NextDNSProfile` to the old one's `status.profileID`, so it adopts the existing remote profile.

The ReferenceGrant CRD must be installed when the operator starts: it is detected once, at startup. The standard-channel CRD file `gateway.networking.k8s.io_referencegrants.yaml` is enough; the rest of Gateway API is not needed. After installing it, restart the operator. The operator now also exits at startup, and its pod restarts, when API discovery fails for `gateway.networking.k8s.io/v1`, instead of starting without gateway support and refusing every cross-namespace `credentialsRef`.

### TLDs applied by earlier releases

TLD entries that an earlier release applied through `/security/tlds`, and that are no longer in any `NextDNSTLDList`, stay on the remote denylist as ordinary entries: this release only removes the TLD entries it recorded in `status.appliedTLDs`. Remove such stale TLDs by hand in the NextDNS dashboard (Denylist).

### `status.appliedTLDs` is trusted only with its digest

The operator honours `status.appliedTLDs` only when `status.appliedTLDsDigest` matches: an HMAC-SHA256 over the profile ID and the IDs, keyed with the profile's API key. A status edit or an API-key rotation makes the operator ignore the record once and write a fresh one on the next sync. TLDs removed from every TLD list in that same window stay on the remote denylist; remove them by hand in the dashboard. The digest proves the operator wrote the record for this profile and key, not that it is the latest one: restoring an older record the operator wrote can make it remove a TLD it applied earlier. A record without a valid digest is cleared from the status.

### The chart now upgrades the CRDs

The chart's CRDs moved from its `crds/` directory, which Helm installs once and never upgrades, to templates, so `helm upgrade` now applies CRD changes (see [Custom resource definitions](../README.md#custom-resource-definitions) for `crds.install` and `crds.keep`). This release needs it: with an older NextDNSProfile CRD the API server drops `status.lastSyncKeyDigest`, so the operator never recreates a profile deleted in NextDNS (it reports `ProfileNotFound` instead). Helm's CRD switches (`helm install --skip-crds`, `helm show crds`, Flux's `install.crds` and `upgrade.crds`) no longer apply to these CRDs; use `crds.install=false` instead.

The CRDs an earlier chart created carry no Helm ownership metadata, so the first plain `helm upgrade` to this release fails, and the release stays as it was:

```text
Error: UPGRADE FAILED: unable to continue with update: CustomResourceDefinition "nextdnsallowlists.nextdns.io" in namespace "" exists and cannot be imported into the current release: invalid ownership metadata; ...
```

Do one of these once; later upgrades need no extra step:

- **Helm 3.17 or later (including Helm 4):** upgrade with `--take-ownership`.
- **Any Helm 3 or 4:** adopt the CRDs, then upgrade as usual. Use your release name and namespace:

  ```bash
  for crd in $(kubectl get crd -o name | grep '\.nextdns\.io$'); do
    kubectl annotate "$crd" --overwrite \
      meta.helm.sh/release-name=nextdns-operator \
      meta.helm.sh/release-namespace=nextdns-operator-system
    kubectl label "$crd" --overwrite app.kubernetes.io/managed-by=Helm
  done
  ```

  On Helm 4, if the CRDs were ever updated with `kubectl apply` (as earlier upgrade notes said to), either way fails on a field conflict instead, after updating some CRDs and marking the release revision `failed`:

  ```text
  Error: UPGRADE FAILED: conflict occurred while applying object /nextdnscorednses.nextdns.io apiextensions.k8s.io/v1, Kind=CustomResourceDefinition: Apply failed with 1 conflict: conflict with "kubectl-client-side-apply" using apiextensions.k8s.io/v1: .spec.versions ...
  ```

  Run the same upgrade again with `--force-conflicts` added, so Helm takes over those fields. Add it only on this error: when the release was last deployed by Helm 3, Helm 4 rejects the flag (`forceConflicts enabled when serverSideApply disabled`), and plain `--take-ownership` works.

- **Flux:** nothing to do, unless something else (a Kustomization, for example) also applies these CRDs: set `crds.install: false` first, so two controllers don't fight over them. helm-controller takes ownership by default ([`spec.upgrade.disableTakeOwnership`](https://fluxcd.io/flux/components/helm/helmreleases/#upgrade-configuration) defaults to `false`) and forces server-side apply conflicts. If the HelmRelease still reports `invalid ownership metadata`, run the loop above.
- **`crds.install=false`:** Helm leaves the CRDs alone. Apply this release's CRDs yourself before upgrading (see [Custom resource definitions](../README.md#custom-resource-definitions)).

After the upgrade each CRD carries `helm.sh/resource-policy: keep` (unless `crds.keep=false`), so `helm uninstall` still leaves the CRDs and your custom resources in place, as it did before.

### CoreDNS resources left by an earlier profile ID

Earlier releases left the ConfigMap, workload, PodDisruptionBudget and Service of a previous profile ID running after the ID changed. The first reconcile after upgrading deletes those that the NextDNSCoreDNS owns, once its current workload is available. Clients that still use the old Service name or ClusterIP stop resolving; point them at the current Service (`status.dnsIP`), or set `spec.service.nameOverride` for a name and IP that survive later ID changes.

---

## Status is operator-only

Only the operator may write `nextdnsprofiles/status`, because it is the trust boundary for two fields:
- `status.profileID` decides which NextDNS profile the spec is synced to. It is not authenticated.
- `status.appliedTLDs` decides which TLD entries the operator may remove. It is authenticated by `status.appliedTLDsDigest`, but an older record the operator wrote can still be replayed (see [Upgrading](#upgrading)).

Anyone who can patch the status subresource can point a profile's sync at another NextDNS profile reachable with the same API key. The chart and `config/rbac` grant `nextdnsprofiles/status` write (`get`, `patch`, `update`) only to the operator's ServiceAccount, through its own ClusterRole and ClusterRoleBinding. Neither ships an aggregated `edit`/`admin` role. Keep it that way: don't grant `patch` or `update` on `nextdnsprofiles/status` to users or other workloads, and check any aggregated or custom roles in your cluster (cluster-admin always has it).

## Rotating the API key

The operator reads the credentials Secret directly from the API server at every reconcile of the profile; it does not cache or watch Secrets, and its RBAC on Secrets is `get` only. A new key in the Secret is therefore used at the profile's next reconcile, not at once:

| `--sync-period` | When a rotated key is used |
|-----------------|----------------------------|
| Default `1h` (or any value above 0) | At the next periodic sync, within the sync period (±10%) |
| `0` | At the next event for the profile: a spec, label or annotation change, a change to a referenced list or to a ReferenceGrant allowing it, an operator restart, or controller-runtime's informer resync (every 10 hours by default) |

To use the new key at once, touch the profile: `kubectl annotate nextdnsprofile <name> nextdns.io/reconcile="$(date +%s)" --overwrite`.

Revoke the old key in NextDNS only after the Secret holds the new one. If a reconcile runs with a key NextDNS already refuses, the profile reports `Ready=False` with reason `Unauthorized` and is retried at the sync period, hourly when it is `0`; each retry reads the Secret again, so it recovers within that interval once the Secret holds a valid key. A missing Secret or key (`CredentialsNotFound`) is retried every 30 seconds.

## Cross-namespace credentials

By default a `NextDNSProfile` reads its API key only from a Secret in its own namespace. To use a Secret in another namespace, create a `ReferenceGrant` in the Secret's namespace that allows `NextDNSProfile` from the profile's namespace to that Secret:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata:
  name: nextdns-credentials-from-default
  namespace: dns-system          # the Secret's namespace
spec:
  from:
    - group: nextdns.io
      kind: NextDNSProfile
      namespace: default         # the profile's namespace
  to:
    - group: ""
      kind: Secret
      name: nextdns-credentials  # omit to allow every Secret in dns-system
```

The operator checks the grant before it reads the Secret, and a refused reference gets the same message whether or not the Secret exists. Creating, changing or deleting a grant takes effect at once. When a grant is deleted, the profiles that relied on it report `CredentialsRefNotPermitted`. Deleting such a profile then removes it without deleting its remote NextDNS profile, because the operator may no longer use the key. This holds for any credentials error at deletion, such as a missing Secret or a failed ReferenceGrant read: the remote profile stays in NextDNS and must be deleted in the dashboard.

Treat the right to create `ReferenceGrant`s in a namespace like the right to read its Secrets: a grant lets every `NextDNSProfile` in the `from` namespace use the Secret's value as its API key. Always set `to.name`. A grant names namespaces, not objects, so it still applies if the `from` namespace is deleted and created again. This chart grants `referencegrants` write to no one; check the roles in your cluster before delegating it.

The ReferenceGrant API must be served at `gateway.networking.k8s.io/v1` (Gateway API v1.5+) when the operator starts. Without it every cross-namespace `credentialsRef` is refused, with a message saying so; install the CRD and restart the operator. Removing the CRD while the operator runs is not detected: it keeps using the grants it last saw until it restarts.

## NextDNSProfile

The primary resource for managing a NextDNS profile. Each `NextDNSProfile` maps to one profile in the NextDNS dashboard.

### Spec Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | No | | Human-readable name shown in NextDNS dashboard (1-100 chars) |
| `mode` | string | No | `managed` | Operational mode: `observe` (read-only) or `managed` (sync spec to remote) |
| `credentialsRef.name` | string | Yes | | Name of the Secret containing the API key |
| `credentialsRef.namespace` | string | No | CR's namespace | Namespace of the Secret. Another namespace needs a ReferenceGrant there; see [Cross-namespace credentials](#cross-namespace-credentials) |
| `credentialsRef.key` | string | No | `api-key` | Key within the Secret |
| `profileID` | string | No | | Existing NextDNS profile ID to adopt. If unset, a new profile is created |
| `allowlistRefs` | ListReference[] | No | | References to NextDNSAllowlist resources |
| `denylistRefs` | ListReference[] | No | | References to NextDNSDenylist resources |
| `tldListRefs` | ListReference[] | No | | References to NextDNSTLDList resources. Their entries form the TLD piece of the remote denylist (inactive ones as `active: false`), managed separately from the domain entries: when the profile sets neither `denylist` nor `denylistRefs`, the operator keeps every remote denylist entry it did not apply (see `status.appliedTLDs`) and replaces only its own TLD entries. Removing every TLD list ref removes the TLD entries the operator applied, provided `status.appliedTLDsDigest` still matches (a status edit or an API-key rotation makes the operator ignore the record once; see [Upgrading](#upgrading)). An ID in both a TLD list and the domain entries is sent once, with the TLD list's `active` flag. A remote denylist entry with the same ID as a TLD-list entry is treated as the operator's: it takes the TLD list's active flag and is removed when that ID leaves every TLD list. NextDNS returns denylist entries newest-first; when the operator keeps remote entries it re-sends them in that order, so their order in the dashboard flips on each PUT. Order has no effect on blocking. When the kept remote list already holds exactly the entries to send, in any order, the PUT is skipped (when a change is needed, a dashboard edit made between the operator's read and its write can still be lost); a profile that replaces its domain entries still sends the PUT every sync. |
| `allowlist` | DomainEntry[] | No | | Inline domains to allow (merged with allowlistRefs). An empty list with no `allowlistRefs` clears the remote allowlist; an absent field leaves it unchanged. At most 5000 entries after merging: NextDNS refuses a larger list (listLimitExceeded), so the list is not sent, and the sync fails with `SyncFailed` |
| `denylist` | DomainEntry[] | No | | Inline domains to block (merged with denylistRefs); together they form the domain piece of the remote denylist. Omitting this field and `denylistRefs` leaves the remote domain entries unchanged. An empty list with no `denylistRefs` explicitly clears them; TLD-list entries are not affected. Single-label IDs (TLDs) are rejected: use a `NextDNSTLDList`. At most 5000 entries including the TLD piece: NextDNS refuses a larger list (listLimitExceeded), so the list is not sent, and the sync fails with `SyncFailed`. A spec that is too big fails before any call; when the kept remote entries push the denylist over the cap, earlier settings may already have been applied. NextDNS returns denylist entries newest-first; when the operator keeps remote entries it re-sends them in that order, so their order in the dashboard flips on each PUT. Order has no effect on blocking. When the kept remote list already holds exactly the entries to send, in any order, the PUT is skipped (when a change is needed, a dashboard edit made between the operator's read and its write can still be lost); a profile that replaces its domain entries still sends the PUT every sync. |
| `security` | SecuritySpec | No | | Threat protection settings (see below) |
| `privacy` | PrivacySpec | No | | Tracker and ad blocking settings (see below) |
| `parentalControl` | ParentalControlSpec | No | | Content filtering settings (see below) |
| `rewrites` | RewriteEntry[] | No | | DNS rewrite rules |
| `settings` | SettingsSpec | No | | Logging, performance, and other options (see below) |
| `configMapRef` | ConfigMapRef | No | | Enable ConfigMap creation with connection details |

> **Upgrading from a release without `status.appliedTLDs`:** see [Upgrading](#upgrading).

**SecuritySpec:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `aiThreatDetection` | *bool | `true` | AI-based threat detection |
| `threatIntelligenceFeeds` | *bool | `true` | Enable threat intelligence feeds |
| `googleSafeBrowsing` | *bool | `true` | Google Safe Browsing protection |
| `cryptojacking` | *bool | `true` | Block cryptomining scripts |
| `dnsRebinding` | *bool | `true` | DNS rebinding attack protection |
| `idnHomographs` | *bool | — | Deprecated: ignored by NextDNS; not sent. |
| `typosquatting` | *bool | — | Deprecated: ignored by NextDNS; not sent. |
| `dga` | *bool | — | Deprecated: ignored by NextDNS; not sent. |
| `nrd` | *bool | `false` | Block newly registered domains |
| `ddns` | *bool | `false` | Block dynamic DNS hostnames |
| `parking` | *bool | `true` | Block parked domains |
| `csam` | *bool | `true` | Block child sexual abuse material. Alias of `settings.csam`; `settings.csam` wins when set |
| `highRiskTlds` | *bool | — | Block domains under top-level domains NextDNS rates as high risk. Unset leaves the NextDNS value unchanged. |
| `newlyActiveDomains` | *bool | — | Block domains that only recently started resolving. Unset leaves the NextDNS value unchanged. |
| `algorithmicallyGeneratedDomains` | *bool | — | Block algorithmically generated domains, as used by malware. Unset leaves the NextDNS value unchanged. |
| `freeHostingDomains` | *bool | — | Block sites on free hosting services, which are often abused for phishing. Unset leaves the NextDNS value unchanged. |
| `tunnelingEndpoints` | *bool | — | Block endpoints of DNS and VPN tunneling services. Unset leaves the NextDNS value unchanged. |
| `dataDropServices` | *bool | — | Block file-drop and paste services often used to exfiltrate data. Unset leaves the NextDNS value unchanged. |
| `residentialHosting` | *bool | — | Block domains hosted on residential IP addresses. Unset leaves the NextDNS value unchanged. |
| `untrustedCertificates` | *bool | — | Block domains that serve untrusted TLS certificates. Unset leaves the NextDNS value unchanged. |
| `fastFluxNetworks` | *bool | — | Block domains on fast-flux networks, whose IP addresses change rapidly. Unset leaves the NextDNS value unchanged. |
| `dnsDataExfiltration` | *bool | — | Block DNS queries that look like data exfiltration. Unset leaves the NextDNS value unchanged. |
| `dnsPayloadDelivery` | *bool | — | Block DNS responses used to deliver malicious payloads. Unset leaves the NextDNS value unchanged. |
| `decentralizedWebGateways` | *bool | — | Block gateways to decentralized web content. Unset leaves the NextDNS value unchanged. |

**PrivacySpec:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `blocklists` | BlocklistEntry[] | | Ad/tracker blocklists (`id` required, `active` defaults to `true`). Omitting the field leaves the remote list unchanged; when set, only active entries are sent and replace the remote list, so an empty list, or one whose entries are all inactive, clears it |
| `natives` | NativeEntry[] | | Native tracking protection per vendor (`id` required, `active` defaults to `true`). Omitting the field leaves the remote list unchanged; when set, only active entries are sent and replace the remote list, so an empty list, or one whose entries are all inactive, clears it |
| `disguisedTrackers` | *bool | `true` | Block CNAME-cloaked trackers |
| `allowAffiliate` | *bool | `false` | Allow affiliate & tracking links |
| `rotatingAdDomains` | *bool | — | Block ad domains that rotate frequently. Unset leaves the NextDNS value unchanged. |

**ParentalControlSpec:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `categories` | CategoryEntry[] | | Content categories to block (`id` required, `active` defaults to `true`). Omitting the field leaves the remote list unchanged; when set, only active entries are sent and replace the remote list, so an empty list, or one whose entries are all inactive, clears it |
| `services` | ServiceEntry[] | | Specific services to block (`id` required, `active` defaults to `true`, `recreation` defaults to `false`). Omitting the field leaves the remote list unchanged; when set, only active entries are sent and replace the remote list, so an empty list, or one whose entries are all inactive, clears it |
| `safeSearch` | *bool | `false` | Enforce safe search on search engines |
| `youtubeRestrictedMode` | *bool | `false` | Enforce YouTube restricted mode |
| `blockBypass` | *bool | `false` | Prevent bypassing parental controls |
| `recreation` | RecreationSpec | | Weekly recreation schedule (see below). Omitting it leaves the remote schedule unchanged. When set, it replaces the remote schedule: a day left out is removed remotely, and category/service `recreation` flags are kept. It cannot be cleared through the CRD. An unknown timezone fails the sync before any change is sent |

Each `CategoryEntry` has:

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `id` | string | | Category identifier |
| `active` | *bool | `true` | Whether this category is blocked |
| `recreation` | *bool | `false` | Let this category through during the recreation schedule |

Each `ServiceEntry` has:

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `id` | string | | Service identifier |
| `active` | *bool | `true` | Whether this service is blocked |
| `recreation` | *bool | `false` | Let this service through during the recreation schedule |

`RecreationSpec` (`parentalControl.recreation`):

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `timezone` | string | Yes | exact IANA name, case-sensitive (`Europe/Paris`, not `europe/paris`). The operator validates it and fails the sync with a clear message if it is unknown (NextDNS accepts any string) |
| `times.<day>.start` | string | Yes | Start time, `HH:MM:SS`. `<day>` is `monday` to `sunday`; omitted days have no interval |
| `times.<day>.end` | string | Yes | End time, `HH:MM:SS`, or `24:00:00` for midnight at the end of the day. An end earlier than `start` runs past midnight |

At least one day must be set under `times`.

**SettingsSpec:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `logs.enabled` | *bool | `true` | Enable query logging |
| `logs.logClientsIPs` | *bool | `false` | Log client IP addresses |
| `logs.logDomains` | *bool | `true` | Log queried domains |
| `logs.retention` | string | `7d` | Log retention (`1h`, `6h`, `1d`, `7d`, `30d`, `90d`, `1y`, `2y`) |
| `logs.location` | string | | Log storage location (e.g., `eu`, `us`, `ch`) |
| `blockPage.enabled` | *bool | `true` | Show block page instead of failing silently |
| `performance.ecs` | *bool | `true` | EDNS Client Subnet for geo-aware responses |
| `performance.cacheBoost` | *bool | `true` | Extended caching at NextDNS edge |
| `performance.cnameFlattening` | *bool | `true` | CNAME flattening |
| `web3` | *bool | `false` | Web3 domain resolution |
| `bav` | *bool | `false` | Bypass Age Verification |
| `csam` | *bool | — | Block child sexual abuse material. Takes precedence over `security.csam`; unset falls back to `security.csam` when `security` is set |

**Shared types:**

| Type | Fields | Description |
|------|--------|-------------|
| `ListReference` | `name` (required), `namespace` (optional) | Reference to a list CRD; namespace defaults to profile's namespace |
| `DomainEntry` | `domain` (required), `active` (default: true), `reason` (optional) | Domain entry for allow/deny lists; a leading `*.` is stripped and IDs are lowercased before sending |
| `RewriteEntry` | `from` (required), `to` (required), `active` (default: true) | DNS rewrite rule |
| `ConfigMapRef` | `enabled` (default: false), `name` (optional) | ConfigMap export config; name defaults to `<profile-name>-nextdns` |

### Status Fields

| Field | Type | Description |
|-------|------|-------------|
| `profileID` | string | NextDNS-assigned profile identifier |
| `fingerprint` | string | Profile fingerprint from the NextDNS API, used for DNS endpoint construction |
| `aggregatedCounts.allowlistDomains` | int | Total allowlisted domains from all sources |
| `aggregatedCounts.denylistDomains` | int | Total denylisted domains from all sources |
| `aggregatedCounts.blockedTLDs` | int | Total blocked TLDs from all sources |
| `appliedTLDs` | []string | The `NextDNSTLDList` entries the operator wrote to the remote denylist in its last sync. When the profile does not manage its domain entries, the operator replaces exactly these and keeps every other remote denylist entry. A remote denylist entry with the same ID as a TLD-list entry is treated as the operator's: it takes the TLD list's active flag and is removed when that ID leaves every TLD list. |
| `appliedTLDsDigest` | string | HMAC-SHA256 (`v1:` + base64url) that authenticates `appliedTLDs`, keyed with the profile API key. The operator ignores `appliedTLDs` when it does not match, for example after a status edit or a key rotation. |
| `referencedResources.allowlists` | []ReferencedResourceStatus | Status of each referenced allowlist |
| `referencedResources.denylists` | []ReferencedResourceStatus | Status of each referenced denylist |
| `referencedResources.tldLists` | []ReferencedResourceStatus | Status of each referenced TLD list |
| `setup.ipv4` | []string | Profile-specific IPv4 upstream addresses |
| `setup.ipv6` | []string | Profile-specific IPv6 upstream addresses |
| `setup.linkedIP.servers` | []string | Linked-IP upstream servers |
| `setup.linkedIP.ip` | string | Linked-IP assigned IP address |
| `setup.linkedIP.ddns` | string | Linked-IP DDNS hostname |
| `setup.dnsCrypt` | DNSCryptConfig | DNSCrypt relay configuration |
| `setup.dotHostname` | string | DNS-over-TLS hostname (e.g., `abc123.dns.nextdns.io`) |
| `setup.dohURL` | string | DNS-over-HTTPS URL (e.g., `https://dns.nextdns.io/abc123`) |
| `conditions` | []Condition | Standard Kubernetes conditions (see Conditions below) |
| `lastSyncTime` | Time | Last time the profile was synced with NextDNS API |
| `lastSyncKeyDigest` | string | Which API key made the last good sync: HMAC-SHA256 (`v1:` + base64url) over the profile ID, keyed with that key; never the key or a plain hash of it. Every good sync rewrites it, so a rotated key that syncs becomes the trusted one. Recreation needs the current key to match it |
| `observedGeneration` | int64 | Generation last processed by the controller |
| `observedConfig` | ObservedConfig | Full observed state of remote profile (observe mode only) |
| `observedConfig.blockedTLDs` | []string | Active single-label entries of the remote denylist (TLD blocks); they also appear in `observedConfig.denylist` |
| `suggestedSpec` | SuggestedSpec | Spec-compatible translation of observed config for easy transition |
| `suggestedSpec.blockedTLDs` | []string | Remote TLD blocks; put them in a `NextDNSTLDList` and reference it via `tldListRefs`; they are not repeated in `suggestedSpec.denylist`. Inactive TLD entries appear only in `observedConfig.denylist` |
| `suggestedSpec.denylist`, `suggestedSpec.allowlist` | []DomainEntry | Entries whose ID fits the `domain` pattern; others stay only in `observedConfig` |

### Conditions

| Type | True | False |
|------|------|-------|
| **Ready** | Profile is fully synced and operational | One or more subsystems have issues |
| **Synced** | Spec successfully applied to NextDNS API | API sync failed (check `message` for details) |
| **ReferencesResolved** | All referenced lists exist and are ready | One or more list references are missing or not ready |
| **ObserveOnly** | Profile is in observe-only mode (reading remote, not writing) | Profile is in managed mode |
| **ProfileRecreated** | The operator replaced a profile it created that was deleted outside the operator; the message names the old ID | Not used: the condition stays True and is overwritten by a later replacement |

A NextDNS API error that retrying cannot fix sets **Ready** (and, in managed mode, **Synced**) to False with its own reason, and the operator retries only at the sync period (`--sync-period`; hourly when it is 0) instead of every 60 seconds. A change to the spec reconciles the profile at once; a new key in the credentials Secret is read at that retry or at the next reconcile (see [Rotating the API key](#rotating-the-api-key)). The same reason labels `nextdns_profiles_sync_errors_total`.

| Reason | Cause | Fix |
|--------|-------|-----|
| `Unauthorized` | NextDNS answered 403: the API key is wrong or revoked, or has no access to the profile | Put a valid key in the credentials Secret |
| `ProfileNotFound` | NextDNS answered 404: the profile was deleted outside the operator, or `spec.profileID` is wrong. A profile the operator created is recreated instead (see below), unless it never synced successfully | Correct `spec.profileID`. In managed mode that works only before `status.profileID` is set; after that the operator keeps using it, so delete and recreate the `NextDNSProfile` |
| `SyncFailed` / `ObserveFailed` | Any other NextDNS API error (network, 5xx, 401, rejected body) | Retried every 60 seconds; see `message` |

On deletion, a 404 from NextDNS means the profile is already gone and counts as deleted.

**A created profile deleted in NextDNS is recreated.** If the operator created the profile (no `spec.profileID`), it had synced successfully at least once, and the API key in use is the one that made the last good sync (`status.lastSyncKeyDigest`), a 404 that a second read confirms makes the operator replace it:

1. The status drops the old `profileID`, `fingerprint`, `setup`, `appliedTLDs`, `lastSyncTime` and `lastSyncKeyDigest`. **Ready** and **Synced** become False with reason `ProfileRecreating`. **ProfileRecreated** becomes True, and a Warning Event `ProfileRecreated` names the old ID.
2. The next reconcile, which that status change starts at once, creates a new NextDNS profile, applies the whole spec and writes the new `status.profileID`. The connection ConfigMap and any `NextDNSCoreDNS` follow the new ID (see [coredns.md](coredns.md)).

A new profile has a new ID, so devices and DoH/DoT URLs that use the old ID must be updated. If the replacement 404s before its first successful sync, the operator does not replace it again; it reports `ProfileNotFound`. If the confirming read fails for another reason, that error is reported with its own reason: `Unauthorized` (retried at the sync period) or `SyncFailed` (retried every 60 seconds). Adopted profiles (`spec.profileID` set) and observe mode are never recreated. If the API key changed since the last good sync, a 404 may mean the profile is in another NextDNS account rather than deleted, so the operator does not recreate it: it reports `ProfileNotFound`, and the message says the key changed. A status written before this release has no `lastSyncKeyDigest` until the next good sync, and is not recreated before then either; nor is any profile while the installed CRD predates the field (see [Upgrading](#upgrading)). To get a new profile in either case, delete and recreate the `NextDNSProfile`. If you adopted a profile and later removed `spec.profileID`, the operator treats it as created: it recreates it when it is gone, and deletes it when the `NextDNSProfile` is deleted.

The credentials Secret sets **Ready** to False with its own reason, which also labels `nextdns_profiles_sync_errors_total`:

| Reason | Cause | Fix |
|--------|-------|-----|
| `CredentialsNotFound` | The Secret or its key is missing, in the profile's own namespace or a granted one, or the operator could not read the ReferenceGrants (see `message`) | Create the Secret, or correct `credentialsRef`. Retried every 30 seconds |
| `CredentialsRefNotPermitted` | `credentialsRef` names a Secret in another namespace with no `ReferenceGrant` there allowing it, or the ReferenceGrant API was not served at operator startup | Create the grant (see [Cross-namespace credentials](#cross-namespace-credentials)), or install the CRD and restart the operator. Retried only at the sync period (`--sync-period`; hourly when it is 0); a grant change reconciles the profile at once |

---

## NextDNSAllowlist

A reusable list of domains to allow. Can be referenced by multiple `NextDNSProfile` resources via `allowlistRefs`.

### Spec Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `description` | string | No | | Human-readable description of this allowlist |
| `domains` | DomainEntry[] | Yes (min 1) | | Domains to allow |

Each `DomainEntry` has:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `domain` | string | Yes | | Domain name, max 253 chars. Punycode (`xn--`) labels, the last one included, are accepted; write Unicode names in Punycode. NextDNS entries cover the domain and all its subdomains, so a leading `*.` is accepted but stripped before sending: `*.example.com` is sent as `example.com` and also covers `example.com` itself. When both appear, one entry is sent, active if either is. IDs are lowercased (NextDNS rejects uppercase). |
| `active` | *bool | No | `true` | Whether this entry is enabled |
| `reason` | string | No | | Why this domain is allowlisted |

### Status Fields

| Field | Type | Description |
|-------|------|-------------|
| `domainCount` | int | Number of active domains in this list |
| `profileRefs` | ResourceReference[] | Profiles currently using this allowlist |
| `conditions` | []Condition | Standard Kubernetes conditions |

---

## NextDNSDenylist

A reusable list of domains to block. Can be referenced by multiple `NextDNSProfile` resources via `denylistRefs`.

### Spec Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `description` | string | No | | Human-readable description of this denylist |
| `domains` | DomainEntry[] | Yes (min 1) | | Domains to block. NextDNS returns denylist entries newest-first; when the operator keeps remote entries it re-sends them in that order, so their order in the dashboard flips on each PUT. Order has no effect on blocking. When the kept remote list already holds exactly the entries to send, in any order, the PUT is skipped (when a change is needed, a dashboard edit made between the operator's read and its write can still be lost); a profile that replaces its domain entries still sends the PUT every sync. |

### Status Fields

| Field | Type | Description |
|-------|------|-------------|
| `domainCount` | int | Number of active domains in this list |
| `profileRefs` | ResourceReference[] | Profiles currently using this denylist |
| `conditions` | []Condition | Standard Kubernetes conditions |

---

## NextDNSTLDList

A reusable list of top-level domains to block. Can be referenced by multiple `NextDNSProfile` resources via `tldListRefs`.

### Spec Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `description` | string | No | | Human-readable description of this TLD list |
| `tlds` | TLDEntry[] | Yes (min 1) | | TLDs to block |

Each `TLDEntry` has:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `tld` | string | Yes | | Top-level domain without the dot (e.g., `com`, `net`, `co.uk`; max 63 chars) |
| `active` | *bool | No | `true` | Whether this TLD is blocked |
| `reason` | string | No | | Why this TLD is blocked |

### Status Fields

| Field | Type | Description |
|-------|------|-------------|
| `tldCount` | int | Number of active TLDs in this list |
| `profileRefs` | ResourceReference[] | Profiles currently using this TLD list |
| `conditions` | []Condition | Standard Kubernetes conditions |

---

## NextDNSCoreDNS

Deploys a CoreDNS instance configured to forward DNS queries to a NextDNS profile.

### Spec Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `profileRef.name` | string | Yes | | Name of the NextDNSProfile to use |
| `profileRef.namespace` | string | No | | Namespace (defaults to same namespace) |
| `corefile.upstream.primary` | DNSProtocol | Yes (if `upstream` set) | `DoT` | Upstream protocol: `DoT` or `DNS` |
| `corefile.upstream.deviceName` | string | No | | Device name for NextDNS Analytics (max 63 chars, alphanumeric/hyphens/spaces) |
| `corefile.upstream.forward.policy` | ForwardPolicy | No | `random` (CoreDNS default) | Failover policy: `random`, `round_robin`, or `sequential` |
| `corefile.upstream.forward.maxConcurrent` | *int32 | No | unlimited | Cap on concurrent upstream queries (min 1) |
| `corefile.upstream.forward.healthCheck` | string | No | `500ms` (CoreDNS default) | Interval between upstream health checks (Go duration) |
| `corefile.upstream.forward.expire` | string | No | `10s` (CoreDNS default) | Idle upstream connection expiration (Go duration) |
| `corefile.upstream.forward.maxFails` | *int32 | No | `2` (CoreDNS default) | Failed health checks before marking upstream down |
| `deployment.mode` | DeploymentMode | No | `Deployment` | `Deployment` or `DaemonSet` |
| `deployment.replicas` | *int32 | No | `2` | Replicas (Deployment mode only, min: 1) |
| `deployment.image` | string | No | `mirror.gcr.io/coredns/coredns:1.15.0` | CoreDNS container image |
| `deployment.nodeSelector` | map[string]string | No | | Node label selector |
| `deployment.affinity` | Affinity | No | | Pod scheduling constraints |
| `deployment.tolerations` | Toleration[] | No | | Pod tolerations |
| `deployment.resources` | ResourceRequirements | No | | CPU/memory requests and limits |
| `deployment.podAnnotations` | map[string]string | No | | Additional pod annotations (prefer `spec.multus` for Multus) |
| `deployment.podDisruptionBudget.minAvailable` | IntOrString | No | | Min pods available (mutually exclusive with maxUnavailable) |
| `deployment.podDisruptionBudget.maxUnavailable` | IntOrString | No | — | Max pods unavailable (mutually exclusive with minAvailable). Defaults to 1 in the generated PDB if neither minAvailable nor maxUnavailable is set. |
| `service.type` | CoreDNSServiceType | No | `ClusterIP` | `ClusterIP` or `LoadBalancer` |
| `service.loadBalancerIP` | string | No | | Static IP for LoadBalancer (valid IPv4) |
| `service.annotations` | map[string]string | No | | Additional service annotations |
| `service.nameOverride` | string | No | | Custom service name |
| `corefile.cache.enabled` | *bool | No | `true` | Enable DNS response caching |
| `corefile.cache.successTTL` | *int32 | No | `3600` | Cache TTL for successful responses (seconds) |
| `corefile.metrics.enabled` | *bool | No | `true` | Enable Prometheus metrics endpoint |
| `corefile.metrics.port` | *int32 | No | `9153` | Prometheus plugin listen port |
| `corefile.health.enabled` | *bool | No | `true` | Enable health plugin and the deployment's liveness probe |
| `corefile.health.port` | *int32 | No | `8080` | Health plugin listen port (also used for the liveness probe) |
| `corefile.health.lameduck` | string | No | | Delay shutdown to drain load-balancer traffic (Go duration string) |
| `corefile.ready.enabled` | *bool | No | `true` | Enable ready plugin and the deployment's readiness probe |
| `corefile.ready.port` | *int32 | No | `8181` | Ready plugin listen port (also used for the readiness probe) |
| `corefile.errors.enabled` | *bool | No | `true` | Enable the errors plugin |
| `corefile.errors.consolidate` | ConsolidateRule[] | No | | Log-spam consolidation rules (see below) |
| `corefile.logging.enabled` | *bool | No | `false` | Enable DNS query logging |
| `corefile.domainOverrides` | DomainOverride[] | No | | Domain-specific upstream overrides |
| `corefile.rewrite` | RewriteRule[] | No | | Query rewrite rules (rewrite plugin) |
| `corefile.hosts.entries` | HostsEntry[] | Yes (if `hosts` set) | | Static IP-to-hostname mappings |
| `corefile.hosts.fallthrough` | *bool | No | `true` | Pass unmatched names to next plugin |
| `corefile.hosts.ttl` | *int32 | No | `3600` (CoreDNS default) | TTL for static entries (seconds) |
| `multus.networkAttachmentDefinition` | string | Yes (if `multus` set) | | Name of the NetworkAttachmentDefinition CR |
| `multus.namespace` | string | No | CR namespace | Namespace of the NetworkAttachmentDefinition |
| `multus.ips` | string[] | No | | Static IPs to request from IPAM (one per pod) |
| `gateway.gatewayClassName` | *string | No | Operator default | GatewayClass to reference (e.g., `envoy-gateway`, `cilium`) |
| `gateway.addresses` | GatewayAddress[] | Yes (if `gateway` set) | | IP addresses or hostnames requested from the gateway implementation |
| `gateway.replicas` | *int32 | No | | Replica count for gateway proxy pods (Envoy Gateway only, min 1). Mutually exclusive with `gateway.infrastructure.parametersRef`. |
| `gateway.annotations` | map[string]string | No | | Additional annotations for the Gateway resource |
| `gateway.infrastructure.annotations` | map[string]string | No | | Annotations propagated to gateway-generated resources (e.g., LB Service) |
| `gateway.infrastructure.labels` | map[string]string | No | | Labels propagated to gateway-generated resources |
| `gateway.infrastructure.parametersRef.group` | string | Yes (if `parametersRef` set) | | API group of the implementation-specific config resource |
| `gateway.infrastructure.parametersRef.kind` | string | Yes (if `parametersRef` set) | | Kind of the implementation-specific config resource |
| `gateway.infrastructure.parametersRef.name` | string | Yes (if `parametersRef` set) | | Name of the implementation-specific config resource |

**GatewayAddress sub-fields:**

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `value` | string | Yes | | IP address or hostname requested from the gateway implementation |
| `type` | string | No | `IPAddress` | Address type: `IPAddress` or `Hostname` |

Each `DomainOverride` has:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `domain` | string | Yes | | DNS domain to override (e.g., `corp.example.com`) |
| `upstreams` | string[] | Yes (min 1) | | Upstream DNS server IPs (IPv4 or IPv4:port) |
| `cacheTTL` | *int32 | No | | Cache TTL for this domain (seconds) |

Each `RewriteRule` has:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | Yes | | Rewrite type: `name`, `class`, `type`, `ttl`, `edns0` |
| `match` | string | Yes | | Pattern to match (query name, class, etc.) |
| `replacement` | string | Yes | | Value to rewrite to |
| `matcher` | string | No | `exact` | Sub-type for `name` rewrites: `exact`, `prefix`, `suffix`, `substring`, `regex` |

Each `ConsolidateRule` (used in `corefile.errors.consolidate`) has:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `interval` | string | Yes | | Consolidation window (Go duration string, e.g., `5m`) |
| `pattern` | string | Yes | | Regular expression matched against error log lines |

### Status Fields

| Field | Type | Description |
|-------|------|-------------|
| `profileID` | string | NextDNS profile ID from the referenced profile |
| `fingerprint` | string | DNS fingerprint from the referenced profile |
| `endpoints` | DNSEndpoint[] | DNS endpoints exposed by the service (`ip`, `port`, `protocol`) |
| `dnsIP` | string | Primary DNS IP address for easy reference |
| `multusIPs` | string[] | IPs assigned to pods via Multus (from network-status annotation) |
| `upstream.url` | string | NextDNS upstream URL being used |
| `replicas.desired` | int32 | Desired replica count |
| `replicas.ready` | int32 | Ready replica count |
| `replicas.available` | int32 | Available replica count |
| `gatewayReady` | bool | Whether the Gateway is programmed and accepting traffic |
| `ready` | bool | Whether the CoreDNS deployment is fully ready |
| `conditions` | []Condition | Standard Kubernetes conditions |
| `lastUpdated` | Time | Last time the status was updated |
| `observedGeneration` | int64 | Generation last processed by the controller |

### Conditions

| Type | True | False |
|------|------|-------|
| **Ready** | All CoreDNS resources deployed and healthy | Workload, service, or configmap has issues |
| **ProfileResolved** | Referenced NextDNSProfile exists and is Ready | Profile not found or not in Ready state |
| **GatewayReady** | Gateway is programmed by external controller | Gateway not programmed, Gateway API CRDs missing or older than v1.6, or no class name configured |
| **TCPRouteReady** | TCPRoute reconciled successfully | TCPRoute creation/update failed |
| **UDPRouteReady** | UDPRoute reconciled successfully | UDPRoute creation/update failed |
| **ProfileSwitchPending** | Resources of an earlier profile ID wait for every pod of the new workload to be available; the message names the old ID | Not used: the condition is removed once the old resources are gone |
