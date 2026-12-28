# Browser exchange attachment

Source-only Chat adapter.

The protocol values live in `apps/engine/modules/chat/domain/bridge` and the consumer-owned
Exchange interface in `apps/engine/modules/chat/app/ports/client`:

    Exchange(context.Context, bridge.Command) (bridge.Reply, error)

Command and Reply are sealed interfaces with exactly six value variants;
`domain/bridge` is the complete field contract. `apps/engine/modules/chat/infra/exchange`
implements the interface: it keeps at most eight live one-shot calls and holds no
JSON. The typed adapter `apps/engine/modules/chat/inbound/rpc/browser` maps fields explicitly
to/from canonical generated DTOs behind a type switch; boot gives that codec to the
exchange, which refuses what cannot be encoded before it is queued. The same adapter
serves `chat.browser.next` and `chat.browser.reply`
([contract](../../../../../api/proto/chat/v1/browser.proto)) over the port
`client.Mailbox`. A reply that cannot be read, or that answers another command than
its call names, still spends the delivered command its operation ID names. Do not
JSON-marshal these in-process types into a second protocol. No arbitrary
invoke/eval/URL/cookies exist. Root only constructs both.

Construct with New(lifetimeContext, Scope{ProfileID,BackendGeneration}, exchange,
clock). The lifetime is the exact existing backend; Clock supplies UTC epoch
milliseconds. Each command carries its exact absolute DeadlineMillis. The adapter
also supplies a cancellation context with the remaining deadline budget and checks
both lifetime and deadline after the reply. Root must unblock Exchange on context
cancellation. A late/error/malformed reply returns a classified unknown without
retry/fallback. Invalid input refuses before Exchange. Binding/lease/profile/backend,
model intent/proof and semantic size are checked at this seam. Root owns request ID,
encoded-frame bounds before decode, transport outcomes and physical one-shot witness
consumption. The existing lifecycle owner still owns queue/intent/result/ACK rules.

The six value pairs are PrepareCommand/PreparedReply, VerifySendCommand/VerifiedReply,
SendCommand/SentReply, ObserveCommand/ObservedReply, CancelCommand/CancelledReply and
DisposeCommand/DisposedReply. All IDs/generations/selection/provenance fields are
mapped without coercion. Observe sequence and limits retain the existing port bounds;
returned events are copied. Scope comes from trusted Root composition, never DOM.

This adapter creates no result repository, and the content-free lifecycle journal
stores no answer bytes; see [durable results](results/durable.md).

Source checks use strict CPU exchanges. They do not qualify the pipe/mailbox,
Electron/browser, physical accepted sends, filesystem result durability or providers.

The provider-binding refinement adds Binding.ProviderState (home/bound),
Observation.ProviderConversationID for a correlated Accepted event, Target.Required
and VerifySendCommand.Required, and independent ControlFact/SelectionFacts DTOs.
Verification.Pinned is configured correlation; Observed holds only field facts and
Required echoes the pinned control policy. Home has no CID, Bound has a real CID.
NewSaved must not be returned as already Saved. Map these fields explicitly in the
canonical Root DTOs. Desktop owns independent public-control capture, catalogue
mapping and atomic witness revalidation/consumption; an echo is not DOM evidence.
