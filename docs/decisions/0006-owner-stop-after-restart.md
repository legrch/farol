# ADR-0006: Owner's stop after an engine restart

Status: Accepted, option C.
Date: 2026-12-24, decided 2026-12-31
Scope: the owner's stop of [a handed off task](../reference/modules/task/handoff.md#the-owner).

## Question

Once the route of a task expired or was withdrawn, the owner can stop it only
with what the running engine read while the route was current. An engine restart
forgets that, while the turn may keep running in Codex. Should Farol store enough
to stop it, or should the owner stop it in Codex?

## What is missing after a restart

| Needed for a stop                        | After a restart with the route gone                                                                                                                                   |
| ---------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Folder, model, thread and turn           | Stored in the Task journal                                                                                                                                            |
| Codex executable, its digest and schema  | Stored in the settings; withdrawing the route keeps them                                                                                                              |
| Socket path and Codex home               | Not available: they are part of the route                                                                                                                             |
| Proof that this Codex takes an interrupt | Never stored: the desktop measures it again by itself only while the settings still have the route, expired or not; once it is withdrawn, only the owner's check does |

## Option A: keep the socket and home with each unfinished task

One record per task: task ID, socket path, Codex home and the digest of the
executable that the create used.

- Written before the create is sent, and removed once the task is seen to have
  ended. A create whose record cannot be written is refused, so no task runs that
  Farol could not stop.
- A file of its own beside the journal, readable by the user alone. Not a journal
  field: the journal refuses unknown fields, so an older Farol would refuse all
  of it.
- No executable path. It comes from the settings, and its digest has to equal the
  recorded one, so the record names nothing that Farol would run.
- The stop-only selection has to do without the approval facts of a route, which
  its check asks today.
- The new run needs a private scratch folder, which stays on disk like that of any
  run that used a route.

**What the record reveals.** Two local paths, which contain the user name. The
task's folders are in the journal already. There is no credential: Codex is
reached over a local socket that the user's own processes can open.

**What it allows.** Farol could reach the owner's Codex after the owner withdrew
the route, also in later runs. Farol's code limits that to looking where a turn
stands and interrupting it; the socket does not limit it. Withdrawing would then
mean that ChatGPT loses access and Farol keeps a way to stop, not that Farol
forgets the way to Codex, and the window has to say so. Whoever can write Farol's
state could point a stop at another socket and make it look taken while the real
turn runs on.

**What it still does not cover.** A Codex that was updated or removed since the
create, and a run in which the host check did not prove the interrupt. A task
started before the record existed has none.

## Option B: the owner stops it in Codex

No code, nothing stored and no new power. The window proposal already says "Stop
it in Codex." where it offers no stop. Two things are not known: whether a turn
started over the shared server shows in Codex's own window and can be stopped
there, and whether the owner finds it from what the row tells, which is the
folder and the times but not the thread.

## Proposed decision of 2026-12-24

Superseded by option C below.

Option B. Before the handoff is switched on for anyone, check on a real Codex that
a running handed off turn can be found and stopped from Codex's own window, and
record the result here. If it cannot, build option A.

## Option C: look for the shared server when Stop is pressed

Since option B was proposed, Farol works with one Codex server per account, whose
socket stands at a fixed place in the Codex home. So nothing has to be stored to
find it again.

- A press of Stop that finds no way in this run looks for that server, proves the
  Codex that answers and the program the server runs, and asks for the interrupt
  of the stored thread and turn. It never starts a server.
- The way it finds gives a cancel alone, needs no publication, approval or folder,
  and lasts for the run.
- Nothing is written to disk, so neither the paths of option A nor a way into
  Codex are kept over a restart.
- A held read is checked before it is used, so an updated Codex is looked for
  anew.

## Decision

Option C. A stop that finds no Codex stores and sends nothing, and may be pressed
again. Not covered: a turn on another Codex server than the shared one. A stop
against a real Codex after a restart is not proven yet.

## Not proposed

- Allowing the folder again. With unchanged settings it brings the stop back, but
  it also gives ChatGPT the folder again, the opposite of what the owner wants at
  that moment.
- Storing the whole route. It would keep an approval alive that the owner ended.
