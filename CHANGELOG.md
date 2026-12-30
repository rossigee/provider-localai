# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `Trigger` `toolBudget`: a declarative tool budget for a trigger's no-agent runs. When set, the provider creates and maintains a dedicated source chat carrying the budget's switches and points `sourceChatId` at it, so the run inherits the budget instead of every installed skill. The `skillsOffAll`/`mcpOffAll` policies expand from the owner's live skill and connector library on every reconcile (with `skillsOn`/`mcpOn` exceptions), so a newly installed tool is switched off and a deleted, adopted or drifted source chat is repaired without a fixture change. The expansion is shared with `ChatSetup` via a new internal `toolbudget` package.

## [0.25.0] - 2026-12-30

### Added

- `BrandingAsset` managed resource (`brandingasset.localai.m.crossplane.io/v1beta1`): uploads the logo, horizontal logo or favicon of a LocalAI instance from a ConfigMap in its own namespace, and uploads it again when LocalAI has lost or replaced it. Deleting the resource returns LocalAI to its default image.

### Changed

- The documentation of `Settings` says that `logo_file`, `logo_horizontal_file` and `favicon_file` have no effect. LocalAI ignores them in `POST /api/settings`, so a `Settings` that names an image nobody uploaded was posted again on every poll. Manage images with a `BrandingAsset` and remove these keys; a later release will reject them.

## [0.24.1] - 2026-12-30

### Changed

- `k8s.io/{api,apimachinery,client-go}` updated from v0.37.3 to v0.37.4.

### CI

- Dependabot auto-merge leaves Go prereleases and untagged commits for review, and waits up to six hours for CI instead of one, because the limit includes the time CI is queued.
- Dependabot ignores Kubernetes 0.38 and later (`k8s.io/api`, `apiextensions-apiserver`, `apimachinery`, `client-go`), which stay on v0.37. No controller-runtime release supports 0.38: v0.25.3 fails to compile against it.
- Dependabot can open pull requests. `dependabot.yml` declared a registry of type `docker`, which is not a valid type, so Dependabot rejected the whole file. The registry was not needed and is gone. The Docker entries now point at the directory that holds the Dockerfile, and the labels are Dependabot's defaults, which it creates itself.
- Dependabot auto-merge starts again. GitHub blocks `pull_request_target` on public repositories by default, so every run ended in `startup_failure`; the workflow now runs on `pull_request`. It takes the kind of update from `dependabot/fetch-metadata` instead of labels that never existed, waits for the CI run, and merges directly because the repository has no required checks. GitHub Actions updates now need a human, since `GITHUB_TOKEN` cannot merge changes to workflow files.

### Fixed

- `kingpin`, which parses the command line, comes from its current module path `github.com/alecthomas/kingpin/v2` (v2.4.0, previously v2.2.6). Dependabot reported an error for the old path on every run.
- `Skill`: a body that differs only in its line ends or in the whitespace around it is up to date. LocalAI trims the body, and a YAML block scalar ends in a newline, so almost every skill was written again on every poll.
- `Agent`: a project agent without `folder` is up to date. LocalAI gives it the folder of the project, which was read as drift, so every such agent was written again on every poll.
- Deleting a `Settings`, an adopted `Model` or a `Collection` no longer hangs. Delete deliberately leaves the settings, the adopted model and the collection in LocalAI, but Observe went on reporting them as existing, so the finalizer was never removed and the delete was retried about once a minute. A `Collection` is released once none of its spec sources are followed.

## [0.24.0] - 2026-12-28

### Added

- `ChatSetup` `tools.skillsOffAll`/`mcpOffAll`: switch off every non-builtin skill and every MCP connector the owner can see, with `skillsOn`/`mcpOn` exceptions. The lists are expanded from the live tool library on every reconcile, so a newly installed skill is switched off without a fixture change.

## [0.23.1] - 2026-12-25

### Changed

