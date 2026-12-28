import { describe, expect, it, vi } from "vitest";
import { RequestNotSentError } from "../bridge/errors";
import { LifetimeBridge } from "../bridge/computer/lifetime";
import { ComputerLifetime } from "./lifetime";

function core() {
  return {
    observe: vi.fn(async () => ({ interrupted: false })),
    drain: vi.fn(async () => {}),
    release: vi.fn(async () => {}),
  };
}

function hold(first: ReturnType<typeof core> | null = core()) {
  const current = { core: first };
  const lifetime = new ComputerLifetime(
    () => current.core as unknown as LifetimeBridge | null,
  );
  return { current, lifetime };
}

const unavailable = "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE";

describe("the hold on the launch root", () => {
  it.each([true, false])(
    "says whether a command was interrupted (%s)",
    async (interrupted) => {
      const owner = core();
      owner.observe.mockResolvedValue({ interrupted });
      await expect(
        hold(owner).lifetime.hasInterruptedShellHistory(),
      ).resolves.toBe(interrupted);
    },
  );

  it("asks nothing of no core", async () => {
    const { lifetime } = hold(null);
    const work = vi.fn(async () => {});
    await expect(lifetime.drained(work)).rejects.toThrow(unavailable);
    expect(work).not.toHaveBeenCalled();
    await expect(lifetime.hasInterruptedShellHistory()).resolves.toBe(false);
  });

  it.each(["gone", "replaced"])(
    "holds nothing once the asked core is %s",
    async (how) => {
      const { current, lifetime } = hold();
      await lifetime.drained(async () => {});
      const next = core();
      current.core = how === "gone" ? null : next;
      const work = vi.fn(async () => {});
      await expect(lifetime.drained(work)).rejects.toThrow(unavailable);
      expect(work).not.toHaveBeenCalled();
      expect(next.drain).not.toHaveBeenCalled();
    },
  );

  it("asks the next engine once the asked one is known to be gone", async () => {
    const { current, lifetime } = hold();
    await lifetime.drained(async () => {});
    const next = core();
    current.core = next;
    lifetime.engineReplaced();
    await expect(lifetime.drained(async () => "done")).resolves.toBe("done");
    expect(next.drain).toHaveBeenCalledOnce();
    expect(next.release).toHaveBeenCalledOnce();
  });

  it("proves no fence for work that outlived its engine", async () => {
    const owner = core();
    owner.release.mockRejectedValue(Error("backend_unavailable"));
    const { current, lifetime } = hold(owner);
    const next = core();
    await expect(
      lifetime.drained(async () => {
        current.core = next;
        lifetime.engineReplaced();
      }),
    ).rejects.toThrow("backend_unavailable");
    expect(next.release).not.toHaveBeenCalled();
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

  // The real bridge over a client whose release meets a full queue.
  function congested(full: number) {
    const context = { profileId: "profile", backendGeneration: "backend" };
    const sent: string[] = [];
    let left = full;
    const bridge = new LifetimeBridge({
      verifiedContext: context,
      request: (async (
        method: string,
        _body: unknown,
        options: { id?: string; operationId?: string },
      ) => {
        sent.push(method);
        if (method === "computer.launch.release" && left-- > 0)
          throw new RequestNotSentError();
        return {
          status: "ok",
          requestId: options.id,
          ...(options.operationId ? { operationId: options.operationId } : {}),
          context,
          data: {},
        };
      }) as never,
    });
    return { sent, lifetime: new ComputerLifetime(() => bridge) };
  }

  it("sends a release that never left again until it does", async () => {
    vi.useFakeTimers();
    try {
      const { sent, lifetime } = congested(2);
      const run = lifetime.drained(async () => "done");
      await vi.advanceTimersByTimeAsync(500);
      await expect(run).resolves.toBe("done");
      expect(sent).toEqual([
        "computer.launch.drain",
        ...Array(3).fill("computer.launch.release"),
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("takes a release that never leaves for a fence still held", async () => {
    vi.useFakeTimers();
    try {
      const { sent, lifetime } = congested(Infinity);
      const run = expect(lifetime.drained(async () => "done")).rejects.toThrow(
        "backpressure",
      );
      await vi.advanceTimersByTimeAsync(10_000);
      await run;
      expect(sent).toHaveLength(9);
    } finally {
      vi.useRealTimers();
    }
  });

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
