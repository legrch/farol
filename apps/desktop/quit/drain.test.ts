import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  createQuitDrain,
  drainOwnedChildren,
  type OwnedCloser,
  type QuitDrainPorts,
  type QuitDrainReceipt,
} from "./drain";

describe("LIF-09 quit drains owned children before claiming they stopped", () => {
  it("reports drained only when every child confirmed its exit", async () => {
    await expect(
      drainOwnedChildren(
        [
          { name: "agent-host", close: async () => undefined },
          { name: "route-b", close: async () => undefined },
        ],
        1_000,
      ),
    ).resolves.toEqual({ drained: true, unconfirmed: [] });
  });

  it("names a child that ignores termination or fails to close", async () => {
    const receipt = await drainOwnedChildren(
      [
        { name: "agent-host", close: () => new Promise<void>(() => undefined) },
        {
          name: "relay",
          close: async () => {
            throw new Error("CODEX_APP_SERVER_SHUTDOWN_UNCONFIRMED");
          },
        },
        { name: "route-b", close: async () => undefined },
      ],
      20,
    );

    expect(receipt).toEqual({
      drained: false,
      unconfirmed: ["agent-host", "relay"],
    });
  });

  describe("LIF-09/Q-08 quit as the product composes it", () => {
    function event() {
      let prevented = 0;
      return {
        preventDefault: () => {
          prevented += 1;
        },
        prevented: () => prevented,
      };
    }

    it("holds the first quit, drains every child collected once, records the receipt, then quits for real", async () => {
      const closed: string[] = [];
      let releaseLate!: () => void;
      const late = new Promise<void>((resolve) => {
        releaseLate = resolve;
      });
      const registered: OwnedCloser[] = [
        {
          name: "host-check",
          close: async () => {
            closed.push("host-check");
          },
        },
        {
          name: "product-agent",
          close: async () => {
            await late;
            closed.push("product-agent");
          },
        },
      ];
      const receipts: unknown[] = [];
      let quits = 0;
      let collects = 0;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 5_000,
        collect: () => {
          collects += 1;
          return [...registered];
        },
        record: async (receipt) => {
          receipts.push(receipt);
        },
        quit: () => {
          quits += 1;
        },
      });
      const first = event();
      drain.onBeforeQuit(first);
      expect(first.prevented()).toBe(1);
      expect(drain.state()).toBe("draining");
      // A child that unregisters itself while quit is under way is still
      // drained: the set was read once.
      await vi.waitFor(() => expect(collects).toBe(1));
      registered.length = 0;
      // A second quit while draining is held too and starts nothing new.
      const second = event();
      drain.onBeforeQuit(second);
      expect(second.prevented()).toBe(1);
      expect(collects).toBe(1);
      expect(quits).toBe(0);
      releaseLate();
      await vi.waitFor(() => expect(drain.state()).toBe("done"));
      expect(closed).toEqual(["host-check", "product-agent"]);
      expect(receipts).toEqual([{ drained: true, unconfirmed: [] }]);
      expect(quits).toBe(1);
    });

    it("names a child that failed to close or outlived the deadline, records that, and still quits", async () => {
      const receipts: unknown[] = [];
      let quits = 0;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 20,
        collect: () => [
          {
            name: "route-b",
            close: async () => undefined,
          },
          {
            name: "connector",
            close: async () => {
              throw new Error("CONNECTOR_STOP_FAILED");
            },
          },
          {
            name: "agent-check",
            close: () => new Promise<void>(() => undefined),
          },
        ],
        record: async (receipt) => {
          receipts.push(receipt);
        },
        quit: () => {
          quits += 1;
        },
      });
      drain.onBeforeQuit(event());
      await vi.waitFor(() => expect(drain.state()).toBe("done"));
      expect(receipts).toEqual([
        { drained: false, unconfirmed: ["connector", "agent-check"] },
      ]);
      expect(quits).toBe(1);
    });

    it("quits no later than the drain deadline even when the receipt record never settles", async () => {
      let quits = 0;
      const startedAt = Date.now();
      let quitAt = 0;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 30,
        collect: () => [{ name: "route-b", close: async () => undefined }],
        record: () => new Promise<void>(() => undefined),
        quit: () => {
          quits += 1;
          quitAt = Date.now() - startedAt;
        },
      });
      drain.onBeforeQuit(event());
      await vi.waitFor(() => expect(drain.state()).toBe("done"), {
        timeout: 500,
      });
      expect(quits).toBe(1);
      expect(quitAt).toBeLessThan(300);
    });

    it("quits even when the diagnostic receipt cannot be written", async () => {
      let quits = 0;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 1_000,
        collect: () => [{ name: "route-b", close: async () => undefined }],
        record: async () => {
          throw new Error("EROFS");
        },
        quit: () => {
          quits += 1;
        },
      });
      drain.onBeforeQuit(event());
      await vi.waitFor(() => expect(drain.state()).toBe("done"));
      expect(quits).toBe(1);
    });

    it("records an unconfirmed drain and quits when collecting owned children throws", async () => {
      const receipts: unknown[] = [];
      let collects = 0;
      let quits = 0;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 1_000,
        collect: () => {
          collects += 1;
          throw new Error("OWNED_CHILD_DISPOSAL_FAILED");
        },
        record: async (receipt) => {
          receipts.push(receipt);
        },
        quit: () => {
          quits += 1;
        },
      });
      const first = event();
      expect(() => drain.onBeforeQuit(first)).not.toThrow();
      expect(first.prevented()).toBe(1);
      const second = event();
      drain.onBeforeQuit(second);
      expect(second.prevented()).toBe(1);
      await vi.waitFor(() => expect(drain.state()).toBe("done"));
      expect(collects).toBe(1);
      expect(receipts).toEqual([
        { drained: false, unconfirmed: ["collection"] },
      ]);
      expect(quits).toBe(1);
    });
  });
});

