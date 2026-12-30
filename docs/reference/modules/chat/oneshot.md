# One-shot ChatGPT operations

The operations that put one message, or one answer, between the owner and
ChatGPT, step by step: who takes the step and what the profile holds when the app
or the core is killed directly after it. A kill always loses what is held in
memory only: the preview, the account approval, the picked paths and the page.

The rules are the same for all of them:

- the record that permits a Send is durable before the Send is asked for;
- a Send whose answer is lost is unknown, and nothing asks for it again;
- a start after a kill reads and settles records. It drives no page.

`Go` is the core and `desktop` the Electron host. The rows state the order as it
runs at this revision; the rules of one record are in
[the ledger and the prepared task](README.md#chatgpt-operation-ledger).

## Read-only preview

`chatgpt.prepare-readonly-task`, on the click that chooses a workspace file. The
steps marked `prepare` are one command, `chat.readonly.prepare`.

| step                                                                 | owner        | a kill after it leaves                                           |
| -------------------------------------------------------------------- | ------------ | ---------------------------------------------------------------- |
| take the chat lane and the mark of the saved conversation            | desktop      | nothing                                                          |
| ask whether a preview may be made (`chat.task.current`)              | Go           | nothing                                                          |
| withdraw and forget a preview that is over (`chat.readonly.discard`) | Go           | its read intent withdrawn in Chat's journal                      |
| the file picker, then the lane and the mark again                    | desktop      | nothing                                                          |
| publish the approved folders (`publishCurrent`)                      | desktop      | a publication no turn used                                       |
| admit the read intent                                                | Go `prepare` | an admitted intent in Chat's journal, never promoted, never sent |
| read the file under that intent, write the prompt and bound it       | Go `prepare` | the same                                                         |
| hold the preview                                                     | Go `prepare` | the same                                                         |
| on any failure after the admission: withdraw the intent              | Go `prepare` | an intent withdrawn, or an admitted one that was never sent      |
| confirm the account the owner was shown (`chat.readonly.approve`)    | Go           | the same admitted intent; the approval is gone                   |

A new preview is refused with `CONNECTOR_STOP_REQUIRED` while a connector runs or
starts, before the picker and again after it; a preview that still stands is shown
as before. The publication is a new approval, and the connector's core serves only
the one it began with. The desktop's look is the early answer. Go decides: the
publication takes the reservation that a start takes, so that neither begins under
the other, and a refused one has withdrawn nothing.

After a failure whose intent was withdrawn the answer is a refusal with the reason
of that failure, and another file may be previewed. An intent that is not known to
be withdrawn is answered as unknown. Go keeps it, never sends it, and admits no
other intent beside it. The withdrawal may be asked again: Chat withdraws an intent
once and answers a repeat from its record. A repeated Discard asks for the preview
that is shown. One that is not shown, because the answer that made it was lost, is
taken back by the next `prepare` before it admits its own.

A withdrawal that was begun ends without its caller. One that met another Chat
write began nothing. A journal write whose own outcome is lost stays unknown for
the life of the engine, and every repeat says so.

## Read-only Send

`chatgpt.submit-readonly-task`, on the click that sends the preview. The desktop
looks at what only it knows and asks once; the steps marked `submit` are that one
command, `chat.readonly.submit`.

| step                                                      | owner       | a kill after it leaves                                   |
| --------------------------------------------------------- | ----------- | -------------------------------------------------------- |
| a running conversation, the profile of the start          | desktop     | nothing new                                              |
| judge the preview, the saved conversation and the account | Go `submit` | nothing new; the intent of a dropped preview withdrawn   |
| capture the model                                         | Go `submit` | nothing new: the capture is in memory                    |
| promote the intent to a turn                              | Go `submit` | a queued turn, not sent                                  |
| reserve the page                                          | Go `submit` | a turn that reserved a page, not sent                    |
| store the intent of the Send, then ask the page for it    | Go `submit` | the intent of the Send, sent or not: unknown             |
| the answer, frame by frame                                | Go          | the turn with what was retained; the next start reads it |

The window offers Send again only when Go answered that it queued no turn and
kept the preview. The decision must match both the preview and the click. A busy
writer returns `CHATGPT_CONVERSATION_BUSY` with `busy`. A refused turn returns
`CHATGPT_CONVERSATION_REFUSED` with `send`. Only a new owner click starts another
attempt. A late copy of a click gets its original answer, including its attempt ID.

A refused command envelope or any other preserved preview offers no second Send.
The owner can discard the preview. Go can drop it on expiry, a changed saved
conversation, required review, lost account verification or lost folder
verification. A confirmed drop lets the owner choose another file. A contradictory
drop leaves the preview and conversation on hold.

After the owner requests Discard, Send stays disabled. If admission refused
before withdrawal, the owner can choose Discard again when the preview is current.
If Go could not confirm withdrawal, the preview needs review. Discard can check
the withdrawal again without repeating its effect. A missing window reply keeps
the action on hold. After an engine restart the old preview can still be
discarded, even though it can no longer be sent.

Once a turn starts, the preview belongs to that turn. A failed read of the turn,
including a refused read, leaves the result unconfirmed. The desktop keeps the
conversation pinned when submission may have succeeded. Neither Send nor
Discard is available. The next start reads the retained record.

One command asks for one page. The page goes to the oldest queued turn, which keeps
it for its own Send. A turn that did not get the page, or whose promotion took
longer than four seconds, stays queued; the progress the desktop asks for next
sends it (`chat.conversation.observe`).

## Direct conversation and follow-up

`chatgpt.start-conversation` and `chatgpt.follow-readonly-conversation`. The desktop
admits the turn and then only asks for its progress, `chat.conversation.observe`. Go
decides what one step of it is:

- a Send of the turn that failed unknown: unknown again, and the page is asked nothing;
- the turn is released, unknown or ended unsent, or another step of it is under way:
  nothing. Neither is a step that another write held off ahead of its own first write
  a failure: the next one takes it;
- no Send of it was attempted, by the sender's own record: the Send, and the step ends
  there;
- otherwise: one look at the page, within the deadline the desktop gives. One that
  passed on the way refuses the look and never a Send. A turn that
  has its answer is still looked at until its page is released.

However often it is asked, a turn is sent once.

| step                                                    | owner        | a kill after it leaves                       |
| ------------------------------------------------------- | ------------ | -------------------------------------------- |
| take the lane and enter the task in Go                  | desktop      | nothing                                      |
| observe the account, twice, and compare                 | desktop      | nothing                                      |
| admit the turn (`chat.conversation.start` or `.create`) | Go           | a queued turn, not sent                      |
| reserve the page                                        | Go `observe` | a turn that reserved a page, not sent        |
| store the intent of the Send, then ask the page for it  | Go `observe` | the intent of the Send, sent or not: unknown |
| with five pages in use: leave the turn queued           | Go `observe` | a queued turn, not sent                      |

A step that no page was given is done, and its turn has ended without a Send: the
result says so and is acknowledged like any other.

The lane and the entry are held until the start or the follow-up is answered, so a
drain that begins meanwhile finds the task. While Go holds tasks off neither
reaches the page, and the prompt stays with the owner. A follow-up observes no
account.

## Reset, and the result of an earlier run

| operation                     | steps                                                                                       | owner   | a kill between them leaves                |
| ----------------------------- | ------------------------------------------------------------------------------------------- | ------- | ----------------------------------------- |
| `chatgpt.reset-conversation`  | remove the saved conversation and give its operation up in one command, then empty the page | Go      | the record gone; the page is empty anyhow |
| `chatgpt.recover-task-result` | show the result that the start read from the ledger                                         | desktop | nothing: it writes nothing                |
| `chatgpt.ack-task-result`     | record what the result says of ChatGPT in the settings, then acknowledge in the ledger      | Go      | the settings written, the result kept     |

A reset is one Go command and the emptying of the page. At startup and again
on acknowledgement, Chat asks Computer to save the observation when the record
has a result. The desktop shows the recovered result. Go coordinates the save
and the ledger acknowledgement.

No control of the window sends the reset. It is kept because nothing else ends a
stored `dispatch_intent` that has no result: the start leaves it and
`chatgpt.ack-task-result` acknowledges a retained result only. Go also has the
writing calls of the prepared attachment task (`chat.task.prepare`, `submit`,
`finish`, `cancel`); no command of the window reaches them.
