# App operations log

Future work for 0.4.2: load Activity in bounded pages while preserving global
search, lifecycle pairing and unknown outcomes. The current
snapshot reads retained entries together. Full process auditing is also future
work: present command and output excerpts are filtered, bounded and may be
withheld or unavailable; they are not a complete transcript.

The desktop records content-free operation observations in the current profile's
`farol-state/operations/` directory. It never uses a global state directory.
Production, Dev, Owner Preview and disposable test profiles keep their existing
identity isolation. The Go core of the launch is the only reader and writer of
that directory: `apps/engine/modules/computer` holds the rules (`domain/audit`), the files
(`infra/repos/audit`), the use cases (`app/services/audit`) and the pipe methods
(`inbound/rpc/audit`). File names, bytes, modes and limits are those of the earlier
TypeScript writer, so existing history opens and an earlier build reads what the
core writes.

Desktop and the Go MCP process only record. `apps/desktop/operations` says what
happened and sends it: Desktop over its host pipe, the MCP process over its
admitted connector socket. It decides nothing about a row. A launch without a
core, or without a state directory, records nothing.

| Method                      | What it does                                                                                                                        |
| --------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| `operation.log.append`      | Makes a row of each of at most 64 events and stores it. Each is answered `kept`, `refused` (no row can be made of it) or `unknown`. |
| `operation.log.labels`      | Takes the owner's workspace names, or returns the current ones.                                                                     |
| `operation.log.snapshot`    | Returns the retained log in pages of at most 256 KiB. Desktop only.                                                                 |
| `operation.log.lookup`      | Returns one retained read diagnostic under the caller's current path authority.                                                     |
| `operation.log.flush`       | Stores a writer's counters; the closing flush also ends the background work of Desktop's core.                                      |
| `operation.log.interrupted` | Writes the notice of a command an earlier run left under way, once (Desktop only).                                                  |

## Rules the core applies to a row

An event carries the metadata of one operation (source, kind, target without its
workspace, request ID, diagnostic), its time and duration, the sender's
lifecycle ID and phase, the execution references of a command, and exactly one
report of how it went:

| Report     | What the sender gives                                                               |
| ---------- | ----------------------------------------------------------------------------------- |
| `stated`   | An outcome and code the caller itself states; every start is stated `pending`.      |
| `answered` | The closed view of what an action returned or, marked `rejected`, of what it threw. |
| `thrown`   | The action threw before it returned a promise. The exception is not read.           |

The closed view (`operations/answer.ts`) holds only the fields the rules read and
in them only words of the vocabulary; anything else is `?`. Messages, bodies and
names stay in the sender. `domain/audit` reads from a report the outcome and the
code, mints the row ID, resolves the workspace, adds the fields of a command's
row, keeps a diagnostic only for a read's own path refusal and counts a code
outside the vocabulary. The rows it builds are replayed against rows and answers
recorded from the earlier desktop rules (`testdata/desktop-*.json`).

A confirmed start of a command (`computer_shell_start`, `done`) is stored with
its operation reference `accepted`; until then the sender only holds the one it
asked for.

At startup Desktop asks `operation.log.interrupted` when the last run left a
command under way. The core writes the `FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN`
row only when it read the whole log and the row is not in it, under the same
lock as every append, so it is written once for each command. The `id` of the
row is derived from the key of the command's unsettled journal record, so a clock
that was set back neither hides a command nor tells it twice. A row of an earlier
version has a random `id`: it stands for the commands whose record is older. One
row stands for all commands older than the 30 days the log keeps. An append that
is not confirmed is
counted as an unrecorded uncertain entry and is not written again. The request
is repeated only while provably not taken.

## Storage and outcomes

The core appends JSON lines to its own timestamp/UUID segment, rotating at
64 KiB or when the next observation belongs to a different UTC calendar day,
including when the clock moves backwards. The directory is mode 0700; regular
single-link files are mode 0600 and opened without following symlinks. A segment
whose last record was torn gets a newline before the next one. An append is
written and synchronized before it is answered.

An unterminated last line is an append in flight only while its segment was
written within the last minute. After that a crash tore it: it counts in
`corruptLines` and no longer marks the read incomplete. An end is written after
its start, so a damaged line can hold the end only of a start written before it.
The core records no terminal and observes no process for such a start; starts
written after the last damaged line keep both.

Recording is observability: `begin`, its completion callback and `record`
validate bounded metadata, enqueue, and return without waiting. One batch is in
flight at a time, in the order of recording, and a batch with its frame stays
under 32 KiB, so that writing one does not make another request see
backpressure. A workspace name change is sent between the events recorded
before and after it. At most 64 changes wait. Equal neighbours are one change
and a change no waiting event depends on goes first. Where one with events must
go, they are stored as `[unknown workspace]` and counted as rejected metadata;
no entry is ever named by a change it did not follow.

