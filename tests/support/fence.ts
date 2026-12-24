// The hold under which the fake registry of `tasks.ts` writes, as Go's registry
// takes it around each command: refused while a promotion holds the lease, and
// verified again right before every write. The product takes this hold in Go
// alone.
export type PromotionLeaseHold = Readonly<{
  release(): Promise<void>;
  verify?(): Promise<boolean>;
}>;
export type PromotionLeaseGuard = Readonly<{
  acquireForAdmission(): Promise<PromotionLeaseHold | null>;
}>;

// Raised by the check before a write when the lease was replaced meanwhile.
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
  // `{ok:false}` where the lease is not held, on entry or before a write. `work`
  // calls its `fence` before each write it makes.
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
