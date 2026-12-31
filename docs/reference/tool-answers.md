# What a tool answer tells ChatGPT to do

Every answer of the Computer MCP that is not `ok` carries a `message` beside its
`status` and `code`. ChatGPT reads it to decide the next call, so it says what is
known to have happened and the one next step. The words come from
[`failure.go`](../../apps/engine/modules/computer/domain/outcome/failure.go);
[`failure_test.go`](../../apps/engine/modules/computer/domain/outcome/failure_test.go)
holds every code that the sources can answer with, so a new code that is not in
its `testdata/codes.json` fails there.

`retry: "never"` in an answer is about the call that was made: the same operation
ID is never sent again. The one other word, `corrected`, is described below for
a command in the other mode's form. A read that got no result can be called again, and its
message says so.

An argument that a tool's schema refuses never reaches Farol. Such an answer has
no status: it is the MCP SDK's error text, which names the argument and the rule
it broke.

## A tool that this connection cannot serve

Every connection lists the same tools with the same words, because ChatGPT keeps
the list that it got when the owner connected Farol. A call of a tool that this
connection cannot serve, once its arguments pass, answers `refused` with
`connector_method_unsupported`. Nothing is asked of the engine and nothing is
written to the operations log. The message says what the owner can do:

| Tool and setting                                                       | Why it cannot serve                                                                                                                   |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| A command tool that Farol withholds although the owner has Commands on | Commands are on but unavailable right now because …. Tell the owner.                                                                  |
| A command tool, Commands neither Workspace only nor Full               | Commands are off. Do not work around it: ask the owner, who sets Commands in Setup → Workspaces.                                      |
| `computer_shell_list`, `computer_shell_input`, Commands Workspace only | This works only where Commands are set to Full access. Do not work around it: ask the owner, who sets Commands in Setup → Workspaces. |
| Another command tool, Commands on                                      | Commands are on, but Farol cannot run them now: ask the owner to look at Setup → Workspaces.                                          |
| A coding task tool, whatever Commands is set to                        | Farol was started without coding tasks, and changing Commands does not turn them on: tell the owner.                                  |
| Every other tool                                                       | This connection does not offer this now: tell the owner.                                                                              |

The message begins with "Nothing was done." for an effect and with "Nothing was
read." for a read. A read that looks back at an effect says before that that it
tells nothing about the effect, and ends with the warning not to repeat it.

`computer_shell_start` while Commands are off or withheld answers
`AUTHORITY_COMMAND_DENIED`, with the same reason. `coding_task_status` asked for
`includeResult` where the engine does not read the text answers the status, with
`connector_method_unsupported` in `resultUnavailable`.

## What each status leaves open

`refused`, `unavailable` and `unsupported` mean that this call did nothing.
`unknown` means that it may have. The sentence an effect adds:

| Tool                                           | Nothing happened                                                                          | It may have happened                                                                                                                                                               |
| ---------------------------------------------- | ----------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `computer_workspace_write`, `_edit`, `_remove` | This call changed nothing.                                                                | The change may have been made: do not send it again. Read it with computer_mutation_read first.                                                                                    |
| `computer_shell_start`                         | This call started nothing.                                                                | The command may have started: do not start it again, with this operationId or a new one. No handle came back to read it by, so check what it would have changed, or ask the owner. |
| `computer_shell_cancel`                        | This call cancelled nothing. Read the command with computer_shell_read for how it stands. | The cancel may or may not have reached the command: do not send it again. Read the command with computer_shell_read.                                                               |
| `computer_shell_input`                         | This call sent no input. Never resend an earlier write with unknown delivery.             | The command may have received some or all of the input. Do not send it again. Read the command output.                                                                             |
| `coding_task_create`, `_message`, `_continue`  | This call did not do what was asked.                                                      | The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.                                     |
| `coding_task_stop`                             | This call did not stop the turn. Read coding_task_status before any other request.        | The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.                                     |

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
effect again. `computer_connection_status` says instead that the call may have counted
toward connection confirmation and is safe to repeat.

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

`computer_shell_start` and `computer_shell_read` have one published form in
both command modes, because a client keeps the list it was given while the
owner switches Commands. The mode in force is checked at the call:

| Field                                 | Workspace only          | Full access        |
| ------------------------------------- | ----------------------- | ------------------ |
| `operationId`, `command`              | required                | required           |
| `relativeCwd`                         | required, inside folder | required           |
| `workspaceId`                         | required                | optional           |
| `access`                              | `"workspace"` or absent | `"full"`, required |
| `write`                               | required boolean        | refused            |
| `stdin`                               | optional                | optional           |
| `keepStdinOpen`                       | refused                 | optional           |
| `stdoutOffset`, `stderrOffset` (read) | up to 4194304           | any                |
| `tail` (read)                         | refused when true       | optional           |

A call in the other mode's form is refused with `PROCESS_ACCESS_MISMATCH`
before anything is asked or recorded, so no operation ID is used. Its message
names the mode in force and the form that it takes, and `retry` is
`corrected`: the caller may send the corrected call under the same operation
ID. No other refusal says so. The engine's connection server does not say it of
a start under an operation ID that it already sent and holds: that one answers
`unknown`. Where Commands are off or verification only, it refuses every start
with `AUTHORITY_COMMAND_DENIED` and `retry` `never`. Absent `access` is never read as Full. Full's
login shell can write anywhere the owner can, use the network and read the
login environment for up to 12 hours; its directory can be absolute or
relative to the selected workspace or, without a workspace, the owner's home.

The desktop connector has no `computer_shell_input` and reads by position
only: it refuses `keepStdinOpen: true` and `tail: true` under Full access with
`PROCESS_INPUT_INVALID`.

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
- `computer_connection_status` sets `readOnlyHint: true`. It observes current
  access without reading workspace files or running commands. Farol can record
  the first successful observation on the connector socket in its own settings.
- The Read only message names the workspace by its label.
- `retry: "never"` stands on a read that got no result too; only the message says
  that the read can be repeated.