The core answers a log call within ten seconds. Work that takes longer is
answered `unknown` with `OPERATION_LOG_STALLED`; while it lasts later calls are
not run and are answered `unavailable`/`handler_backpressure`, which a writer
keeps and asks again. A name change stays queued until the core accepts it, and
no event recorded after it is sent before it. A write goes on, holding the log. A lookup or snapshot is
cancelled when its answer is given up or its caller leaves, and a lookup begins
no further authorization. Closing the core refuses new calls and waits, at most
half a second, for the work under way before it releases what that work uses. A
stalled log so never ends a pipe, and it does not hold up the close of the core.

One batch has one counter. A writer that was answered `OPERATION_LOG_STALLED`
counts the batch itself, so the core leaves what that batch could not record out
of its own counters and keeps only the codes it has no place for. The core asks
this after the batch's writes, under the lock of the log. If such a batch is
stored after all, the writer's count stays: the log then says that rows are
missing when none are.

Retention runs with an append and at least once a day.
Age retention deletes a complete segment only when its newest valid record is
strictly older than 30 days. Segment creation names never decide record age or
visibility. Each segment has a private `.jsonl.index.json` sidecar containing
minimum/maximum valid record times and raw nonempty record count. The core keeps
the index in memory and makes the sidecar equal to it, rebuilding a missing,
corrupt or stale one atomically. A retention pass opens a segment and its sidecar
again only when a stat finds either no longer as it was last judged: private and
single-linked, of the same size and modification time, the sidecar also the same
file. What the core appends itself it counts as it writes. An unreadable or oversized
segment and one without valid record times cannot establish age expiry. Readers
filter individual valid records against the 30-day cutoff, including in legacy
segments spanning that cutoff; a record exactly at the cutoff stays visible.
Future records do not advance the cutoff, and backwards clocks do not lower a
segment's maximum record time. A temporary file that a crash left in the middle
of a replacement is deleted once it is a day old.

The independent 8 MiB (including indexes) and 20,000 raw-record caps still delete
whole segments, ordered by newest record time rather than creation name.
Segments with no readable record come last in that order, so they go before
readable history and never push any of it out. A segment too large to read counts
its real bytes and no records. An earlier TypeScript writer counted it as a full
log and deleted every readable segment while it stayed; the core does not. A
segment already at its size when the next record arrives is left, and a new one
is begun. A segment that only fails to read is not such a segment: that retention
pass deletes nothing and the next one reads it again. A segment that is not
private is left where it is, and a sidecar that cannot be written, as on a full
disk, is reported after the pass: neither stops the deletion of other segments.
Whole-segment deletion can retain fewer than the maximum. Readers skip
and count invalid lines, unsafe files and oversized segments. Logging failures
are counted and shown once as aggregate diagnostics in Activity and support export,
without changing the original operation's result. No raw filesystem error text is
recorded. Per-writer private diagnostic sidecars expose MCP-process counts after
a successful write, survive restart, and have a separate 64 KiB/30-day bound. If
the disk cannot store even diagnostics, counts remain in that process's memory.
The core's own counts stay owed: every later append and turn of the background
work tries again, and a flush confirms nothing while they are owed. No logger can
promise durable evidence on an unavailable disk.

The closed schema stores time, source, operation kind, workspace label, opaque workspace identity, relative
path, closed command category, outcome, closed code and duration. The optional lifecycle
field contains only a UUID and started/observed phase. The names-only workspace
label index is atomically replaced in the same private directory; it grants no
access. Command categories are `git` and `other`, never arbitrary executable names; search patterns, file contents, prompts,
replies, credentials and raw exception text are never projected.

Shell read/cancel observations inherit the dispatched start's workspace, relative
directory and command category by original operation ID, checking the returned
handle when available. This server-local metadata cache keeps at most 1,024
starts, excludes proven refusals and never relabels a retained ID. For an unknown, evicted or
previous-connection start, the target contains only the fixed `handle: "unrecognized"` marker and
`start: "unknown"`; the supplied handle is never recorded; Activity displays that limitation. This lookup grants no
execution authority and never reads command arguments, stdin or output.

The recorder observes admission without granting it. Promise-based desktop
observers enqueue their start event first, invoke the action inside a guarded
region, attach isolated settlement callbacks and return the exact original promise.
A synchronous throw is reported as `thrown`, which the core records as `unknown` /
`OPERATION_SYNC_THROW`, and the exact original exception is rethrown
synchronously. A rejection that says nothing of how it ended is recorded
`unknown` / `OPERATION_OUTCOME_UNKNOWN`. They add no await or result
transformation to health checks, Stop or Quit. The MCP tool adapter enqueues its
start at the existing handler boundary. A flushed unmatched start remains pending
across restart. Its separately appended observation supplies the actual result;
the raw start line is never edited. Activity folds only such matched start
markers. Explicit unknown and pending results remain immutable, including after a
later independent read-back. A helper ACK is pending, not proof that an update was
installed. No logger invokes retries or reconciliation.

## Closed vocabulary and field provenance (B9)

