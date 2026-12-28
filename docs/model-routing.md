# Farol provider and model identity

Status: accepted naming and extension contract. Farol serves no model to Codex: the
switched-off Responses endpoint, its Codex configuration and its host check were
removed on 25 December 2026. What is kept of them is the removal of a managed block
that an earlier version wrote into a Codex configuration (`model.rollback`). The
default-resolution policy below is a requirement for a future route, not a claim.

## Wire identity, not development generation

Codex configuration has independent provider and model fields:

```toml
model_provider = "farol"
model = "chatgpt"
```

App Server uses the equivalent `modelProvider: "farol"` and `model: "chatgpt"`.
The provider table is `model_providers.farol`.

`farol/chatgpt` is a derived display name (`provider/model`), never the wire model.
A slash is not interpreted as an instruction to switch providers. Supplying
`model: "farol/chatgpt"`, the former `legacy-route/chatgpt`, or an unregistered model
is a refusal before a model operation, not an alias
rewrite. Whitespace, case and punctuation are not silently normalized.

The engine checks the provider and the model name of every selection. The rule and its catalogue of one
live in `apps/engine/modules/chat/domain/selection/selection.go`. A model catalogue label is not proof of the upstream execution model.

The catalogue holds only `chatgpt`. No DeepSeek, Kimi,
version pin or additional effort is enabled merely by adding syntax for a name.

## Codex Responses contract observer

`tests/e2e/codex-responses-contract.e2e.mjs` is an explicit macOS compatibility
observer, outside the ordinary suite. It requires an exact binary digest,
expected version and caller-selected source commit. A fresh credential-free
`CODEX_HOME`, allowlisted environment and deny-default Seatbelt profile separate
its synthetic loopback peer from owner state and public networking. It measures
allowed loopback access and denied external/owner-tree access before starting the
selected client. It retains bounded original-child receipts and never retries a
failed phase. The existing child supervisor's nine tests cover ordinary close,
one requested stop and bounded unknown cleanup.

The October 5 observation verified the selected `codex-cli 0.160.0` binary and
those containment probes, but stopped before any Responses request because the
confined client could not synchronize managed preferences. The last report is
`_output/evidence/codex-responses-contract-5674023c-6bc9-4ad1-a02c-468ccf23aa9a.json`.
All original children exited normally and all synthetic roots were retained.
This is a blocked consumer qualification, not a request-shape fixture, successful
two-turn client journey, live-provider result or business ACK. Earlier local
profile syntax/path failures keep their original receipts. Managed requirements
and preference checks were not disabled to obtain a passing observation.

## Default aliases and explicit pins

`chatgpt` is a **floating default alias**, not a fixed version pin. It requests the
latest qualified default supported by the ChatGPT adapter and available to the
current account for the requested capabilities. "Latest" must not be computed by
lexically sorting labels, guessed from an API catalogue, or inferred from whatever
happens to be selected in an unrelated browser conversation.

A future explicit pin has an independently registered provider-local name, such as
`chatgpt-gpt-5.5`. This is a naming example, not an availability assertion. A pin's
meaning does not drift when a newer model ships. If its required selection is no
longer available, return a specific unavailable result; do not substitute the
default or another provider. Adding a pin must not rename or change the semantics
of the existing `chatgpt` alias.

The same rule can be used by a future upstream: `deepseek` for its qualified default
and `deepseek-<explicit-target>` for a pin. These are extension examples, not
implemented integrations. Register each complete ID explicitly. Never select an
adapter by splitting the ID at the first hyphen or using `startsWith("chatgpt")`:
that would silently turn a misspelled pin into the default route.

Provider-local IDs use lowercase ASCII letters/digits with dot or hyphen separators,
start with a letter and are bounded to 128 characters. A syntactically valid name
is not necessarily available. The exact catalogue, not the name grammar, decides
availability. An adapter must separately prove its transport, tool, context,
streaming and cancellation capabilities before its entries can be offered.

## Resolution lifetime

Resolve a floating alias for a new logical task, not on every network round trip.
Record requested alias, resolution policy/revision, the independently observed
upstream model and supported effort, account/profile identity without credentials,
and the task/conversation/build binding. Unknown observations stay unknown.

Before Send, the supported public controls must prove that the requested selection
is effective in the same document. The existing pure model-observation validator
is not itself that browser proof. Navigation, same-URL reload or a changed selection
invalidates old observations. Capture/validation and the actual send require the
existing atomic submission boundary; a previous successful check is not a reusable
permission to send after another asynchronous operation.

A continuing task keeps its resolved selection through tool rounds, recovery and
compaction. Upgrading the default alias affects new tasks. Changing an active task's
upstream model is an explicit transition, not an incidental effect of a catalogue
refresh. A provider retiring the bound model may make continuation unavailable; do
not pretend a stable ID can guarantee upstream availability.

A default child inherits the parent's virtual route **and resolved selection**.
Codex's inheritance of the provider-local alias alone does not prove that two
separate ChatGPT conversations selected the same upstream model. Farol must carry
and verify the resolved binding when it creates the child's conversation. It may
narrow the child's permissions, but naming or model selection never widens them.

