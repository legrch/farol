# TypeScript policy: settings, connector and host

What the TypeScript of `apps/desktop/configuration`, `apps/desktop/connector` and
`apps/desktop/host` still decides, and where that decision belongs. The target is
Go for policy, application, state and orchestration, and TypeScript for the
window, Electron, preload and adapters. It is read from the source, not from an
installed app; "built" has the meaning of
[What a shipped launch reaches](reachable.md).

- **Reached** says whether a built app runs the file's rule.
- **Go** says whether Go decides the same thing. Where it does and nothing here
  needs an answer before Go is asked, the TypeScript copy goes.
- An _adapter_ asks Go, shows a native dialog, reads the page or maps a code. It
  stays.

## Rules that only TypeScript holds

These are the moves still to make, largest first. Each needs an answer from Go
that no method gives today, so each begins with a change of the wire.

| Rule                                                                                                                                                    | Where                                                                                                               | Reached                    | What Go has                                                                                                                                     |
| ------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- | -------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| Whether a check may be asked now, and the one cause named when it may not: app, tunnel, runtime state, build, generations, running, an unsettled effect | `connector/connection.ts` `connectionCheckRuntimeRefusal`, asked by `configuration/deep.ts` alone                   | Yes: Full check            | `CheckFacts` names the same causes in the same order; Ping and Setup are refused by the claim                                                   |
| Which folder a check is about when none is checked now                                                                                                  | `connector/check.ts` `connectorCheckWorkspace`, for what is published after a check and for `configuration/deep.ts` | Yes                        | `Computer.CheckFolder` chooses the folder a Ping is prepared for; no answer tells the desktop which                                             |
| When a new challenge is issued for a check, and whether the proof or the challenge is used                                                              | `configuration/deep.ts`; `connector/check.ts` chooses only between the proof and the challenge                      | Yes                        | The claim of a Ping refuses a challenge that is not the one of the running start, and makes none; `PrepareChallenge` writes it for a Full check |
| Whether the connection is healthy: runtime, build and generations, then the tunnel, polling, and that nothing moved between two reads                   | `configuration/connector.ts`, command `check-health`                                                                | Yes: Connection page, Home | Every fact, in the health and polling observations; the verdict is put together here                                                            |
| Whether an app verification may begin, and that its binding holds while the page is prepared; from the claim on only Go is asked                        | `connector/verify.ts`                                                                                               | Yes                        | `AppScope.Current`, `AppScope.Claimable` and `Separately`, asked for the claim, its withdrawal and the attachment                               |
| What the verification asks ChatGPT                                                                                                                      | `connector/verify.ts`                                                                                               | Yes                        | `connector.Prompt`, for the explicit check only and in other words                                                                              |
| What stands in the way of an update                                                                                                                     | `host/admission.ts` `updateBlocker`                                                                                 | Yes, an installed build    | The holds of `admission`; the desktop adds its own work                                                                                         |
| Which tunnel client may be verified while the connector runs                                                                                            | `host/executable.ts`                                                                                                | Yes                        | Verifies the file; the refusal while running is made here                                                                                       |

The binding rules exist on both sides until the third and fifth rows move:
`tests/fixtures/app-scope-cases.json` is replayed by both, so that they cannot
drift apart.

## Where the two sides disagree

- `configuration/connector.ts` refuses `discover-client` with
  `CONNECTOR_RUNTIME_OUTCOME_UNKNOWN` whenever the connect step is unknown. Go's
  `SelectClient` lets it pass where that unknown is only an app check without an
  answer. The owner sees the TypeScript refusal, so it stays until Go refuses the
  same.

## Configuration