`apps/desktop/ipc/operations/outcomes.ts` owns one explicit mapping from
codes and outcome kinds to `done`, `refused`, `failed`, `unknown` or `pending`.
`codes.ts` derives the recording vocabulary from that mapping:
`mappedOperationCodes`, the explicit `providerOperationCodes`, and
`provider_error`. Provider codes are limited to `server_error`,
`rate_limit_exceeded`, `invalid_api_key`, `insufficient_quota`,
`invalid_request_error`, `context_length_exceeded`, and
`content_policy_violation`. An unlisted result code or outcome kind becomes
`unknown` / `OPERATION_CODE_UNMAPPED`; a raw code a caller states outside the
vocabulary is stored as `provider_error`. The core counts each such row in the
durable `unmappedCodes` diagnostic shown in Activity and support export; no raw
value is retained or leaves the sender. Absence remains null. New Farol
classifications require an explicit source change before their detail is
recordable. A regex, uppercase spelling, HTTP status suffix, provider failed-frame
code, or handler refusal reason never extends the set.

The core reads string errors, structured error kinds/codes, Go outcome and phase
fields, configuration evidence/connector receipts and MCP data
(`domain/audit/outcome.go`). Unknown or unconfirmed evidence dominates every
contradictory terminal assertion, including `ok: true`, explicit failure/refusal
and HTTP errors. Pending evidence stays pending; `ok: false` alone supplies no
refusal proof. A code that says unknown or pending outweighs a stated outcome.
`CHATGPT_CONVERSATION_UNCONFIRMED` therefore remains unknown.

`tests/unit/operations-outcome-inventory.ts` discovers TS contract/producer code
literals and closed result discriminants, plus Go code/outcome constants in the
observed owners. The inventory deliberately includes a conservative superset for
open string contracts. The exhaustiveness test fails with source paths for every
unmapped value and rejects duplicate mapping entries; it does not compare the
mapping against another copied list of contract codes. Shape, precedence, redaction
and persistence fixtures are source tests, not native or live-provider acceptance.

`createTotalOperationsRecorder` validates metadata before calling any sink, including
`begin`, `record`, finish handles and workspace labels. The strict store/read/export
schemas independently reject records outside the vocabulary. Existing invalid disk
lines are counted as corruption and excluded from snapshots/export; they are not
rewritten or replayed. The core validates the same closed schema before it stores
a row, with the lists generated from the TypeScript mapping into
`domain/audit/inventory.go` by `tooling/generate-operation-vocabulary.mjs`.
Action results remain unchanged outside the diagnostic projection.

A code that an earlier build recorded and the vocabulary has since lost is not an
invalid line. The core reads it as `OPERATION_CODE_UNMAPPED` and keeps the
recorded outcome; `domain/audit/retired.go` holds those codes, and a code taken
out of the vocabulary is added there. No new row takes one.

| Stored field                            | Origin and recording rule                                                                                                                                                                                                          |
| --------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `source`                                | Farol adapter selection; exact `ChatGPT`, `Setup`, `You`, `Updater`, `Codex` enum.                                                                                                                                                 |
| `kind`                                  | Static Farol operation names and validated command discriminants; exact `operationKinds` enum. Arbitrary strings are rejected, including regex-shaped names.                                                                       |
| `target.workspace`                      | Exact caller ID resolved to the owner-configured label at observation time; otherwise `[unknown workspace]`. Labels retain existing bounded owner-text normalization.                                                              |
| `target.workspaceIdentity`              | Lowercase 64-character SHA-256 of the exact configured workspace ID, computed only after exact caller-ID resolution. Caller-supplied identity fields are ignored. It grants no authority.                                          |
| `target.relativePath`                   | Selected relative-path/directory metadata only after workspace resolution; existing bounded normalization removes control/format characters and rejects absolute paths, empty segments, traversal and backslashes. `.` is allowed. |
| `target.command`                        | MCP's selected executable word or Farol's fixed Git action, reduced at the recorder boundary to `git` or `other`; no arbitrary tool-argument word survives.                                                                        |
| `target.handle`, `target.start`         | Unmatched process arguments have no trusted start metadata; fixed `unrecognized` and `unknown` only. Matched starts retain their validated target; raw handles are never persisted.                                                |
| `outcome`, `code`                       | The core's closed outcome rules and the single closed code set above. Provider, ChatGPT, process, tool and network text cannot add a value.                                                                                        |
| `id`, `lifecycle.id`, `lifecycle.phase` | Row UUID minted by the core; lifecycle UUID minted by the store and exact `started`/`observed` phase. Adapter metadata cannot supply or override them.                                                                             |
| `at`, `durationMs`                      | Farol wall/monotonic clocks; finite, nonnegative safe integers. Duration is rounded locally; invalid numeric values are rejected.                                                                                                  |
| Workspace label index                   | Only `workspaceId`/`label` selected from owner configuration; same name bounds, at most 128 pairs. Other configuration fields never reach the sink. Disk label values are validated again before substitution.                     |
| Diagnostic/index counters               | Local increments or counts of validated/read records; nonnegative safe integers at the snapshot/export boundary. No external text or error message is retained.                                                                    |

