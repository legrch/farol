// One durable critical phase under the cross-process admission lease of
// `lease.ts`, for a write made by this process; each operation takes its own
// hold. The live task registry and the ChatGPT operation ledger take it in Go.
//
// S35-03/2: a lease that is only ever checked, never held, excludes
// nothing — a promotion could take the lease and validate drained in the
// gap right after the check passed and before the durable write lands.
// `acquireForAdmission` takes the SAME cross-process lease a promotion
// holds from before its drain check through placement, and it is held for
// the whole of `work`. Whichever side actually holds the lease wins; the
// other gets its own refusal, deterministically, not from a race.
// `verify` is the fencing check taken immediately before the durable write:
// the lease must still be the one lock everybody else honours (see
// `verifyPromotionLease` in `update/lease.ts`). A hold that no longer
// verifies is treated exactly like a lease that was never acquired.
export type PromotionLeaseHold = Readonly<{
  release(): Promise<void>;
  verify?(): Promise<boolean>;
}>;
export type PromotionLeaseGuard = Readonly<{
  acquireForAdmission(): Promise<PromotionLeaseHold | null>;
}>;

// S35-H1-1: one entry check is not a fence. A critical phase may perform
// several durable writes, and between the entry check and any of them the
// lease file can be deleted and re-created — at which point a second
// acquirer locks the new inode and two holders exist. `work` is therefore
// handed a `fence` it must call immediately before EVERY durable write it
// makes; the fence re-verifies the hold and throws this error when the hold
// no longer names the inode everybody else honours. `withPromotionLease`
// turns that into its ordinary `{ok:false}` refusal, which every caller
// already maps to its own readable code (`promotion_pending`,
// `TASK_ROUTE_UNAVAILABLE`, `CHATGPT_TASK_PROMOTION_PENDING`,
// `WORKSPACE_MUTATION_PROMOTION_PENDING`), so a lost lease is refused
// rather than written through.
export class PromotionLeaseLost extends Error {
  constructor() {
    super("PROMOTION_LEASE_LOST");
    this.name = "PromotionLeaseLost";
  }
}

export type PromotionLeaseFence = () => Promise<void>;

// Without a lease guard there is no exclusion to lose, so the fence a
// `work` callback calls is a no-op.
const UNFENCED: PromotionLeaseFence = async () => undefined;

export type PromotionFence = Readonly<{
  // Returns `{ok:false}` (never throwing) when a live promotion already holds
  // the lease, so the caller can map that to its own ordinary refusal.
  //
  // S35-H1-1: `work` receives the `fence` it must call immediately before
  // every durable write it performs. The entry check refuses before any
  // in-memory mutation happens, but it is not the only one: a
  // `PromotionLeaseLost` raised by any fence leaves through the same
  // `{ok:false}` refusal, so the caller cannot tell a lease lost mid-phase
  // from a lease never acquired, and neither writes.
  withPromotionLease<T>(
    work: (fence: PromotionLeaseFence) => Promise<T>,
  ): Promise<Readonly<{ ok: true; value: T }> | Readonly<{ ok: false }>>;
}>;

export function createPromotionFence(
  guard?: PromotionLeaseGuard,
): PromotionFence {
  return {
    async withPromotionLease<T>(
      work: (fence: PromotionLeaseFence) => Promise<T>,
    ) {
      if (!guard) return { ok: true as const, value: await work(UNFENCED) };
      const hold = await guard.acquireForAdmission();
      if (!hold) return { ok: false as const };
      const fence: PromotionLeaseFence = async () => {
        if (hold.verify && !(await hold.verify())) {
          throw new PromotionLeaseLost();
        }
      };
      try {
        await fence();
        return { ok: true as const, value: await work(fence) };
      } catch (error) {
        if (error instanceof PromotionLeaseLost) return { ok: false as const };
        throw error;
      } finally {
        await hold.release();
      }
    },
  };
}
