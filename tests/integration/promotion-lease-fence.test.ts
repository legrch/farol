import { afterEach, describe, expect, it } from "vitest";

import { createPromotionFence } from "../../apps/desktop/host/fence";
import {
  holdLeaseInAnotherProcess,
  racingLeaseGuard,
  releaseLeaseFixtures,
  stealLease,
  userData,
} from "../support/lease";

// S35-H1-1. One entry check is not a fence: `withPromotionLease` used to
// verify the hold once and then run the whole critical phase, so a lease
// deleted and re-created after that check (a second acquirer then locks the
// NEW inode, and two holders exist) was written straight through. Every
// durable write now takes its own fence.
//
// The adversary here is real on both sides: a real lease file on a real
// private state directory, and a real second process — the same
// `fixtures/promotion-lease-child.mjs` in `hold` mode that
// `update/lease.test.ts` uses — holding the replacement inode. The only
// fixture is the instant at which it strikes: `racingLeaseGuard` fires it
// once, after the entry check has already passed and before the durable
// write's own fence, which is exactly the gap the old code left open.

afterEach(releaseLeaseFixtures);

describe("promotion lease: every durable write is fenced, not only the entry", () => {
  // One admission: the entry check, then the fence right before its write.
  const write = (
    fence: ReturnType<typeof createPromotionFence>,
    written: string[],
  ) =>
    fence.withPromotionLease(async (verify) => {
      await verify();
      written.push("journal");
    });

  it("S35-H1-1 refuses and writes nothing when the lease is stolen between the entry check and the durable write", async () => {
    const root = await userData();
    const written: string[] = [];
    const guard = racingLeaseGuard(root, () => stealLease(root));

    await expect(write(createPromotionFence(guard), written)).resolves.toEqual({
      ok: false,
    });

    expect(written).toEqual([]);
    // Two checks: the entry one (which passed) and the fence immediately
    // before the durable write (which refused).
    expect(guard.verifies()).toBe(2);
  });

  it("S35-H1-1 control: the same write runs when nobody steals the lease", async () => {
    const root = await userData();
    const written: string[] = [];
    const guard = racingLeaseGuard(root, null);

    await expect(
      write(createPromotionFence(guard), written),
    ).resolves.toMatchObject({ ok: true });

    expect(written).toEqual(["journal"]);
    expect(guard.verifies()).toBe(2);
  });

  it("S35-TA-1 refuses before the work while a live promotion already holds the lease", async () => {
    const root = await userData();
    const written: string[] = [];
    const fence = createPromotionFence(racingLeaseGuard(root, null));
    await holdLeaseInAnotherProcess(root);

    await expect(write(fence, written)).resolves.toEqual({ ok: false });

    expect(written).toEqual([]);
  });

  it("S35-H1-1 a fence built without a lease guard hands work an unfenced no-op", async () => {
    const written: string[] = [];
    await expect(write(createPromotionFence(), written)).resolves.toMatchObject(
      { ok: true },
    );
    expect(written).toEqual(["journal"]);
  });
});
