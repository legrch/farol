# Local Claude

Claude Code and Claude Desktop on this Mac can use the folders and commands the
owner allows in Settings → Claude. It is off by default.

## Who can use it

The connection is a private socket of the signed-in Mac user. Any program that
runs as that user can use it, and the page says so. Farol never starts for
Claude: while it is closed, every tool answers that Farol is unavailable.

Only the installed Farol offers the setup command that adds Farol to Claude Code.
Claude Desktop uses the same program. Both have one identity, `claude-local`, and
one set of rights.

## What it may do

- **Folders** are chosen from those already in Farol, each read only or read and
  write, never wider than the folder is in Farol.
- **Commands** are off or `Workspace`: they run under the sandbox, in a folder
  that this build has checked, without network.
- Full access given to ChatGPT does not reach Claude. Coding tasks are not
  offered.

`domain/claude` derives these rights from the owner's approval at every read.
The raw approval in the access store is never changed for Claude. The tools that
Claude is shown and the methods its socket serves both come from the derived
rights, so a tool called by name is refused like one that is not listed.

`app/capabilities/claude` holds the saved choice and evidence that narrow those
reads. Settings pauses Claude access before it saves or adopts a document that
changes these rights. A start waits for the saved choice and the matching
approval. Turning access off also clears a failed start on the page.

## Life of the connection

A session belongs to one saved Claude choice and one publication of the
owner’s approval. A new choice, a change of rights or a withdrawal ends the
session and its commands before another opens. Renewing the expiry keeps
the session.

When Claude leaves, its withdrawal waits for any publication in progress.
Farol reads the current store revision just before it writes the approval.
A participant that leaves between withdrawal and publication can therefore
advance the revision safely.

If a start fails, Farol shows the failure until the choice or the approved
rights change. A pause during a save and a new publication of the same rights
keep the failure.

At shutdown Farol refuses new commands, withdraws the launch, closes the
session and waits for the commands. After five seconds the page shows any
missing confirmation. Farol checks again every 30 seconds while it runs.
Quit and update cancel pending reads and wait for the settings follower and
the session worker before they close the connection. If the worker finishes
without proof, Farol reports an unconfirmed stop.

Activity shows Claude’s calls and the filtered text and working folder of each
command. The owner can stop a command there even after turning access off. The
socket takes the records of Claude’s own calls. It does not tell Claude the
names of the owner’s folders.
