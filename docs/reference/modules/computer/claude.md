# Local Claude

Claude Code and Claude Desktop on this Mac can use the folders and commands the
owner allows in Settings → Claude. It is off by default.

## Who can use it

The connection is a private socket of the signed-in Mac user. Any program that
runs as that user can use it, and the page says so. Farol never starts for
Claude: while it is closed, every tool answers that Farol is unavailable.

The page copies one command that adds Farol to Claude Code. Claude Desktop uses
the same program. Both have one identity, `claude-local`, and one set of rights.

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

## Life of the connection

The service `claude` follows the saved choice. A change of rights ends the
session with its commands before the next one opens. The order of an end is:
refuse new commands, withdraw the published launch, close the session, wait for
the commands.

- A start that failed is not tried again until the choice changes.
- An end that is not confirmed in 5 seconds is shown as such and collected every
  30 seconds. Nothing opens meanwhile, and no command is repeated.
- Farol's quit and update end Claude's session before the connection to ChatGPT.

The owner sees Claude's commands in Activity beside those of ChatGPT and can stop
each of them, also after access was turned off.
