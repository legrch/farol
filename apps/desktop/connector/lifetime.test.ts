import { describe, expect, it, vi } from "vitest";
import { LifetimeUnanswered, type LifetimeBridge } from "../bridge/lifetime";
import { ComputerLifetime } from "./lifetime";

const proof = {
  lifecycleId: "life",
  stopRevision: "1",
  preparationRevision: "1",
};

function core(state = { unconfirmed: false, interrupted: false }) {
  return {
    prepare: vi.fn(async () => {}),
    stop: vi.fn(async () => ({ lifecycleId: "life", stopRevision: "1" })),
    wait: vi.fn(async () => {}),
    confirm: vi.fn(async () => {}),
    observe: vi.fn(async () => ({
      lifecycleId: "life",
      stopRevision: "0",
      stopping: false,
      ...state,
    })),
    drain: vi.fn(async () => {}),
    release: vi.fn(async () => {}),
    clearReceipt: vi.fn(async () => {}),
    confirmReceipt: vi.fn(async () => ({
      parentOperationId: "parent",
      effectId: "effect",
      readback: "verified-absent",
      digest: "d".repeat(64),
    })),
  };
}

function hold(first: ReturnType<typeof core> | null = core()) {
  const current = { core: first };
  const lifetime = new ComputerLifetime(
    () => current.core as unknown as LifetimeBridge | null,
  );
  return { current, lifetime };
}

const unconfirmed = "COMPUTER_MCP_LIFECYCLE_UNCONFIRMED";
const unavailable = "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE";