Workspace names and relative paths are the explicit owner-metadata exception, not
code or kind vocabularies. International names and normal relative filenames remain
visible. Raw file/process/network contents, command arguments, search text, prompts,
answers and exception messages have no log field. Unknown target/metadata keys are
rejected. Failing observation never suppresses work, changes promise identity,
adds an await turn or retries an operation.

## After going back to an earlier release

An update can be rolled back over a log the newer build wrote. The earlier build
reads a row only if it has the row's code, and release 0.5.34 lacks many codes
added since. It starts as usual, and:

- Activity and the support export leave such rows out, and Activity says
  "N unreadable log lines skipped.".
- An operation whose finishing row is skipped keeps its started row and reads as
  still pending.
- While any such line is retained, no terminal fact of a command is recorded
  (the answer is `unavailable`), a read diagnostic cannot be looked up (the view
  is incomplete), and a command left under way is not marked interrupted.

Nothing is rewritten, so the newer build shows the rows again. In the earlier
build a segment ages out thirty days after its newest row that it can read; a
segment with none goes only when the size or row limit reaches it.

## Native process refusal diagnostics

The additive `nativeRefusalReason` field on `farol.operation/2` records a closed
pre-start class for `PROCESS_NATIVE_REFUSED` / `refused`. Old V2 records without
the field remain readable. The field passes through the Computer process service,
independent Go contract, desktop `Outcome`, validated connector bridge and MCP
error to the execution recorder. Activity details and support metadata retain the
same safe class. `retry: never`, the public code, null `startedAt` and absent
execution facts are unchanged; a diagnostic is neither launch evidence nor
permission to retry. Unknown-effect results keep their original classification.

| Value                     | Native origin                                                                                                                                                                         |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `admission_policy`        | Selected invocation validation, context/deadline and final owner checks in `process.go` / `watchdog.go`.                                                                              |
| `confinement_policy`      | Seatbelt selection, compilation, exact environment/profile binding and root/Git policy in `confinement.go`, `scope.go`, `git.go`, `platform.go`.                                      |
| `executable_integrity`    | Descriptor/path, ownership/mode/link count, digest or platform/support image mismatch in `spawn_darwin.go`, `measure_darwin.go`, `platform.go`.                                       |
| `workspace_root_identity` | Approved root descriptor/path/identity measurement in `measure.go` / `platform.go`.                                                                                                   |
| `cwd_fence`               | Cwd containment or anchored cwd measurement in `measure.go` / `platform.go`.                                                                                                          |
| `directory_policy`        | Scratch privacy, protected bundle/state, metadata or scoped-directory measurement in `measure.go`.                                                                                    |
| `filesystem_policy`       | Frozen mount-denial/topology policy mismatch in `mount.go` / `platform.go`. A measured unsupported filesystem still uses its separate existing `PROCESS_FILESYSTEM_UNSUPPORTED` code. |
| `runtime_integrity`       | Installed host-runtime inventory recheck or qualified Git runtime resource/alias measurement in `measure.go`, `platform.go`, `git.go`, `git_darwin.go`.                               |
| `helper_preflight`        | Watchdog socket-pair / connection setup before the helper start attempt in `spawn.go`.                                                                                                |
| `unclassified`            | Missing legacy classification or future/malformed native reason.                                                                                                                      |

The allowlists reject arbitrary native text. Service/contract mappings and incoming
JSON transports normalize unknown reasons to `unclassified`; the recorder and
persisted-record parser independently bound them. No OS message, absolute path,
environment value, argv, errno text or secret is carried. Spawn errors already
classified as outcome unknown remain unknown, so there is no invented known
spawn-errno refusal category. See [the native investigation](../development/native-process-refusals.md)
for the pre-start checks and remaining incident hypothesis.

## Workspace resolution and target inventory (B14)

The core resolves workspaces. Adapter metadata carries the workspace ID, and
the event carries it apart from its target. The core resolves that exact ID against
the owner index before it stores the row, before any normalization. A caller
cannot impersonate an ID by supplying its owner label, a control-character
variant or a truncated prefix. Missing configuration resolves nothing. Unmatched
workspace values become `[unknown workspace]`; relative paths and directories are
absent unless a workspace resolved. Resolved labels and paths keep their existing
per-field normalization. Command names become only `git`/`other`; unknown process
handles become only `unrecognized`/`unknown`. Unknown target keys still fail the
closed schema.

Desktop tells the core the owner's names; a name change cannot retrospectively
resolve an earlier entry. The separate MCP process reads the current names from
the core before serving tools; unanswered leaves its workspace targets unnamed.
The connector socket only reads them: a request that tells names is refused
there and changes nothing. The names grant no access.

Persisted targets contain owner labels and a bounded opaque SHA-256 identity of
exact configured IDs, never raw caller IDs. Reads match that identity against the
current owner index before substituting the current label. A rename of the same
ID retains its relative path. Different IDs with duplicate or reused labels never
inherit one another's paths; a removed identity becomes `[unknown workspace]`
without a relative path or retained identity. Ambiguous duplicate configured IDs
also fail closed. Caller-supplied identity fields cannot override exact adapter-ID
resolution, including at settlement.

