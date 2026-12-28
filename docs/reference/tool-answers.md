# What a tool answer tells ChatGPT to do

Every answer of the Computer MCP that is not `ok` carries a `message` beside its
`status` and `code`. ChatGPT reads it to decide the next call, so it says what is
known to have happened and the one next step. The words come from
[`answers.ts`](../../apps/desktop/mcp/answer/answers.ts);
[`answers.test.ts`](../../apps/desktop/mcp/answer/answers.test.ts) holds every code
that the sources can answer with, so a new code without an answer fails there.

`retry: "never"` in an answer is about the call that was made: the same operation
ID is never sent again. A read that got no result can be called again, and its
message says so.

An argument that a tool's schema refuses never reaches Farol. Such an answer has
no status: it is the MCP SDK's error text, which names the argument and the rule
it broke.

## What each status leaves open

`refused`, `unavailable` and `unsupported` mean that this call did nothing.
`unknown` means that it may have. The sentence an effect adds:

| Tool                                           | Nothing happened                                                                                               | It may have happened                                                                                                                                                               |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `computer_workspace_write`, `_edit`, `_remove` | This call changed nothing.                                                                                     | The change may have been made: do not send it again. Read it with computer_mutation_read first.                                                                                    |
| `computer_shell_start`                         | This call started nothing.                                                                                     | The command may have started: do not start it again, with this operationId or a new one. No handle came back to read it by, so check what it would have changed, or ask the owner. |
| `computer_shell_cancel`                        | This call cancelled nothing. Read the command with computer_shell_read for how it stands.                      | The cancel may or may not have reached the command: do not send it again. Read the command with computer_shell_read.                                                               |
| `coding_task_create`, `_message`, `_continue`  | This call did not do what was asked.                                                                           | The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.                                     |
| `coding_task_stop`                             | This call did not stop the turn. Read coding_task_status before any other request.                             | The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.                                     |
| `farol_connector_verify`, `_catalogue`         | This call verified nothing: do not send it again. The owner can run the check again in Setup → Add to ChatGPT. | The check may have been recorded: do not send it again. Call computer_connection_status to see what stands.                                                                        |

A refusal speaks of its own call. Where this connection sent the same operation
ID before for the same kind of effect (a file change, a command or a coding task
request), and that call was not refused, one sentence more points at it:

- An earlier call with this operationId may have made the change: read it with computer_mutation_read.
- An earlier call with this operationId may have run the command: read it with computer_shell_read by its handle.
- An earlier call with this operationId may have been carried out: read it with coding_task_operation_read.

After a reconnect the bridge does not know what was sent before, and says only
what this call did.

A read says "calling it again is safe" for `unknown` and `unavailable`. A read
that looks back at an effect (`computer_mutation_read`, `computer_shell_read`,
`coding_task_operation_read`) first says that its own failure tells nothing about
that effect, and each of its `unknown` answers says not to send or start the
effect again. `computer_connection_status` says instead that the owner's check
may have been counted.

## Where the code changes the step

| Cause                                          | Step                                                        |
| ---------------------------------------------- | ----------------------------------------------------------- |
| Farol is stopping                              | Wait; after a change of access it reconnects, else Connect  |
| The call ran out of time, or access expired    | Call again; if it fails the same way, the owner reconnects  |
| The link to Farol does not answer              | If it goes on, the owner disconnects and connects there     |
| Farol is busy, updating, or access is changing | Wait                                                        |
| Access changed since the connection started    | `computer_workspace_catalogue`, then the owner reconnects   |
| The access does not allow it                   | The owner decides, in Setup → Workspaces (Access, Commands) |
| Arguments, text or path of a file              | Correct them; read or list first                            |
| A command's folder cannot be used, or is gone  | See with `computer_workspace_list`; then ask the owner      |
| An operation ID already stands for something   | Read that record before anything else                       |
| A task is busy, moved on or in another state   | Read the list, project or status named                      |
| Farol's own records, helper or lock fail       | Tell the owner                                              |

## What a command's result adds

A read of a command says beside the output, when it applies:

- that the command ended with processes of its own still running and Farol ended
  them (Linux; the macOS watchdog does not tell it);
- that Git could not open the repository a `.git` file names, that the file is
  not broken if the repository is outside the approved folders, and that the
  owner can add that folder in Setup → Workspaces and check access to it (Read &
  write to commit there). Until the check, no command starts in any folder.

## What an answer leaves out, and what a read waits for

A workspace, command or mutation record answer does not repeat who asked: owner,
session, task, participant, turn, generation, call ID, computer generation and
origin stay in the bridge, which has matched the answer by them. No tool takes
any of them, and the operations log still records the whole answer.

`computer_shell_read` of a running command waits up to 8 seconds. It answers
when the command ends, when a 64 KiB page is waiting, or when output that is
waiting has been quiet for a second.

A `computer_shell_start` sent again on the same connection, with the same
operation ID and the same request, still answers `unknown`, and gives back the
handle of the command it started.

## Access taken away, and the connection gone

A change of folders or access stops the connection at once. The window, where
the owner makes the change, then checks the folders that stay and connects
again by itself where the Mac was connected. The owner presses Connect after a
Stop of their own, and where no folder stays or a check fails. A call under way
is answered that Farol is stopping this connection, and which of these follows.
A call sent meanwhile never reaches Farol, so what the caller reads then is its
own provider's error. Once the connection is back a removed folder is gone from
the catalogue and its ID is refused, as is reading a command that was started in
it. Folders that stay serve files and commands as before.

## Known

- Every answer still carries `context` (profile ID and backend generation) in
  its structured data, and some read refusals a `diagnosticBinding` digest. No
  tool needs them from ChatGPT; leaving them out is a change of the answer's
  schema.
- An edit or a removal takes the file's digest from a read, from the receipt of
  one's own write or edit, or from `sha256sum` in a command. Proposed and not
  built: an optional `fileSha256` on a search match (`ComputerSearchMatch` in the
  wire schema), so that a file found by a search can be edited with no call
  between where Commands are off. Search reads the whole file already. A listing
  cannot carry digests without reading every file it names.
- `farol_connector_verify`, `farol_connector_verify_catalogue` and
  `computer_connection_status` say `readOnlyHint: true`, although a check they
  answer is recorded once in Farol's own state. None of them touches a file, a
  command, a task or anything outside this Mac. OpenAI's
  [developer-mode guide](https://developers.openai.com/api/docs/guides/custom-mcp-server)
  (read 2026-12-24) says ChatGPT treats a tool without the hint as a write
  action and that write actions ask for confirmation by default, so dropping it
  would put a confirmation in front of each setup check. Its
  [server guide](https://developers.openai.com/plugins/build/mcp-server) wants
  the hint only where a tool cannot change state; a public app review could
  hold that against these three.
- The Read only message names the workspace by its label.
- `retry: "never"` stands on a read that got no result too; only the message says
  that the read can be repeated.
