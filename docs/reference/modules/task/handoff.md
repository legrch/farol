# Task handoff

The `handoff` service shows a connector participant the owner's coding tasks
that no Chat turn started. Farol saves tasks, operations and final answers in
the Task journal. An authorized participant can find them across chats.

## Connector clients

The trusted slot supplies the client at creation. The task keeps it in
`Admission.Binding.Client` and every operation in `Intent.Admission.Client`.
ChatGPT omits this member, preserving journal bytes and intent fingerprints.
A missing member means ChatGPT. The only other client is `claude-local`.
An unknown client or a change of client invalidates the record.

A slot can read and control only its own tasks. A foreign task or operation
reads as absent. Reusing the other client's operation ID returns
`TASK_OUTCOME_UNKNOWN` and sends nothing. Both clients share the operation IDs
and the limit of one writer per folder. The owner and background collection
work across both clients using each task's stored admission.

## Where it is composed

The ordinary native desktop launch selects `see`, `create` and
`control`. It offers saved work, qualified starts and the message, continue and
stop of a task through the connector. It collects unfinished work in the
background. Without `see` the connector offers no handoff methods. Packaged, installed and live provider
qualification belong to the host.

Only the host pipe serves `task.owner.list`, `task.owner.stop` and
`task.owner.release` for [the owner](#the-owner), independently of connector
rights.

The methods are the typed contract `api/proto/task/v1/handoff.proto`, served by
`task/inbound/rpc/handoff`, which only decodes, asks once and encodes. What is checked
around each call below is the `Run` of the application service, and the one
lifetime of an engine belongs to the `profile` service.

- The connector's methods are registered on a connector slot only, never on the
  host pipe.
  `see` registers catalogue, list, status, result and operation. Adding
  `create` registers only the start method alongside those reads. Adding
  `control` to `see` registers create, message, continue and stop.
- Every call takes a lease of its slot and asks that the slot still has a
  publication, before the operation, inside it and again before the answer. A
  change asks the publication before it reads any grant. Every change takes a
  write lease.
- The grant of the saved route is read from the live publication on each call. An
  approval policy of it other than `untrusted` or `on-request` gives no grant.
- A connector start needs Full command access, a live participant with
  mutation ownership, write access to the folder and no excluded paths in
  the approval or participant grant. Create also needs the
  proof that Codex gives back the message ID it was sent
  (`codex-message-schema/v1`), continue needs that and the follow-up proof, stop
  needs the interrupt proof, and a message needs nothing beyond the grant. See
  "What the grant offers" for where the proofs come from.
- Codex gets the lease less two seconds: a change that would be sent later is
  refused, and a look that takes longer leaves the answer to the journal.
- Once a Stop of the connector stands, no further change is sent to Codex for a
  call under way, also while the grant still stands: a change that takes access
  away stops a running connector before it withdraws the approval, and waits for
  that call. The Stop does not wait for a slow Codex: it ends every wait of the
  call for Codex, and a change's wait behind another call. A read answers nothing
  then; see "Lost answers" for a change. A start that Codex answered before is
  recorded and stays known. The owner's own stop of a task goes on.
- The handoff has one Task lifetime, so the journal is opened once, and one
  scratch directory, where the clients of the lifetime work. The lifetime opens
  on the first call.
- At the end of a run and before retirement the handoff takes no more calls. A
  change under way sends nothing further, except a stop. It waits up to five
  seconds for a change under way, ends the lifetime, which cuts the reads, and
  joins every call, all within nine seconds. Then the lifetime closes the
  scratch directory, with two seconds of its own.
- At the end of a run the handoff goes first: it takes no more calls and waits
  for the change under way, whose outcome is recorded under the publication. The
  publication is withdrawn next, before anything waits for the handoff to end,
  and the connector is shut down last. A retirement withdraws nothing before the
  handoff has ended.
- What did not end or return in time leaves the end unknown, and so does an
  opening that was not plainly refused. The scratch is then not released. A call
  that meets such an opening answers `TASK_OUTCOME_UNKNOWN`.

The answer to a change follows its receipt: `outcome_unknown` answers `unknown`
and a refused receipt `refused`, both with the data. A caller that lost its lease
or publication during a call gets no data; a change that ran answers
`TASK_OUTCOME_UNKNOWN`, whatever it met, or `TASK_OPERATION_IN_PROGRESS`.

A failed preparation of agent work is named, for nothing of a task was sent.
`TASK_FULL_ACCESS_REQUIRED` and `TASK_AGENT_WORKSPACE_UNAVAILABLE` answer
`refused`; `TASK_AGENT_PROJECT_UNAVAILABLE` and `TASK_AGENT_MODEL_UNAVAILABLE`
answer `unavailable`. So do the `CODEX_DAEMON_*` codes, `CODEX_AGENT_PREPARING`,
`CODEX_HOST_NOT_CONFIGURED`, `CODEX_HOST_RECHECK_REQUIRED` and the codes of the
check of a Codex executable, each under its own code, also where
`TASK_UNAVAILABLE` wraps it. `CODEX_DAEMON_START_UNKNOWN` is about the shared
server, not about a task. The checks before a send can also report
`CODEX_SELECTION_CHANGED`, `CODEX_CONNECTION_UNAVAILABLE`, `CODEX_MODELS_UNREADABLE`,
`CODEX_PROJECTS_UNREADABLE` or `CODEX_ACCOUNT_CHANGED` as unavailable.
Only the code is told. Every other Codex code
(task source, socket, proxy, route, observation) can come after a native effect
and answers `TASK_OUTCOME_UNKNOWN`, as does anything joined with it. Message,
continue and stop prepare it too, where they go over an agent's grant, and tell
its refusals. Status, result and the
background reader prepare it to observe a stored task and tell none of its
refusals: the stored row answers.

## Projects and starts

The list and the start stand on the projects of the running Codex, which the
[agent capability](agent.md) reads. The saved route serves neither, but the repeat
of a start that was made over it.

A catalogue asks the caller, lists the projects, keeps those whose folder the
participant may work in and asks the caller again. A project whose folder is
refused for itself is left out. A row has an opaque `projectId`, the folder, its
revision, the model and effort, `workspace-write` and `never`. `create` is offered
where the revision was read and the program gives back message IDs. A launch that
may control tasks also offers in a row what else the program proves: `message`
with that proof, `continue` with the follow-up proof as well, and stop with the
interrupt proof. A task is asked
for them only as its status says. A list holds 100 rows, and `partial` says that
the participant may work in more. An
empty list carries why: `TASK_FULL_ACCESS_REQUIRED`,
`TASK_AGENT_WORKSPACE_UNAVAILABLE`, `TASK_AGENT_PROJECT_UNAVAILABLE` where no
project is left, or `TASK_CAPABILITY_UNAVAILABLE` in a launch that may not
create, which starts no server. A Codex that cannot be found or prepared fails
the call under its own code, so `CODEX_AGENT_PREPARING` never reads as no
project. Any other failure of the look is `TASK_UNAVAILABLE`, in a create too,
for nothing was sent. Commands that are off, or on without Full access, are
`TASK_FULL_ACCESS_REQUIRED`.

A create of a new operation lists the projects again, before it waits for its
turn and within the execution part of the call. An ID that is not listed is
`TASK_AGENT_PROJECT_CHANGED`, refused. Behind the turnstile the
[agent grants](agent.md#grants) measure the publication, the folder approval and
the server again, and the participant is asked about the folder as for every
change. The journal keeps the Codex project ID, never the listed one. Nothing
listed or prepared is kept.

A repeat of a stored create lists no project. It accepts the listed ID of the
stored binding, or its Codex project ID, and is answered over the saved route
while it covers that binding, and else over an agent's grant of it, for which a
Codex may be started. Where that cannot be had, the answer
is `TASK_OUTCOME_UNKNOWN`.

## Words

- **Operation ID:** chosen by the caller for one request. A repeat with the same
  ID is the same request.
- **Task ID:** `t-` and 24 hexadecimal digits, derived from the profile and the
  operation ID of the create.
- **Dispatch ID:** the operation ID of the create or continue that started the
  current turn.
- **Accepted:** the intent is in the journal. **Started:** Codex answered with a
  turn. The two are never the same field.
- **Pending:** the action whose outcome is not known. A task has one at most.

## Who sees what

A read and a change see different tasks. Both show only a task of the same owner
that has no Chat parent. Every other task answers `TASK_NOT_FOUND`, as one that
never existed.

Status, result, operation and list read a Codex task by the journal grant of the
binding stored with it, from
[the agent grants](agent.md#grants): its folder has to be readable under its
workspace ID, whatever project, model or policy is selected now. The folder is
bound by its path and Git common directory, so a renumbered volume hides nothing.
A folder that is gone or replaced, that has another Git common directory, or that
is withdrawn or excluded for the participant hides its rows alone, and a read of
one of them answers as an ID that never was. That is `TASK_NOT_FOUND`, and
`TASK_OUTCOME_UNKNOWN` while the journal cannot tell whether its last write
arrived. A publication that cannot be asked fails the call, a whole list too.

The grant, the participant and the folder are asked before Codex and before
anything of the row decides an answer. A read of one row asks them and the caller
again before it tells the answer or its own failure. A list asks once for each
binding, and every grant whose rows it speaks of, also that of the row that only
sets the next page, is checked again before the answer: one that is lost by then
makes the whole list `TASK_UNAVAILABLE`.

Message, continue and stop go over the binding stored with the task. A task
that is not in the journal, is not the owner's, or whose folder refuses the
caller answers as an ID that never was, and no Codex is looked for. The live saved
route goes first while it has control and exactly that binding: project, folder,
model and policy. A newly approved route can cover earlier records at the same
paths after a reboot renumbers a volume. It is the only way to a task in a linked
worktree apart from its project, which no agent grant reaches. Otherwise the
[agent capability](agent.md) finds the Codex before the call takes its turn, and
behind the turnstile the agent grants make the grant of work on the stored
project. It has to be of exactly the stored binding, or the answer is
`TASK_IDENTITY_MISMATCH`. A message and a continue may start the shared
server; a stop never does, and without one nothing is stored and it answers
`CODEX_DAEMON_UNAVAILABLE`. Full command access, a participant who may write to
the folder, the repository proof, the lease and the caller are asked on every
path and again before the write to Codex. Changes to a task still require the
exact original binding. A grant with control is asked for that write access also
where its own sandbox is read-only, so a saved read-only route gives no control of
a turn that may write to a participant who may not.

A task that an earlier Farol started over a saved route may be continued like any
other. A turn over an agent's grant runs under the agents' sandbox,
`workspace-write`, and approval policy, `never`, whatever its earlier turns ran
under.

A stored answer may be read wherever its folder may be read: the journal grant of
a read asks neither a command mode nor the approval of Git history, shell, network,
write access or mutation ownership, for the approved folder and a repository below
it alike. Computer answers that as a
[fact of its own](../computer/authority.md#where-an-agent-may-work), and the grant
names no sandbox or approval policy, for it executes nothing. Control is another
question, and over a repository below the approved folder it needs Full command
access.

The caller and the live grant are asked before anything is read and again before
the answer is given. For a change they are also asked when the intent is stored
and last before the write to Codex. What the started turn reports later is stored
under the grant alone.

One thing is told across grants. A create is refused with `TASK_PROJECT_BUSY`
while a task writes to the same folder, or may, whoever started it. The
owner can release the folder of an unresolved start as described below. A folder
inside that one or around it counts as the same: `/a/b` and `/a/b/c` exclude each
other, `/a/b` and `/a/bc` do not. A worktree below its project is such a folder.
Paths that differ in letter case only are different, as for a grant. The journal
checks that in the update that stores the create, and the same for a continue.
Existing tasks remain readable. Stop is available for eligible running turns.
The refusal names no task. A Chat is refused the same way, for a start and for a
next turn, where a task without a Chat parent is at work: it answers
`TASK_PROJECT_BUSY` as `refused`, for nothing was stored. Two tasks of Chats may
share a folder.

## What is seen now

A list always comes from the journal and observes nothing. When the journal
cannot tell whether its last write arrived, the list is `TASK_OUTCOME_UNKNOWN`.
Status and result return saved progress, and ask for a grant to observe only
where the row is running or pending, or, for a status, where evidence is asked
for. A status of an ended row that could be continued asks too, in a launch that
may control tasks. An ended row asks no Codex otherwise.

That grant is the saved route while it covers the binding of the row and gives
control. Otherwise the [agent capability](agent.md) prepares the Codex, and the
agent grants make the grant of work on it. The preparation may start the shared
server only in a launch that may create or control tasks; a launch that may only
see starts none. The
project of the row has to be one the participant may control. It is asked for
before the call takes the turnstile. Without it, or while another call holds the
turn, the response gives saved progress with `Observed` false and no unverified
evidence; a running or pending row has `Observed` false then.

The whole look, from the grant to the evidence, has 12 seconds, and ends two
seconds before the caller's deadline where that comes first. A look that runs out
answers the row as the journal has it then and reads no evidence, and so does one
whose preparation is still under way. A caller that has left is told nothing.

A status offers actions only in a launch that may control tasks, and only those
that a change would be admitted to do over the grant the row was looked at with.
For an ended row that could be continued, a status looks at its Codex to tell so.
The actions are asked last, after the look and the evidence: the grant has to
have the exact binding of the row and to hold still, for this caller with
control, once they are computed. Anything else offers nothing and fails no
status. A turn's own approval policy is not stored, so `MayNeedApproval` of a
running turn is true unless the live saved route has the row's binding and its
policy is `never`.

A journal reader needs read access to the folder of a task even when commands are
off. A missing or replaced Codex socket leaves reads available. Provider access,
controls and owner stop retain their own full verification. If the result request
reveals lost access, the combined MCP response also withholds the earlier
status.

A definite page, size or content limit can leave a completed turn without
retained text. Running out of paging time is inconclusive. The saved lifecycle
stays unchanged so a later observation can read the remaining answer.

## What an ended turn reported

A journal-only status reports `turn_not_seen_ended` for an unseen end and
`unreadable` for unavailable evidence of an ended turn. A status that asks for
evidence and has a grant to observe reads what Codex stored of the turn that its
`reference` names, once that turn is seen to have ended and no outcome is
pending. It carries the exit codes of command items, the names of changed files
under the project folder, counts, and the gaps.

All of it is **as Codex reported it**, which is what `reportedCommands`,
`reportedExitCode` and `reportedPaths` say. Farol has seen no process exit and
looks at no file. Paths are never all that changed: a command writes files too,
and `failedFileChangeCount` counts file changes marked failed, some of whose
files may have been written and none of whose names are given.

The read is slow and opens a connection to Codex of its own, so a status does it
only when asked, and then says in `evidenceState` what became of it:

- `read`: `evidence` is there.
- `unreadable`: the turn ended and what it reported could not be read now. This
  is never that the turn did nothing.
- `turn_not_seen_ended`: nothing was read, for no end of the turn is seen.

One evidence read runs at a time, and another is told `unreadable` at once. The
read takes at most three quarters of the look's time that the close of its
connection leaves, and is not started with less than a second, so that the status
itself is still answered. A connection that does not close ends evidence reads
until Farol restarts. It needs the Codex message witness. The rules of what is
given and dropped are those of
[the Codex client](infra/clients/codex.md).

## Lost answers

An operation is claimed for one call at a time; a second call meanwhile gets
`TASK_OPERATION_IN_PROGRESS`. A stored operation answers with its receipt, in
this engine run or a later one, and is never sent again. It is answered over the
saved route or the agents' grant of its own binding, as above; a repeat of a stop
starts no server. The same ID with another
project, task or message is `TASK_OPERATION_CONFLICT`. A journal that cannot be
read answers `TASK_OUTCOME_UNKNOWN`, and so does the repeat of a stored operation
that cannot be checked or shown because Codex or the grant has changed, or the
grant is over.

Farol asks the caller and the grant once more right before it writes to Codex. An
effect that it keeps back there, or on the way there once it is stored, is refused
with `TASK_NOT_SENT` before the work is sent. After a create or a continue the folder
and the task are free again, and after a message or a stop the turn runs on and
takes another one, also when the caller is gone for good by then. Where the
control of the turn was closed while a message was being stored, the message is
refused the same, and the turn takes no other one: it can be stopped, and a
continue follows it once it ended. A create may
leave an empty Codex thread, which nothing names any more. A continue first
loads the stored thread with `thread/resume`. If Codex refuses the load, its answer
is lost or the settings differ, the operation is refused with `TASK_NOT_SENT`.
The previous dispatch can be continued again and the folder is free. Once
`turn/start` begins, a missing answer leaves the outcome unknown.

A Stop of the connector ends the wait for such an answer, not the work: Codex
runs on what it took. A change whose intent is not stored yet answers
`TASK_UNAVAILABLE`: nothing was sent. After that it answers unknown, and a status
over the next connector tells what became of it; one that was stored and not sent
is refused there with `TASK_NOT_SENT`. The client of the task goes with the wait,
as with every lost answer.

The journal is bounded and removes nothing by itself. A create, a continue or a
message that it has no room for answers `TASK_UNAVAILABLE` too: nothing was stored
or sent. It keeps room for the stop and the end of what runs. An answer that was
lost while the journal wrote stays unknown.

An authorized observation during status, result or a change can settle a
pending operation. Lists and operation reads consult only the journal.
A foreground read ends with its call. A lost reused connection can be replaced
once for a read. No observer resends an effect.

In a `see` plus `create` or `control` composition, the first handoff
opening by the owner or connector starts one background reader. Opening,
dispatch (including a lost reply), successful publication, amendment and
restoration wake it. Wakes coalesce. Each wake grants a window of up to 12
hours with a 10-second pause before each look and at most 20 seconds per read.
A pending create without a thread never requested a turn. The reader or a
competing start can claim that operation once its caller has left. The journal
checks the exact snapshot and empty lineage before closing it as
`TASK_TURN_NOT_STARTED`, even if the grant changed or disappeared. This
requires no provider call. For provider observations the reader takes one task
per look in rotating task ID order and gets its grant outside the turnstile. It
never starts a Codex server. It keeps the grant for the next look and checks it
again before it uses it. A task whose folder, project or identity is refused
is passed over, at most once round; any other failure, a missing Codex included, puts the
reader to sleep until it is woken. A released start still gets a look alongside
the next agent. A missing proof in the create-only composition sends nothing. The
reader sleeps when no eligible work remains or it cannot read the journal.
Retirement cancels the reader. It never dispatches work.

The journal records only established outcomes.

| Lost answer      | What is read                        | Outcome                          |
| ---------------- | ----------------------------------- | -------------------------------- |
| create           | no thread was recorded              | refused, `TASK_TURN_NOT_STARTED` |
| create, continue | its recorded turn observed          | known                            |
| create, continue | new turn identified and observed    | known                            |
| create, continue | anything else                       | stays pending                    |
| message, stop    | the acknowledgement was recorded    | known                            |
| message          | its turn has its ID                 | known                            |
| message, stop    | the turn runs                       | stays pending                    |
| message          | the turn ended, read whole, without | never known                      |
| message          | read to the client's bound, without | never known                      |
| message          | the turn ended and cannot be read   | stays pending                    |
| message          | the message proof is not measured   | stays pending                    |
| stop             | the turn was interrupted            | known                            |
| stop             | the turn ended otherwise            | never known                      |

A thread is recorded before a turn is asked for in it, so no thread means no
turn. A send names its message with its operation ID, and Codex gives that ID
back with the turn. A turn without it may be the owner's. A next continue has
another operation ID, so no ID names two messages.

A message that steers is named the same way, and the turn gives its ID back with
it. A history that could not be read is never taken for one without the message:
the message stays pending, its task running and its folder held, until a status
reads it. A turn longer than the client ever reads, in items, in the size of one
page or in the time of a look, is judged by what was read. A turn that still runs
can be stopped all the same. The proof that Codex gives the ID back is held in
memory, so after a restart of the engine it is missing until Codex is checked
again, and a message is not looked for without it: it stays pending like one in a
history not read. So it does after a check that could not read the message
schema. A Codex whose schema was read and gives no ID back shows nothing, and its
lost message is never known once the turn has ended.

A thread that shows no newer turn proves nothing: Codex may still run what it
took. Such a create or continue stays pending and is never sent again. It holds its folder until the owner
releases it or the turn is seen to end. Status says so with three fields: `Pending` names it, the task is not
`Observed`, and no action is offered. A controller can settle it by finding
the turn. If the request was lost on its way to Codex, the operation stays
pending. The journal stores no intent timestamp, so restarting the machine
does not settle it.

**Never known** is told as an unknown outcome with the code
`TASK_OUTCOME_NEVER_KNOWN`. A turn that completed says nothing of its lost stop:
Codex may have taken it. Whether the turn has ended is told apart. Asking again
brings no other answer, and nothing is sent again. The journal stores it as a
refusal, and `Receipt.Told` in the domain is the one place that translates it.

A create also names the Git revision the caller saw. Another one is refused with
`TASK_REVISION_CHANGED`. This is a check at one moment, not a lock. The revision
is not stored, so a repeat is answered whatever revision it names.

## Message, continue and stop

Each names the dispatch the caller saw; another one is `TASK_DISPATCH_CHANGED`.
What the status does not offer is `TASK_STATE_REFUSED`. A message steers the
running turn, in the engine run that started it and while no outcome of the task
was lost in that run. A message or a stop that is refused before it is stored
costs the turn nothing. A continue starts the next turn after one that completed,
failed or was interrupted, in any run. Farol checks the latest turn before
and after loading the thread, then asks once for the next turn.

A stop is three facts:

- **Requested:** the stop is in the journal. The turn takes no message any more,
  also when Codex refuses the stop.
- **Acknowledged:** the receipt is known. Codex took the stop; the turn may still
  run.
- **Ended:** the turn was seen to have ended. It may have completed before the
  stop reached it.

A turn that is seen to run can be stopped after a restart, without the client
that started it, and while the outcome of a message or an earlier stop is not
known. That one is never known once the new stop is stored, in one step with it: a
stop that is refused before that gives nothing up. An acknowledged stop is not
sent a second time. A turn whose end Codex reported takes no stop, and none is
offered, although Codex may list it as running for a while: the journal keeps that
report, and in one run of the engine so does the memory of its clients, also of
those that were closed. A turn that is not known cannot be stopped here. A journal that cannot tell
whether its last write arrived takes no stop until the engine is started again.

## The owner

Home shows the owner's coding agents. List, Stop and Release folder use the
host pipe. None needs a slot right, lease or publication. No connector can
offer them.

- **List** reads the journal and asks no provider. It has every task of the owner
  that has no Chat parent, whatever folder or model is granted now, at most 50:
  those that may be at work first, then the last heard of. A row has the folder
  the task writes to, `startedAt`, `seenAt` and `canStop`. `reportedLifecycle`
  is the end Codex reported of the current turn while nobody looked. It stands
  only beside a `lifecycle` of `running` with no create, continue or resume
  pending, and `canStop` is then false.
- **Release folder** is offered for a pending create with a recorded thread
  or a pending continue, without a known new turn. The owner confirms that
  the agent may still be changing files. The window sends the exact
  `release` selection from that row to `task.owner.release`. It names the
  task and original operation, a fingerprint of the exact task and admission
  bindings, and the revision of the whole journal. The original dispatch
  cannot be in progress. The journal compares the selection and writes the
  release time and selected revision on that operation in one update. A
  stale selection changes nothing. Repeating the same selection answers
  the recorded time, even after a restart.

  The task stays pending and its outcome unknown. The row shows
  `releasedAt` instead of another release. No provider is contacted and
  nothing is stopped. A different operation can start in the folder under
  the usual checks. The old ID never dispatches again. Observation still
  identifies a late start by its original message ID. The journal saves the
  exact turn, ends the waiver and invalidates outstanding release selections
  in one write before reading the turn's state. The original release still
  answers a repeated request. If that read fails, the receipt stays uncertain
  and the folder stays occupied. Both agents may be running by then.

- **Stop** requires an explicit owner click. Each click gets a new operation
  ID and targets the exact thread and turn of a task Farol created. The
  request and reply use the same format as `task.handoff.stop`. A changed
  model, project or folder alone does not prevent the request. When Farol
  can establish turn order, a newer running turn rules out the selected
  turn. The stop-only route lacks that proof and may send the interrupt
  even if another turn is listed as running: it stands on Codex keeping
  an interrupt to the turn it names, which the
  [interrupt proof](#what-the-grant-offers) asks of its version.

  A refused stop retires its client. A stored stop is never sent again.
  Farol reports refusal only for a stored refusal or a request it knows
  it did not send. A lost answer remains `TASK_OUTCOME_UNKNOWN`.

`startedAt` and `seenAt` are the first and last reports of Codex that the journal
retains. Either may be missing. The owner release time is separate and does not
change the order of provider reports.

A stop needs a way to Codex, which `HandoffOwners` gives. It is no permission.
While a current route names the folder, model and policy of the task and carries
the interrupt proof, it is the live publication under both rights. Where no
current route gives that, because none names the task or the one that does ran
out, is refused or carries no interrupt proof, it is a selection that can only
stop:

- it is of the binding stored with the task, with the Codex file, socket path and
  private folder that a grant of this run was read with while its route was live;
  a late read of an older route replaces nothing;
- over a read of the saved route the server is the one that listens at that path
  when the grant or its recheck asks, so a replaced Codex server does not end
  the way. A read an agent was granted under, and one a stop looked for, keep
  the server their program was proven for: once another one or none listens they
  give no way, and a press looks afresh;
- it proves Codex and the turn, not the folder: the file, the socket and the
  private folder at every use, and with Codex exactly this thread and this turn.
  A folder that moved, a branch or HEAD Farol does not follow, and a model or
  project that Codex lists no more hold no stop back;
- the file is measured again at every use, and the interrupt proof is the one of
  that read, or the one the desktop measured last of the same file, in a launch
  with or without the rights. A proof measured of another file leaves no way over
  that read;
- it checks the turn and requests an interrupt for its exact ID. It sends no call that starts or
  steers a turn and reads no item of one. The connector's grants never come from
  it, and it has no expiry of the route.

The same selection is taken beside a current route that does not pass: a stop that
the route's proofs refuse is asked again over it, under the same operation ID, so
it is sent once at most. The engine then opens a client of its own for it, and the
one of the running turn is closed. Create, message and continue never go over it:
its client refuses them, its connection sends none of their calls, and its grant
offers a cancel alone.

A task stored under other device or inode numbers than the route was read with,
as after a volume was renumbered, takes nothing from that read: Codex is written
to only under the binding the task was started with, which the search below keeps.

It takes no answer, so a turn that completed by itself stays `running` in the
journal until a current route reads it. Nothing of it is saved.

Where nothing read in this run gives that selection, as after a restart of the
engine with the route already gone, or where the read held is refused, a press of
Stop looks for the shared server ([Reach](agent.md)) and never starts one:

- the binding is the one stored with the task, with no device or inode measured
  anew and no folder needed, and the private folder is this run's own;
- it asks no publication, approval, model or project, and gives a cancel alone;
- the file is the managed program of the server, so the proof the desktop
  measured of the Codex of the settings is not asked of it, nor of a read an agent
  was granted under;
- what was found is held like any other read, and only a stop reads it. It is
  not held where its server is no longer the one that listens. Codex is looked
  for once per press, before the stop takes its turn;
- a held read is checked before it is taken, so one whose program was replaced
  since, as by an update, is looked for anew.

So `canStop` is true for a running turn that is known and takes a stop: it says
that Farol will try. A press that finds no Codex answers `TASK_UNAVAILABLE`,
stores and sends nothing, and the next one may try again. The list itself looks
for nothing.

## Restarts

A restart preserves recorded work and unresolved claims. It never repeats a
start. The ordinary launch reads the saved journal on demand. The first
handoff opening resumes collection in a start-capable launch, even if
the previous caller disconnected. A later proof or restored publication
wakes that reader without another handoff call. Quit ends observation without
waiting for the provider turn to finish.

## What the grant offers

Create and continue need the message proof of the published Codex, stop needs its
interrupt proof; a Codex without one has that action refused by name, and keeps
the rest. Both are read from the schema the Codex generates when the host is
checked. They are saved nowhere: the engine holds the last ones measured,
also for the owner's stop. A start-capable launch adds them
to publications of the same executable. After a restart each action waits for
its required proof. Saved answers remain readable throughout. A create-only
grant needs the message proof before it can observe. A full controller can
look for a lost turn while the proof is pending.

The interrupt proof is the schema and the version. The schema only says that
`turn/interrupt` has a `turnId`. On 31 December 2026 a real `codex-cli 0.180.0`,
with a local stand-in model, refused an interrupt that named an ended or an
unknown turn while another ran (`-32600`, `expected active turn id X but found
Y`), let that turn run on, and interrupted the one that was named. Older versions
are unproven. So the witness is that of a version 0.180.0 or newer, but no
prerelease of 0.180.0 itself; any other Codex lacks it
(`CODEX_HOST_INTERRUPT_UNAVAILABLE`), for the connector, for the start of an
agent and for the owner's stop alike: a stop that may end another turn is no
stop. The version is that of the executable that was checked; a server at the
socket of a saved route is not asked for its own.
`tests/integration/handoff/interrupt_test.go` repeats the proof over the Codex
that `FAROL_TEST_CODEX` names, and is skipped without one.

The engine makes that check by itself, once in its life
(`computer/app/capabilities/settings/probe.go`). `computer.settings.document.publish`,
which the desktop asks for at each start of an engine, begins it beside itself,
whatever becomes of the publication, and waits for none of it. It is made where the
saved settings have a task route, no measurement of that file is held, and either
the launch may control tasks or the journal holds a task no Chat turn started that
is not seen at its end. In a launch that may not control tasks that last case serves
one thing, the owner's stop of the task, so the two belong together: without that
stop such a check has no reader. Where nothing is to be checked, the next
publication looks again.

Task runs the file and reads what it proves, as for the owner's check, and
publishes that as `task/inbound/peers/probe`. The program runs outside every lock
and holds back no start and no change. A runtime that retires or closes
gives it up, ends it with everything it started and waits for that; nothing is
taken from it afterwards. An engine started in the place of a lost one makes a check
of its own.

What was found is taken in the turn of the settings' changes and writes nothing to
the settings and withdraws nothing: the publication that serves them is told the
proofs in place, so a connector that runs keeps running. A call under way goes on: a
proof that joins is no change to it, while one that is gone or different is. A publication that could not be told is
told after the next saved change of the settings. That change is saved and
answered the same when the telling fails again, and withdraws nothing for it:
only the owner's own check, which states the proofs, publishes anew for them. A file
that is no longer the saved one, a version, protocol or schema that is not the saved
one, or a check that fails, gives no proof, is not tried again and tells the owner
nothing. A check of the owner's recorded meanwhile stands. The first schema proof that refused is a row of the operations log.

## Not built yet

- A stop that is stored and then kept back before its first byte has already
  settled the lost operation before it as never known, though the turn runs on.
  The turn can still be stopped, and takes no message, as after every lost
  answer.
- A journey of a stop that reaches Codex after a restart: the stand-in Codex has
  no `daemon` commands and no signed server program.
- A stored time of a task, so that the list is in the order of creation.