This naming migration implements the permanent wire identity and exact alias
catalogue. Persistent resolution at this lifetime and public-control selection are
still part of model/Send integration; do not enable a green live-model badge from
this document or the catalogue's `latest-qualified` descriptor.

## Three separate identities

**Transport:** `provider=farol`, `model=chatgpt` identify the host transport and
requested virtual route.

**Execution:** observed upstream model/effort identify what the owning ChatGPT
conversation actually selected.

**Summary:** checkpoint summarizer provenance identifies the engine that produced
a validated continuity summary.

A `chatgpt` route is not an observed GPT version. A selected host effort is not proof
of the browser's effective effort. A Luna-generated summary does not switch the
execution route to Luna and must not claim to be a current-ChatGPT summary.

Keep effort separate from the model ID. Expose only qualified combinations in the
catalogue. Current `low` is the bounded host transport-check capability; it is not a
claim that all ChatGPT effort modes are wired. Names such as Instant or Pro are not
automatically interchangeable with the host's reasoning-effort enum. Capability
mapping belongs to the adapter and requires actual supported selection evidence.

## Compatibility and isolation

The former public pair was `legacy_provider` / `legacy-route/chatgpt`. New tasks use only
`farol` / `chatgpt`. Stored checkpoints and historical receipts keep their original
binding and provenance. Reading old data must not rewrite it or make it count as
proof for the new route. Tests cover both explicit checkpoint replay and markerless
recovery after restart, including the old neutral route with the same `chatgpt`
mode suffix.

A new build cannot silently resume a saved old-route task under the new identity.
Keep the old task inspectable. Never repeat an unknown operation
or replace a child to get past an identity mismatch.

Farol writes no managed block any more. The removal of an existing one preserves
unrelated bytes and foreign `model_providers.farol` entries, and does not restart the
owner's host. Existing shared marker/version formats are not reinterpreted.

Development coexistence is a different concern. The standalone source, Preview/Dev application
IDs, browser partitions, state directories, temporary process names and private
`FAROL_*` environment variables remain isolated from Legacy. Existing MCP
tool names and opaque call/receipt prefixes are not model IDs; their compatibility
is unchanged by this provider migration. A tested product cutover owns their later
migration. The final product brand and all new protocol names are Farol.

## Qualified public code wrapper regression

The candidate message-anchor parser now recognizes only the explicit public
`DIV[data-markdown-copy="code-block"]` shape as a code block. One visible CODE
is projected into the existing fenced-code serialization, preserving newlines,
indentation and fence/language escaping. DIV/SPAN/PRE content containers must
contain no outside prose. A toolbar is a DIV/SPAN containing a direct visible
button, text/SPAN-only labels and no CODE. PRE or generic DIV content cannot be
removed as a label; button evidence stays local to its container. Transient
localized label text never identifies or fingerprints answer content. Hidden/control descendants are not traversed. Unknown elements,
multiple or nested CODE nodes, nested qualified wrappers and visible outside prose
are refused. A not-yet-mounted CODE buffers as pending; an empty CODE is preserved
as an empty fenced block. Shared traversal, depth and character limits still apply.

Synthetic source/reducer fixtures cover toolbar removal after content is committed,
real code mutation refusal, two equal code blocks, two horizontal rules and exact
message IDs through prefix virtualization. Serialized production functions are
exercised in those fixtures. They do not prove native layout, current live ChatGPT
selectors or Model availability. The prepared exact-source hidden Electron fixture
is built with the pinned Node runtime by:

```sh
node tests/e2e/chatgpt-public-source.e2e.mjs --build-only
```

Its `--run-native` lane requires the already established native authority boundary;
build-only never counts as a native PASS.
No account/profile/Send operation or imported upstream bridge is part of this fix.

## Readiness ordering regression

Public readiness is scoped to the exact route surface, URL and document generation.
After an asynchronous public page read, replacement/disposal/navigation invalidates
that answer. An older read cannot replace a newer settled observation or authorize
work while a newer read is pending. A same-document unrecognized probe retains an
already observed sign-in requirement; only a current positive probe clears it.
Navigation does not reuse that sign-in latch. Profile preparation re-observes
the new document; missing or differently scoped readiness is never permission. A cached positive result is usable
only if it belongs to the latest started read, including three-read interleavings;
an intermediate settled success cannot override a newer pending probe. A visible sign-in barrier takes
precedence over a guest composer. These are ephemeral page observations, not
credential/account verification or persistent authentication authority.

Local surface fixtures prove ordered recovery, stale same-URL document refusal and
zero composer/Send effects when an older task readiness read loses to a new sign-in
requirement. Existing admission points also recheck this current public evidence
after asynchronous preparation/intent/app verification: a new negative or pending
read refuses before upload/Send with the proper no-submit classification. This
never rewrites an acknowledgement or makes an unknown submission retryable. The existing closing diagnostics remain a separate pre-close snapshot;
they are not reusable public readiness or Send permission. No automatic retry or
replay is introduced after an unknown submission. Native/account/replacement proof
remains separate and unqualified.