The core reapplies identity resolution to every read and says with every answer
under which names it did, as a digest of them. Desktop applies it itself
(`apps/desktop/operations/target.ts`) only to rows answered under other names
than the owner holds now, as when a read stalls after a rename. Names the core
could not save are still the ones it resolves under while it runs. Legacy label-only records cannot establish identity: their
workspace becomes `[unknown workspace]` and their relative path is omitted while
the operation and outcome remain visible. Historical segments are never rewritten.

The support report is built from the same stored lines: the core reads them under
the workspace names of the saved settings, so a line whose identity no saved
workspace proves leaves as `[unknown workspace]` without a path, and unread
settings name nothing. The renderer receives the sanitized store snapshot through
the operations IPC; no renderer label map grants trust.

| Target producer / caller input                                                                                                                                                                                                | Projection and handling                                                                                                                                                                                                                                                                                             |
| ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcp/tools/verification.ts`: `farol_connector_verify`                                                                                                                                                                         | Caller `workspaceId` only; exact-ID resolution or fixed marker. Challenge is excluded.                                                                                                                                                                                                                              |
| Same: `computer_workspace_bootstrap`                                                                                                                                                                                          | Caller `workspaceId`, `relativeDirectory` projected as relative path; directory survives only with resolved workspace.                                                                                                                                                                                              |
| Same: `computer_workspace_list`, `computer_workspace_read`, `computer_workspace_search`                                                                                                                                       | Caller `workspaceId`, `relativePath`; same resolution. Search pattern and returned file/match data are excluded.                                                                                                                                                                                                    |
| Same: `computer_workspace_write`, `computer_workspace_edit`, `computer_mutation_read`                                                                                                                                         | Caller `workspaceId`, `relativePath`; same resolution. Operation IDs, hashes, content and edits are excluded.                                                                                                                                                                                                       |
| Same: `computer_shell_start`                                                                                                                                                                                                  | Caller `workspaceId`, `relativeCwd`, executable word; workspace/directory resolution and closed command category. Arguments/stdin are excluded.                                                                                                                                                                     |
| Same: `computer_shell_read`, `computer_shell_cancel`                                                                                                                                                                          | Original operation ID/handle select server-local start metadata; inherited raw ID is resolved anew at observation. No match yields fixed markers only. Provider-returned handles are used only for matching; never stored.                                                                                          |
| Same: `computer_connection_status`, `farol_connector_verify_catalogue`, `computer_workspace_catalogue`, `codex_selected_thread_read`                                                                                          | Empty targets. Catalogue entries, selected thread/turn IDs and provider text are excluded.                                                                                                                                                                                                                          |
| Same: the `coding_*` tools                                                                                                                                                                                                    | Empty targets. The row keeps the kind and request ID; task, turn and operation IDs, project, message and result are excluded.                                                                                                                                                                                       |
| `operations/configuration.ts`: every `configurationOperation` command                                                                                                                                                         | Only command `workspaceId`, optional `relativePath`, and Farol's fixed Git category/root directory are selected. The recorder resolves the ID; absent/unresolved workspace drops the path. Add labels, filesystem roots, exclusions, executable settings, thread IDs and other configuration payloads are excluded. |
| Same: every `configurationResultTarget` receipt                                                                                                                                                                               | Only receipt `workspaceId`, optional `relativePath`, and Farol's fixed Git category/root directory; the same recorder resolves against the updated owner configuration, including Add. No independent label substitution.                                                                                           |
| `mcp/engine/computer.ts`, `change.ts`, `process.ts`, `selected.ts`, `bridge/computer/verification.ts`                                                                                                                         | Go contract adapters return typed results, not operation targets. The enclosing MCP observer selects the fields above; Go response identifiers cannot add target fields.                                                                                                                                            |
| `browser/chat.ts`: Consult send and turn                                                                                                                                                                                      | Empty targets. Request/provider conversation, thread, turn, response and model-route identifiers are excluded.                                                                                                                                                                                                      |
| `configuration/dispatch.ts`, `task/dispatch.ts`, `connector/{command,supervisor}.ts`, `core/start.ts`: task configuration, Codex chat turns, backend/connector lifecycle, connection health/start/repair/stop, Hub start/stop | Empty targets. IDs and lifecycle/provider payloads are excluded; source/kind remain the closed vocabulary.                                                                                                                                                                                                          |
| `operations/updater.ts`: recovery/check/download/apply/apply-on-quit/restore/rollback                                                                                                                                         | Empty targets. Update versions, build IDs and provider metadata cannot enter targets.                                                                                                                                                                                                                               |

The MCP table drives every registered tool, including retained, unknown, repeated,
refused, evicted and mismatched shell starts, with a configured ID, an unmatched
private sentence, and a label used as an ID. Configuration projection tables are
derived from every command and receipt discriminant. Store/recorder fixtures cover
record-time resolution, finish enrichment, private-index loading, missing
configuration and legacy read/export suppression. A disposable store-to-controller
renderer test verifies Activity data and rendered text. Existing model/browser and
updater fixtures exercise their empty-target projections. These are bounded source
and renderer fixtures, not live Go/provider, installed or native acceptance.

## Recording boundaries

| Operation kinds                                                                                                                                                                        | Source                 | Recording boundary                                                                              |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------- | ----------------------------------------------------------------------------------------------- |
| `computer_workspace_catalogue`, `computer_workspace_bootstrap`, `computer_workspace_list`, `computer_workspace_read`, `computer_workspace_search`                                      | ChatGPT                | `createGoComputerMcpServer` final fenced handler outcome, through injected `OperationsRecorder` |
| `computer_workspace_write`, `computer_workspace_edit`, `computer_mutation_read`                                                                                                        | ChatGPT                | Same adapter, after Go contract result and final abort/drain classification                     |
| `computer_shell_start`, `computer_shell_read`, `computer_shell_cancel`                                                                                                                 | ChatGPT                | Same adapter; executable name only, no command arguments/stdin/output                           |
| `computer_connection_status`, `farol_connector_verify`, `farol_connector_verify_catalogue`                                                                                             | ChatGPT                | Same adapter's existing Go verification contracts                                               |
| `codex_selected_thread_read`                                                                                                                                                           | Codex                  | Same adapter's selected read contract                                                           |
| `coding_project_list`, `coding_task_list`, `coding_task_status`, `coding_task_operation_read`, `coding_task_create`, `coding_task_message`, `coding_task_continue`, `coding_task_stop` | ChatGPT                | Same adapter's coding task tools, offered only where the connector names their methods          |
| `hub.start`, `hub.lifecycle`, `connection.lifecycle`                                                                                                                                   | Setup                  | Existing main-process Go host startup and original lifecycle observations                       |
| `hub.stop`                                                                                                                                                                             | You                    | The Go core's own close, from Desktop's closing flush to the last owner                         |
| `connection.health`                                                                                                                                                                    | Setup                  | Original explicit and background connector health checks                                        |
| `connection.start`, `connection.repair`, `connection.stop`                                                                                                                             | You / Setup for resume | Main process's original connector lifecycle functions, including automatic calls                |
| `chatgpt.open-sign-in`, `chatgpt.observe-sign-in`, `chatgpt.verify`                                                                                                                    | Setup                  | Validated `configureProduct` use-case boundary                                                  |
| `connector.*`, including health/attachment checks, client discovery/adoption, connect/start/stop                                                                                       | Setup                  | Same configuration boundary, including refused checks                                           |
| `computer.add-workspace`, `computer.remove-workspace`, `computer.guide-folder` (access, policy, commands, Git history and checks of a folder), exclusions                              | You                    | Same configuration boundary; Add resolves the saved workspace label after success               |
| Other validated `computer.*`, `chatgpt.*`, `support.export`, settings commands                                                                                                         | You                    | Same configuration boundary; only named target metadata is selected                             |
| `host.*`, `model.*`, `task.*`                                                                                                                                                          | Codex                  | Configuration and task-command boundaries                                                       |
| `model.responses.turn`, `model.responses.compact`                                                                                                                                      | Codex                  | No current producer; the closed kinds stay so retained journals read                            |
| `chatgpt.consult.send`, `chatgpt.consult.turn`                                                                                                                                         | ChatGPT                | Go Browser adapter's existing send contract and terminal observation callback                   |
| `update.recover`, `update.rollback`                                                                                                                                                    | Updater                | No current producer; the closed kinds stay so retained journals read                            |
| `chat.turn`                                                                                                                                                                            | Codex                  | No current producer; the closed kind stays so retained journals read                            |
| `update.check`, `update.download`, `update.apply`, `update.apply-on-quit`, `update.recovery-check`                                                                                     | Updater                | Injected updater ports, including automatic and normal-Quit paths                               |

A build that does not have a row's kind, as an earlier one does not have the
`coding_*` kinds, leaves that row out, counts it as an unreadable line and reads
the other rows. While such a row is retained, that build also holds the log
incomplete: it records no process end and answers a diagnostic lookup with
`incomplete`.

Process ends are recorded by the core itself: it reads the terminal fact of each
process started in its own backend generation and appends
`computer.process.terminal`, never repeating a lost read or an uncertain write.
Which processes still lack one it reads from the log only after it has written to
it: between writes its turns read no file. A log that did not read whole, with a
line that cannot be read or a segment that could not be read to its end, is not
remembered: every turn reads it again until it does.
The core writes the interrupted-command notice and the passive health rows. A
passive check makes a row only where the health it finds changes.

The desktop's queue holds at most 1,024 events and 1 MiB, the batch in flight
included. It gives up nothing it holds: a full queue loses the event that comes
in, counted as not recorded and as uncertain, and Activity says that rows are
missing. Operations continue. The last sixteenth of both limits is kept for ends
and single records, so that a burst of starts cannot push them out. Counters
describe events, so a begin/completion pair can count twice.

While no core is attached, events wait in that queue and are sent once it is.
A batch is kept for another attempt only when nothing of it left the process. A
batch whose answer is lost, or that the core could not write, is counted as
unrecorded and is never sent again. A writer sends its counters only while the
core has not confirmed saving them, and with every lookup, where they replace the
stored ones. Counters that were not taken wait for the next record or flush: a
refusal of them alone is not asked again at once. Logging failures never escape
into operations.

Quit flushes the log before it closes the core, within half of the existing
recording reserve: the batch in flight is joined, the queue is sent, the core
ends its observation of process ends after the turn in progress, and the writer's
counters are stored. A request that was provably not taken is asked again until
the deadline. The core waits at most 500 ms for that turn and otherwise answers
that it did not drain. The record step takes the same answer and warns
`FAROL_OPERATIONS_LOG_FLUSH_UNCONFIRMED` when it was not confirmed; child drain,
lease retention and release, the Quit receipt and the run marker keep their
ordering. What Desktop records after that flush is not stored.

The core records its own stop as `hub.stop`, with source `You`. It writes the
start when Desktop's closing flush arrives and the end after its other owners
closed, each within retention's limits as any append is: `done` when all closed, `unknown` when one did not confirm. A core that
is killed before that, or whose log is stalled, leaves the start unanswered, and
the next run shows it as any other interrupted operation.
MCP exit gives its own flush 250 ms. An operations entry is not a clean-Quit
receipt. A crash or forced exit can lose the observations still queued or in
flight. Previously stored observations remain immutable.

Snapshots never prune and never wait for the queue. A 100 ms read deadline
returns the last snapshot marked as still reading, so a stalled profile disk
cannot hang Activity or the support operation. Fresh process-local loss counters
are still included, and reads are coalesced. Only a successful read is kept. A
failed one answers the last good rows marked incomplete and claims no running
operation; without a core it does so at once and counts the waiting events as
missing. The next successful or unchanged answer clears the mark. The
interrupted-command notice is decided only on a complete read and is otherwise
not written. The support report is a point-in-time view: the desktop first gives
its queue up to one second to reach the log, and exports whether or not it did.

Damaged lines and lost or dropped writes hide no running operation in Activity:
the desktop knows what it has under way, and the counts say the log has gaps.
The support report is narrower and names one only when nothing was lost.

The core does not read an unchanged log again for a snapshot. It tells from the
names and file facts of what it would read, the workspace names and its own
counts whether anything changed, and answers from the read it holds until
something did or a row or count ages out of the window. A log that did not read
whole, with a file that did not open or an append that may be in flight, is read
every time.

Nor do rows that have not changed cross again, from the core to the desktop or
from the desktop to the window. The core names the revision of the rows it
answers. A reader that names the revision answered last is told only that the
rows stand or, after a change, a delta: in the order of the log, the stretches of
its rows that stand as they were and the rows that are new or changed, in pages
within the frame limit. It is answered in full when it names none, an older one
or one of another run of the core, and when a delta would be no shorter than the
rows. The desktop checks only the rows that crossed, puts the delta on the rows
it holds and passes the same delta to a window that holds the same revision; any
other window is told every row. Counts, diagnostics and what runs are told with
every answer. The window reads every 1.5 seconds while it can be seen and when it
is shown again, and never while a read is still out.

Activity reads the same durable snapshot as Home's Recent activity. It offers
source/outcome filters, search and expandable details. It renders the newest 100
entries and adds 100 older ones on request; filters and search read all of them,
a linked entry is always rendered, and a newer entry removes none.
Unknown/pending rows link to Unresolved actions, without granting replay. Support
export includes the same validated metadata and diagnostics; its ordinary non-log
fields retain a 64 KiB bound, with a separate 12 MiB bound for a report
containing a validated log.

## Support report

`support.export` is one command to the core, `computer.support.export`. The
desktop picks the file and sends only what the core cannot know: its build,
runtime, capabilities, embedded versions and task counts, and its part of this
log, which is the writer name it records under, the counts of what it could not
record and the operations it still has under way. The core reads the log and the
settings from their own owners, writes the file and answers its name, size and
SHA-256. It does not flush the desktop's queue: what waits there is not in the
report.

The desktop also sends what a fault is found by, which is in no log once the
engine is gone:

- `system.osVersion`, the macOS version;
- `engine.sha256`, the digest of the engine binary this build declares; `build`
  already names the application's version and source;
- `update`, the updater's phase with its code, what blocks it and the version;
- `tunnel`, whether it runs or is unresolved, and its exit code or signal. Where
  no engine answers, `current` is false and `wasRunning` stands for `running`:
  what was last known, which nobody read now;
- `ends`, up to 16 of the latest ends of the engine and of the tunnel since the
  application started, each with its time, source, phase, event, code, state,
  exit code, signal and whether it was forced. A tunnel's own end during an
  admitted Stop is not listed unless its cleanup could not be confirmed.

Each is a closed word or a number. The desktop leaves out whatever does not fit
the wire's shape, and the core takes nothing else, so a member nobody knew of is
absent and never refuses a report. Nothing of them survives a restart of the
application.

`domain/evidence` is the allowlist: only the members named there leave, so a new
field of an entry or of the settings does not appear by itself. The kind, path
and code of a rejected report are read back from files: a kind that is not one
of the operation kinds, a code that is not one of the validator's and a path
that does not consist of member names of an entry is reported as `unrecognized`.
The report without its operations is at most 64 KiB, or it is refused with
`SUPPORT_EXPORT_TOO_LARGE`, and the whole at most 12 MiB. A log that does not
fit loses its oldest entries in the report, not in the log, and
`operations.omittedEntries` says how many. As in the Activity view, a log
directory or a segment that cannot be opened counts in `corruptLines`. A report
is marked `readIncomplete` when a segment written within the last minute ends in
an append that was not completed, or the log was not read at all; an older torn
line counts in `corruptLines`. Unread settings are reported by their code.

`infra/repos/evidence` writes the file with mode `0600`. The parent is resolved,
must be a folder of this user and is held open; the target must be absent or one
regular file of this user with one link. A staged sibling is synchronized and
renamed over it relative to that descriptor; where a file system refuses the full
sync of macOS, an ordinary `fsync` takes its place. A failure before the rename changes
nothing and is `SUPPORT_EXPORT_FAILED`; from the rename on the outcome is unknown
and is `SUPPORT_EXPORT_OUTCOME_UNKNOWN`, as is an answer to a sent command that
is lost or does not fit it. Desktop says then that the file may already be there
and to look in the chosen folder before saving again, and never sends the command
again. No path or content of a report is logged.

An export changes no state of Farol and a second one is harmless. So a pending or
unknown one holds up no other action, setup, connection or update and is listed as
no unresolved action; only a pending one holds up the next export. Save support
file… works whenever the window has heard its build from main, whether or not the
settings can be read and the core runs.

A report is wanted most when no core runs. `farol export-support` is one run of
the bundled executable: it reads the same request from stdin, builds the report
with the same domain code and writes it through the same writer, then answers
one line, the receipt with exit 0 or a code with exit 1. It opens no log, no
settings, no state and no network and starts nothing, so its report says
`SETTINGS_READ_FAILED` and `readIncomplete`, with the desktop's counts and the
members a fault is found by, and no entries. Desktop runs it only where there is
no core or the command never left for it, never after any other failure, and
says after it that the report holds no log and no settings. It rechecks the
declaration, the resources and the executable as a launch does, passes no
environment and stops the run after 25 seconds, which is unknown: Go answers by
itself after 20, and a kill at that same moment would turn its clear answer into
an unknown one.

A chosen folder may stop answering, and the desktop's request would end after 30
seconds and take the whole connection with it. So the report is built and written
in a goroutine of its own and waited for 20 seconds, or until the core is told to
end. Then one decision is taken: a write that has not begun to rename is given up,
publishes nothing any more, removes its staged file as soon as the call it is in
returns and is answered as refused; one that has begun is unknown. At most four
writes are under way at once and the next is refused. A core that ends while a
write is stalled does not wait for it, which can leave the staged
`.farol-support-*.tmp` file in that folder.

## Evidence limits

The Go tests of `apps/engine/modules/computer` cover admission, names, retention, rotation,
torn and corrupt lines, unsafe files, two writers, a full disk, paging, lookup
and process ends, with golden rows frozen from the earlier TypeScript writer
read and written byte for byte.

The classification, row building and interrupted-notice rules are Go
tests of the same packages. `tests/unit/operations-log.test.ts` exercises
use-case metadata/source mapping, what each observer reports, the queue bounds,
name order, lost answers, a missing core, Quit with a batch in flight, snapshot
deadlines, privacy and every updater port over an in-memory log
(`tests/support/operations-log.ts`).
`tests/unit/operations-paths.test.ts` dispatches an MCP tool through real
composition with fixture socket/lifecycle ports and checks that Desktop's store
reads what the MCP process recorded under Desktop's names. The MCP table in
`tests/unit/go-computer-mcp.test.ts` invokes every registered tool through the SDK
with fabricated start/refused contract fixtures and asserts the content-free
target that leaves the recorder. These are policy and adapter fixtures, not live
providers, native effects or installed-profile qualification.

`tests/e2e/operations-log.e2e.mjs` runs the exact built app hidden with a disposable
profile; on Linux it is the test application of `tests/support/linux-app`, not a
candidate ([Continuous integration](../development/ci.md)). It adds and verifies an actual temporary workspace, records a real refused
connection check, and restarts to verify log/sidebar persistence. Only the OS
folder picker is an explicit fixture. No signed-in ChatGPT/tunnel is available in
that profile, so it does not claim a live ChatGPT-side read. Screenshots and its
mode/cleanup report are under `_output/shell-screens/`. The shell-rail runner
provides separately labelled synthetic renderer/recovery screenshots.
