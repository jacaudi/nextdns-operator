# Changelog

## [1.0.2](https://github.com/jacaudi/nextdns-operator/compare/v1.0.1...v1.0.2) (2026-12-22)


### Dependencies

* **renovate:** upgrading googleapis/release-please-action from v5.0.2 to v5.0.3 ([#209](https://github.com/jacaudi/nextdns-operator/issues/209)) ([b49ca54](https://github.com/jacaudi/nextdns-operator/commit/b49ca5481b3835cabb16f7e3ba8f539b76d8dbf6))
* **renovate:** upgrading sigs.k8s.io/gateway-api from v1.7.0 to v1.7.1 ([#213](https://github.com/jacaudi/nextdns-operator/issues/213)) ([7fb890c](https://github.com/jacaudi/nextdns-operator/commit/7fb890c0911eed823fa17a243430bab1efa6cdb2))

## [1.0.1](https://github.com/jacaudi/nextdns-operator/compare/v1.0.0...v1.0.1) (2026-12-17)


### Bug Fixes

* **chart:** default the image tag to v + appVersion ([c186ba4](https://github.com/jacaudi/nextdns-operator/commit/c186ba4f0abb0fb9c882109bed32de23e69edeb7))

## [1.0.0](https://github.com/jacaudi/nextdns-operator/compare/v0.20.9...v1.0.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* **chart:** the first helm upgrade from an earlier chart fails until Helm takes ownership of the existing CRDs, a one-time step that https://github.com/jacaudi/nextdns-operator/blob/main/docs/reference.md#the-chart-now-upgrades-the-crds describes.
* **controller:** a change to a credentials Secret no longer triggers a reconcile; a rotated API key is used at the profile's next sync, see https://github.com/jacaudi/nextdns-operator/blob/main/docs/reference.md#rotating-the-api-key.
* **controller:** a NextDNSProfile whose credentialsRef names a Secret in another namespace now needs a ReferenceGrant (gateway.networking.k8s.io/v1) in that namespace, otherwise it reports Ready=False with reason CredentialsRefNotPermitted; see https://github.com/jacaudi/nextdns-operator/blob/main/docs/reference.md#upgrading.
* **coredns:** `spec.corefile.upstream.primary: DoH` is no longer valid for NextDNSCoreDNS. Set it to `DoT` (same encryption, port 853 instead of 443). Existing DoH objects are reported Ready=False with reason UnsupportedProtocol and their running CoreDNS is left as is until the spec is changed. Helm does not upgrade chart/crds/, so apply the updated CRDs manually with `kubectl apply -f chart/crds/`.
* **gateway:** clusters with Gateway API CRDs older than v1.6 (routes served only at v1alpha2) now have gateway support disabled and report GatewayAPICRDsMissing on NextDNSCoreDNS resources that set spec.gateway. Upgrade the Gateway API CRDs to v1.6+ and restart the operator.

### Features

* **api:** add NextDNS v1 settings and deprecate ignored security fields ([359dd88](https://github.com/jacaudi/nextdns-operator/commit/359dd880152a142d783a3733fae905604eead124))
* **chart:** ship the CRDs as templates so helm upgrade upgrades them ([4ad1fd4](https://github.com/jacaudi/nextdns-operator/commit/4ad1fd45cf0428e5c500703e5decbfd0689576ef))
* **controller:** recreate a created profile deleted in NextDNS ([ffda8cb](https://github.com/jacaudi/nextdns-operator/commit/ffda8cbab2df9a0488986a21aad4756147cdb4df))
* **controller:** recreate only under the key of the last good sync ([8e126e1](https://github.com/jacaudi/nextdns-operator/commit/8e126e173029346619806de0e1632b888b0f4508))
* **coredns:** remove DoH upstream protocol from NextDNSCoreDNS ([c60f2ec](https://github.com/jacaudi/nextdns-operator/commit/c60f2ecf58e29687bb6cf73762c6caebbd4e5152))
* **gateway:** migrate TCPRoute/UDPRoute to Gateway API v1 ([ddfa40a](https://github.com/jacaudi/nextdns-operator/commit/ddfa40a640f83a3c44d45ede2393907e008baa6f))
* manage the denylist as a domain piece and a TLD piece ([99ee115](https://github.com/jacaudi/nextdns-operator/commit/99ee11551ef49e98193b2ba027a548a497a27c27))
* send NextDNSTLDList entries through the denylist ([8c1cbb8](https://github.com/jacaudi/nextdns-operator/commit/8c1cbb8e09a16e0cb1bc9979e50156702a3ab786))
* sync recreation flags and schedule, new security toggles, csam and rotating ad domains ([42f2a88](https://github.com/jacaudi/nextdns-operator/commit/42f2a88494aa117a0b36f84b8e21205dfad39261))


### Bug Fixes

* **api:** accept a Punycode last label in domain entries ([9b3ff7c](https://github.com/jacaudi/nextdns-operator/commit/9b3ff7cd8204dde140ca9622dea2160b16ab808d))
* **api:** bound the Punycode last label and accept uppercase xn-- ([fc1aff3](https://github.com/jacaudi/nextdns-operator/commit/fc1aff3e16132ac00fc730e27032c85c43e9ccea))
* **build:** bump Go toolchain to 1.26.10 and x/net to v0.62.0 for security fixes ([847bde0](https://github.com/jacaudi/nextdns-operator/commit/847bde022977ba855f696533ce0da9e45fc71053))
* **chart:** make the ServiceMonitor select the metrics Service ([6e97ad5](https://github.com/jacaudi/nextdns-operator/commit/6e97ad52ff0ee7447845bbc79084fbbe41854eac))
* **chart:** point the generated RBAC template header at task, not make ([4d0f483](https://github.com/jacaudi/nextdns-operator/commit/4d0f4833bcac375548dc2768f0c954270c2fcb33))
* **chart:** seed namespace values for bjw-s common 5.3.0 ([feeda16](https://github.com/jacaudi/nextdns-operator/commit/feeda16699fb3390b1daa9c9d877da5de03b9e5a))
* **ci:** pass the App token only to release, as towonel-operator does ([33d0e95](https://github.com/jacaudi/nextdns-operator/commit/33d0e95e36ef6049f7336578c482ffa9148cc10c))
* **ci:** republish pushes to GHCR with GITHUB_TOKEN, not the App ([67bc607](https://github.com/jacaudi/nextdns-operator/commit/67bc607b013eab2b0c90beff0ec2ea12808ace9f))
* clear an untrusted appliedTLDs record, harden its digest and check the TLD list cap ([18483af](https://github.com/jacaudi/nextdns-operator/commit/18483af000e7a8b87a5f8fc9a9e79aa2866e3403))
* clear remote lists on an explicit empty spec list and keep [] through the finalizer ([7223f6c](https://github.com/jacaudi/nextdns-operator/commit/7223f6c08d61c50283bf7b600668e6931e2b40a9))
* **controller:** keep a pruned key digest from rewriting status every sync ([efa5ff6](https://github.com/jacaudi/nextdns-operator/commit/efa5ff6649f33d130d628495939e4a585c6af10b))
* **controller:** let the reset's status write start the recreate ([2cec614](https://github.com/jacaudi/nextdns-operator/commit/2cec6145f27b17e2ba63b9a97e92f36010b43fef))
* **controller:** read Secrets live and drop the cluster-wide Secret list/watch ([a14333e](https://github.com/jacaudi/nextdns-operator/commit/a14333e4fa905128748e76694d62ff748024431d))
* **controller:** require a ReferenceGrant for a cross-namespace credentialsRef ([305dd2b](https://github.com/jacaudi/nextdns-operator/commit/305dd2be8f7ab26b8f9540f04323a82da01dad09))
* **controller:** retry terminal API errors hourly when sync is off ([de76ea5](https://github.com/jacaudi/nextdns-operator/commit/de76ea5c75ba4a0fa8de4ae57da432899d9892f8))
* **controller:** stop fast-retrying terminal NextDNS API errors ([60d3fa6](https://github.com/jacaudi/nextdns-operator/commit/60d3fa6102c18809d19b0eae5040dae4a9970ae4))
* **coredns:** never delete the current set on a stale read ([0e5127b](https://github.com/jacaudi/nextdns-operator/commit/0e5127bcbe132a28929eb72373dde1e3f84c205c))
* **coredns:** remove the resources of an earlier profile ID ([600dc85](https://github.com/jacaudi/nextdns-operator/commit/600dc85ac85c4225eb7da76bca1698b2c9a42693))
* **coredns:** skip only the current name of each kind ([0b69b3b](https://github.com/jacaudi/nextdns-operator/commit/0b69b3bcf626e4154a86dcb4cfe3f65c5e000893))
* count list entries after normalisation ([e02adc6](https://github.com/jacaudi/nextdns-operator/commit/e02adc660724baffa8020b80270fadfd810e84bd))
* guard empty NextDNS read responses in observe mode ([69f4eea](https://github.com/jacaudi/nextdns-operator/commit/69f4eea6d1c0c1216c64516c7d48cfd306a4413e))
* **nextdns:** treat a 404 on a stale rewrite delete as already gone ([928f43a](https://github.com/jacaudi/nextdns-operator/commit/928f43af6c05e85090d452371eb23eb495f27127))
* normalise list IDs, validate the recreation schedule and harden observe reads ([d720525](https://github.com/jacaudi/nextdns-operator/commit/d720525d68c47499fae1ed81ffe462747e804c4c))
* refuse an empty denylist read before replacing it ([9ee93d2](https://github.com/jacaudi/nextdns-operator/commit/9ee93d2ea5ea5f9eb107e27509d7d375ededa57d))
* **renovate:** group controller-tools with the k8s libraries and regenerate on k8s and yq bumps ([d4a4d2f](https://github.com/jacaudi/nextdns-operator/commit/d4a4d2fe23605b6a52a97e74137c0a0a18918fb6))
* **renovate:** regenerate with hack/regenerate.sh and go tool controller-gen ([3aa65a0](https://github.com/jacaudi/nextdns-operator/commit/3aa65a09e45ce7c64b0b16d85b6c5c5c549af72f)), closes [#166](https://github.com/jacaudi/nextdns-operator/issues/166)
* skip nil rewrites when syncing ([a6d91de](https://github.com/jacaudi/nextdns-operator/commit/a6d91de9404b8320c461f8435069e6ad89603de6))
* trust status.appliedTLDs only with a valid digest, cap lists at 5000 and skip no-op denylist PUTs ([dad44e7](https://github.com/jacaudi/nextdns-operator/commit/dad44e7c7abf55d4af7b30da6c9b430deb27a1a4))


### Refactors

* **cmd:** drop the now-unused gocyclo nolint on main ([88e9621](https://github.com/jacaudi/nextdns-operator/commit/88e96216cf7e8affeb398c95fd1701c1a1ab4b96))


### Dependencies

* move to github.com/jacaudi/nextdns v1.0.0 ([4c06556](https://github.com/jacaudi/nextdns-operator/commit/4c065568f771dce612e83ce7c7893cc371b70332))
* **renovate:** upgrading github.com/mikefarah/yq/v4 from v4.54.3 to v4.55.1 ([55694bf](https://github.com/jacaudi/nextdns-operator/commit/55694bfebdb2437e9c2e6b3087369f6695b68feb))
* **renovate:** upgrading kubernetes-client-libraries ([e7bc5b4](https://github.com/jacaudi/nextdns-operator/commit/e7bc5b4cab55297338303f2e5ccfb10144f13e74))
* Update dependency go to v1.27.4 ([#177](https://github.com/jacaudi/nextdns-operator/issues/177)) ([59c4ffd](https://github.com/jacaudi/nextdns-operator/commit/59c4ffde1536755079cdbfd6970c500061924d01))
* Update dependency helm/helm to v4 ([593a71b](https://github.com/jacaudi/nextdns-operator/commit/593a71b01015d5b65d33d173e0768b0c2f1ec5e0))
* Update dependency helm/helm to v4.3.2 ([#178](https://github.com/jacaudi/nextdns-operator/issues/178)) ([294bedd](https://github.com/jacaudi/nextdns-operator/commit/294bedd6c95f7bf71f5b329053e4deca8f67155c))
* Update GitHub Actions ([c55beb4](https://github.com/jacaudi/nextdns-operator/commit/c55beb4c05c6e5c2d6b78aaf537bbcd19ce514c0))
* Update go-toolchain to v1.27.3 ([5cbb4d7](https://github.com/jacaudi/nextdns-operator/commit/5cbb4d7d88c97347f7b91071590e9d11ecfdbbf1))
* Update Helm release common to v5.3.0 ([87fbb64](https://github.com/jacaudi/nextdns-operator/commit/87fbb647d351befc5f56f550108cf42e6061ed0a))
* Update kubernetes-client-libraries ([0954be3](https://github.com/jacaudi/nextdns-operator/commit/0954be3b629c6ad80b42cc2800afa9d71dfaa9ee))
* Update mirror.gcr.io/coredns/coredns Docker tag to v1.15.0 ([ced801d](https://github.com/jacaudi/nextdns-operator/commit/ced801d239fcc5d3c153be8fbabf5b3f2c194614))
* Update module github.com/prometheus/client_golang to v1.25.0 ([50703b4](https://github.com/jacaudi/nextdns-operator/commit/50703b4519aeac8c4c728046ede13a699484b1ab))
* Update module golang.org/x/vuln to v1.10.0 ([9636f67](https://github.com/jacaudi/nextdns-operator/commit/9636f67a5fded44e79d9a2c0e93e3beb926260ea))
* Update module sigs.k8s.io/controller-runtime to v0.25.3 ([#180](https://github.com/jacaudi/nextdns-operator/issues/180)) ([67f0282](https://github.com/jacaudi/nextdns-operator/commit/67f028214e54c66910c1bfa7f6dca25761f66f94))
* Update module sigs.k8s.io/controller-tools to v0.23.0 ([1bceaa4](https://github.com/jacaudi/nextdns-operator/commit/1bceaa4d5095bdfd80e3687a2507ab16c17c624c))
* Update module sigs.k8s.io/gateway-api to v1.7.0 ([7b714eb](https://github.com/jacaudi/nextdns-operator/commit/7b714eb044ef82f0dae1e33919268ed4c6f27452))
* upgrading common from 5.3.0 to 5.4.0 ([5e6f25c](https://github.com/jacaudi/nextdns-operator/commit/5e6f25c35c947534af6084080e872a6fbe92e0ca))
* upgrading GitHub Actions ([f0b499f](https://github.com/jacaudi/nextdns-operator/commit/f0b499f10b149454312eeab35707818d61059fdd))
* upgrading go-toolchain ([1487f49](https://github.com/jacaudi/nextdns-operator/commit/1487f4956a8c209ba58349359f3b1f8a50c921af))
* upgrading golang.org/x/net to v0.64.0 and go to v1.27.5 ([aed0297](https://github.com/jacaudi/nextdns-operator/commit/aed029764f14f92218793c5095b347799b461bb6))
* upgrading hadolint/hadolint from v2.15.1 to v2.16.1 ([e714587](https://github.com/jacaudi/nextdns-operator/commit/e71458739cfd932ad6d2fab8a4f77370b1aadfaf))
* upgrading helm/helm from v4.3.2 to v4.3.3 ([#201](https://github.com/jacaudi/nextdns-operator/issues/201)) ([9cb3eeb](https://github.com/jacaudi/nextdns-operator/commit/9cb3eeb83e45e0199499a081ba59e7c016b22518))
* upgrading kubernetes-client-libraries ([#183](https://github.com/jacaudi/nextdns-operator/issues/183)) ([70a2420](https://github.com/jacaudi/nextdns-operator/commit/70a2420c069f53fb971aa0c293cc17917338049a))

## [0.20.9](https://github.com/jacaudi/nextdns-operator/compare/v0.20.8...v0.20.9) (2026-08-23)

## [0.20.8](https://github.com/jacaudi/nextdns-operator/compare/v0.20.7...v0.20.8) (2026-08-16)

## [0.20.7](https://github.com/jacaudi/nextdns-operator/compare/v0.20.6...v0.20.7) (2026-07-26)

## [0.20.6](https://github.com/jacaudi/nextdns-operator/compare/v0.20.5...v0.20.6) (2026-07-24)

## [0.20.5](https://github.com/jacaudi/nextdns-operator/compare/v0.20.4...v0.20.5) (2026-07-12)

## [0.20.4](https://github.com/jacaudi/nextdns-operator/compare/v0.20.3...v0.20.4) (2026-07-10)

## [0.20.3](https://github.com/jacaudi/nextdns-operator/compare/v0.20.2...v0.20.3) (2026-06-15)

## [0.20.2](https://github.com/jacaudi/nextdns-operator/compare/v0.20.1...v0.20.2) (2026-06-06)

## [0.20.1](https://github.com/jacaudi/nextdns-operator/compare/v0.20.0...v0.20.1) (2026-06-05)

## [0.20.0](https://github.com/jacaudi/nextdns-operator/compare/v0.19.2...v0.20.0) (2026-05-29)

### Bug Fixes

* adapt to nextdns-go v0.14 API changes ([3c5b3df](https://github.com/jacaudi/nextdns-operator/commit/3c5b3df39019d83a1410afca83cf485bd1bf6410))
* **chart:** adapt to bjw-s common v5 ([b1d2696](https://github.com/jacaudi/nextdns-operator/commit/b1d2696f861a056c293e8dba3bad62f812e8f098))
* **deps:** update kubernetes-client-libraries to v0.35.4 ([#137](https://github.com/jacaudi/nextdns-operator/issues/137)) ([dcfb1d2](https://github.com/jacaudi/nextdns-operator/commit/dcfb1d2de85e1fe5904fa71a193d61718915972d))
* **deps:** update module k8s.io/apimachinery to v0.35.4 ([#136](https://github.com/jacaudi/nextdns-operator/issues/136)) ([5b3ed9b](https://github.com/jacaudi/nextdns-operator/commit/5b3ed9b5879189462a9a65ddb68c0d563d029936))


### Features

* add --version flag with build-time version stamping ([da46430](https://github.com/jacaudi/nextdns-operator/commit/da464304ab7dcffcf4b72f735c597af88a14c8c4))

## [0.19.2](https://github.com/jacaudi/nextdns-operator/compare/v0.19.1...v0.19.2) (2026-04-17)

### Bug Fixes

* update Renovate config and backfill v0.19.1 changelog ([bed25a2](https://github.com/jacaudi/nextdns-operator/commit/bed25a2292c0f548bda452a3e28d1bba875438d2)), closes [#121](https://github.com/jacaudi/nextdns-operator/issues/121) [#89](https://github.com/jacaudi/nextdns-operator/issues/89)

## [0.19.1](https://github.com/jacaudi/nextdns-operator/compare/v0.19.0...v0.19.1) (2026-04-12)

### Dependencies

* **deps:** update jacaudi/github-actions action to v0.20.1 ([#121](https://github.com/jacaudi/nextdns-operator/issues/121)) ([93d6f65](https://github.com/jacaudi/nextdns-operator/commit/93d6f65))

### Documentation

* restructure documentation into feature-specific files ([#135](https://github.com/jacaudi/nextdns-operator/issues/135)) ([e253b99](https://github.com/jacaudi/nextdns-operator/commit/e253b996f1817692ca3bfb0342a0f7fe6a2c1dfa))

## [0.19.0](https://github.com/jacaudi/nextdns-operator/compare/v0.18.0...v0.19.0) (2026-04-12)

### Features

* **gateway:** expose proxy pod replica count via spec.gateway.replicas ([#134](https://github.com/jacaudi/nextdns-operator/issues/134)) ([0ac603e](https://github.com/jacaudi/nextdns-operator/commit/0ac603ee2e9af471006e88cbf2247acd369044aa)), closes [#127](https://github.com/jacaudi/nextdns-operator/issues/127)

## [0.18.0](https://github.com/jacaudi/nextdns-operator/compare/v0.17.2...v0.18.0) (2026-04-12)

* refactor(api)!: group CoreDNS plugin config under spec.corefile ([#128](https://github.com/jacaudi/nextdns-operator/issues/128)) ([e6f663e](https://github.com/jacaudi/nextdns-operator/commit/e6f663e0a9956ae4cbf64dc35e93b6db753183eb)), closes [#122](https://github.com/jacaudi/nextdns-operator/issues/122)


### Features

* **coredns:** expose forward plugin tuning options ([#131](https://github.com/jacaudi/nextdns-operator/issues/131)) ([659bd47](https://github.com/jacaudi/nextdns-operator/commit/659bd47756bbad7ab1a5adbf708d52acb634534f)), closes [#125](https://github.com/jacaudi/nextdns-operator/issues/125)
* **coredns:** expose hosts plugin for inline static overrides ([#130](https://github.com/jacaudi/nextdns-operator/issues/130)) ([61dfd08](https://github.com/jacaudi/nextdns-operator/commit/61dfd089e23cf452686e6c021ca04ddec95cceca)), closes [#124](https://github.com/jacaudi/nextdns-operator/issues/124)
* **coredns:** expose rewrite plugin for query rewriting ([#129](https://github.com/jacaudi/nextdns-operator/issues/129)) ([c082184](https://github.com/jacaudi/nextdns-operator/commit/c08218474065324f9f6622ec605c5cc4e120b496)), closes [#123](https://github.com/jacaudi/nextdns-operator/issues/123)
* **coredns:** make health/ready/errors/metrics plugins configurable ([#132](https://github.com/jacaudi/nextdns-operator/issues/132)) ([56aaac1](https://github.com/jacaudi/nextdns-operator/commit/56aaac1a61a49017772499d71394015be0e30ace)), closes [#126](https://github.com/jacaudi/nextdns-operator/issues/126)


### BREAKING CHANGES

* NextDNSCoreDNS manifests must move upstream, cache,
metrics, logging, and domainOverrides fields under spec.corefile. The
old top-level fields will be rejected by CRD validation. Kubernetes-level
fields (profileRef, deployment, service, multus, gateway) are unchanged.
See docs/README.md for a before/after migration example.

## [0.17.2](https://github.com/jacaudi/nextdns-operator/compare/v0.17.1...v0.17.2) (2026-04-09)

### Bug Fixes

* include refactor and chore(deps) commits in release notes ([#120](https://github.com/jacaudi/nextdns-operator/issues/120)) ([551b0ee](https://github.com/jacaudi/nextdns-operator/commit/551b0eeee834e8d4e5573d3ae361de51c2e019da)), closes [#119](https://github.com/jacaudi/nextdns-operator/issues/119)

## [0.17.1](https://github.com/jacaudi/nextdns-operator/compare/v0.17.0...v0.17.1) (2026-04-09)

### Bug Fixes

* deduplicate setup data in NextDNSProfile status ([#118](https://github.com/jacaudi/nextdns-operator/issues/118)) ([a55bf1c](https://github.com/jacaudi/nextdns-operator/commit/a55bf1c68369f90024434672bb09e130cb218602)), closes [#111](https://github.com/jacaudi/nextdns-operator/issues/111) [#111](https://github.com/jacaudi/nextdns-operator/issues/111)
* **deps:** update module k8s.io/klog/v2 to v2.140.0 ([8e0a304](https://github.com/jacaudi/nextdns-operator/commit/8e0a3046f6d3d1ee1128780be9636869d59ccca5))

## [0.17.0](https://github.com/jacaudi/nextdns-operator/compare/v0.16.1...v0.17.0) (2026-04-08)

### Features

* add Gateway spec.infrastructure support ([#114](https://github.com/jacaudi/nextdns-operator/issues/114)) ([4edd518](https://github.com/jacaudi/nextdns-operator/commit/4edd5189d53e65c6656bcf77b791636eaad64114)), closes [#113](https://github.com/jacaudi/nextdns-operator/issues/113)

## [0.16.1](https://github.com/jacaudi/nextdns-operator/compare/v0.16.0...v0.16.1) (2026-04-08)

### Bug Fixes

* GatewayClass redesign - operator as consumer, not controller ([#112](https://github.com/jacaudi/nextdns-operator/issues/112)) ([24f4c8a](https://github.com/jacaudi/nextdns-operator/commit/24f4c8a592dc4e759dbdb7f18cf863dc19440359))

## [0.16.0](https://github.com/jacaudi/nextdns-operator/compare/v0.15.4...v0.16.0) (2026-04-07)

### Bug Fixes

* address final review findings in gateway helpers ([d47eccf](https://github.com/jacaudi/nextdns-operator/commit/d47eccf605eb56d8851f191bc74651c97d39659d))
* auto-sync CRDs to Helm chart in manifests task ([00a0a93](https://github.com/jacaudi/nextdns-operator/commit/00a0a9374d4158f142f47331e157f4990966b89c))
* ignore .worktrees/ directory in gitignore ([db659aa](https://github.com/jacaudi/nextdns-operator/commit/db659aa0f6229c5b5c08a852c9ebed7d87446050))
* sync Helm chart CRDs with generated CRDs ([71ce048](https://github.com/jacaudi/nextdns-operator/commit/71ce048df6ede34268369b7734b81c36cf285e37))


### Features

* add Gateway API CRD detection and GatewayClass startup creation ([09472e0](https://github.com/jacaudi/nextdns-operator/commit/09472e004875a0782b852246c6e3939530016c6b))
* add Gateway API RBAC markers, update Helm chart, add sample CR ([8ca8136](https://github.com/jacaudi/nextdns-operator/commit/8ca813697c8a22b00a8780aafd9eab680cff0fae))
* add gateway validation (mutual exclusivity and CRD detection) ([43f8292](https://github.com/jacaudi/nextdns-operator/commit/43f8292002aa2d88c8f6fcd891de050311bf0aa9))
* add GatewayConfig and GatewayAddress API types ([726cc19](https://github.com/jacaudi/nextdns-operator/commit/726cc19fafca334a890b52376969403364a4ef98))
* add sigs.k8s.io/gateway-api dependency ([24babc6](https://github.com/jacaudi/nextdns-operator/commit/24babc67ee91e8e7f6a909e0899474ec9c289a18))
* implement gateway, TCPRoute, and UDPRoute reconciliation helpers ([4a11746](https://github.com/jacaudi/nextdns-operator/commit/4a11746617246ebef69935522288b0d4ffeb55fa))
* wire gateway reconciliation into main loop and force ClusterIP when gateway is set ([986e8ca](https://github.com/jacaudi/nextdns-operator/commit/986e8cac32223384da70a50a247b5be9d5c15f5e))
* wire gateway status updates into reconcile loop and add conditional watches ([1aa57ee](https://github.com/jacaudi/nextdns-operator/commit/1aa57ee4b99854550e38f027ad71cfde11612ec9))

## [0.15.4](https://github.com/jacaudi/nextdns-operator/compare/v0.15.3...v0.15.4) (2026-04-07)

### Bug Fixes

* use new-release-version-v output for v-prefixed versions ([db3a2a1](https://github.com/jacaudi/nextdns-operator/commit/db3a2a1e7717d0c014f3e5e3ea6829008e61417f))

## [0.15.3](https://github.com/jacaudi/nextdns-operator/compare/v0.15.2...v0.15.3) (2026-04-06)

### Bug Fixes

* add v prefix to container image tag ([85f728c](https://github.com/jacaudi/nextdns-operator/commit/85f728c475fd264afdd7f3b0302f284ef3d5e6d4))

## [0.15.2](https://github.com/jacaudi/nextdns-operator/compare/v0.15.1...v0.15.2) (2026-04-06)

### Bug Fixes

* add v prefix to helm chart OCI tag ([3b6bf2c](https://github.com/jacaudi/nextdns-operator/commit/3b6bf2c9177f800746cd8681a28c6d4ad97eb7de))

## [0.15.1](https://github.com/jacaudi/nextdns-operator/compare/v0.15.0...v0.15.1) (2026-04-06)

### Bug Fixes

* fall back to linkedIP.servers when setup.ipv4 is empty ([#100](https://github.com/jacaudi/nextdns-operator/issues/100)) ([f8a6725](https://github.com/jacaudi/nextdns-operator/commit/f8a67253b1db315d1e62029c633196a2a50f3a52))

## 0.15.0 (2026-04-06)

#### Feature

* fix retention sync, add status.setup, profile-specific CoreDNS IPs (#104) ([f255102d](https://github.com/jacaudi/nextdns-operator/commit/f255102d887469a77055ca0c1259c6efdce91066))

#### CI

* add manual release gate and promote skip-update logs to INFO (#102) ([793ac805](https://github.com/jacaudi/nextdns-operator/commit/793ac80536f5cac28eceb3c5ea120e1b11759e41))


## 0.14.11 (2026-04-05)

#### Bug Fixes

* **ci:** bump github-actions to v0.15.3 ([5e2f0aef](https://github.com/jacaudi/nextdns-operator/commit/5e2f0aefef658ec5b423c487bf0e51a85031c884))

#### Chores

* **changelog:** update for v0.14.10 [skip ci] ([0e2fccec](https://github.com/jacaudi/nextdns-operator/commit/0e2fccece3c68d0277ed8aaa2b3a24e30ac51e1e))


## 0.14.10 (2026-04-05)

#### Bug Fixes

* **docs:** clean up changelog noise and remove stale header ([8e61a4ce](https://github.com/jacaudi/nextdns-operator/commit/8e61a4ce4cb8a698553b6ac376c15776aa22906f))

#### Chores

* **changelog:** update for v0.14.9 [skip ci] ([6879879b](https://github.com/jacaudi/nextdns-operator/commit/6879879be744066a343ab32f7849822257ca2058))


## 0.14.9 (2026-04-05)

#### Bug Fixes

* **ci:** bump github-actions to v0.15.2 ([dcf917a5](https://github.com/jacaudi/nextdns-operator/commit/dcf917a510f17ed59710d6946f9906a242875261))


## 0.14.8 (2026-04-04)

#### Bug Fixes

* **ci:** disable emojis in changelog generator ([0ce90c00](https://github.com/jacaudi/nextdns-operator/commit/0ce90c007a5550ade66301798db2a681d03ca6db))


## 0.14.7 (2026-04-04)

#### Bug Fixes

* **ci:** align semrelrc config with github-actions template ([b1254e76](https://github.com/jacaudi/nextdns-operator/commit/b1254e76e095aa278d65a26d0e0b7cb5b9313863))


## 0.14.6 (2026-04-04)

#### Bug Fixes

* **docs:** add missing v0.14.4 and v0.14.5 changelog entries ([e0d64d73](https://github.com/jacaudi/nextdns-operator/commit/e0d64d73))

---

## [v0.14.5](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.5) - 2026-04-04

- [`082ceca`](https://github.com/jacaudi/nextdns-operator/commit/082ceca) fix: resolve lint failures from v0.15.1 upgrade

## [v0.14.4](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.4) - 2026-04-04

- [`bde175d`](https://github.com/jacaudi/nextdns-operator/commit/bde175d) fix(ci): upgrade github-actions to v0.15.1 with component- prefix rename

## [v0.14.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.3) - 2026-04-03

- [`3289ce1`](https://github.com/jacaudi/nextdns-operator/commit/3289ce1e22acdc1d57e8c0bd096205189f5769ef) fix(ci): configure go-semantic-release with changelog and GitHub provider

## [v0.14.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.2) - 2026-04-03

- [`166fb62`](https://github.com/jacaudi/nextdns-operator/commit/166fb624bdeaad4ac6d3cc1d0dafb8dd08a2d337) fix(ci): bump github-actions to v0.14.2 for changelog commit-back fix

## [v0.14.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.1) - 2026-04-03

- [`8078893`](https://github.com/jacaudi/nextdns-operator/commit/8078893d0fe5dabe9e6ee5ce5ec3af5bef5384bc) fix(docs): simplify README features section
- [`ca55e29`](https://github.com/jacaudi/nextdns-operator/commit/ca55e29cbfa3d604dbfce559551334f47ca6cb1f) ci: enable automatic CHANGELOG.md generation via go-semantic-release

## [v0.14.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.14.0) - 2026-04-03

- [`6d16a82`](https://github.com/jacaudi/nextdns-operator/commit/6d16a8223370485b9d6bebf3f5b6d4ddd71e9bd9) feat: CoreDNS enhancements - deviceName warning, ServiceMonitor removal, PDB support (#98)
- [`ace1005`](https://github.com/jacaudi/nextdns-operator/commit/ace1005952599100b861b1f8d162b34f2730722b) chore: remove NodePort as supported CoreDNS service type (#97)

## [v0.13.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.13.3) - 2026-04-01

- [`69ae291`](https://github.com/jacaudi/nextdns-operator/commit/69ae29144a6c602c282e08d4333cb4483290bb42) fix: validate ProfileID before building CoreDNS Corefile (#96)
- [`e1a99e4`](https://github.com/jacaudi/nextdns-operator/commit/e1a99e4675279b7ae836fc3599a70d9b54ee1a73) chore: migrate from Makefile to Taskfile (#89)

## [v0.13.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.13.2) - 2026-03-29

- [`4fe5d1b`](https://github.com/jacaudi/nextdns-operator/commit/4fe5d1b7b7ac26648800fa59f3bb46a7eac1c07d) fix: add events RBAC for leader election announcements

## [v0.13.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.13.1) - 2026-03-29

- [`c442621`](https://github.com/jacaudi/nextdns-operator/commit/c44262112af9e5aa895374fffcea34388fd1c247) fix: prevent reconcile loop from unconditional status updates (#88)
- [`acbb905`](https://github.com/jacaudi/nextdns-operator/commit/acbb90597d2b17fc6caff95808033fdd15d47d73) ci: rename docker to container and parallelize container+helm builds (#86)

## [v0.13.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.13.0) - 2026-03-29

- [`a2d4bf3`](https://github.com/jacaudi/nextdns-operator/commit/a2d4bf3ecc80fd9189822dce0f36e052088a0c26) feat: add BAV (Bypass Age Verification) to settings (#85)

## [v0.12.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.12.1) - 2026-03-28

- [`1566a9a`](https://github.com/jacaudi/nextdns-operator/commit/1566a9a73acee8e23a929c374c5d89deba6a4bf0) fix(deps): update module github.com/jacaudi/nextdns-go to v0.13.0

## [v0.12.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.12.0) - 2026-03-28

- [`3fa2e14`](https://github.com/jacaudi/nextdns-operator/commit/3fa2e14ea86f34b89f2a9bf4d5397ac0df2c29e2) feat: observe mode completeness - setup, parental control, logs.location (#84)

## [v0.11.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.11.3) - 2026-03-27

- [`21aa93d`](https://github.com/jacaudi/nextdns-operator/commit/21aa93d180a650d1a77452879864c7371dedd989) fix: use real API fingerprint instead of hardcoded DNS endpoint (#82)

## [v0.11.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.11.2) - 2026-03-27

- [`ce6ee25`](https://github.com/jacaudi/nextdns-operator/commit/ce6ee251d527aaa5446f84ea4acad3a539a65452) fix: read and invert logs.drop fields in observe mode (#81)

## [v0.11.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.11.1) - 2026-03-27

- [`e9128cf`](https://github.com/jacaudi/nextdns-operator/commit/e9128cf04ee48fed7190767e2fd800e6c3c162f2) fix: clamp formatRetentionString to valid CRD enum values (#72) (#73)
- [`9027202`](https://github.com/jacaudi/nextdns-operator/commit/9027202865ff8361b790006c7bf9553b122bea4a) docs: add implementation plan for cross-namespace secrets

## [v0.11.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.11.0) - 2026-03-26

- [`6641ce1`](https://github.com/jacaudi/nextdns-operator/commit/6641ce19b00e912904d6c807e5543300d32989c4) feat: support cross-namespace secret references in credentialsRef (#71)
- [`a1f77f7`](https://github.com/jacaudi/nextdns-operator/commit/a1f77f7bb0fdda7e9057a0d8f94f7d0687fda6da) docs: update documentation for current feature set

## [v0.10.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.10.1) - 2026-03-26

- [`f9e8088`](https://github.com/jacaudi/nextdns-operator/commit/f9e80885606cec3a85eaba9bb5f8376a3861101d) fix(deps): update kubernetes-client-libraries to v0.35.3

## [v0.10.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.10.0) - 2026-03-26

- [`eaacfc5`](https://github.com/jacaudi/nextdns-operator/commit/eaacfc5c71436cd0d196095961849a0ab425edab) feat: remove deprecated ConfigMap Import feature (#69)

## [v0.9.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.9.0) - 2026-03-26

- [`ff4af50`](https://github.com/jacaudi/nextdns-operator/commit/ff4af5072fc00356023d48096afa96938332ef29) feat: observe-only mode for existing NextDNS profiles (#62)

## [v0.8.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.8.3) - 2026-03-26

- [`77a2c47`](https://github.com/jacaudi/nextdns-operator/commit/77a2c47e066e7f21ca32ac9026fae5c84a3fabec) fix: address minor code review findings (M1-M8) (#67)

## [v0.8.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.8.2) - 2026-03-24

- [`667bb11`](https://github.com/jacaudi/nextdns-operator/commit/667bb112d8d2e74bfa2ea996ebfabfbdf0b0461a) fix: address important code review findings (I1-I8) (#66)

## [v0.8.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.8.1) - 2026-03-24

- [`c683552`](https://github.com/jacaudi/nextdns-operator/commit/c683552dbfa6a4a0ad41f5de28c50657b8aa5336) fix: sync all spec fields to NextDNS API in managed mode (C1, C2) (#65)
- [`1f46f87`](https://github.com/jacaudi/nextdns-operator/commit/1f46f87de2fb6e27c2e2e0d8203a2ab500259ff0) ci: bump jacaudi/github-actions to v0.14.1
- [`3b855a0`](https://github.com/jacaudi/nextdns-operator/commit/3b855a096d62f13220ecb160190b33778583dbb9) docs: update WORKFLOWS.md to reflect trivy removal
- [`8591960`](https://github.com/jacaudi/nextdns-operator/commit/859196011c5f3ba1e720eb40a7be90ef4cf5cd24) ci: remove trivy image scanning
- [`de5739f`](https://github.com/jacaudi/nextdns-operator/commit/de5739f80928c4a0067cc8dcf3453f53a63d5c29) chore(config): migrate config .github/renovate.json (#61)

## [v0.8.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.8.0) - 2026-03-18

- [`34738c1`](https://github.com/jacaudi/nextdns-operator/commit/34738c1cb8e64b900089c57abafb41b1afec1a9b) feat: add first-class Multus CNI support for secondary IPs (#58)

## [v0.7.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.7.3) - 2026-03-18

- [`64586fd`](https://github.com/jacaudi/nextdns-operator/commit/64586fd7e0562e17de89aec3db1848731c412f2a) fix: regenerate CRDs for controller-tools v0.20.1 and add postUpgradeTasks
- [`07cc455`](https://github.com/jacaudi/nextdns-operator/commit/07cc45530edd472c743985a5bfbf052c3a339e49) chore(deps): update module sigs.k8s.io/controller-tools to v0.20.1

## [v0.7.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.7.2) - 2026-03-15

- [`1322841`](https://github.com/jacaudi/nextdns-operator/commit/132284199ba951816ff9d4e0dd767983452f9dd6) fix(deps): update kubernetes-client-libraries
- [`6016238`](https://github.com/jacaudi/nextdns-operator/commit/6016238caf910ef62b03bd2129d0722017da252a) chore(deps): update jacaudi/github-actions action to v0.14.0
- [`096fade`](https://github.com/jacaudi/nextdns-operator/commit/096fade850060ac40414e1d43c188267372a3823) chore(deps): update github actions
- [`f1ee04e`](https://github.com/jacaudi/nextdns-operator/commit/f1ee04ec7df64d0fa5ec51fbc5beb4eee0010842) chore(deps): update dependency go to v1.26.1
- [`444049d`](https://github.com/jacaudi/nextdns-operator/commit/444049d5622a01ce51f2d301b54be751b5ac42d7) chore(deps): update golang docker tag to v1.26.1

## [v0.7.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.7.1) - 2026-02-18

- [`8a04d51`](https://github.com/jacaudi/nextdns-operator/commit/8a04d51c5ed4ae6cfc27c736caf8f823ea353c9b) fix(deps): update kubernetes-client-libraries to v0.35.1
- [`25e3e3f`](https://github.com/jacaudi/nextdns-operator/commit/25e3e3fdda8ec5b20fe367887bef39d0a4bb4c39) chore(deps): update github actions
- [`16b00b9`](https://github.com/jacaudi/nextdns-operator/commit/16b00b999824967531fa4f10c46a9050a502c9ed) chore(deps): update dependency go to v1.26.0
- [`704042f`](https://github.com/jacaudi/nextdns-operator/commit/704042f12449eea6ae271537fd8bbe28cfbb1449) chore(deps): update golang docker tag to v1.26.0
- [`6b1cbcc`](https://github.com/jacaudi/nextdns-operator/commit/6b1cbcc910c1e8caf2de45b16239157b6d8e8da2) chore(deps): update actions/setup-go action to v6 (#42)
- [`8b68e34`](https://github.com/jacaudi/nextdns-operator/commit/8b68e34ef1dcabc04b6fa80d702c9b1ed703adb4) chore(deps): update dependency go to v1.25.7 (#9)
- [`91a9a35`](https://github.com/jacaudi/nextdns-operator/commit/91a9a3504514ace97b87f28292ac941a68e89df2) chore(deps): update golang docker tag to v1.25.7 (#8)

## [v0.7.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.7.0) - 2026-02-07

- [`8566d3a`](https://github.com/jacaudi/nextdns-operator/commit/8566d3a98470fd3e812c7cb41d35d521d8bd0efc) feat: import profile configuration from ConfigMap JSON (#45)

## [v0.6.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.6.0) - 2026-02-07

- [`486595f`](https://github.com/jacaudi/nextdns-operator/commit/486595fdbd760fb541dd5f179e59b71418a8711f) feat: add domain override support to NextDNSCoreDNS (#44)

## [v0.5.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.5.3) - 2026-02-04

- [`a856967`](https://github.com/jacaudi/nextdns-operator/commit/a856967f73d5221c4e8257b0fedc8352dd5db093) fix(coredns): remove fallback protocol support to fix forward syntax (#40)
- [`9bf08aa`](https://github.com/jacaudi/nextdns-operator/commit/9bf08aafe26d1bf9261d62d82952796000ef1e31) ci: add coredns package to CI/CD test coverage

## [v0.5.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.5.2) - 2026-02-04

- [`b5ce95b`](https://github.com/jacaudi/nextdns-operator/commit/b5ce95b00783427c6561b9634afd741f7e20f7bc) fix: CoreDNS security context, image update, and Helm CRD sync (#38)

## [v0.5.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.5.1) - 2026-02-04

- [`772deeb`](https://github.com/jacaudi/nextdns-operator/commit/772deeb3725a6d2d4297df98c032193d3c97c79a) fix(rbac): use plural resource name for NextDNSCoreDNS (#35)

## [v0.5.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.5.0) - 2026-02-04

- [`9d20551`](https://github.com/jacaudi/nextdns-operator/commit/9d20551010aa73ec0cbaacbcadb49e3e6f3104c1) feat: Add NextDNSCoreDNS CRD for deploying CoreDNS with NextDNS upstream (#33)
- [`5923807`](https://github.com/jacaudi/nextdns-operator/commit/592380738cc609efb004f650922347173bca5ed0) Merge pull request #31 from jacaudi/docs/acknowledgements
- [`b46250b`](https://github.com/jacaudi/nextdns-operator/commit/b46250b6dbeed83ce9242ed7b17cb73eb3b8abb8) docs: add acknowledgements section
- [`adfedfe`](https://github.com/jacaudi/nextdns-operator/commit/adfedfe4d1edb50787ed434535d0a3d68598b281) Merge pull request #29 from jacaudi/renovate/github-actions
- [`6c8c316`](https://github.com/jacaudi/nextdns-operator/commit/6c8c316499f3def32dde748356f0b15a2b29db8e) chore(deps): update jacaudi/github-actions action to v0.8.0

## [v0.4.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.4.3) - 2026-02-01

- [`f1aed40`](https://github.com/jacaudi/nextdns-operator/commit/f1aed40a6e500c55a3b982075eab6f29011d1ac5) Merge pull request #30 from jacaudi/fix/list-controller-rbac-group
- [`92cddf0`](https://github.com/jacaudi/nextdns-operator/commit/92cddf09be3b1a991801cd2b46db608bf5458424) fix(rbac): use correct API group for list controllers

## [v0.4.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.4.2) - 2026-02-01

- [`49892b7`](https://github.com/jacaudi/nextdns-operator/commit/49892b73edf0c5db8072f8a6e62c45fae72d45db) fix(rbac): add lease permissions for leader election

## [v0.4.1](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.4.1) - 2026-02-01

- [`20da18b`](https://github.com/jacaudi/nextdns-operator/commit/20da18b219387eae0aa25365ca220976a836f9ea) fix(rbac): add ConfigMap permissions to Helm chart (#27)
- [`3029bbe`](https://github.com/jacaudi/nextdns-operator/commit/3029bbed19c6b660eff5f6d3f90e418030844a39) docs: add ConfigMap export documentation

## [v0.4.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.4.0) - 2026-01-31

- [`4c1f85f`](https://github.com/jacaudi/nextdns-operator/commit/4c1f85f2b4b587d33045f13b8662ca85613a3138) Merge pull request #26 from jacaudi/feature/configmap-connection-details
- [`840d289`](https://github.com/jacaudi/nextdns-operator/commit/840d289b1019aae116ca06850defd1c987f8bdc8) test(controller): add test for ConfigMap watch trigger
- [`c5c61a2`](https://github.com/jacaudi/nextdns-operator/commit/c5c61a219c01d92fa9038ab9ba588981cf6eef68) feat(controller): watch ConfigMaps for re-reconciliation
- [`43b3200`](https://github.com/jacaudi/nextdns-operator/commit/43b3200adba95293961f8cbb5cad83169f53c8ce) feat(controller): implement ConfigMap creation for connection details
- [`680f173`](https://github.com/jacaudi/nextdns-operator/commit/680f173667193cfe4618c92038e8a3af55a896a3) test(controller): add tests for ConfigMap creation
- [`9243485`](https://github.com/jacaudi/nextdns-operator/commit/92434854a109d6aa69451be09b6b0a7fb92effbd) feat(rbac): add ConfigMap permissions for profile controller
- [`a9ae704`](https://github.com/jacaudi/nextdns-operator/commit/a9ae704e44f34d72f041e00fa149d7662ad1d969) feat(api): add ConfigMapRef field to NextDNSProfile spec
- [`b8b3a60`](https://github.com/jacaudi/nextdns-operator/commit/b8b3a609f6c6cac01c5d6a1c692fcede275047a8) fix: rename testing.go to testing_helpers_test.go

## [v0.3.0](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.3.0) - 2026-01-31

- [`dd2a6ee`](https://github.com/jacaudi/nextdns-operator/commit/dd2a6eeeb08d0d66dcad0e3273c38677dbae2aec) Merge pull request #24 from jacaudi/feature/sdk-upgrade-v0.11.0
- [`34466ad`](https://github.com/jacaudi/nextdns-operator/commit/34466ad02028c9cb05c6d3082d25cad2603febd0) test(nextdns): add tests for individual list operations
- [`5fe2c08`](https://github.com/jacaudi/nextdns-operator/commit/5fe2c08b04ebe9008d12da44ee4738a63e0ea0e5) test(nextdns): add HasErrorCode test coverage
- [`58e5f1f`](https://github.com/jacaudi/nextdns-operator/commit/58e5f1f3d88529aa06ee25383d7ffa1440858971) feat(nextdns): implement TLD and privacy native operations
- [`af5b8d4`](https://github.com/jacaudi/nextdns-operator/commit/af5b8d459e15601a7b61188fb8c2cc5061ec4e08) feat(nextdns): implement individual allowlist and denylist operations
- [`a49ed6c`](https://github.com/jacaudi/nextdns-operator/commit/a49ed6c4ca3a238aa7307a73343e3406a3596dde) feat(nextdns): add individual list operations to interface
- [`e67ef4d`](https://github.com/jacaudi/nextdns-operator/commit/e67ef4db2be3f157cd6c97fd093bb9cad3777d0f) feat(nextdns): add error helper utilities
- [`c862a95`](https://github.com/jacaudi/nextdns-operator/commit/c862a95e622e1b25be1c814319428127355fc5cc) chore(deps): upgrade nextdns-go SDK to v0.11.0
- [`3cd5c80`](https://github.com/jacaudi/nextdns-operator/commit/3cd5c80531e4f2aef5c3985d0968f233197d0232) chore: add .worktrees to gitignore
- [`8a698e7`](https://github.com/jacaudi/nextdns-operator/commit/8a698e742f9d597702f68786086aa82aa5bb8279) chore(deps): migrate to shared renovate config (#23)

## [v0.1.3](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.1.3) - 2026-01-30

- [`bb14243`](https://github.com/jacaudi/nextdns-operator/commit/bb142436d0e722a564858def809e6425abac84f3) fix: replace deprecated Requeue with RequeueAfter
- [`58d9eda`](https://github.com/jacaudi/nextdns-operator/commit/58d9eda2d03e0092adbaa4c263fa95bb0751378a) chore(deps): update module sigs.k8s.io/controller-runtime to v0.23.1
- [`4cd7454`](https://github.com/jacaudi/nextdns-operator/commit/4cd745452f51b67d446523dcd898422d6bdeaefb) chore(renovate): group kubernetes dependencies together
- [`a10103d`](https://github.com/jacaudi/nextdns-operator/commit/a10103d7ef051b0910ab2c97dfc05c1303909bd3) chore: configure Renovate dashboard and go mod tidy

## [v0.1.2](https://github.com/jacaudi/nextdns-operator/releases/tag/v0.1.2) - 2026-01-30

- [`8c8f104`](https://github.com/jacaudi/nextdns-operator/commit/8c8f104e5da6555aa294cc6d7586444a9b8afc2f) ci: use native multi-arch builds for PR validation
- [`74e7f3b`](https://github.com/jacaudi/nextdns-operator/commit/74e7f3b50e35e15f1dbf592106e74f965bb851d4) chore(ci): update PR workflow to github-actions v0.5.2
- [`134314d`](https://github.com/jacaudi/nextdns-operator/commit/134314dbeb9c020b8d1d063ff5c244e7f39648d4) refactor(controller): update resolvedLists to use DomainEntry type
- [`29a0448`](https://github.com/jacaudi/nextdns-operator/commit/29a0448bf43cae4f82e7ab0d875f529953061a04) refactor(client): update SyncAllowlist to accept DomainEntry with active state
- [`22ede0b`](https://github.com/jacaudi/nextdns-operator/commit/22ede0b6ac9e6cc7c23f76bf6aea3cf07254e10e) refactor(client): update SyncDenylist to accept DomainEntry with active state
- [`feb3860`](https://github.com/jacaudi/nextdns-operator/commit/feb38601d34a9178aea55ac1e6ae0ce1357a5ce4) refactor(client): add DomainEntry type for active state tracking
- [`bab0743`](https://github.com/jacaudi/nextdns-operator/commit/bab07431332b724d7e4682fd991bb3f3f95b8457) fix(rbac): add full CRUD permissions for list CRDs
