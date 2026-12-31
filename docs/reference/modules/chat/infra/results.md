# Lifetime result retention stand-in

`memoryresults.New(lifetime, journal.Root, journal.Scope, result.TextLimits())`
(`tests/support/memoryresults`) implements the Chat-owned `store.DurableResults`
without a disk. No program composes it: tests use it with a real lifecycle owner.
Its receipts name a well formed publication under the given root, which must be
the journal's. Inject the same profile/backend scope and lifetime as the owner's.

The current text subset holds at most 1,024 results, 8 KiB per payload and 8 MiB
of payload bytes in total. Smaller positive limits may be injected. Metadata and
map entries are bounded separately by result count and existing 120-byte IDs/codes.
The stand-in copies exact payload bytes before returning the existing receipt.
A matching known duplicate observes its existing receipt; changed full binding,
result metadata or payload conflicts without overwriting stored bytes. Capacity
refuses a new result without evicting any old one. Errors do not authorize retries.

Client result ACK remains a lifecycle action through the already admitted opaque
Conversation handle. Frame ACK, reading/rendering, local close and request-body
booleans cannot ACK or purge this store. This first slice conservatively retains
all results, including acknowledged results, until backend lifetime closure. The
existing queue also bounds admitted turns over that lifetime. No individual purge
or new ACK receipt is added. Existing Conversation.Result/Events/Resume supply
client delivery. `Read` answers only the exact publication of a receipt, and there
is no lookup by request ID. `Fence` refuses every later call as unknown.

Root stops the owner and ends its exact lifetime before calling Close. Close refuses
an active lifetime, then drops only owned RAM references. It is not secure erasure,
quiescence or clean-retirement evidence. All answer bytes are volatile: a backend
crash/restart loses them. A renderer/client reconnect to the same live backend can
observe its retained result; reconnect/restart must not Send again. This package
never loads an old result, reconstructs admission, replaces a journal claim or
claims durable restart delivery. Root's admission/restart reconciliation must keep
unknown work fenced when bytes are unavailable. The content-free lifecycle journal
records metadata and never supplies missing answer bytes. Activity gets no payload.

Its own tests cover copies, bounds, conflict without eviction, lifetime shutdown
and the lifecycle with the browser Exchange adapter. The journal and Exchange in
those tests are strict doubles. Programs compose the [durable
adapter](results/durable.md).
