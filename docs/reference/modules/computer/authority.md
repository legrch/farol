# Change of the Computer's authority

## The Go owner (not yet called)

`app/services/authority` answers whether a change may run now, stops the
connector where the change needs it, records each durable step, writes the
stopped settings and applies the change. Nothing composes it yet: the desktop
still does all of this (`configuration/{admission,pipeline,quiesce,drain}.ts`).

- `Change` takes the parsed command and the function that applies it. It answers
  done, refused (the change is not applied and nothing of the change itself was
  written or sent) or unknown. Unknown is never retried and no step is repeated.
  A change that answers none of the three is an unknown `SETTINGS_WRITE_FAILED`.
- The answer of a drain also says whether the connector was confirmed stopped
  and whether the stopped settings were written. Both can be true where the
  change was then refused or lost.
- `domain/admission` is the table of command kinds: what refuses each one, which
  change the authority and which stop a running connector themselves.
- One reservation has one holder: an authority change, a connector start or an
  Agent admission. A second is refused at once, never queued. `Hold` serves the
  starts and admissions; `Reserve` serves the connector key change.
- A drain keeps one order: admit the original stop, stop and confirm the
  connector, `stop_ack`, `settings_intent`, the stopped settings (the settings
  owner's `Stop` turn), `settings_ack`, `cleanup_intent`, remove the
  verification receipt and read it back, `cleanup_ack`,
  `prerequisite_complete`, then the change. Whether the drain is still current is
  asked at the desktop's places.
- The launch root's one store in `infra/repos/receipt` removes the receipt,
  `desktop/authority` answers the settings and continuity ports, and the package
  comment of the service states the lock order.

`tests/integration/authority-change-cases.test.ts` records each path of the
desktop with its answer, the order of its calls, what the stop journal was handed
and the digest of the settings; `tests/integration/authority` replays them, and
kills a drain after every step over the real stop journal. The rows are recorded
again while the desktop still does this, over the core that writes the settings,
and are frozen at the switch. `tests/support/recorders.ts` stands in for the
core's write of a stop, and asks whether the drain is current where the removed
desktop writer asked. The receipt rows of `authority-change-digests.json` are
frozen already: the TypeScript cleanup they were recorded from is deleted.

Where Go differs, on purpose:

- A drain of a connector opened under another generation than the saved settings
  name is refused with nothing stopped. The journal could never take the
  settings of that stop, and the original-stop owner refuses the generation
  where it used to replace it, for the desktop's admission too.
- A change that fails outside a drain is an unknown `SETTINGS_WRITE_FAILED`. The
  desktop lets the failure reach its caller as an exception.
- The answer carries a status besides the code. It is refused only while the
  journal was asked to hold nothing: a drain that stops being current after the
  admission of its stop is unknown, under the desktop's code.
- `CONNECTOR_STOP_UNCONFIRMED` is always unknown.
- An admitted change runs to its end whatever becomes of the caller.
- The receipt removal refuses with a plain error. The desktop's names for those
  refusals never reached the window.

## A pending folder transition

A drain refuses while a folder continuity transition is recorded or restricts.
A change with the connector stopped does not ask. Such a transition can stay for
ever: after a restart its native holds cannot be made again, so no start and no
running core finishes it, and a committed one stays restricted until it is
qualified again, which nothing composed does. No product code writes the journal
today. Were the stopped route to refuse as well, the owner would have no way
left to change the folders.

## The switch

`Apply` is a change of the Go settings owner, which is already the only writer
of the document ([how the desktop asks](settings.md#how-the-desktop-asks)).

| Desktop today                                                                       | Becomes                                                      |
| ----------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| `configureUnfencedProduct` (`configuration/pipeline.ts`), admission and both routes | One command to `computer.authority.change`, to `Change`      |
| `configureDrainedWorkspaceChange` (`configuration/drain.ts`)                        | Inside `Change`                                              |
| The key change's reservation in the pipeline and in save-and-connect                | The custody service asks `Reserve` before it takes its gate  |
| The launch drift scan (`configuration/workspace.ts`)                                | `computer.authority.hold`, or the scan moves with the writer |
| Agent admission (`configuration/host.ts`, `task/agent.ts`)                          | `computer.authority.hold` and a release                      |
| Installed update (`update/host.ts`)                                                 | `computer.authority.hold` and a release                      |
| Connector start (`connector/{start,supervisor,quiet}.ts`, `host/claim.ts`)          | `computer.authority.hold`, until the start is owned in Go    |
| Quit, installed update and a running Agent, asked by the drain                      | `computer.authority.facts`, pushed when they change          |

No step of a drain may call back into the desktop, so the facts are pushed. All
holders move to the Go reservation in one change: two reservations would admit a
start beside a change.

- `computer.authority.change`, `hold`, `release` and `facts` are `Concurrent`
  methods of the transport. A change lasts as long as a stop, and none of the
  other three may wait behind it.
- The release of an Agent admission carries whether an Agent now runs. The owner
  records it and frees the reservation in one step, so no change sees the one
  without the other. The end of an Agent is pushed after that release was
  answered.
- Quit and an installed update are pushed, and answered, before they go on.
- `Closed`, `AgentActive` and the connector's `Unresolved` answer from memory,
  without a lock: a drain asks them inside the settings turn.

Composition still needs three adapters:

- `ExecutionLifecycle` over the Go lifecycle owner: unconfirmed stop, begin,
  wait, confirm and the confirmed original stop.
- `ExecutionConnector` over the tunnel owner and the connector session. `Close`
  closes the saved chat and then the connector, and digests the closing reply as
  `desktop/connector` does. It refuses, as the desktop does, a parent for a
  connector that is not running.
- `Admissions` over the pushed facts.

The key change has one owner of its reservation: `Configure` of the custody
service asks `Reserve` before its gate, for the settings command and for
save-and-connect alike, and releases it after the settlement
(`desktop/authority` answers that port). `Change` only applies the command. Until
this switch the reservation is the desktop's, and the custody service takes it as
a [fact of the request](connector.md#the-key-and-the-app-check).

The switch deletes `configuration/{admission,pipeline,quiesce,drain}.ts` (the
reply publication stays), the reservation in `host/transition.ts`,
`commitOriginalStoppedSettings` in `configuration/product.ts`,
`src/modules/computer/infra/repo/consent.ts`, the approval derivation of
`src/modules/computer/infra/repo/settings.ts`, the receipt removal of
`src/modules/computer/infra/mcp/receipt.ts` and the `computer.stop.admit`,
`computer.stop.advance` and `computer.stop.refuse` methods: the drain is their
only user. `computer.stop.status` stays: it is how a restart is read.
