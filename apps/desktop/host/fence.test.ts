import { describe, expect, it, vi } from "vitest";
import {
  PromotionLeaseLost,
  createPromotionFence,
  type PromotionLeaseGuard,
} from "./fence";

// The order of one critical phase over a scripted hold. The real lease file
// and a real second process are in
// `tests/integration/promotion-lease-fence.test.ts`.

// `verdicts` are the answers of successive verifications; then the last one.
function guard(verdicts: boolean[] = [true]) {
  const events: string[] = [];
  const answers = [...verdicts];
  const value: PromotionLeaseGuard = {
    acquireForAdmission: async () => {
      events.push("acquire");
      return {
        release: async () => {
          events.push("release");
        },
        verify: async () => {
          events.push("verify");
          return answers.length > 1 ? answers.shift()! : answers[0]!;
        },
      };
    },
  };
  return { events, fence: createPromotionFence(value) };
}

describe("promotion fence", () => {
  it("holds the lease around the work and verifies it on entry and before a write", async () => {
    const { events, fence } = guard();
    await expect(
      fence.withPromotionLease(async (verify) => {
        events.push("work");
        await verify();
        events.push("write");
        return 7;
      }),
    ).resolves.toEqual({ ok: true, value: 7 });
    expect(events).toEqual([
      "acquire",
      "verify",
      "work",
      "verify",
      "write",
      "release",
    ]);
  });

  it("takes its own hold for each operation", async () => {
    const { events, fence } = guard();
    await fence.withPromotionLease(async () => undefined);
    await fence.withPromotionLease(async () => undefined);
    expect(events.filter((event) => event === "acquire")).toHaveLength(2);
    expect(events.filter((event) => event === "release")).toHaveLength(2);
  });

  it("refuses without running the work when the lease is held elsewhere", async () => {
    const work = vi.fn(async () => undefined);
    const fence = createPromotionFence({
      acquireForAdmission: async () => null,
    });
    await expect(fence.withPromotionLease(work)).resolves.toEqual({
      ok: false,
    });
    expect(work).not.toHaveBeenCalled();
  });

  it("refuses without running the work when the hold no longer verifies", async () => {
    const { events, fence } = guard([false]);
    const work = vi.fn(async () => undefined);
    await expect(fence.withPromotionLease(work)).resolves.toEqual({
      ok: false,
    });
    expect(work).not.toHaveBeenCalled();
    expect(events).toEqual(["acquire", "verify", "release"]);
  });

  it("refuses the write when the lease is lost during the work", async () => {
    const { events, fence } = guard([true, false]);
    const write = vi.fn();
    await expect(
      fence.withPromotionLease(async (verify) => {
        await verify();
        write();
      }),
    ).resolves.toEqual({ ok: false });
    expect(write).not.toHaveBeenCalled();
    expect(events).toEqual(["acquire", "verify", "verify", "release"]);
  });

  it("releases the hold and rethrows any other failure of the work", async () => {
    const { events, fence } = guard();
    await expect(
      fence.withPromotionLease(async () => {
        throw new Error("ENOSPC");
      }),
    ).rejects.toThrow("ENOSPC");
    expect(events.at(-1)).toBe("release");
  });

  it("lets a hold without a verification write", async () => {
    const release = vi.fn(async () => undefined);
    const fence = createPromotionFence({
      acquireForAdmission: async () => ({ release }),
    });
    await expect(
      fence.withPromotionLease(async (verify) => {
        await verify();
        return "written";
      }),
    ).resolves.toEqual({ ok: true, value: "written" });
    expect(release).toHaveBeenCalledOnce();
  });

  it("without a guard runs the work under a fence that refuses nothing", async () => {
    await expect(
      createPromotionFence().withPromotionLease(async (verify) => {
        await verify();
        return 1;
      }),
    ).resolves.toEqual({ ok: true, value: 1 });
  });

  it("names a lost lease", () => {
    expect(new PromotionLeaseLost()).toMatchObject({
      name: "PromotionLeaseLost",
      message: "PROMOTION_LEASE_LOST",
    });
  });
});
