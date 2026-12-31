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
