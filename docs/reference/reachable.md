# What a shipped launch reaches

What the product can be used for as it is built, and what is composed but cannot
be reached. It is read from the source and its tests, not from an installed app:
it makes no claim about a release, a saved profile or a live provider.

| Surface                                                                        | Reached by                                    | Through                              | File and line                                                                                                 | What switches it on                                                        |
| ------------------------------------------------------------------------------ | --------------------------------------------- | ------------------------------------ | ------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------- |
| Computer tools and connection verification                                     | ChatGPT                                       | Secure MCP connector                 | `apps/engine/modules/computer/inbound/cli/server/server.go:45`                                                | The owner saves and starts the connector                                   |
| Folders and their access                                                       | Owner                                         | Setup and Settings                   | `apps/desktop/renderer/computer/folder/folders.tsx:13`                                                        | Always                                                                     |
| Tunnel: save, connect, start                                                   | Owner                                         | Connection page                      | `apps/desktop/renderer/computer/connection/connect.ts:67`, `:82`                                              | Always                                                                     |
| Support export                                                                 | Owner                                         | General settings, Unresolved actions | `apps/desktop/renderer/pages/settings/general.tsx:24`, `apps/desktop/renderer/command/controls/sheet.tsx:130` | Always                                                                     |
| ChatGPT itself                                                                 | Owner                                         | Embedded page of the ChatGPT area    | `apps/desktop/boot/recover.ts:105`                                                                            | Always                                                                     |
| Activity list                                                                  | Owner                                         | Activity area                        | `apps/desktop/renderer/shell/stage.tsx:81`                                                                    | Always; `model` and `compaction` rows exist only if an earlier build wrote |
| Sheets: search, task options, unresolved actions                               | Owner                                         | Buttons and menu actions             | `apps/desktop/renderer/shell/sheets.tsx:45-124`, `apps/desktop/renderer/computer/check/probe.tsx:54`          | Always                                                                     |
| Typed and file-backed Chat turns, their history and stored replies             | Nobody from the window; tests open it         | `chat-conversations` sheet           | `apps/desktop/renderer/shell/sheets.tsx:73`                                                                   | Nothing: no opener since `75afaab42`                                       |
| "Recorded event" sheet                                                         | Nobody from the window                        | `activity` sheet                     | `apps/desktop/renderer/shell/sheets.tsx:88`                                                                   | Nothing: no opener since `393c9fbeb`                                       |
| Actions on a saved task                                                        | Owner, only for a task an earlier build saved | Task list and Chat options           | `apps/desktop/renderer/shell/sheets.tsx:115`                                                                  | Saved state; no screen creates a task or chooses a Codex host              |
| Creating a task                                                                | Nobody from the window; end-to-end scripts    | `task.create-chatgpt`                | `apps/desktop/task/command.ts:291`                                                                            | No screen sends it                                                         |
| `coding_*` saved progress and answers                                          | ChatGPT                                       | Secure MCP connector                 | `apps/engine/modules/task/infra/launch/launch.go:54`                                                          | Native journal launch, current project grant and readable participant slot |
| Coding task starts, refresh and settlement                                     | ChatGPT                                       | Secure MCP connector                 | `apps/engine/modules/task/app/services/handoff/effect.go`                                                     | Qualified project and Create proof. Other controls require Control         |
| `codex_selected_thread_read`                                                   | Nobody in the ordinary launch                 | Secure MCP connector                 | `apps/engine/boot/container/task.go:215`                                                                      | Requires a separate provider history selection                             |
| `task.owner.list`, `task.owner.release` and `task.owner.stop`                  | Owner                                         | Host pipe                            | `apps/engine/boot/container/task.go:286`                                                                      | Independent of connector rights                                            |
| Context store of an earlier version: its deletion and the start reconciliation | The start where a fence record stands; Close  | Launch, task close                   | `apps/desktop/boot/recover.ts`, `apps/engine/boot/container/chat.go`                                          | A fence record, or a closed task                                           |
| Fences an earlier build's summaries raised                                     | Every Computer tool call                      | Refused while a record stays         | `apps/engine/modules/computer/domain/fence/admission.go:31`                                                   | A record on disk                                                           |

## Commands no control sends that are kept

| Command                      | What holds it                                                                            |
| ---------------------------- | ---------------------------------------------------------------------------------------- |
| `chatgpt.reset-conversation` | a stored `dispatch_intent` without a result: only its Dismiss opens the shared journal   |
| `computer.search-workspace`  | the launch manifest `tooling/runtime-launch-manifest.mjs` pins its route to Go           |
| `computer.list-workspace`    | the disclosure journey in `tests/e2e/go-core-startup.e2e.mjs`: Go lists no excluded name |

The workspace rename, `computer.update-exclusions`, `general.update`, the guarded
edit of a file, `model.rollback` and `host.*` are abilities with no control in this
window; keeping or removing them is the owner's decision.

Sheet names live in `apps/desktop/renderer/navigation/destinations.ts`. A sheet
nothing opens is listed there as closed, and
`tests/unit/desktop-sheet-openers.test.ts` holds every other one to having an
opener. Whether to bring the two closed sheets back or
remove them is the owner's decision; their code, the one-shot ledger and the
saved replies are unchanged.
