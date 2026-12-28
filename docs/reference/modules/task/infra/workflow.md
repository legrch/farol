# Existing Task owner workflow runtime

The package is `apps/engine/modules/task/infra/workflow` (formerly `workflowruntime`); the
consumer-owned workflow ports and DTOs live in `apps/engine/modules/task/app/ports`
(`capability`, with the store in `repo` and the Chat turn in `peer`); the facts a
run exchanges are in `task/domain/workflow`.

This adapter joins the finite Workflow application to the same Task profile
journal, lifecycle owners and published control facades used by ordinary tasks.
It owns no provider, Task owner, scheduler, timer, second journal, account,
credential store or admission-epoch producer.

`app/services/profile.CaptureWorkflow` owns the rules of one workflow over
already selected turns: the captured associations, the readiness check around
every step, the recheck of each distinct initiating parent and the control that
serves each call. It reads the Chat turn and the journal's store through
`peer.WorkflowChats` and `repo.WorkflowStores`, and runs rounds through a
`capability.WorkflowRunner`. Here `Held` issues the store handle (equal only for the
same filesystem object), `Controls` reads the retained control facades and
`Runners` builds the runtime of one capture. No production code composes a
workflow yet.

`NewTasks` accepts trusted `Routes` composition. `Original` selects the original
operation's retained read route; `Selected` selects the already approved current
mutation/observation route on that same Task owner. `Resolve` reads the existing
selected host/model authority. Missing routes remain unavailable. Only a
classified `TASK_NOT_FOUND` from the actual operation query proves absence.
Mutations delegate to `CancelExact`, `DeliverExact`, `ContinueExact` and
`ResumeExact`; they never replace the atomic Task dispatch/reference guards.

`New` takes the existing concrete `task.Filesystem`, these Tasks, a composer,
a `capability.WorkflowEngines` factory (boot passes the workflow service's
`Engines` over this package's `JSONOutputs`, so this package imports no service),
the actual initiating-parent
recheck and a trusted global capacity. `Activate`
explicitly retains the exact immutable content-free plan before one finite
scheduling round. `Reconnect` reconstructs that plan for observation only;
construction, storage reads and restart restore no live admission. `Cancel` and
`Deliver` use the original stored task/operation/parent identities. These methods
perform no background scheduling or automatic provider/parent retry.

Plans and pre-callback consumption are stored in an optional extension of the
existing atomic Task image. Ordinary Task `Admit` enforces the same global count.
A reservation with no original Task operation remains occupied and unknown;
restart, missing children, cancellation requested, revoke, closed parents and
lost acknowledgements cannot release it. Original known terminal or rejected
Task receipts provide release evidence. One refusal gives a reservation back by
itself: `TASK_PROJECT_BUSY` says that the step's folder is at work and that nothing
was stored. The step is then `unavailable`, its slot is free, and a later round
may start it. An engine that ends between that refusal and the write that gives
the reservation back leaves it occupied and unknown for good, like every other
one without an operation: nothing stored tells the two apart, so no later round
releases it. Existing reservations never permit another callback. Parent authority is rechecked before reservation and after its
publication waits, and Task still rechecks the original actual grant before its
provider boundary. No parent callback runs while the Task journal mutex is held.

The optional extension preserves byte-identical canonical v1 images when absent.
Old binaries reject enriched images: downgrade/upgrade and native persistence
acceptance must remain explicit. There is no migration, pruning, recovery,
lock stealing or format fallback. Reaching fixed bounds refuses further work.

Workflow follow-up activation is intentionally not exposed by this runtime:
initial-plan callback reservations cannot grant a new follow-up operation.
The low-level Tasks adapter supports existing exact owner methods for a future
explicit original-plan follow-up seam. Production Codex cancellation remains
unsupported unless the actual selected host supports it; no controlled test
capability is promoted to shipping evidence.

Co-located composed tests use the actual Task filesystem/lease, `Owner`,
`NewOwned`, published facade and Workflow runtime on disposable state. Authority,
provider and parent IO are controlled. Linux tests do not prove Darwin locking,
selected native host/schema, installed UI, provider credentials, live effects or
whole-product activation. Root owns shipping selection/composition and must
supply the original initiating Chat authority and physical owner boundaries.
