import {
  acquirePromotionLease,
  releasePromotionLease,
  verifyPromotionLease,
  type PromotionLeaseHandle,
} from "./lease";

export type StartupPromotionLeasePorts = Readonly<{
  acquire: typeof acquirePromotionLease;
  verify: typeof verifyPromotionLease;
  release: typeof releasePromotionLease;
}>;

const defaultPorts: StartupPromotionLeasePorts = {
  acquire: acquirePromotionLease,
  verify: verifyPromotionLease,
  release: releasePromotionLease,
};

export class StartupPromotionLeaseReleaseError extends AggregateError {
  readonly releaseFailure: unknown;
  readonly primaryFailure: Readonly<{ error: unknown }> | undefined;

  constructor(
    releaseFailure: unknown,
    primaryFailure: Readonly<{ error: unknown }> | undefined,
  ) {
    super(
      primaryFailure
        ? [primaryFailure.error, releaseFailure]
        : [releaseFailure],
      "STARTUP_PROMOTION_LEASE_RELEASE_FAILED",
      { cause: primaryFailure ? primaryFailure.error : releaseFailure },
    );
    this.name = "StartupPromotionLeaseReleaseError";
    this.releaseFailure = releaseFailure;
    this.primaryFailure = primaryFailure;
  }
}

// Verify the locked inode before admission and again before each durable step.
export async function withStartupPromotionLease<T>(
  userData: string,
  generation: string,
  critical: (
    verify: () => Promise<boolean>,
    lease: PromotionLeaseHandle,
  ) => Promise<T>,
  ports: StartupPromotionLeasePorts = defaultPorts,
): Promise<T> {
  const lease = await ports.acquire(userData, generation, "admission");
  if (lease === null) throw new Error("STARTUP_PROMOTION_BUSY");

  let primaryFailure: Readonly<{ error: unknown }> | undefined;
  try {
    const verify = () => ports.verify(lease);
    if (!(await verify())) {
      throw new Error("STARTUP_PROMOTION_LEASE_LOST");
    }
    return await critical(verify, lease);
  } catch (error) {
    primaryFailure = { error };
    throw error;
  } finally {
    try {
      await ports.release(lease);
    } catch (error) {
      throw new StartupPromotionLeaseReleaseError(error, primaryFailure);
    }
  }
}
