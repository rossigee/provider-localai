# Provider-localai API coverage

This document maps LocalAI's admin API to the Crossplane resources this provider
manages, and lists which LocalAI `/api/settings` keys the `Settings` managed
resource accepts, blocks, or excludes.

## Resource coverage

| LocalAI API | CRD | Controller | Endpoints covered | Notes |
|-------------|-----|------------|-------------------|-------|
| `/api/chats/agents` | `agents.localai.m.crossplane.io` | `internal/controller/agent` | list, get (raw `GET`), create, update, delete | Skills/collections/MCP servers referenced by name; `spec.forProvider.owner` sends `user_id` for admin impersonation; project membership via raw `/project` |
| `/api/chats/skills` | `skills.localai.m.crossplane.io` | `internal/controller/skill` | get, create, update, delete (project layer via raw path) | No list: a managed skill is addressed by layer and name |
| `/api/collections` + `/sources` | `collections.localai.m.crossplane.io` | `internal/controller/collection` | list collections, create, add/remove sources | |
| `/api/chats/projects` (+ archive/restore) | `projects.localai.m.crossplane.io` | `internal/controller/project` | list, get, create, update, delete, archive, restore | `Archived *bool` |
| `/api/models` (capabilities, enabled, pinned) | `models.localai.m.crossplane.io` | `internal/controller/model` | list, capabilities read, enabled/pinned update | Enabled/pinned via `SetModelEnabled`/`SetModelPinned` |
| `/models/import` + `/models/delete/{name}` | `models.localai.m.crossplane.io` | `internal/controller/model` | create (raw `POST /models/import`), delete (raw `POST /models/delete/{name}`) | Not in localai-client's typed methods; `ImportModel`/`DeleteModel` unused |
| `/models/apply` + `/models/jobs/` | `models.localai.m.crossplane.io` | `internal/controller/model` | gallery install via `spec.gallery` | `PendingImportUUID` tracked |
| `/api/agent/tasks` | `agenttasks.localai.m.crossplane.io` | `internal/controller/agenttask` | get, create, update, delete | No list: a managed task is addressed by ID |
| `/api/chats/triggers` | `triggers.localai.m.crossplane.io` | `internal/controller/trigger` | get, create, update, delete (raw HTTP) | No list. `acts` and `source_chat_id` are not in localai-client, so the controller sends them itself |
| `/api/backends` + install/delete/jobs | `backends.localai.m.crossplane.io` | `internal/controller/backend` | list, install, delete, job status | `PendingJobID` tracked |
| `/api/settings` | `settings.localai.m.crossplane.io` | `internal/controller/settings` | GET + POST (allow-listed keys only) | See settings coverage below |
| `/api/branding/asset/{kind}` | `brandingassets.brandingasset.localai.m.crossplane.io` | `internal/controller/brandingasset` | upload, delete, read (`GET /branding/asset/{kind}`) | One image per resource, from a ConfigMap. The uploaded file name is read from `GET /api/settings` |
| `/api/chats/connectors` (kind `mail`) | `mailconnections.localai.m.crossplane.io` | `internal/controller/mailconnection` | get, create, update, delete, test (`POST .../test`) | Tool-only binding: `enabled` and `accept_any` are never sent. Duplicate names are adopted by lookup |
| `/api/chats/connectors` (kind `kubernetes`) | `kubernetesconnections.localai.m.crossplane.io` | `internal/controller/kubernetesconnection` | get, create, update, delete, test (`POST .../test`) | `resources` names `<server>#context=<name>`. Duplicate names are adopted by lookup |
| `/api/chats/wellknown/setups` | `chatsetups.chatsetup.localai.m.crossplane.io` | `internal/controller/chatsetup` | GET + PUT (one named setup) | `spec.forProvider.owner` sends `user_id` for admin impersonation; other setups in the file are preserved |
| Provider endpoint/key/CA | `providerconfigs.localai.m.crossplane.io` | `internal/controller/providerconfig` | — | Connection credentials |

