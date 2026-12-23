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

`chatgpt.prepare-readonly-task`, on the click that chooses a workspace file.

| step                                                             | owner   | a kill after it leaves                                           |
| ---------------------------------------------------------------- | ------- | ---------------------------------------------------------------- |
| take the chat lane and the mark of the saved conversation        | desktop | nothing                                                          |
| ask whether a preview may be made (`chat.task.current`)          | Go      | nothing                                                          |
| withdraw and forget a preview that no longer stands              | desktop | its read intent withdrawn in Chat's journal                      |
| the file picker, then the lane and the mark again                | desktop | nothing                                                          |
| publish the approved folders (`publishCurrent`)                  | desktop | a publication no turn used                                       |
| admit the read intent (`chat.turn`)                              | Go      | an admitted intent in Chat's journal, never promoted, never sent |
| read the file under that intent (`computer.workspace.read`)      | Go      | the same                                                         |
| write the prompt and bound it                                    | desktop | the same                                                         |
| hold the preview (`chat.task.prepare`)                           | Go      | the same                                                         |
| on any failure after the admission: withdraw the intent          | desktop | an intent withdrawn, or an admitted one that was never sent      |
| confirm the observed account (`chat.readintent.account.approve`) | Go      | the same admitted intent; the approval is gone                   |

## Read-only Send

`chatgpt.submit-readonly-task`, on the click that sends the preview.

| step                                                         | owner   | a kill after it leaves                                   |
| ------------------------------------------------------------ | ------- | -------------------------------------------------------- |
| judge the preview; drop one that is over                     | Go      | nothing new                                              |
| the mark, the running conversation, the account, the profile | desktop | nothing new                                              |
| capture the model (`chat.readintent.resolve`)                | Go      | nothing new: the capture is in memory                    |
| promote the intent to a turn (`chat.readintent.promote`)     | Go      | a queued turn, not sent                                  |
| ask for the page (`chat.conversation.prepare`)               | desktop | a turn that reserved a page, not sent                    |
| ask for the Send (`chat.conversation.send`)                  | desktop | the intent of the Send, stored before the page is asked  |
| the answer, frame by frame                                   | Go      | the turn with what was retained; the next start reads it |

Discarding a preview withdraws its intent and then forgets the task. An intent
that was promoted is not withdrawn.

## Direct conversation and follow-up

`chatgpt.start-conversation` and `chatgpt.follow-readonly-conversation`.

| step                                                        | owner   | a kill after it leaves                                  |
| ----------------------------------------------------------- | ------- | ------------------------------------------------------- |
| observe the account, twice, and compare                     | desktop | nothing                                                 |
| admit the turn (`chat.conversation.start` or `.create`)     | Go      | a queued turn, not sent                                 |
| ask for the page (`chat.conversation.prepare`)              | desktop | a turn that reserved a page, not sent                   |
| ask for the Send (`chat.conversation.send`)                 | desktop | the intent of the Send, stored before the page is asked |
| with five pages in use: leave the turn queued and ask again | desktop | a queued turn, not sent                                 |

## Attachment preview

`chatgpt.prepare-attachment-task`.

| step                                                    | owner   | a kill after it leaves                                    |
| ------------------------------------------------------- | ------- | --------------------------------------------------------- |
| take the lane and the mark, ask whether one may be made | desktop | nothing                                                   |
| cancel a preview that no longer stands                  | Go      | its record acknowledged, or prepared; its copies gone     |
| the file picker, then the lane and the mark again       | desktop | nothing                                                   |
| copy the picked files, then record the operation        | Go      | copies, and with the record `prepared`; the start removes |
| write the prompt                                        | desktop | the same                                                  |

## Attachment Send

`chatgpt.submit-attachment-task`.

| step                                                    | owner   | a kill after it leaves                                          |
| ------------------------------------------------------- | ------- | --------------------------------------------------------------- |
| judge the preview; drop one that is over                | Go      | `prepared`, or acknowledged                                     |
| the mark and the running conversation                   | desktop | `prepared`: the start gives it up                               |
| record the intent (`chat.task.submit`)                  | Go      | `dispatch_intent`: unknown, the journal stays closed            |
| drive the page; the last look directly before the click | desktop | `dispatch_intent`, sent or not: unknown                         |
| remove the copies (`chat.task.cancel`)                  | desktop | `dispatch_intent`; the copies go at the next start              |
| retain the address of the conversation                  | desktop | `dispatch_intent` and the saved address                         |
| retain the result (`chat.operation.retain`)             | desktop | `result_retained`: shown again by the next start, not delivered |
| record what was seen of ChatGPT in the settings         | desktop | the same                                                        |
| the owner acknowledges: the settings, then the ledger   | desktop | `delivery_acknowledged`                                         |

## Deep test and connection test

`chatgpt.run-deep-test`, with a journal of its own for each attempt.

| step                                                            | owner   | a kill after it leaves                                  |
| --------------------------------------------------------------- | ------- | ------------------------------------------------------- |
| the page, the connector, the settings, the challenge, two lanes | desktop | at most a challenge in the settings                     |
| record the attempt (`chat.operation.prepare`)                   | Go      | `prepared`: the start records one that sent nothing     |
| write the prompt and drive the page                             | desktop | the same                                                |
| record the intent, asked by the page before its click           | Go      | `dispatch_intent`: the start retains an unknown outcome |
| the last look and the click                                     | desktop | the same, sent or not                                   |
| retain the result, except over an intent that may be stored     | desktop | `result_retained`                                       |
| the owner acknowledges                                          | Go      | `delivery_acknowledged`                                 |

## Reset, and the result of an earlier run

| operation                     | steps                                                                                       | owner   | a kill between them leaves                |
| ----------------------------- | ------------------------------------------------------------------------------------------- | ------- | ----------------------------------------- |
| `chatgpt.reset-conversation`  | remove the saved conversation and give its operation up in one command, then empty the page | Go      | the record gone; the page is empty anyhow |
| `chatgpt.recover-task-result` | show the result that the start read from the ledger                                         | desktop | nothing: it writes nothing                |
| `chatgpt.ack-task-result`     | record what the result says of ChatGPT in the settings, then acknowledge in the ledger      | desktop | the settings written, the result kept     |
