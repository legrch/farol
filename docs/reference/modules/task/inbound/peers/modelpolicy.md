# Configured Task model policy

The selected desktop Task setup path resolves configured harness, model alias,
runtime model and effective effort through `app/services/policy`. The Go
owner also computes the unchanged `farol-task-policy/1` semantic SHA-256. The
compiled supported-harness list comes from trusted boot, never from a request.
There is no account, permission, entitlement or runtime catalogue inference.

The published `inbound/peers/policy` boundary maps independent DTOs to that
application service. Trusted boot composes the deterministic JSON decoder and
SHA-256 adapter and registers the read-only `task.model.resolve` method. This
pure method is available without opening a native Task/profile/provider owner;
normal Task lifecycle and MCP tools remain disabled/unregistered separately.

The request carries the exact settings revision, configured policy and requested
selection. Missing/null policy, invalid policy, invalid request, missing harness,
unsupported harness and missing model keep their existing resolution order.
Missing effort uses the configured default only; a model catalogue cannot supply
another default. The output carries a binding only for `ready`. Alias/harness
ordering does not change identity; changes to any configured model do.

Raw policy is bounded to 1 MiB and selection to 4096 bytes. The desktop method
carries both compacted, so padding does not count there; the enclosing existing
desktop frame limit also applies. JSON rejects unknown
or duplicate keys, malformed UTF-8, unpaired surrogate escapes, explicit null
optionals and invalid value types. Names, models, efforts and counts retain the
existing ASCII rules. These raw-input restrictions are stronger than accepting
an already parsed JavaScript object; there is no Unicode replacement or fallback.

TypeScript retains Electron/pipe adapters and response-shape and correlation
checks. Setup resolves once before native observation; the settings writer
resolves again when it saves the selected route, over the revision the desktop
names. Each read is one original request; an unavailable, lost, crossed or stale
reply refuses without a TS resolver or retry. No await may move an old binding
onto a newer revision.

`apps/engine/modules/task/inbound/rpc/policy` serves `task.model.resolve` and the read-only
`task.models.describe` over the contract `api/proto/task/v1/policy.proto`, mapping
each request and its closed outcomes; `boot` only composes the service and
registers them.
`task.models.describe` has had no caller since the desktop command
`host.refresh-codex-task-models` was removed on 2026-12-25; the schema still holds
it. The same policy capability validates the complete saved configuration, and the
service compares configured choices with the separately observed catalogue. It preserves
configured insertion order, the first matching runtime model, hidden-model
observations, optional defaults, and the existing yes/no/unknown and nullable
effort-availability results. An unavailable catalogue cannot supply another default
or grant account authority.

The catalogue JSON is bounded to 1 MiB, with the enclosing desktop frame limit
also applying to the combined request. Its closed shapes retain the existing
UTF-16 string limits, safe integer observation time, model and effort limits,
and optional-field rules. Duplicate keys, malformed Unicode and trailing values
refuse.

The old TS resolver remains as the oracle of the tests alone
(`tests/fixtures/owner-task-model.ts`). The normal desktop setup and save select
their Go owner. The
[current-settings comparison](currentsettings.md) separately reuses full policy
identity. Chat identity projections still require their own Go cutover. These
capabilities do not activate Task creation, message, continuation or cancellation.

Portable tests cover exact Go/TS policy vectors and a real inherited-pipe Go
process, response correlation, revision loss, settings-writer exclusion and
absence of fallback. Those tests do not qualify packaged/installed Task setup,
native account/host authority or actual provider operations.

## The model in force for an agent

`Effective` of `app/capabilities/policy` takes the saved policy and the runtime's model list. A saved
policy decides as the source model resolution does, and an invalid or
unsupported one is refused with `TASK_AGENT_MODEL_UNAVAILABLE`; it never falls
back. Only an absent policy takes the one visible model that the runtime marks as
default, with its default effort, the alias `default` and the SHA-256 of
`farol-task-default-model/1`, the model and the effort, each on a line of its own.