- Built with Go 1.27.5 (previously 1.27.4). `go.mod` now matches Makefile and CI.
- Go module dependencies refreshed. `crossplane-runtime/v2` remains on the rossigee fork `v2.5.0-dev-5` pin. `k8s.io/{api,apimachinery,client-go}` stay on v0.37.3 because controller-runtime v0.25.3 uses structured-merge-diff/v6 and does not compile against Kubernetes 0.38.

### Tests

- Connector, raw client, collection and ProviderConfig path coverage from `test/provider-api-coverage` (merged in #103) ships in this patch.

## [0.23.0] - 2026-12-21

### Added

- `ChatSetup` managed resource: one named setup in a user's LocalAI new-chat setups file (`LocalAI/setups.json`). `spec.forProvider.owner` scopes every call with `?user_id=` (an administrator API key can manage another user's file), `id`/`name`/`default`/`model`/`effort` and the `tools` switch lists describe the setup, and the other setups in the file are preserved. An invalid setups file is reported as an error and never overwritten; deleting the resource removes only its own setup and clears the file's default when it pointed at it.
- `ChatSetup` `tools.skillsOffAll`/`mcpOffAll`: switch off every non-builtin skill and every MCP connector the owner can see, with `skillsOn`/`mcpOn` exceptions. The lists are expanded from the live tool library on every reconcile, so a newly installed skill is switched off without a fixture change.

## [0.21.2] - 2026-12-10

### Fixed

- Release packaging: the v0.21.1 xpkg's `package.yaml` lacked the Skill `owner` field (stale staged CRD in the build), so the installed Skill CRD/MRD never gained `spec.forProvider.owner` even though the controller supports it — project-layer Skill fixtures were rejected (`field not declared in schema`) and the 12 managed project skills could not sync. v0.21.2 is built from a freshly generated tree with the package contents verified before publishing. No code change.

## [0.21.1] - 2026-12-10

### Added

- `Agent` gains `spec.forProvider.projectOwner`: the project-move call impersonates the project owner when set (falling back to `owner`). Required for cross-owner membership (e.g. a service-owned agent in a human-owned project), which otherwise fails with 404 "project not found" because the SA key cannot see the project at all. Empty keeps previous behavior.

## [0.21.0] - 2026-12-10

### Added

- `Trigger` gains `spec.forProvider.owner`: when set, every trigger call (get/create/update/delete) sends `user_id=<owner>`, so GitOps triggers belong to a person instead of the ProviderConfig API-key identity. Empty keeps previous behavior. `status.atProvider.owner` echoes the spec.
- `AgentTask` gains `spec.forProvider.owner`: when set, every task call (get/create/update/delete) sends `user_id=<owner>` via `localai-client` v0.11.3, so GitOps tasks belong to a person instead of the ProviderConfig API-key identity. Empty keeps previous behavior. `status.atProvider.owner` echoes the owner.
- `Skill` gains `spec.forProvider.owner`: when set, every skill call (get/create/update/delete, all layers) sends `user_id=<owner>`, mirroring `MailConnection`/`KubernetesConnection`. Required for project-layer skills under a service-account key: a project belongs to its owner, so without impersonation the caller cannot see it (`project not found`). Empty keeps previous behavior (the API-key identity).

### Fixed

- CI: set `TMPDIR`/`GOTMPDIR` to a disk-backed `${GITHUB_WORKSPACE}/.ci-tmp` so unit tests do not exhaust the runner's `/tmp` tmpfs (`no space left on device` during `go test`).
## [0.20.2] - 2026-12-09

### Fixed

- Connector binding adoption on duplicate name: LocalAI answers a duplicate-name create with 400 "you already have a connection named …" (checkConnectionName), not 409, so `MailConnection`/`KubernetesConnection` adoption of a same-name binding made outside Crossplane never fired and creation failed instead. The shared clients package gains `IsNameTaken` (409 or the 400 duplicate-name message) and both controllers adopt on either signal.

## [0.20.1] - 2026-12-09

### Added

