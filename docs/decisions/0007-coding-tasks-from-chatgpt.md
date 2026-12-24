# ADR-0007: Coding tasks ChatGPT starts

Status: Proposed.
Date: 2026-12-24
Scope: [task handoff](../reference/modules/task/handoff.md) and its window.
The production switch is off: no launch turns the rights on and no build shows
the window's part.

## Open for the owner

Each row is built in its simplest form until the owner says otherwise.

| Question                                                                                              | Built meanwhile                                                                                                                                                                    | If the answer differs                                                                                 |
| ----------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| 1. May ChatGPT start, steer and stop Codex work in a folder you approve, as a right beside seeing it? | Off by default, one folder, 12 hours; saved as `taskRoute.control`, absent means see only                                                                                          | Refused: remove the field and the switch. A build older than the field refuses settings that carry it |
| 2. What may started work do, and where are approvals answered?                                        | Writes only in the folder, no network, approval policy `on-request`; Farol answers no approval. Needs one check by hand that Codex shows you the approvals of a task Farol started | Codex does not show them: start read-only instead                                                     |
| 3. Which work is visible and can be stopped?                                                          | Only tasks started this way, and the one turn you pick by hand                                                                                                                     | Wider sight is new work                                                                               |
| 4. May ChatGPT see more than the final answer?                                                        | It is given, when it asks, the commands, exit codes and changed file names Codex reports, never file contents or command output                                                    | Refused: the evidence read is removed and the window's sentence shortened                             |
| 5. Shall a title, starting revision and expected result be saved with a task?                         | No                                                                                                                                                                                 | A new stored format                                                                                   |
| 6. May results be read after the approval ends?                                                       | No: approve again first                                                                                                                                                            | Results stay readable without a route                                                                 |
| 7. How many tasks at once?                                                                            | One at work per folder                                                                                                                                                             | A limit to change                                                                                     |
| 8. May Farol save that your Codex can be stopped?                                                     | No: it is measured while the desktop runs and saved nowhere, so after a restart there is no stop from ChatGPT until Codex is checked again                                         | A new stored field                                                                                    |
| 9. What does the window show?                                                                         | One switch per folder, a short list with state and Stop, and that disconnecting stops no work                                                                                      | Window work only                                                                                      |
| May a second folder turn the first off?                                                               | Yes: the saved route holds one Codex project                                                                                                                                       | A new stored format for several routes                                                                |
| May a change of folders or of Codex turn the switch off?                                              | Yes: the route is of one generation of each                                                                                                                                        | Keep the approval across changes                                                                      |
| May the switch ship before the release after this one?                                                | No: release 0.5.34 refuses a settings file that holds `taskRoute.control`, and reads an outcome nobody learned as a refusal                                                        | Ship it: turn the folder off before going back to 0.5.34                                              |
| Stopping after a restart of the engine                                                                | In Codex                                                                                                                                                                           | [ADR-0006](0006-owner-stop-after-restart.md)                                                          |

## Not built

- Nothing finds the socket, home and Codex project of a folder, which turning a
  folder on needs. The switch cannot be lent by a build before that.
- Farol does not learn that a turn waits for an approval: it reads as running.
- After a stop with the folder switched off or its route gone, the list alone
  does not learn that the turn ended: it keeps saying that the stop was asked and
  taken. With the folder on it does, a disconnect included. The turn's reports
  are stored by the client of the route, which is closed for the one that only
  stops.
- Nothing here was run against a real Codex.