| File                                                                  | What it decides                                                                           | Reached                                                                                | Go                                                                                                 | What becomes of it                                                          |
| --------------------------------------------------------------------- | ----------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------- |
| `product.ts`                                                          | One request at a time; names Go's refusals                                                | Yes                                                                                    | The document and every change                                                                      | Adapter                                                                     |
| `store.ts`, `input.ts`, `service.ts`                                  | How `config.json` is read safely before a core exists                                     | Yes                                                                                    | Reads it once it serves                                                                            | Stays: it runs before Go does                                               |
| `authority.ts`                                                        | Nothing: maps the answers of the authority owner                                          | Yes                                                                                    | Yes                                                                                                | Adapter                                                                     |
| `connector.ts`                                                        | Health verdict (above); refuses to look for the client over an unknown connection (below) | Yes; of the three client commands the window sends only `discover-client`              | `SelectClient` refuses it, except where the unknown is only an app check without an answer (above) | The health verdict moves; the refusal follows once the two agree            |
| `deep.ts`                                                             | Preconditions and binding of the Full check                                               | Yes                                                                                    | In part (above)                                                                                    | Moves with the check's causes; the page and the ledger order stay           |
| `support.ts`, `facts.ts`                                              | Which facts a support file may hold                                                       | Yes                                                                                    | No                                                                                                 | Adapter over the operations log                                             |
| `computer.ts`                                                         | Routes a command; joins relative exclusions to a folder                                   | Yes, except Git status and head                                                        | Yes                                                                                                | Adapter. The Git reads run only in the explicit build without Go, see below |
| `folder.ts`, `workspace.ts`                                           | Pickers, the bound of a folder measure, the report of a withdrawal at launch              | Yes; the commands `list-workspace` and `search-workspace` have no sender in the window | Yes, the folder owner                                                                              | Adapter                                                                     |
| `files.ts`, `directory.ts`                                            | Names a failed read for the Agent check                                                   | File picker only; the Agent check is refused                                           | Yes, the reads                                                                                     | Waits with the Agent                                                        |
| `dispatch.ts`, `request.ts`, `observed.ts`, `ports.ts`, `assembly.ts` | Which handler gets a command; that a repeated request gets its first answer               | Yes                                                                                    | No                                                                                                 | Composition and IPC                                                         |
| `browser.ts`, `chatgpt.ts`, `signin.ts`                               | What the page shows of the sign-in                                                        | Yes                                                                                    | No                                                                                                 | Adapter over the embedded page                                              |
| `readonly.ts`, `attachment.ts`, `conversation.ts`                     | The Chat turn; described with the Chat                                                    | See the Chat                                                                           | See the Chat                                                                                       | See the Chat                                                                |
| `host.ts`, `owner.ts`                                                 | The Codex host and task route                                                             | No screen; an earlier build's saved state                                              | In part                                                                                            | Waits for the owner's decision on Codex                                     |
| `model.ts`                                                            | The Codex configuration block of the model endpoint                                       | No: `FAROL_MODEL_ENABLED`                                                              | In part                                                                                            | Waits for the owner's decision on the endpoint                              |
| `fault.ts`                                                            | Which reply an end-to-end test loses                                                      | No: `FAROL_E2E` only                                                                   | No                                                                                                 | Stays: a test seam of the IPC boundary                                      |

## Connector

| File                                                                                                 | What it decides                                                                          | Reached                          | Go                                                                        | What becomes of it                                                                                                                 |
| ---------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- | -------------------------------- | ------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| `verify.ts`                                                                                          | The app verification (above), the owner's consent to a separate check, one Send          | Yes                              | The claim, its withdrawal, the attachment                                 | From the claim on Go alone judges the binding; the checks before it and the prompt move, which needs a read that carries the scope |
| `check.ts`, `connection.ts`                                                                          | The explicit check: the page before a Send, and how long a receipt is awaited            | Yes                              | The causes, the folder, the challenge, the claim, the phases, the receipt | The page steps stay; the causes go with the Full check                                                                             |
| `wait.ts`                                                                                            | The attachment that still stands; the bounded wait for a receipt                         | Yes                              | `CurrentAttachment`                                                       | The copy goes with the binding checks of `verify.ts`; the wait stays until Go waits                                                |
| `remote.ts`                                                                                          | Keeps Go's last word on the tunnel; what an answer that was lost leaves unknown          | Yes                              | The tunnel                                                                | Adapter                                                                                                                            |
| `supervisor.ts`, `status.ts`, `projection.ts`, `capture.ts`, `ports.ts`                              | Whether an observation still belongs to the connection it was made of, and what is shown | Yes                              | The state and its health                                                  | Changed by an open branch; judged after it lands                                                                                   |
| `command.ts`, `launch.ts`                                                                            | Nothing: save, start and stop are asked of Go                                            | Yes                              | Yes                                                                       | Adapter; changed by an open branch                                                                                                 |
| `attempt.ts`, `proof.ts`, `setup.ts`, `lifetime.ts`, `unrecorded.ts`, `diagnostic.ts`, `assembly.ts` | The consent dialog, retained replies, names of log lines                                 | Yes                              | No                                                                        | Adapter and composition                                                                                                            |
| `contract.ts`                                                                                        | The selected Codex task route                                                            | Only the installed update helper | No                                                                        | Waits for the owner's decision on Codex                                                                                            |

