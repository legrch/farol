# Agent projects

`app/services/agent` says which projects an agent may work in now, whether or
not a route is saved. It grants nothing and starts no task. Nothing calls it
yet.

`Prepare` reads what the publication says to agents. Facts that refuse agent
work are that refusal, and no host is touched. Then one preparation serves all
callers at once, for at most 40 seconds, and ends with the engine. It proves the
Codex that asks, reads the facts again, makes sure that the shared server runs
and proves the managed program of that server, which is the one that works for
an agent. A caller that leaves gets `CODEX_AGENT_PREPARING` while the
preparation goes on. A finished preparation is not kept.

`Projects` prepares, attaches to the server and reads its models and projects.
The model is that of the saved policy, or the runtime's default where none is
saved. A root is listed where one project alone names it once, the longest
approved folder that holds it gives write access, and it is a repository of its
own with a commit. Any other root is left out without a word. The answer holds
at most 100 rows by root path and then project, and says when more were left
out for that reason. It is refused as `TASK_UNAVAILABLE` when the approval,
host, policy or permission moved during the call. `Close` ends the preparation
and refuses every later call.

A row is named by `p-` and the SHA-256 of its binding, without the device and
inode of its folders, and of its execution policy: `workspace-write` and no
questions. Another default model is another row.

## Grants

`infra/peers/publication.AgentGrants` turns one listed row into the grant of the
handoff, and grants the reading of stored work. Nothing calls it yet. It reads
the publication and measures the socket and folders; it cannot find, start or ask
a Codex.

`Execute` asks that the facts refuse nothing, that the host and approval
generations are those of the row, that the longest approved folder around the
repository gives write access under the row's workspace ID, that the row is of
this profile, host and home, and that the program proves handoff, message ID,
interrupt and an unattended turn. The grant is `workspace-write` with no
questions. Every check of its authority reads the facts again and asks the same,
and that the saved host, policy and origin are unmoved, and measures the server
that listens. A change refuses the grant; nothing is adopted.

`Journal` needs no full access. The workspace that holds the repository may give
read access alone, but carries no excluded path. It grants no control and no
capability, and its authority refuses everything but the reading of stored work,
which checks the publication and the folders of the binding.

A grant lives 12 hours from the start of one window that all grants share and
that moves an hour before it ends. The expiry of the published approval judges
nothing here: whether the approval still stands is asked of Computer for each
call.
