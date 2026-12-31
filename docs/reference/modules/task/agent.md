# Agent projects

`app/capabilities/agent` says which projects an agent may work in now, whether or
not a route is saved. It grants nothing and starts no task. A launch of the
[handoff](handoff.md) composes it for its
[list and starts](handoff.md#projects-and-starts), as the port
`capability.AgentProjects`, and for the reading of stored tasks. It is made on
the first use and starts nothing by itself. It works in the Codex home of the
account, `.codex`, and keeps the folders of its checks and server commands in
`codex-agent` of the state directory. Retiring the handoff closes it, then the
daemon, then its search for Codex, before the lifetime of the handoff ends. Each
refuses everything new, cancels what runs and waits for it, together for at most
2 seconds; what did not end by then is reported as unknown, and the lifetime
ends all the same.

Everything here reads the publication's facts, whose expiry is that of the live
approval: without a renewal they end with it.

`Prepare` reads what the publication says to agents. Facts that refuse agent
work are that refusal, and no host is touched. Then one preparation serves all
callers at once, for at most 40 seconds, and ends with the engine. It proves the
Codex that asks, reads the facts again, makes sure that the shared server runs
and proves the managed program of that server, which is the one that works for
an agent. A caller that leaves gets `CODEX_AGENT_PREPARING` while the
preparation goes on. A caller whose context has ended begins and joins none. A
finished preparation is not kept.

`Projects` prepares, attaches to the server and reads its models and projects.
The model is that of the saved policy, or the runtime's default where none is
saved. A root is listed where one project alone names it once, the longest
approved folder that holds it gives write access, and it is a repository of its
own with a commit. Any other root is left out without a word. The answer is
in the order of root path and then project, and it is refused as `TASK_UNAVAILABLE` when the approval,
host, policy or permission moved during the call. Every other failure is that
too, beside its own cause, for a list sends nothing of a task. `Close` ends the preparation
and the reach under way and refuses every later call.

A row also carries the identity of the proven server, its socket's device, inode
and time, which is no part of its ID. `Projects` attaches to that server alone:
another one at the path is `CODEX_DAEMON_IDENTITY_MISMATCH` before a proxy
starts.

`Stored` answers what the reading of a stored agent task, and a message, a
continue or a stop of it, stand on. The binding
has to be a Codex one of this profile and host with one folder, the longest
approved folder that holds it has to give write access under its workspace ID,
and the folder, measured anew, has to be the bound one by path and Git common
directory. The answer carries the folder as measured, since a reboot may
renumber the volume. Then the Codex is prepared as `Prepare` does it, and the
publication is read once more. Neither the models nor the projects are asked: a
task is read even where its model or project is gone. The capability is the port
`capability.AgentWork`, by which the handoff asks this.

`Reach` answers the proven managed program, the socket of the shared server and
the identity of the server that the program was proven for, for the owner's stop of a stored task, a Codex one of this profile and host. It
asks no publication, approval, folder or model and never starts a server: without
one the answer is `CODEX_DAEMON_UNAVAILABLE`. It proves the Codex that a search
finds and then the managed program. Both have to carry the handoff and
interrupt proofs, and none that only an unattended start needs. The interrupt
proof needs
[codex-cli 0.180.0 or newer](handoff.md#what-the-grant-offers). It
takes at most 12 seconds, ends with `Close`, and callers that ask at once share
one search, never a preparation. The capability is the port
`capability.AgentReach`, by which the owner's way of the handoff asks this.

With `Begin` unset no server is started: the daemon is only looked for, and
without a server the answer is `CODEX_DAEMON_UNAVAILABLE`. There is still one
preparation at a time. A caller that may not start shares one that may; a caller
that may start takes a server or a refusal from one that may not, and begins its
own where that one found nothing.

The daemon's `Find` observes the server as `Ensure` does and never starts one;
without a server it answers false and no error. Both use one flight and share it
by the same rule. A caller of `Find` that leaves gets
`CODEX_DAEMON_START_UNKNOWN` only where the flight it shared had begun a start.

A row is named by `p-` and the SHA-256 of its binding, without the device and
inode of its folders, and of its execution policy: `workspace-write` and no
questions. Another default model is another row.

## Grants

`infra/peers/publication.AgentGrants` turns one listed row into the grant of the
handoff, and grants the reading of stored work. The handoff calls both. It reads
the publication and measures the socket and folders; it cannot find, start or ask
a Codex.

`Execute` asks that the facts refuse nothing, that the host and approval
generations are those of the row, that the longest approved folder around the
repository gives write access under the row's workspace ID, that the row is of
this profile, host and home, and that the program proves handoff, message ID,
interrupt (which needs
[codex-cli 0.180.0 or newer](handoff.md#what-the-grant-offers)) and an
unattended turn, and that the server proven for the row still
listens at its socket. The grant is `workspace-write` with no questions. Every
check of its authority reads the facts again and asks the same, and that the
saved host, policy and origin are unmoved. A change refuses the grant; nothing is
adopted: after a replaced server the next look prepares anew.

`Journal` needs no full access. The workspace that holds the repository may give
read access alone, but carries no excluded path. It grants no control and no
capability, and its authority refuses everything but the reading of stored work,
which checks the publication and the folders of the binding. A folder is bound by
its path and Git common directory: the device and inode are measured anew, since a
reboot may renumber the volume. A linked worktree of a saved route is read too.

A grant's selection lives 12 hours from the start of one window that all grants
share and that moves an hour before it ends. The grant also ends with the live
approval, which each check reads; a renewal at the same generation keeps it.