describe("Quit reserves recording inside one absolute budget", () => {
  const startedAt = 1_000_000;
  const overallDeadline = startedAt + 60_000;
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(startedAt);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  function deferred<T>() {
    let resolve!: (value: T) => void;
    let reject!: (reason: Error) => void;
    const promise = new Promise<T>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    return { promise, resolve, reject };
  }

  function harness(overrides: Partial<QuitDrainPorts> = {}) {
    const receipts: QuitDrainReceipt[] = [];
    const close = vi.fn(async () => undefined);
    const collect = vi.fn(() => [{ name: "original-child", close }]);
    const record = vi.fn(async (receipt: QuitDrainReceipt) => {
      receipts.push(receipt);
    });
    const quit = vi.fn();
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 60_000,
      preparationMs: 10_000,
      recordReserveMs: 2_000,
      collect,
      record,
      quit,
      ...overrides,
    });
    return { drain, receipts, close, collect, record, quit };
  }

  it("caps pending preparation and drains before the original overall deadline", async () => {
    const preparation = deferred<void>();
    const h = harness({
      prepare: () => preparation.promise,
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(9_999);
    expect(h.collect).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(h.collect).toHaveBeenCalledWith({
      deadlineAt: overallDeadline - 2_000,
    });
    expect(h.close).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
    preparation.resolve();
    await expect(preparation.promise).resolves.toBeUndefined();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.record).toHaveBeenCalledTimes(1);
    expect(h.quit).toHaveBeenCalledTimes(1);
  });

  it("reserves an asynchronous record after a stalled closer", async () => {
    const child = deferred<void>();
    const recorded = deferred<void>();
    const close = vi.fn(() => child.promise);
    const records: { at: number; receipt: QuitDrainReceipt }[] = [];
    const h = harness({
      collect: () => [{ name: "original-child", close }],
      record: (receipt) => {
        records.push({ at: Date.now(), receipt });
        return recorded.promise;
      },
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(58_000);
    expect(records).toEqual([
      {
        at: overallDeadline - 2_000,
        receipt: { drained: false, unconfirmed: ["original-child"] },
      },
    ]);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1_000);
    recorded.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(Date.now()).toBe(overallDeadline - 1_000);
    child.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(records[0]?.receipt.drained).toBe(false);
  });

  it("retains the overall deadline when the reserved write itself stalls", async () => {
    const h = harness({
      collect: () => [
        {
          name: "stalled-child",
          close: () => new Promise<void>(() => undefined),
        },
      ],
      record: () => new Promise<void>(() => undefined),
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(58_000);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1_999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(Date.now()).toBe(overallDeadline);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("ends preparation and child drain only when the clock is at their deadlines, timers firing early", async () => {
    // Node can fire a timer a millisecond before Date.now reaches its instant.
    const armed = globalThis.setTimeout;
    vi.stubGlobal("setTimeout", (run: () => void, ms = 0) =>
      armed(run, ms > 1 ? ms - 1 : ms),
    );
    const h = harness({
      prepare: () => deferred<void>().promise,
      collect: () => [
        { name: "original-child", close: () => deferred<void>().promise },
      ],
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(9_999);
    await vi.advanceTimersByTimeAsync(1);
    await vi.advanceTimersByTimeAsync(47_999);
    expect(h.receipts).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation", "original-child"] },
    ]);
  });

  it("charges synchronous collection to the reserved drain deadline without renewing it", async () => {
    const child = deferred<void>();
    const recorded = deferred<void>();
    const h = harness({
      collect: (context) => {
        expect(Object.isFrozen(context)).toBe(true);
        vi.setSystemTime(context.deadlineAt);
        return [{ name: "original-child", close: () => child.promise }];
      },
      record: () => recorded.promise,
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).not.toHaveBeenCalled();
    child.resolve();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(Date.now()).toBe(overallDeadline);
  });

  it("bounds preparation by the earlier drain deadline when the preparation cap is longer", async () => {
    const h = harness({
      preparationMs: 120_000,
      prepare: () => new Promise<void>(() => undefined),
    });
    h.drain.onBeforeQuit({ preventDefault() {} });
    await vi.advanceTimersByTimeAsync(58_000);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation", "original-child"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
  });

  it.each([
    { deadlineMs: -1 },
    { deadlineMs: Number.NaN },
    { deadlineMs: Infinity },
    { recordReserveMs: -1 },
    { recordReserveMs: Number.NaN },
    { recordReserveMs: Infinity },
    { recordReserveMs: 60_001 },
    { preparationMs: -1 },
    { preparationMs: Number.NaN },
    { preparationMs: Infinity },
  ])("refuses invalid budgets before any Quit effect: %j", (overrides) => {
    expect(() => harness(overrides)).toThrow("QUIT_BUDGET_INVALID");
  });
});

describe("normal Quit preparation shares the original absolute drain budget", () => {
  const startedAt = 1_000_000;
  const deadlineAt = startedAt + 10_000;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(startedAt);
  });
  afterEach(() => vi.useRealTimers());

  function deferred<T>() {
    let resolve!: (value: T) => void;
    let reject!: (reason: Error) => void;
    const promise = new Promise<T>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    return { promise, resolve, reject };
  }

  function event() {
    return { preventDefault: vi.fn() };
  }

  function harness(overrides: Partial<QuitDrainPorts> = {}) {
    const receipts: QuitDrainReceipt[] = [];
    const close = vi.fn(async () => undefined);
    const collect = vi.fn(() => [{ name: "actual-child", close }]);
    const record = vi.fn(async (receipt: QuitDrainReceipt) => {
      receipts.push(receipt);
    });
    const quit = vi.fn();
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 10_000,
      collect,
      record,
      quit,
      ...overrides,
    });
    return { drain, receipts, close, collect, record, quit };
  }

  it("reserves recording time even when preparation and child drain time out", async () => {
    const recorded = deferred<void>();
    const collect = vi.fn(() => [
      { name: "stalled-child", close: () => new Promise<void>(() => {}) },
    ]);
    const h = harness({
      preparationMs: 3_000,
      recordReserveMs: 1_000,
      prepare: () => {
        return new Promise(() => {});
      },
      collect,
      record: () => recorded.promise,
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(3_000);
    expect(collect).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(6_000);
    expect(h.quit).not.toHaveBeenCalled();
    expect(h.drain.state()).toBe("draining");
    await vi.advanceTimersByTimeAsync(500);
    recorded.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(Date.now()).toBe(startedAt + 9_500);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("bounds a stalled recorder at the original deadline without confirming late child completion", async () => {
    const child = deferred<void>();
    const record = vi.fn(() => new Promise<void>(() => {}));
    const h = harness({
      recordReserveMs: 1_000,
      collect: () => [{ name: "late-child", close: () => child.promise }],
      record,
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(9_000);
    expect(record).toHaveBeenCalledWith({
      drained: false,
      unconfirmed: ["late-child"],
    });
    expect(h.quit).not.toHaveBeenCalled();
    child.resolve();
    await vi.advanceTimersByTimeAsync(999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(record).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it.each([-1, 10_001, NaN, Infinity])(
    "rejects invalid receipt reserve %s",
    (recordReserveMs) => {
      expect(() => harness({ recordReserveMs })).toThrow("QUIT_BUDGET_INVALID");
    },
  );

  it("collects once after preparation settles", async () => {
    const preparation = deferred<void>();
    const prepare = vi.fn(() => preparation.promise);
    const h = harness({ prepare });
    h.drain.onBeforeQuit(event());
    expect(h.collect).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(2500);
    preparation.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(prepare).toHaveBeenCalledTimes(1);
    expect(h.collect).toHaveBeenCalledTimes(1);
    expect(h.close).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([{ drained: true, unconfirmed: [] }]);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("still collects and quits with unconfirmed preparation on rejection", async () => {
    const h = harness({
      prepare: async () => {
        throw new Error("STARTUP_FAILED");
      },
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    expect(h.collect).toHaveBeenCalledTimes(1);
    expect(h.close).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
  });

  it.each(["resolve", "reject"] as const)(
    "bounds pending preparation without rewriting its late %s result or confirming late child exits",
    async (lateOutcome) => {
      const preparation = deferred<void>();
      const settled = vi.fn();
      void preparation.promise.then(settled, settled);
      const prepare = vi.fn(() => preparation.promise);
      const h = harness({ prepare });
      h.drain.onBeforeQuit(event());
      await vi.advanceTimersByTimeAsync(9_999);
      h.drain.onBeforeQuit(event());
      expect(h.collect).not.toHaveBeenCalled();
      expect(h.quit).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(Date.now()).toBe(deadlineAt);
      expect(h.drain.state()).toBe("done");
      expect(h.collect).toHaveBeenCalledTimes(1);
      expect(h.close).toHaveBeenCalledTimes(1);
      expect(h.receipts).toEqual([
        { drained: false, unconfirmed: ["preparation", "actual-child"] },
      ]);
      expect(h.quit).toHaveBeenCalledTimes(1);
      expect(settled).not.toHaveBeenCalled();
      expect(prepare.mock.results[0]?.value).toBe(preparation.promise);
      if (lateOutcome === "reject")
        preparation.reject(new Error("LATE_PREPARATION_UNKNOWN"));
      else preparation.resolve();
      await vi.advanceTimersByTimeAsync(0);
      expect(settled).toHaveBeenCalledTimes(1);
      expect(prepare).toHaveBeenCalledTimes(1);
      expect(h.record).toHaveBeenCalledTimes(1);
      expect(h.receipts[0]?.drained).toBe(false);
      expect(vi.getTimerCount()).toBe(0);
    },
  );

  it("expires preparation by absolute time before a delayed timeout callback runs", async () => {
    const preparation = deferred<void>();
    const h = harness({
      prepare: () => preparation.promise,
    });
    h.drain.onBeforeQuit(event());
    vi.setSystemTime(deadlineAt);
    preparation.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation", "actual-child"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
  });

  it("claims preparation before synchronous reentry", async () => {
    const preparation = deferred<void>();
    const reentrant = event();
    const prepare = vi.fn(() => {
      expect(h.drain.state()).toBe("draining");
      h.drain.onBeforeQuit(reentrant);
      return preparation.promise;
    });
    const h = harness({ prepare });
    const first = event();
    h.drain.onBeforeQuit(first);
    expect(first.preventDefault).toHaveBeenCalledTimes(1);
    expect(reentrant.preventDefault).toHaveBeenCalledTimes(1);
    expect(prepare).toHaveBeenCalledTimes(1);
    preparation.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(prepare).toHaveBeenCalledTimes(1);
  });

  it("gives child drain only the time remaining after preparation", async () => {
    const preparation = deferred<void>();
    const child = deferred<void>();
    const close = vi.fn(() => child.promise);
    const h = harness({
      prepare: () => preparation.promise,
      collect: () => [{ name: "actual-child", close }],
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(7_000);
    preparation.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(close).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(2_999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["actual-child"] },
    ]);
    child.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.receipts[0]?.drained).toBe(false);
  });

  it("charges collection time to the same budget and cannot confirm an exit at the deadline", async () => {
    const child = deferred<void>();
    const h = harness({
      prepare: async () => undefined,
      collect: () => {
        vi.setSystemTime(deadlineAt - 1);
        return [{ name: "actual-child", close: () => child.promise }];
      },
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    vi.setSystemTime(deadlineAt);
    child.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["actual-child"] },
    ]);
  });

  it("shares receipt time with preparation and drain without granting a fresh write budget", async () => {
    const preparation = deferred<void>();
    const child = deferred<void>();
    const recorded = deferred<void>();
    const record = vi.fn(() => recorded.promise);
    const h = harness({
      prepare: () => preparation.promise,
      collect: () => [{ name: "actual-child", close: () => child.promise }],
      record,
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(2_000);
    preparation.resolve();
    await vi.advanceTimersByTimeAsync(3_000);
    child.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(record).toHaveBeenCalledWith({ drained: true, unconfirmed: [] });
    await vi.advanceTimersByTimeAsync(4_999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(Date.now()).toBe(deadlineAt);
    expect(h.quit).toHaveBeenCalledTimes(1);
    recorded.resolve();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("does not wait for recording when pending preparation spent the whole budget", async () => {
    const h = harness({
      prepare: () => new Promise<void>(() => undefined),
      record: () => new Promise<void>(() => undefined),
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(10_000);
    expect(h.close).toHaveBeenCalledTimes(1);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("skips preparation on an expired budget, invokes actual closers, and does not fake confirmation", async () => {
    const prepare = vi.fn(async () => undefined);
    const h = harness({ deadlineMs: 0, prepare });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    expect(prepare).not.toHaveBeenCalled();
    expect(h.collect).toHaveBeenCalledTimes(1);
    expect(h.close).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["actual-child"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("preserves both failed preparation and failed collection in the existing receipt", async () => {
    const h = harness({
      prepare: async () => {
        throw new Error("STARTUP_FAILED");
      },
      collect: () => {
        throw new Error("COLLECTION_UNCONFIRMED");
      },
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation", "collection"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
  });

  it("counts synchronous preparation against the deadline without waiting for its promise", async () => {
    const preparation = deferred<void>();
    const h = harness({
      prepare: () => {
        vi.setSystemTime(deadlineAt);
        return preparation.promise;
      },
    });
    h.drain.onBeforeQuit(event());
    // The original attempt is still pending; expiry cannot depend on its ACK
    // or on the timeout callback being serviced after synchronous hook work.
    await vi.advanceTimersByTimeAsync(0);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["preparation", "actual-child"] },
    ]);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("counts synchronous closer time before starting its remaining drain timer", async () => {
    const h = harness({
      prepare: async () => undefined,
      collect: () => [
        {
          name: "actual-child",
          close: () => {
            vi.setSystemTime(deadlineAt - 1_000);
            return new Promise<void>(() => undefined);
          },
        },
      ],
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(Date.now()).toBe(deadlineAt);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(h.receipts).toEqual([
      { drained: false, unconfirmed: ["actual-child"] },
    ]);
  });

  it("counts synchronous receipt time before starting its remaining write timer", async () => {
    const record = vi.fn(() => {
      vi.setSystemTime(deadlineAt - 1_000);
      return new Promise<void>(() => undefined);
    });
    const h = harness({
      prepare: async () => undefined,
      record,
    });
    h.drain.onBeforeQuit(event());
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(999);
    expect(h.quit).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(Date.now()).toBe(deadlineAt);
    expect(h.quit).toHaveBeenCalledTimes(1);
    expect(record).toHaveBeenCalledTimes(1);
  });
});

describe("Quit claim steps and stage observation (0.5.27 stabilization)", () => {
  const flush = async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
  };

  it("latches every claim step before the first synchronous preparation step", async () => {
    const order: string[] = [];
    const quit = vi.fn();
    const drain = createQuitDrain({
      deadlineMs: 1_000,
      onClaim: [
        { name: "admission", run: () => order.push("admission") },
        { name: "start", run: () => order.push("start") },
      ],
      prepare: () => {
        order.push("prepare");
        return Promise.resolve();
      },
      collect: () => {
        order.push("collect");
        return [{ name: "attachment-staging", close: async () => undefined }];
      },
      record: async () => undefined,
      quit,
    });
    const event = { preventDefault: vi.fn() };
    drain.onBeforeQuit(event);
    expect(event.preventDefault).toHaveBeenCalledOnce();
    expect(order.slice(0, 3)).toEqual(["admission", "start", "prepare"]);
    await vi.waitFor(() => expect(quit).toHaveBeenCalledOnce());
    expect(order).toEqual(["admission", "start", "prepare", "collect"]);
  });

  it("still drains when a claim step throws and records it as unconfirmed", async () => {
    const receipts: QuitDrainReceipt[] = [];
    const closed = vi.fn(async () => undefined);
    const quit = vi.fn();
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 1_000,
      onClaim: [
        {
          name: "transport-watch",
          run: () => {
            throw new Error("closed twice");
          },
        },
        { name: "admission", run: () => undefined },
      ],
      collect: () => [{ name: "connector", close: closed }],
      record: async (receipt) => void receipts.push(receipt),
      quit,
    });
    drain.onBeforeQuit({ preventDefault: () => undefined });
    await vi.waitFor(() => expect(quit).toHaveBeenCalledOnce());
    expect(closed).toHaveBeenCalledOnce();
    expect(receipts).toEqual([
      { drained: false, unconfirmed: ["claim:transport-watch"] },
    ]);
  });

  it("runs claim steps once and reports a re-entrant Quit without restarting", async () => {
    const admission = vi.fn();
    const stages: string[] = [];
    let release!: () => void;
    const quit = vi.fn();
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 1_000,
      onClaim: [{ name: "admission", run: admission }],
      collect: () => [
        {
          name: "connector",
          close: () => new Promise<void>((r) => (release = r)),
        },
      ],
      record: async () => undefined,
      quit,
      observe: (stage) => stages.push(stage.stage),
    });
    drain.onBeforeQuit({ preventDefault: () => undefined });
    drain.onBeforeQuit({ preventDefault: () => undefined });
    expect(admission).toHaveBeenCalledOnce();
    expect(stages).toContain("second-quit");
    await vi.waitFor(() => expect(release).toBeDefined());
    release();
    await vi.waitFor(() => expect(quit).toHaveBeenCalledOnce());
  });

  it("confirms two closers that share a name separately", async () => {
    let releaseSecond!: () => void;
    const receipt = await drainOwnedChildren(
      [
        { name: "host-check", close: async () => undefined },
        {
          name: "host-check",
          close: () => new Promise<void>((r) => (releaseSecond = r)),
        },
      ],
      30,
    );
    releaseSecond?.();
    expect(receipt).toEqual({ drained: false, unconfirmed: ["host-check"] });
  });

  it("emits the full stage sequence and survives a throwing observer", async () => {
    const stages: string[] = [];
    const quit = vi.fn();
    const drain = createQuitDrain({
      deadlineMs: 1_000,
      prepare: async () => undefined,
      collect: () => [
        { name: "connector", close: async () => undefined },
        {
          name: "go-core",
          close: async () => {
            throw new Error("unconfirmed");
          },
        },
      ],
      record: async () => undefined,
      quit,
      observe: (stage) => {
        stages.push(
          stage.stage === "closer-end"
            ? `closer-end:${stage.name}:${stage.result}`
            : stage.stage === "record-end"
              ? `record-end:${stage.result}`
              : stage.stage,
        );
        throw new Error("observer bug");
      },
    });
    drain.onBeforeQuit({ preventDefault: () => undefined });
    await vi.waitFor(() => expect(quit).toHaveBeenCalledOnce());
    await flush();
    expect(stages).toEqual([
      "drain-entered",
      "preparation-begin",
      "preparation-end",
      "collect-end",
      "closer-begin",
      "closer-begin",
      "closer-end:connector:confirmed",
      "closer-end:go-core:failed",
      "drain-end",
      "record-begin",
      "record-end:recorded",
      "exit-requested",
    ]);
  });

  it("marks a recorder that outlives the budget as timed out and still quits", async () => {
    vi.useFakeTimers();
    try {
      const outcomes: string[] = [];
      const quit = vi.fn();
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 100,
        collect: () => [
          { name: "attachment-staging", close: async () => undefined },
        ],
        record: () => new Promise<void>(() => undefined),
        quit,
        observe: (stage) => {
          if (stage.stage === "record-end") outcomes.push(stage.result);
        },
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      await vi.advanceTimersByTimeAsync(150);
      expect(quit).toHaveBeenCalledOnce();
      expect(outcomes).toEqual(["timed-out"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("gives a hung closer one terminal timeout before recording and reports a late finish separately", async () => {
    vi.useFakeTimers();
    try {
      const stages: string[] = [];
      let release!: () => void;
      const quit = vi.fn();
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 100,
        collect: () => [
          {
            name: "connector",
            close: () => new Promise<void>((r) => (release = r)),
          },
        ],
        record: async () => undefined,
        quit,
        observe: (stage) =>
          stages.push(
            stage.stage === "closer-end"
              ? `closer-end:${stage.result}`
              : stage.stage,
          ),
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      await vi.advanceTimersByTimeAsync(150);
      expect(quit).toHaveBeenCalledOnce();
      const timedOut = stages.indexOf("closer-end:timed-out");
      expect(timedOut).toBeGreaterThan(-1);
      expect(timedOut).toBeLessThan(stages.indexOf("record-begin"));
      release();
      await vi.advanceTimersByTimeAsync(1);
      expect(stages.filter((s) => s.startsWith("closer-end"))).toEqual([
        "closer-end:timed-out",
      ]);
      expect(stages.at(-1)).toBe("closer-late");
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps one terminal recorder result when the recorder finishes after the budget", async () => {
    vi.useFakeTimers();
    try {
      const stages: string[] = [];
      let release!: () => void;
      const quit = vi.fn();
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 100,
        collect: () => [
          { name: "attachment-staging", close: async () => undefined },
        ],
        record: () => new Promise<void>((r) => (release = r)),
        quit,
        observe: (stage) =>
          stages.push(
            stage.stage === "record-end"
              ? `record-end:${stage.result}`
              : stage.stage,
          ),
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      await vi.advanceTimersByTimeAsync(150);
      release();
      await vi.advanceTimersByTimeAsync(1);
      expect(stages.filter((s) => s.startsWith("record-end"))).toEqual([
        "record-end:timed-out",
      ]);
      expect(stages).toContain("record-late");
      expect(quit).toHaveBeenCalledOnce();
    } finally {
      vi.useRealTimers();
    }
  });

  it("reports a recorder that settles after the deadline as timed out while the timer is still pending", async () => {
    vi.useFakeTimers();
    try {
      const stages: string[] = [];
      let release!: () => void;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 100,
        collect: () => [
          { name: "attachment-staging", close: async () => undefined },
        ],
        record: () => new Promise<void>((r) => (release = r)),
        quit: () => undefined,
        observe: (stage) =>
          stages.push(
            stage.stage === "record-end"
              ? `record-end:${stage.result}`
              : stage.stage,
          ),
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      for (let i = 0; i < 20; i++) await Promise.resolve();
      expect(stages).toContain("record-begin");
      // Move the clock past the deadline without running the overdue timer.
      vi.setSystemTime(Date.now() + 101);
      release();
      for (let i = 0; i < 20; i++) await Promise.resolve();
      expect(stages.filter((s) => s.startsWith("record-end"))).toEqual([
        "record-end:timed-out",
      ]);
      expect(stages.slice(-3)).toEqual([
        "record-end:timed-out",
        "record-late",
        "exit-requested",
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["fulfilled", "rejected"] as const)(
    "reports preparation %s after its deadline as one timeout plus a late event",
    async (settlement) => {
      vi.useFakeTimers();
      try {
        const stages: string[] = [];
        let fulfil!: () => void;
        let reject!: (error: Error) => void;
        const drain = createQuitDrain({
          deadlineMs: 1_000,
          preparationMs: 100,
          prepare: () =>
            new Promise<void>((resolve, no) => {
              fulfil = resolve;
              reject = no;
            }),
          collect: () => [
            { name: "attachment-staging", close: async () => undefined },
          ],
          record: async () => undefined,
          quit: () => undefined,
          observe: (stage) =>
            stages.push(
              stage.stage === "preparation-end"
                ? `preparation-end:${stage.result}`
                : stage.stage,
            ),
        });
        drain.onBeforeQuit({ preventDefault: () => undefined });
        vi.setSystemTime(Date.now() + 150);
        if (settlement === "fulfilled") fulfil();
        else reject(new Error("late"));
        for (let i = 0; i < 20; i++) await Promise.resolve();
        expect(stages.filter((s) => s.startsWith("preparation-"))).toEqual([
          "preparation-begin",
          "preparation-end:timed-out",
          "preparation-late",
        ]);
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it.each(["fulfilled", "rejected"] as const)(
    "keeps the late preparation event when the timer wins and the attempt then %s",
    async (settlement) => {
      vi.useFakeTimers();
      try {
        const stages: string[] = [];
        const receipts: QuitDrainReceipt[] = [];
        let fulfil!: () => void;
        let reject!: (error: Error) => void;
        const drain = createQuitDrain({
          deadlineMs: 1_000,
          preparationMs: 100,
          prepare: () =>
            new Promise<void>((resolve, no) => {
              fulfil = resolve;
              reject = no;
            }),
          collect: () => [
            { name: "attachment-staging", close: async () => undefined },
          ],
          record: async (receipt) => void receipts.push(receipt),
          quit: () => undefined,
          observe: (stage) =>
            stages.push(
              stage.stage === "preparation-end"
                ? `preparation-end:${stage.result}`
                : stage.stage,
            ),
        });
        drain.onBeforeQuit({ preventDefault: () => undefined });
        // Fire the timer, then settle before the race continuation runs.
        vi.advanceTimersByTime(100);
        if (settlement === "fulfilled") fulfil();
        else reject(new Error("late"));
        await vi.advanceTimersByTimeAsync(10);
        expect(stages.filter((s) => s.startsWith("preparation-"))).toEqual([
          "preparation-begin",
          "preparation-end:timed-out",
          "preparation-late",
        ]);
        expect(receipts[0]?.unconfirmed).toContain("preparation");
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it.each(["fulfilled", "rejected"] as const)(
    "reports a closer %s after the deadline as one timeout plus closer-late while the timer is pending",
    async (settlement) => {
      vi.useFakeTimers();
      try {
        const stages: string[] = [];
        let fulfil!: () => void;
        let reject!: (error: Error) => void;
        const pending = drainOwnedChildren(
          [
            {
              name: "connector",
              close: () =>
                new Promise<void>((resolve, no) => {
                  fulfil = resolve;
                  reject = no;
                }),
            },
          ],
          1_000,
          Date.now() + 100,
          (stage) =>
            stages.push(
              stage.stage === "closer-end"
                ? `closer-end:${stage.result}`
                : stage.stage,
            ),
        );
        vi.setSystemTime(Date.now() + 150);
        if (settlement === "fulfilled") fulfil();
        else reject(new Error("late"));
        for (let i = 0; i < 20; i++) await Promise.resolve();
        await vi.advanceTimersByTimeAsync(1_000);
        expect(await pending).toEqual({
          drained: false,
          unconfirmed: ["connector"],
        });
        expect(stages).toEqual([
          "closer-begin",
          "closer-end:timed-out",
          "closer-late",
        ]);
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it("keeps preparation unconfirmed when startup settles before the deadline but the drain resumes after it", async () => {
    vi.useFakeTimers();
    try {
      const stages: string[] = [];
      const receipts: QuitDrainReceipt[] = [];
      let fulfil!: () => void;
      const drain = createQuitDrain({
        deadlineMs: 1_000,
        preparationMs: 100,
        prepare: () => new Promise<void>((resolve) => (fulfil = resolve)),
        collect: () => [
          { name: "attachment-staging", close: async () => undefined },
        ],
        record: async (receipt) => void receipts.push(receipt),
        quit: () => undefined,
        observe: (stage) =>
          stages.push(
            stage.stage === "preparation-end"
              ? `preparation-end:${stage.result}`
              : stage.stage,
          ),
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      vi.setSystemTime(Date.now() + 90);
      fulfil();
      // Let the settlement be observed, then cross the deadline before the
      // drain's continuation runs.
      await Promise.resolve();
      vi.setSystemTime(Date.now() + 20);
      await vi.advanceTimersByTimeAsync(10);
      expect(receipts[0]?.unconfirmed).toContain("preparation");
      expect(stages).toContain("preparation-end:timed-out");
      expect(stages).not.toContain("preparation-end:accepted");
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["fulfilled", "rejected"] as const)(
    "times out a closer whose timer fires in the same turn it %s (relative deadline)",
    async (settlement) => {
      vi.useFakeTimers();
      try {
        const results: string[] = [];
        let fulfil!: () => void;
        let reject!: (error: Error) => void;
        const pending = drainOwnedChildren(
          [
            {
              name: "connector",
              close: () =>
                new Promise<void>((resolve, no) => {
                  fulfil = resolve;
                  reject = no;
                }),
            },
          ],
          100,
          undefined,
          (stage) => {
            if (stage.stage === "closer-end") results.push(stage.result);
            if (stage.stage === "closer-late") results.push("late");
          },
        );
        vi.advanceTimersByTime(100);
        if (settlement === "fulfilled") fulfil();
        else reject(new Error("late"));
        await vi.advanceTimersByTimeAsync(1);
        expect(await pending).toEqual({
          drained: false,
          unconfirmed: ["connector"],
        });
        expect(results).toEqual(["timed-out", "late"]);
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it("reports zero-budget closers as timed out and then late when they finish", async () => {
    vi.useFakeTimers();
    try {
      const stages: string[] = [];
      const receipts: QuitDrainReceipt[] = [];
      let release!: () => void;
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 100,
        collect: () => {
          // Collection spends the whole remaining budget.
          vi.setSystemTime(Date.now() + 200);
          return [
            {
              name: "connector",
              close: () => new Promise<void>((r) => (release = r)),
            },
          ];
        },
        record: async (receipt) => void receipts.push(receipt),
        quit: () => undefined,
        observe: (stage) =>
          stages.push(
            stage.stage === "closer-end"
              ? `closer-end:${stage.result}`
              : stage.stage,
          ),
      });
      drain.onBeforeQuit({ preventDefault: () => undefined });
      await vi.advanceTimersByTimeAsync(1);
      release();
      await vi.advanceTimersByTimeAsync(1);
      expect(receipts[0]).toEqual({
        drained: false,
        unconfirmed: ["connector"],
      });
      expect(stages.filter((s) => s.startsWith("closer-"))).toEqual([
        "closer-begin",
        "closer-end:timed-out",
        "closer-late",
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("starts recording in the drain's own continuation, without an extra turn", async () => {
    const order: string[] = [];
    let releaseCloser!: () => void;
    const quit = vi.fn();
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 1_000,
      onClaim: [
        {
          name: "watch",
          run: () => {
            throw new Error("claim");
          },
        },
      ],
      collect: () => [
        {
          name: "connector",
          close: () => new Promise<void>((r) => (releaseCloser = r)),
        },
      ],
      record: async () => void order.push("record"),
      quit,
    });
    drain.onBeforeQuit({ preventDefault: () => undefined });
    await vi.waitFor(() => expect(releaseCloser).toBeDefined());
    releaseCloser();
    // Count the turns between the drain settling and recording starting.
    let turns = 0;
    while (!order.includes("record") && turns < 20) {
      await Promise.resolve();
      turns++;
    }
    expect(order).toContain("record");
    // The preparation continuation receives the drain result before recording.
    expect(turns).toBe(6);
  });
});