describe("the hold on the launch root", () => {
  it("asks the current core", async () => {
    const owner = core({ unconfirmed: true, interrupted: true });
    owner.observe.mockResolvedValue({
      lifecycleId: "life",
      stopRevision: "0",
      stopping: true,
      unconfirmed: true,
      interrupted: true,
      proof,
    } as never);
    const { lifetime } = hold(owner);
    await lifetime.prepare("a".repeat(64));
    await lifetime.beginStop();
    await lifetime.waitForStop();
    await lifetime.confirmStop();
    await expect(lifetime.hasUnconfirmedStop()).resolves.toBe(true);
    await expect(lifetime.confirmedOriginalStop()).resolves.toEqual(proof);
    await expect(lifetime.hasInterruptedShellHistory()).resolves.toBe(true);
    await lifetime.clearReceipt();
    await lifetime.confirmReceipt("parent", "effect");
    expect(owner.prepare).toHaveBeenCalledWith(
      "a".repeat(64),
      expect.objectContaining({ stopRevision: "0" }),
    );
    expect(owner.stop).toHaveBeenCalledOnce();
    expect(owner.wait).toHaveBeenCalledOnce();
    expect(owner.confirm).toHaveBeenCalledOnce();
    expect(owner.clearReceipt).toHaveBeenCalledOnce();
    expect(owner.confirmReceipt).toHaveBeenCalledWith("parent", "effect");
  });

  it("confirms the Stop it last saw, and prepares over the current one", async () => {
    const owner = core();
    const stopped = { lifecycleId: "life", stopRevision: "3" };
    owner.stop.mockResolvedValueOnce(stopped);
    const { lifetime } = hold(owner);
    await lifetime.beginStop();
    await lifetime.confirmStop();
    expect(owner.confirm).toHaveBeenLastCalledWith(stopped);
    expect(owner.observe).not.toHaveBeenCalled();
    // A preparation reads the revision again, so that a Stop asked after this
    // call is newer than what it carries.
    const now = { ...stopped, stopRevision: "4", stopping: true };
    owner.observe.mockResolvedValueOnce(now as never);
    await lifetime.prepare("a".repeat(64));
    expect(owner.prepare).toHaveBeenLastCalledWith("a".repeat(64), now);
    await lifetime.confirmStop();
    expect(owner.confirm).toHaveBeenLastCalledWith(now);
  });

  it("reads the revision of a Stop it has not seen before it confirms", async () => {
    const owner = core();
    await hold(owner).lifetime.confirmStop();
    expect(owner.confirm).toHaveBeenCalledWith(
      expect.objectContaining({ lifecycleId: "life", stopRevision: "0" }),
    );
  });

  it("has no proof where Go has none", async () => {
    await expect(hold().lifetime.confirmedOriginalStop()).resolves.toBeNull();
  });

  it("asks nothing of no core: it refuses every change, and a Stop has nobody to stop", async () => {
    const { lifetime } = hold(null);
    await expect(lifetime.prepare("a".repeat(64))).rejects.toThrow(unavailable);
    await expect(lifetime.clearReceipt()).rejects.toThrow(unavailable);
    await expect(lifetime.confirmReceipt("p", "e")).rejects.toThrow(
      unavailable,
    );
    const work = vi.fn(async () => {});
    await expect(lifetime.drained(work)).rejects.toThrow(unavailable);
    expect(work).not.toHaveBeenCalled();
    await lifetime.beginStop();
    await lifetime.waitForStop();
    await lifetime.confirmStop();
    await expect(lifetime.hasUnconfirmedStop()).resolves.toBe(false);
    await expect(lifetime.confirmedOriginalStop()).resolves.toBeNull();
    await expect(lifetime.hasInterruptedShellHistory()).resolves.toBe(false);
  });

  it.each(["gone", "replaced"])(
    "leaves a Stop unconfirmed for the run once the asked core is %s",
    async (how) => {
      const first = core();
      const { current, lifetime } = hold(first);
      await lifetime.beginStop();
      const next = core();
      current.core = how === "gone" ? null : next;
      await expect(lifetime.confirmStop()).rejects.toThrow(unconfirmed);
      await expect(lifetime.waitForStop()).rejects.toThrow(unconfirmed);
      await expect(lifetime.hasUnconfirmedStop()).resolves.toBe(true);
      await expect(lifetime.confirmedOriginalStop()).resolves.toBeNull();
      // Not even the core that was asked takes it back.
      current.core = first;
      await expect(lifetime.beginStop()).rejects.toThrow(unconfirmed);
      expect(first.confirm).not.toHaveBeenCalled();
      expect(next.confirm).not.toHaveBeenCalled();
      expect(next.observe).not.toHaveBeenCalled();
    },
  );

  it("is final after a call the core did not answer", async () => {
    const owner = core();
    owner.confirm.mockRejectedValueOnce(new LifetimeUnanswered("lost"));
    const { lifetime } = hold(owner);
    await expect(lifetime.confirmStop()).rejects.toThrow("lost");
    await expect(lifetime.confirmStop()).rejects.toThrow(unconfirmed);
    await expect(lifetime.hasUnconfirmedStop()).resolves.toBe(true);
    expect(owner.confirm).toHaveBeenCalledOnce();
  });

  it("asks again after a call the core refused", async () => {
    const owner = core();
    owner.confirm.mockRejectedValueOnce(Error("COMPUTER_MCP_STOPPING"));
    const { lifetime } = hold(owner);
    await expect(lifetime.confirmStop()).rejects.toThrow(
      "COMPUTER_MCP_STOPPING",
    );
    await lifetime.confirmStop();
    expect(owner.confirm).toHaveBeenCalledTimes(2);
  });

  it.each(["returns", "throws"])(
    "releases a drain when its work %s",
    async (how) => {
      const owner = core();
      const order: string[] = [];
      owner.drain.mockImplementation(async () => void order.push("drain"));
      owner.release.mockImplementation(async () => void order.push("release"));
      const { lifetime } = hold(owner);
      const run = lifetime.drained(async () => {
        order.push("work");
        if (how === "throws") throw Error("work failed");
        return "done";
      });
      if (how === "throws") await expect(run).rejects.toThrow("work failed");
      else await expect(run).resolves.toBe("done");
      expect(order).toEqual(["drain", "work", "release"]);
    },
  );

  it("runs nothing when the drain is refused", async () => {
    const owner = core();
    owner.drain.mockRejectedValueOnce(
      Error("EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"),
    );
    const work = vi.fn(async () => {});
    await expect(hold(owner).lifetime.drained(work)).rejects.toThrow(
      "EXECUTION_FENCE_ACTIVE_COMPUTER_WORK",
    );
    expect(work).not.toHaveBeenCalled();
    expect(owner.release).not.toHaveBeenCalled();
  });
});
