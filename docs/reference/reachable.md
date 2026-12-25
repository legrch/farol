# What a shipped launch reaches

What the product can be used for as it is built, and what is composed but cannot
be reached. It is read from the source and its tests, not from an installed app:
it makes no claim about a release, a saved profile or a live provider. "Built"
means `FAROL_MODEL_ENABLED` and `FAROL_BACKED_PRODUCT_AGENT_ENABLED` are both
`false` (`apps/desktop/host/features.ts:5-6`); they are compiled constants that
no setting, command or environment variable changes.

| Surface                                                                                                | Reached by                                    | Through                              | File and line                                                                      | What switches it on                                                           |
| ------------------------------------------------------------------------------------------------------ | --------------------------------------------- | ------------------------------------ | ---------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| Computer tools and connection verification                                                             | ChatGPT                                       | Secure MCP connector                 | `apps/desktop/bridge/mcp.ts:393`                                                   | The owner saves and starts the connector                                      |
| Folders and their access                                                                               | Owner                                         | Setup and Settings                   | `apps/desktop/renderer/folders.tsx:55`                                             | Always                                                                        |
| Tunnel: save, connect, start                                                                           | Owner                                         | Connection page                      | `apps/desktop/renderer/connection.tsx:154`, `:167`                                 | Always                                                                        |
| Support export                                                                                         | Owner                                         | General settings, Unresolved actions | `apps/desktop/renderer/general.tsx:18`, `apps/desktop/renderer/unresolved.tsx:119` | Always                                                                        |
| Updates                                                                                                | Owner                                         | Update sheets                        | `apps/desktop/update/host.ts:413`                                                  | An installed build                                                            |
| ChatGPT itself                                                                                         | Owner                                         | Embedded page of the ChatGPT area    | `apps/desktop/boot/recover.ts:91`                                                  | Always                                                                        |
| Activity list                                                                                          | Owner                                         | Activity area                        | `src/ui/renderer/shell.tsx:526`                                                    | Always; `model` and `compaction` rows exist only if an earlier build wrote    |
| Sheets: search, task options, update, update recovery, unresolved actions, connection tests, deep test | Owner                                         | Buttons and menu actions             | `src/ui/renderer/shell.tsx:698-724`, `apps/desktop/renderer/probe.tsx:244`         | Always                                                                        |
| Typed and file-backed Chat turns, their history and stored replies                                     | Nobody from the window; tests open it         | `chat-conversations` sheet           | `src/ui/renderer/shell.tsx:604`                                                    | Nothing: no opener since `75afaab42`                                          |
| "Recorded event" sheet                                                                                 | Nobody from the window                        | `activity` sheet                     | `src/ui/renderer/shell.tsx:686`                                                    | Nothing: no opener since `393c9fbeb`                                          |
| Actions on a saved task, including starting its agent                                                  | Owner, only for a task an earlier build saved | Task list and Chat options           | `src/ui/renderer/shell.tsx:718`, `src/ui/renderer/task.tsx:177`                    | Saved state; no screen creates a task or chooses a Codex host                 |
| Creating a task                                                                                        | Nobody from the window; end-to-end scripts    | `task.create-chatgpt`                | `apps/desktop/task/command.ts:291`                                                 | No screen sends it                                                            |
| `coding_*` task delegation tools                                                                       | Nobody                                        | Secure MCP connector                 | `apps/desktop/bridge/mcp.ts:839`                                                   | A core that offers `task.handoff.*`; none composes it                         |
| `codex_selected_thread_read`                                                                           | Nobody                                        | Secure MCP connector                 | `apps/desktop/bridge/mcp.ts:772`, `apps/desktop/core/start.ts`                     | A core started with `codexRead`; the desktop passes none                      |
| Responses endpoint for Codex and the managed config block                                              | Nobody                                        | Loopback model endpoint, `model.*`   | `apps/desktop/boot/owners.ts:167`                                                  | `FAROL_MODEL_ENABLED`                                                         |
| Route B listener and runtime                                                                           | Nobody                                        | Loopback port with a token           | `apps/desktop/task/launch.ts:58`, `apps/desktop/provider/chatgpt.ts:1424`          | `FAROL_MODEL_ENABLED`                                                         |
| Route B host check                                                                                     | No screen; refused `ROUTE_B_UNAVAILABLE`      | `host.run-route-b-check`             | `apps/desktop/configuration/host.ts:690`                                           | `FAROL_MODEL_ENABLED`                                                         |
| Caller relay for Route B host tools                                                                    | Nobody: no product client                     | Unix socket with a token             | `apps/desktop/task/launch.ts:56`, `src/apps/desktop/codex-caller-relay.ts:399`     | `FAROL_MODEL_ENABLED`, or `FAROL_E2E=1`; no ChatGPT tool serves it either way |
| Context store, its compaction and the start reconciliation                                             | The start where a fence record stands; Close  | Launch, task close                   | `apps/desktop/task/launch.ts:33`, `apps/engine/boot/container/chat.go:328`         | `FAROL_MODEL_ENABLED` or `FAROL_E2E=1`; else a fence record, or a closed task |
| Fences an earlier build's summaries raised                                                             | Every Computer tool call                      | Refused while a record stays         | `apps/engine/modules/computer/domain/fence/admission.go:31`                        | A record on disk, whatever the flag says                                      |
| Product agent                                                                                          | Nobody                                        | Task dispatch                        | `apps/desktop/task/dispatch.ts:81`                                                 | `FAROL_BACKED_PRODUCT_AGENT_ENABLED`                                          |

## Commands no control sends that are kept

| Command                       | What holds it                                                                            |
| ----------------------------- | ---------------------------------------------------------------------------------------- |
| `chatgpt.reset-conversation`  | a stored `dispatch_intent` without a result: only its Dismiss opens the shared journal   |
| `chatgpt.verification-return` | the policy test `tests/unit/shell-action-policy.test.ts`                                 |
| `computer.search-workspace`   | the launch manifest `tooling/runtime-launch-manifest.mjs` pins its route to Go           |
| `computer.list-workspace`     | the disclosure journey in `tests/e2e/go-core-startup.e2e.mjs`: Go lists no excluded name |

The workspace rename, `computer.update-exclusions`, `general.update`, the guarded
edit of a file, `model.*` and `host.*` are abilities with no control in this
window; keeping or removing them is the owner's decision.

Sheet names live in `apps/desktop/renderer/navigation-destinations.ts`. A sheet
nothing opens is listed there as closed, and
`tests/unit/desktop-sheet-openers.test.ts` holds every other one to having an
opener. Whether to bring the two closed sheets back or
remove them is the owner's decision; their code, the one-shot ledger and the
saved replies are unchanged.
