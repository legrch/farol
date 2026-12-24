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
of that failure, and another file may be previewed. An intent that could not be
withdrawn is answered as unknown. Go keeps it and
prepares no other preview beside it, and the desktop asks nothing more of the
published folders until the next start.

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

Up to the promotion, its own refusal included, nothing is queued, and a preview
that is not over stands in Go: it may be sent or discarded. The desktop then
forgets the attempt, so that no conversation is pinned, and shows the reason. After
`CHATGPT_CONVERSATION_BUSY` the window offers the same preview again. After any
other reason it keeps Send disabled; the owner discards the preview and chooses the
file again.

From the promotion on the preview belongs to its Send: it is not discarded, and an
answer that was lost is unknown. The desktop keeps the conversation pinned after
every unknown answer, so no other preview, Send or conversation starts beside it in
that process; the next start reads what was retained. The one exception is an
intent that Go could not take back from a preview that is over: nothing was
queued, so nothing is pinned and the owner is asked for a review.

One command asks for one page. The page goes to the oldest queued turn, which keeps
it for its own Send. A turn that did not get the page, or whose promotion took
longer than four seconds, stays queued; the progress the desktop asks for next
sends it (`chat.conversation.dispatch`).

## Direct conversation and follow-up

`chatgpt.start-conversation` and `chatgpt.follow-readonly-conversation`. Sending
is one command, `chat.conversation.dispatch`: however often it is asked, a turn is
sent once, and a repeat is answered with what came of the first.

| step                                                    | owner         | a kill after it leaves                       |
| ------------------------------------------------------- | ------------- | -------------------------------------------- |
| take the lane and enter the task in Go                  | desktop       | nothing                                      |
| observe the account, twice, and compare                 | desktop       | nothing                                      |
| admit the turn (`chat.conversation.start` or `.create`) | Go            | a queued turn, not sent                      |
| reserve the page                                        | Go `dispatch` | a turn that reserved a page, not sent        |
| store the intent of the Send, then ask the page for it  | Go `dispatch` | the intent of the Send, sent or not: unknown |
| with five pages in use: leave the turn queued           | Go `dispatch` | a queued turn, not sent                      |

The lane and the entry are held until the start or the follow-up is answered, so a
drain that begins meanwhile finds the task. While Go holds tasks off neither
reaches the page, and the prompt stays with the owner. A follow-up observes no
account.

## Attachment preview

`chatgpt.prepare-attachment-task`.

| step                                                    | owner   | a kill after it leaves                                    |
| ------------------------------------------------------- | ------- | --------------------------------------------------------- |
| take the lane and the mark, ask whether one may be made | desktop | nothing                                                   |
| cancel a preview that no longer stands                  | Go      | its record acknowledged, or prepared; its copies gone     |
| the file picker, then the lane and the mark again       | desktop | nothing                                                   |
| copy the picked files, then record the operation        | Go      | copies, and with the record `prepared`; the start removes |

## Attachment Send

`chatgpt.submit-attachment-task`. The desktop asks Go before the page and once
after it: the steps marked `submit` are `chat.task.submit` and those marked
`finish` are `chat.task.finish`.

| step                                                     | owner       | a kill after it leaves                                          |
| -------------------------------------------------------- | ----------- | --------------------------------------------------------------- |
| the mark and the running conversation                    | desktop     | `prepared`: the start gives it up                               |
| judge the preview and the mark; give up one that is over | Go `submit` | `prepared`, or acknowledged                                     |
| record the intent, then write the message                | Go `submit` | `dispatch_intent`: unknown, the journal stays closed            |
| drive the page; the last look directly before the click  | desktop     | `dispatch_intent`, sent or not: unknown                         |
| remove the copies                                        | Go `finish` | `dispatch_intent`; copies that stayed go at the next start      |
| keep the address of the conversation                     | Go `finish` | `dispatch_intent` and the saved address                         |
| keep the result                                          | Go `finish` | `result_retained`: shown again by the next start, not delivered |
| record what was seen of ChatGPT in the settings          | desktop     | the same                                                        |
| the owner acknowledges: the settings, then the ledger    | desktop     | `delivery_acknowledged`                                         |

Go does not ask for the page itself: a page run takes minutes, and what the core
may ask of the host is answered within seconds. The permit is the answer to
`submit`, and what the page did is the body of `finish`. Neither is sent twice.
Where `finish` is lost, the ledger holds the intent, or the result, and the next
start reads it.

## Deep test and connection test

`chatgpt.run-deep-test`, with a journal of its own for each check. The desktop
asks Go three times: `chat.check.begin`, `chat.check.intent` and
`chat.check.finish`.

| step                                                            | owner       | a kill after it leaves                                  |
| --------------------------------------------------------------- | ----------- | ------------------------------------------------------- |
| the page, the connector, the settings, the challenge, two lanes | desktop     | at most a challenge in the settings                     |
| record the check, then write its message                        | Go `begin`  | `prepared`: the start gives it up                       |
| drive the page                                                  | desktop     | the same                                                |
| record the intent, asked by the page before its click           | Go `intent` | `dispatch_intent`: the start retains an unknown outcome |
| the last look and the click                                     | desktop     | the same, sent or not                                   |
| keep the result, by whether the intent was recorded             | Go `finish` | `result_retained`: shown by the next start              |
| the owner acknowledges (`chat.operation.acknowledge`)           | Go          | `delivery_acknowledged`                                 |

An intent that may be stored permits no Send and is given no result: the next
start reads it. After such an answer, or a result that was not kept, neither Go
nor the desktop begins another check in that process.

## Reset, and the result of an earlier run

| operation                     | steps                                                                                       | owner   | a kill between them leaves                |
| ----------------------------- | ------------------------------------------------------------------------------------------- | ------- | ----------------------------------------- |
| `chatgpt.reset-conversation`  | remove the saved conversation and give its operation up in one command, then empty the page | Go      | the record gone; the page is empty anyhow |
| `chatgpt.recover-task-result` | show the result that the start read from the ledger                                         | desktop | nothing: it writes nothing                |
| `chatgpt.ack-task-result`     | record what the result says of ChatGPT in the settings, then acknowledge in the ledger      | desktop | the settings written, the result kept     |

These three keep the order they had. A reset is one Go command and the emptying of
the page. The other two write the settings, whose owner is not Chat's.