## Host

| File                                                                                      | What it decides                                                                 | Reached              | Go                                                    | What becomes of it                                                   |
| ----------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------- | -------------------- | ----------------------------------------------------- | -------------------------------------------------------------------- |
| `settings.ts`, `paths.ts`, `identity.ts`, `environment.ts`, `build.ts`, `features.ts`     | Which profile, name and folder this process may use                             | Yes                  | No                                                    | Stays: decided before Electron opens a path and before a core exists |
| `instance.ts`, `peer.ts`, `single.ts`, `primary.ts`, `startup.ts`, `launch.ts`            | Which of two started apps goes on                                               | Yes                  | No                                                    | Stays: Electron's own lock and handshake                             |
| `quit.ts`, `collect.ts`, `claim.ts`, `record.ts`, `sequence.ts`, `cleanups.ts`, `stop.ts` | The order in which a Quit ends the owners                                       | Yes                  | Each owner's own end                                  | Stays: it ends the process that Go is a child of                     |
| `admission.ts`                                                                            | Which work of this process excludes which; what stands before an update (above) | Yes                  | The holds of the authority                            | The lanes stay beside the page they guard; `updateBlocker` moves     |
| `authority.ts`, `facts.ts`                                                                | Nothing: asks for a hold, tells Go what the desktop is doing                    | Yes                  | Yes                                                   | Adapter                                                              |
| `executable.ts`, `discovery.ts`                                                           | The tunnel client that is offered (above); the Codex program                    | Yes; Codex not built | Verifies files; which Codex may replace the saved one | The refusal moves; Codex waits for the owner                         |
| `reason.ts`, `failure.ts`                                                                 | The code and the text of a start that failed                                    | Yes                  | No                                                    | Stays: most of them say that no core came up                         |
| `state.ts`, `cell.ts`, `witness.ts`, `pipes.ts`, `workspaces.ts`                          | Nothing: cells and handles                                                      | Yes                  | No                                                    | Stays                                                                |

## Commands no window sends

`computer.list-workspace`, `computer.search-workspace`, `computer.run-git-status`,
`computer.run-git-head`, `connector.select-client`,
`connector.select-discovered-client` and `connector.configure`, with the Chat's
attachment, reset, sidebar and verification-return commands, are removed as
commands, apart from the moves above. `connection.tsx` still checks its form with
the shape of `connector.configure`, though it never sends it.

## Waiting for a decision

- Git status and head without Go: `configuration/computer.ts`,
  `src/apps/desktop/verification.ts` and much of `src/modules/computer` run only
  in the explicit build without a Go core. A shipped build answers
  `WORKSPACE_COMMAND_UNAVAILABLE` and never reaches them. They were kept for that
  build on purpose.
- The Agent, the model endpoint and the Codex task route.
- `computer.settings.policy`: no part of the product asks it. It replays the
  recorded rows for the contract tests, and leaves the wire when those tests ask
  Go in another way.

[References](README.md) · [Documentation](../README.md)