The pinned [`github.com/rossigee/localai-client`](https://github.com/rossigee/localai-client) is v0.11.3, the latest release. It exports 43 methods: 34 are called directly by a controller, and 9 are either served by raw HTTP or not used (see *Client methods not used directly* below). `Agent` and `Project` resources can set `spec.forProvider.owner` to send `user_id` to LocalAI when an administrator manages another user's objects.

## Settings coverage — `POST /api/settings` allow-list

`Settings` writes are allow-list driven: any key not listed below is rejected with
`settings value not allowed`. LocalAI merges the given keys into its saved
settings, so unset keys are left unchanged.

### Allowed without type validation (`allowedKeys`)

These keys accept whatever JSON type the user writes (LocalAI is tolerant of
e.g. numeric strings there):

- `watchdog_enabled`, `watchdog_idle_enabled`, `watchdog_busy_enabled`
- `watchdog_idle_timeout`, `watchdog_busy_timeout`
- `max_active_backends`
- `force_eviction_when_busy`
- `lru_eviction_max_retries`, `lru_eviction_retry_interval`
- `vram_budget`, `vram_persistent_cache`
- `threads`, `context_size`
- `f16`
- `artifact_download_concurrency`
- `max_concurrent_backend_operations`, `max_concurrent_model_operations`
- `debug`

### Typed settings (validated)

| Key | Type | Constraint |
|-----|------|------------|
| `size_aware_eviction` | boolean | must be JSON `true`/`false` |
| `memory_reclaimer_enabled` | boolean | must be JSON `true`/`false` |
| `distributed_disk_headroom_check` | boolean | must be JSON `true`/`false` |
| `home_page_area_enabled` | boolean | must be JSON `true`/`false` |
| `shared_pages_enabled` | boolean | must be JSON `true`/`false` |
| `user_page_shares_enabled` | boolean | must be JSON `true`/`false` |
| `mcp_connectors_allow_private` | boolean | must be JSON `true`/`false`; deliberate opt-in so chat MCP connectors can reach private/internal addresses (defaults false in LocalAI — pair with network policies) |
| `memory_reclaimer_threshold` | number | 0.0–1.0 fraction |
| `tracing_max_items` | integer | non-negative |
| `tracing_max_body_bytes` | integer | non-negative |
| `watchdog_interval` | duration string | non-negative Go duration, e.g. `30s`, `0` |
| `open_responses_store_ttl` | duration string | non-negative Go duration, e.g. `1h`, `0` |

### Chats keys (tool gating, kept out of `allowedKeys`)

| Key | Accepted values |
|-----|-----------------|
| `chats_tool_search` | `auto`, `on`, `off` |
| `chats_localai_admin` | `false` only (can close admin tools, never open them) |

Every other `chats_*` key is rejected.

### Branding keys (instance name, tagline, logo/favicon)

| Key | Kind | Validation |
|-----|------|------------|
| `instance_name` | text | string, ≤256 chars, no control characters |
| `instance_tagline` | text | string, ≤256 chars, no control characters |
| `logo_file` | filename | plain basename (no `/`, `\`, `.`, `..`), ≤128 chars. LocalAI ignores it here: use a `BrandingAsset` |
| `logo_horizontal_file` | filename | same as `logo_file` |
| `favicon_file` | filename | same as `logo_file` |

### Blocked keys (rejected with a specific message)

| Key | Reason |
|-----|--------|
| `auto_upgrade_addons` | set on the add-on owner, not through `/api/settings` |

### Excluded keys (not allow-listed, rejected generically)

These LocalAI settings keys exist but are intentionally **not** exposed because
they control credentials, reach remote hosts, or gate tools:

- `api_keys`, `csrf`, `cors`, `cors_allow_origins` — authentication / cross-origin access
- `galleries`, `autoload_*` — make LocalAI fetch remote content
- `p2p_*`, `federated` — open a network
- `chats_*` (other than the two above), `client_jobs_allow_all_tools` — enable tools

If you need one of these exposed, file an issue and the maintainer can add it to
the allow-list with an appropriate validator after a security review.

## What counts as "coverage complete"

A LocalAI resource is considered covered when it has:
1. a CRD under `package/crds/`,
2. a controller under `internal/controller/<resource>/` with Create/Observe/Update/Delete,
3. registration in `apis/apis.go` (`AddToScheme`),
4. generation verified by `make generate` (CI `check-diff` job).

All managed resources above (including `MailConnection` and
`KubernetesConnection`) satisfy (1)–(4). The only surface that is intentionally
partial is `Settings` /api/settings keys, as documented above.

## Client methods not used directly

Of the 43 exported methods in localai-client v0.11.3, these 9 are not called
as typed client methods by any controller:

| Method(s) | Where the provider reaches the endpoint | Reason |
|-----------|------------------------------------------|--------|
| `CreateTrigger`, `GetTrigger`, `UpdateTrigger`, `DeleteTrigger` | Raw HTTP in `internal/controller/trigger` | The library's trigger type lacks `acts` and `source_chat_id` |
| `ImportModel`, `DeleteModel` | Raw HTTP in `internal/controller/model` (`/models/import`, `/models/delete/{name}`) | Model controller builds its own request bodies and job handling |
| `GetAgent` | Raw HTTP `GET` in `internal/controller/agent` (`agent.go:101`) | Agent observe reads the agent through the raw client |
| `ListSkills` | Not used | A managed skill is addressed by layer and name; no list operation is needed |
| `Ping` | Not used | The ProviderConfig controller does not probe LocalAI |

`ListSkills` and `Ping` are deliberately not wired into any CRD. Recommended
resolution, recorded here: keep both unwired. A skill list has no managed-resource
meaning, and a connectivity probe would change the ProviderConfig status contract.
Revisit only if a managed resource needs either one.

## Known gaps

- **Integration target (`make test-integration`) is not passing.** The script
  creates a kind cluster and installs the provider package, but the Provider
  never becomes healthy. Crossplane 2.5 resolves the package reference against a
  registry before it reads the local package cache, so `packagePullPolicy: Never`
  does not avoid the lookup. The fix needs a registry the cluster can pull from.
  Deferred by decision.
- **Unit coverage is partial.** `internal/controller/providerconfig` is at about
  61% and `cmd/provider` at about 52%. The uncovered code is `Reconcile` branches
  and `main()` wiring, which need a live manager to exercise.