- `KubernetesConnection` managed resource: a LocalAI Kubernetes add-on connector binding (one cluster context as a sealed kubeconfig) managed with GitOps semantics, mirroring `MailConnection`. `spec.forProvider.kubeconfigSecretRef` holds the kubeconfig (one context, all data embedded); the controller pins the context (`spec.forProvider.context`, else the kubeconfig's only or current one), derives the binding's resource (`<server>#context=<name>`, server normalized as the add-on keys clusters), and refuses kubeconfigs naming files, credential plugins, proxies or `insecure-skip-tls-verify`. Kubernetes is tool-only, so `enabled` is never sent. `spec.forProvider.owner` scopes the binding to an agent's owner via `?user_id=`, like `MailConnection`. A binding of the same name made outside Crossplane (e.g. in the UI) is adopted on create, but its stored credential is not trusted: with no hash recorded, the next reconcile reports drift and pushes the spec kubeconfig and resource. `status.atProvider.bindingId` is the ID agents name in their `connections.kubernetes` lists; `status.atProvider.server`/`context` report the pinned cluster. The shared connector client gains `resources` on writes and reads. The `localai.crossplane.io/test` annotation runs the connector test and records the outcome in status, as for mail.

## [0.20.0] - 2026-12-08

### Added

- `MailConnection` gains `spec.forProvider.owner`: the LocalAI user id the binding belongs to. When set, every connectors call (create/update/delete/get/test) sends `user_id=<owner>`, so the add-on authorizes the request as that user instead of the identity behind the ProviderConfig's API key, and the binding is owned by that user. Required when the provider runs as a service account without add-on access and agents are human-owned: the add-on requires the connection and the agent to share an owner. Empty keeps the previous behavior (binding owned by the API-key identity). The controller test suite covers the impersonation path.

## [0.19.1] - 2026-12-08

### Fixed

- Docs: `mcp_connectors_allow_private` is documented as an admitted Settings
  bool key (matching the controller allow-list), not as an excluded network key.
- Agent `Builtins` DeepCopy preserves unset (`nil`) instead of turning it into
  an empty slice, matching omit/empty leave-stored semantics.

## [0.19.0] - 2026-12-07

_Consolidated from the "Unreleased" section, which had not been updated since v0.13.1; the entries below shipped across v0.14.x–v0.19.0 (releases were cut without per-version changelog updates)._

### Added

- `Agent` `spec.forProvider.connections`: map of add-on ID → connector binding
  IDs (`mail: ["<binding-id>"]`). Omit to keep LocalAI's stored set; set to
  `{}` to clear. Bindings must belong to the same LocalAI identity as the
  agent (the ProviderConfig API key when `owner` is unset). Requires
  `localai-client` with agent connections support.

### Changed

- **Breaking:** `spec.forProvider.builtins` on `Agent` is now a list of grant
  names (`["act.spend", "act.files", ...]`) end to end, matching LocalAI.
  Omit or leave empty to leave LocalAI's stored grants alone; a non-empty list
  replaces the agent's full grant set. Requires `localai-client` v0.11.1.
- `VERSION` tracks the released image again (`v0.15.1`), so `scripts/release.sh` validates the version being tagged instead of being bypassed by a manual tag.
- `crossplane-runtime/v2` is pinned to the `rossigee` fork's `v2.5.0-dev-5` series, matching the platform standard.

### Fixed

- `MailConnection` create/update no longer send `enabled` (or `agent_id`) to
  LocalAI. Mail is a tool-only connector kind; LocalAI refuses `enabled` with
  `400 a tool-only connection does not listen`. Spec `enabled` is ignored;
  Observe no longer treats it as drift.
- Agent writes no longer send builtins as a boolean object (`{files, addons,
  send, spend}`), which LocalAI rejected with `400 the body is not valid JSON`
  and which broke Observe decoding for every agent since v0.15.3.
- Memory leak: controllers were building new LocalAI HTTP transports, TLS CA pools and raw clients on every reconcile of every managed resource, while `Disconnect` was a no-op. Idle connections and their goroutines accumulated until the provider pod was OOMKilled. Clients are now cached per ProviderConfig and reused for the lifetime of the process.
- `Project` managed resource: when a slug-valued external-name yields a 404 from LocalAI's UUID-only lookup, `Observe` now falls back to a name lookup and adopts the existing project's real UUID, instead of treating the project as absent and creating a duplicate on every reconcile.
- `Project` managed resource: `Observe` now compares new-chat tool defaults and always-on attached lists (order-insensitively), so GitOps-only edits to those lists reconcile instead of being silently ignored.

### Added

- `MailConnection` managed resource (`mailconnection.localai.m.crossplane.io/v1beta1`): manages a LocalAI Mail add-on connector binding — mailbox address, IMAP/SMTP endpoints, write mode (`off|propose|auto`) and optional folder allowlist — as a managed resource. Spec `enabled` is ignored (mail is tool-only). The password is read from a referenced Secret (never logged, never in status); the SHA-256 of the applied credential is stored in `status.atProvider.credentialHash` so secret rotations trigger a re-apply while the value itself never leaves the cluster. The binding belongs to the identity behind the ProviderConfig's API key; grant it to other users' agents in the UI. Set the `localai.crossplane.io/test: <rfc3339>` annotation to run the connector's authentication test (IMAP+SMTP login) and record the outcome in `status.atProvider.lastTestResult`.


- `Settings` managed resource: instance, runtime and page settings that were
  previously rejected are now accepted:
  - Branding: `instance_name`, `instance_tagline`, `logo_file`,
    `logo_horizontal_file`, `favicon_file`. The filename keys must be plain
    basenames (no path separators); an empty string resets to the built-in
    default.
  - Typed tuning keys: `memory_reclaimer_enabled`, `memory_reclaimer_threshold`
    (0..1), `size_aware_eviction`, `distributed_disk_headroom_check`,
    `open_responses_store_ttl` (Go duration), `tracing_max_items`,
    `tracing_max_body_bytes`, `max_concurrent_model_operations`,
    `watchdog_interval`.
  - Page/UI toggles: `home_page_area_enabled`, `shared_pages_enabled`,
    `user_page_shares_enabled`.
- `Settings` values are now type-checked for the typed keys above, so a
  mistyped value is rejected with a clear error instead of being silently
  ignored by LocalAI.
- `Agent` managed resources accept `spec.forProvider.owner` and report
  `status.atProvider.owner`. When set, the provider sends `user_id` to LocalAI
  so an administrator can manage another user's agents.

## [0.13.1] - 2026-11-22

### Fixed

- `Project` managed resource: `Observe` now resolves the project by external-name (LocalAI project ID) when set, falling back to a name-based list lookup for adoption of pre-existing projects. `Create` sets external-name from the created project's ID and adopts an existing project with the same name instead of failing when the create call errors.

## [0.13.0] - 2026-11-22

### Fixed

- `Settings` managed resource: reject `auto_upgrade_addons` with a specific error message instead of silently accepting it.
- Remove stale v0.9.0 entries from `go.sum`.

### Changed

- `Project` managed resource: add update, archive, restore and error-case tests.

## [0.12.0] - 2026-11-20

### Added

- `Project` managed resource (`project.localai.m.crossplane.io/v1beta1`) for LocalAI projects that group chats around a folder. Supports create, read, update, delete, archive and restore.

## [0.11.0] - 2026-11-18

### Added

- `acts` on `Trigger`. A scheduled trigger can now manage the action classes
  (`act.files`, `act.addons`, `act.send`, `act.spend`, ...) it is permitted to
  use when no user is present. Unset acts leave LocalAI's current value; an
  explicit empty list clears them. Acts are treated as a set on drift detection.

## [0.10.1] - 2026-11-17

### Fixed

- A Settings resource whose hash was lost after Create no longer loops. Observe reads
  LocalAI when no hash is recorded, and adopts the settings when LocalAI already holds
  them, so the resource becomes Ready instead of posting the settings again each reconcile.

## [0.10.0] - 2026-11-17

### Added

- A Settings resource may set two `chats_*` keys with fixed values:
  `chats_tool_search` accepts `auto`, `on` or `off`, and `chats_localai_admin`
  accepts `false` only, so a resource can close the LocalAI admin tools but never
  open them. Every other `chats_*` key stays rejected.

## [0.9.1] - 2026-11-17

### Fixed

- An Agent whose name already exists in LocalAI, for example one created before
  the external name became the LocalAI ID, is adopted instead of failing with a
  409. Its ID is recorded, and the next reconcile updates it to the spec.

## [0.9.0] - 2026-11-17

### Added

- `Backend` resource for LocalAI backends installed from a gallery. It is named
  by its gallery entry. Creating it installs the backend, and deleting it
  uninstalls it. Models that use the backend cannot run while it is removed.

## [0.8.0] - 2026-11-17

### Added

- `Trigger` resource for LocalAI chat triggers. It manages the name, prompt,
  schedule kind and time, daily cap, agent, model and enabled flag. Only the
  `schedule` kind is managed. Plans, costs and proposals are not managed.

## [0.7.0] - 2026-11-17

### Added

- `spec.forProvider.gallery` on Model installs the model from a LocalAI gallery
  entry (`id`, optional `variant`) instead of importing `config`. The install is
  named after the Model. A failed install is reported and retried on the next
  reconcile. `gallery` and `config` are mutually exclusive.
- `spec.forProvider.enabled` and `spec.forProvider.pinned` on Model. When set,
  the provider keeps the model enabled or disabled, and pinned or unpinned, in
  LocalAI. Unset flags are not managed.
- A Settings resource now reads its managed keys back from LocalAI on each
  observe. A value changed in LocalAI, or a managed key LocalAI no longer
  reports, marks the resource out of date and it is applied again.
- `AgentTask` resource for saved LocalAI agent tasks: the name, description,
  model, agent ID, prompt and enabled flag. Cron, multimedia sources and
  webhooks are not managed. LocalAI rejects cron on a task, and webhook headers
  are hidden on read.

### Fixed

- Register the `Collection` and `AgentTask` API groups in the provider's scheme.
  v0.6.0 added the `Collection` controller and CRD but never called
  `collectionv1beta1.AddToScheme`, so the provider panicked at startup with
  `no kind "Collection" is registered for version
  collection.localai.m.crossplane.io/v1beta1 in scheme` and crash-looped.
  A regression test now asserts that every API type is registered.

## [0.6.0] - 2026-11-15

### Added

- `Collection` resource for LocalAI knowledge-base collections. It keeps the
  URLs listed in `spec.forProvider.sources` followed. Deleting it stops those
  URLs; LocalAI has no endpoint that deletes a collection.

## [0.5.0] - 2026-11-14

### Breaking

- Agents and skills use the chats API (`/api/chats/agents`, `/api/chats/skills`).
  The `/api/agents` endpoints this provider used no longer exist in LocalAI.
- An Agent is identified by its LocalAI ID, recorded as the external name. The
  provider no longer looks an agent up by name.
- Agent fields: `systemPrompt` is now `instructions`; `mcpServers` is a list of
  server names; `collections`, `addons` and `network` are added; `folder` is
  added. `enableKB`, `kbAsTools`, `longTermMemory`, `enableSkills`,
  `allowedTools`, `excludedTools`, `apiKeySecretRef` and the MCP `url` and
  `tokenSecretRef` fields are removed. The chats API has no equivalent for them.
- Skills are identified by `layer` (`personal` or `shared`) and `name`. The
  `layer` field is required.
- Deleting an Agent or Skill deletes the LocalAI object. An object already gone
  is not an error.

## [0.4.0] - 2026-11-14

### Added

- Settings resources apply LocalAI runtime settings through
  `POST /api/settings`. `spec.forProvider.settings` is a JSON object, and only
  allow-listed keys are accepted. The provider records a hash of the applied
  settings and posts them again when they change. Settings changed directly in
  LocalAI are not detected. Deleting the resource leaves LocalAI's settings
  unchanged.

### Removed

- `spec.forProvider.baseURL` on Settings. It was never used. Set the endpoint on
  the ProviderConfig.

### Breaking (Model URLs)

- A Model whose configuration contains an `http` or `https` URL is rejected
  unless the URL's host is listed in the ProviderConfig's
  `spec.allowedModelUpstreams`. The default is an empty list. This covers
  `proxy.upstream_url`, `download_files`, and URI-valued `model` or `mmproj`.
  Add the hosts to the ProviderConfig before those Models are next applied.

### Changed

- The `internal/tracing` package, which nothing imported, is removed. Its
  direct OpenTelemetry dependencies are gone from `go.mod`.
- State metrics are recorded for Agent, Model, Skill and Settings. The
  `--poll-state-metric` flag was parsed, but no resource kinds were listed, so
  nothing was recorded.

## [0.3.1] - 2026-11-13

### Breaking

- Agent, Model, Skill and Settings resolve their ProviderConfig in their own
  namespace. The provider no longer falls back to `crossplane-system`. Create
  a ProviderConfig beside each resource, or set the resource's namespace to
  the ProviderConfig's namespace.
- Secrets referenced by a ProviderConfig (`credentials.secretRef`,
  `rootCACertificateRef`, `clientSecretRef`) must be in the ProviderConfig's
  namespace. An Agent's `apiKeySecretRef` must be in the Agent's namespace.
  Other references are rejected.
- `spec.forProvider.mcpServers[].token` is no longer accepted. An Agent that
  sets it fails to connect. Move the value into a Secret in the Agent's
  namespace and set `tokenSecretRef` instead.

### Changed

- The ProviderConfig controller makes an authenticated request to LocalAI
  (`/v1/models`) and reports Ready only if it succeeds. Previously it reported
  Ready unconditionally. Resources wait for Ready before connecting, so a wrong
  or revoked API key now blocks them with a visible condition.
- Agents record the name and `resourceVersion` of each Secret their API key and
  MCP tokens come from, in `status.atProvider.secretVersions`. Rotating a
  referenced Secret updates the agent. The status holds no secret values.
  MCP token values are no longer compared with LocalAI.

- Agents, Models and Skills record `status.atProvider.ownership`. An object
  that was already in LocalAI when the resource first observed it is adopted,
  and deleting the resource leaves it in place. Objects created by the provider
  are deleted as before. Resources from before this change keep their current
  delete behaviour.

### Fixed

- A Model whose import is still queued in LocalAI is no longer re-posted on
  every poll. The job ID is kept in `status.atProvider.pendingImportUUID` and
  the import is resubmitted after 10 minutes if the model has not appeared.
- Go moves to 1.27.4, which fixes GO-2026-6859 (HTTP/1 server crash via a
  `MaxBytesReader` header race in `net/http`). The govulncheck step had been
  silently failing to run, so the finding went unreported. It now runs the
  installed scanner directly.
- Auto-merge for Dependabot PRs no longer treats a missing or unfinished
  required check as passed.
- govulncheck in CI and the security workflow fails when the scanner itself
  errors, instead of reporting "No vulnerabilities found".
- The auto-merge notification step passes PR title and labels through
  environment variables rather than interpolating them into the script.

## [0.2.2] - 2026-11-08

### Fixed

- The Model controller's raw HTTP calls (`/models/import`, `/models/delete`)
  now use the ProviderConfig's `rootCACertificateRef` and OAuth2 settings
  instead of `http.DefaultClient`, which ignored both.

## [0.2.0] - 2026-11-07

### Added

- The Model controller manages models: `Create`/`Update` write the
  configuration through `POST /models/import` (re-importing overwrites) and
  `Delete` posts to `/models/delete/{name}`. The new
  `spec.forProvider.config` field carries the full model configuration as
  YAML; drift is detected by comparing the sha256 recorded in
  `status.atProvider.configHash`, since LocalAI has no endpoint that returns
  a model's stored configuration. Requires `localai-client` v0.1.5.

### Breaking

- Agent, Model, Settings and Skill are now namespaced and served from
  `<kind>.localai.m.crossplane.io/v1beta1`. They were cluster-scoped under
  `*.localai.crossplane.io/v1alpha1`. ProviderConfig moved to
  `localai.m.crossplane.io/v1beta1`. Orphan existing resources before removing
  the old CRDs; see [docs/migration-namespaced-groups.md](docs/migration-namespaced-groups.md).

## [0.1.16] - 2026-10-26

### Changed

- Move to `github.com/rossigee/crossplane-runtime/v2` v2.5.1, the version
  the rest of the fleet is standardising on. It brings
  `sigs.k8s.io/controller-runtime` v0.25.1 and `k8s.io` v0.37.0 with it.
- The CRDs are regenerated with controller-gen v0.22.0; only the
  `controller-gen.kubebuilder.io/version` annotation changes.

## [0.1.15] - 2026-10-26

### Changed

- Require `github.com/rossigee/localai-client` v0.1.2, which uses
  `golang.org/x/oauth2` v0.37.0 instead of v0.36.0.
- The `build` submodule moves to the head of `rossigee/build@rossigee-lint-fixes`
  (8b2ef29), which reports the advisories govulncheck found instead of only
  a count.

## [0.1.14] - 2026-10-26

### Fixed

- Build and scan with Go 1.27.3. Go 1.27.1's standard library has twelve
  known advisories (`crypto/x509` GO-2026-6809, `net/http`, `net/http/internal/http2`,
  `net/textproto`, `crypto/tls`, `html/template`) and Go 1.27.2 still carries
  GO-2026-6809. They are what made the `check-diff` job fail on every commit,
  including the ones that never touched this code. `go.mod` requires 1.27.3
  as well, so the provider binary is always linked against a patched standard
  library.
- `securego/gosec@master` and `trufflesecurity/trufflehog@main` are pinned to
  v2.30.0 and v3.99.7. Branch references make a build change without a
  commit and leave the version that ran unrecorded.

### Changed

- Require `github.com/rossigee/localai-client` v0.1.1, which requires Go
  1.27.3, uses `golang.org/x/oauth2` v0.36.0 instead of v0.24.0, and carries
  its own CI and tests.
- The `reviewable` target prints the advisories govulncheck found instead of
  only a count, and the `check-diff` job dumps the findings when it fails.
- The Makefile's `GO_REQUIRED_VERSION` moves to 1.27.3, which is the version
  the crossplane-providers audit expects.

## [0.1.13] - 2026-10-25

### Fixed

- `golang.org/x/net` v0.58.0 -> v0.60.0, which fixes the HTTP/2 framing and
  memory exhaustion advisories govulncheck reports against the version
  pulled in by controller-runtime and the OpenTelemetry exporter
  (GO-2026-6610, GO-2026-6603 and related). The matching `golang.org/x/mod`,
  `x/sync`, `x/sys`, `x/term` and `x/text` versions moved with it.

### Changed

- `gofmt` the three files the linter rejected: import ordering in
  `internal/clients/localai.go` and `internal/controller/settings/settings.go`
  and the field alignment in `internal/controller/agent/agent.go`. Whitespace
  only.

## [0.1.12] - 2026-10-25

Repository cleanup. No API changes and no change in behaviour on the cluster.

### Removed

- Dead Keycloak client code carried over from the provider this repository was
  scaffolded from: `internal/clients/{keycloak,connector,config,singleton}.go`,
  the unregistered `deletecomplete` and `mappingreconcile` controllers, and the
  `github.com/rossigee/provider-keycloak` module dependency.
- Keycloak documentation, examples and changelog, which described a different
  provider.

### Changed

- Depend on `github.com/rossigee/localai-client` v0.1.0 instead of a `replace`
  directive pointing at a local path, so the repository builds anywhere.
- `VERSION` reflects the released images instead of the scaffold's `v0.21.0`.
- README documents the LocalAI resources, credential shape and agent
  behaviour.

## [0.1.11] and earlier

Pre-release builds of the provider: agent, skill, model and settings
controllers; API-key credentials; private CA support; config-endpoint reads and
whole-agent drift comparison. Only v0.1.12 and later are supported.
