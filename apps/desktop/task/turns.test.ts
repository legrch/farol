// What the desktop adds to Go's turns, over a bridge that answers as told: the
// one connection, and the wait Quit holds for every claimed turn. What a turn
// writes to its task is Go's and is tested there.
import { describe, expect, it, vi } from "vitest";

import { admitted, scriptedLink, started } from "../../../tests/support/link";
import { createRouteTurns } from "./turns";

const flush = () => new Promise<void>((resolve) => setImmediate(resolve));

function build(
  closeUnderWay: (thread: string) => Promise<boolean> | null = () => null,
) {
  const go = scriptedLink();
  const connect = vi.fn(() => go.link);
  const turns = createRouteTurns({
    connect,
    closeUnderWay,
    desktop: {
      stop: async () => "cancelled",
      tasksChanged: () => undefined,
    },
  });
  const ended = vi.fn();
  const close = () => void turns.close().then(ended);
  return { go, connect, turns, ended, close };
}

const completed = { state: "completed", code: null, matches: true } as const;
const lost = { status: "lost", code: "route_turn_channel_lost" } as const;

describe("the desktop's side of Go's turns", () => {
  it("connects once, when the runtime takes its owner", () => {
    const h = build();
    expect(h.turns.turn("thread")).toBe("none");
    expect(h.connect).not.toHaveBeenCalled();
    expect(h.turns.owner()).toBe(h.turns.owner());
    expect(h.connect).toHaveBeenCalledTimes(1);
  });

  it("proves nothing and sends nothing without a Go core", async () => {
    const turns = createRouteTurns({
      connect: () => null,
      closeUnderWay: () => null,
      desktop: {
        stop: async () => "cancelled",
        tasksChanged: () => undefined,
      },
    });
    await expect(turns.cancel("thread", 1)).resolves.toBe("unavailable");
    const owner = turns.owner();
    await expect(
      owner.receive({
        thread: "thread",
        identity: "1".repeat(64),
        key: "1".repeat(64),
        binding: "b".repeat(64),
        mentions: [],
      }),
    ).resolves.toEqual({ kind: "refused", code: "TASK_STATE_UNAVAILABLE" });
    expect(owner.held("thread")).toBe(false);
    expect(turns.turn("thread")).toBe("none");
    await turns.close();
  });

  it("names the turn a thread is on for its Cancel", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    expect(h.turns.turn("thread")).toBe("none");
    const claimed = h.go.hold("begin");
    const claim = owner.claim(turn);
    expect(h.turns.turn("thread")).toBe("admitting");
    claimed();
    await claim;
    expect(h.turns.turn("thread")).toBe("admitting");
    await owner.start(turn);
    expect(h.turns.turn("thread")).toBe(1);
    expect(h.turns.turn("another")).toBe("none");
    await expect(h.turns.cancel("thread", 1)).resolves.toBe("cancelled");
    await owner.settle(turn, completed);
    expect(h.turns.turn("thread")).toBe("none");
  });
});

describe("a request behind a close of its thread", () => {
  const request = {
    thread: "thread",
    identity: "1".repeat(64),
    key: "1".repeat(64),
    binding: "b".repeat(64),
    mentions: [],
  };
  // A close whose judgement the test gives.
  function judged() {
    let answer!: (goesOn: boolean) => void;
    const close = new Promise<boolean>((resolve) => (answer = resolve));
    return { close, answer };
  }

  it("asks Go in the same step where there is no close", async () => {
    const h = build();
    const owner = h.turns.owner();
    const received = owner.receive(request);
    expect(h.go.sent).toEqual(["receive"]);
    await received;
    expect(owner.held("thread")).toBe(true);
  });

  it.each(["receive", "summarize"] as const)(
    "holds %s until the close is judged, and refuses it where the close goes on",
    async (method) => {
      const { close, answer } = judged();
      const h = build(() => close);
      const owner = h.turns.owner();
      const answered =
        method === "receive"
          ? owner.receive(request)
          : owner.summarize("thread");
      await flush();
      expect(h.go.sent).toEqual([]);
      expect(owner.held("thread")).toBe(false);
      answer(true);
      await expect(answered).resolves.toEqual({
        kind: "refused",
        code: "TASK_CLOSING",
      });
      expect(h.go.sent).toEqual([]);
      expect(owner.held("thread")).toBe(false);
    },
  );

  it.each(["receive", "summarize"] as const)(
    "takes %s where Go refused the close",
    async (method) => {
      const { close, answer } = judged();
      const h = build(() => close);
      const owner = h.turns.owner();
      const answered =
        method === "receive"
          ? owner.receive(request)
          : owner.summarize("thread");
      answer(false);
      await expect(answered).resolves.toMatchObject({
        kind: method === "receive" ? "new" : "taken",
      });
      expect(h.go.sent).toEqual([method]);
      expect(owner.held("thread")).toBe(true);
    },
  );
});

describe("Quit over Go's turns", () => {
  it("ends at once with no claimed turn, and claims none after it began", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    h.close();
    await flush();
    expect(h.ended).toHaveBeenCalledOnce();

    await expect(owner.claim(turn)).resolves.toEqual({
      kind: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    // The claim never left, and the record was released as for a turn that
    // reached no page.
    expect(h.go.sent).toEqual(["receive", "admit", "lost"]);
    expect(owner.held("thread")).toBe(false);
  });

  it("waits until Go answered the end of every claimed turn", async () => {
    const h = build();
    const owner = h.turns.owner();
    const first = await started(owner, "one");
    const second = await admitted(owner, "two");
    await owner.claim(second);
    h.close();
    h.close();

    const settled = h.go.hold("settle");
    const settle = owner.settle(first, completed);
    await flush();
    expect(h.ended).not.toHaveBeenCalled();
    settled();
    await settle;
    await flush();
    expect(h.ended).not.toHaveBeenCalled();

    const refused = h.go.hold("refuse");
    const refusal = owner.refuse(second, "TASK_SURFACE_UNREACHABLE");
    await flush();
    expect(h.ended).not.toHaveBeenCalled();
    refused();
    await refusal;
    await flush();
    expect(h.ended).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["owes a task a write", { status: "done", value: { owing: true } }, true],
    ["owes nothing", { status: "done", value: { owing: false } }, false],
    ["cannot be asked", lost, true],
  ] as const)(
    "says whether Go %s after its turns",
    async (_, answer, saved) => {
      const h = build();
      const owner = h.turns.owner();
      const turn = await started(owner);
      await owner.settle(turn, completed);
      h.go.hold("drain")(answer);

      await expect(h.turns.close()).resolves.toMatchObject({
        unconfirmed: saved,
      });
      expect(h.go.sent.filter((method) => method === "drain")).toHaveLength(1);
    },
  );

  it("asks Go nothing at Quit where no turn was claimed", async () => {
    const h = build();
    await admitted(h.turns.owner());

    await expect(h.turns.close()).resolves.toMatchObject({
      unconfirmed: false,
    });
    expect(h.go.sent).not.toContain("drain");
  });

  it("never submits a turn whose claim was out when it began", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    const claimed = h.go.hold("begin");
    const claim = owner.claim(turn);
    h.close();
    await flush();
    expect(h.ended).not.toHaveBeenCalled();
    claimed();
    await expect(claim).resolves.toMatchObject({ kind: "claimed" });
    await expect(owner.start(turn)).resolves.toEqual({
      kind: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    expect(h.go.sent).not.toContain("start");
    await flush();
    expect(h.ended).not.toHaveBeenCalled();
    // The run's end refuses the claimed turn, which leaves its task idle.
    await owner.settle(turn, completed);
    expect(h.go.sent).toContain("refuse");
    await flush();
    expect(h.ended).toHaveBeenCalledOnce();
  });

  it("never submits a turn whose start was out when it began", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    await owner.claim(turn);
    const startedBy = h.go.hold("start");
    const start = owner.start(turn);
    h.close();
    await flush();
    startedBy();
    await expect(start).resolves.toEqual({
      kind: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    expect(h.ended).not.toHaveBeenCalled();
    await owner.settle(turn, completed);
    expect(h.go.sent).toContain("settle");
    await flush();
    expect(h.ended).toHaveBeenCalledOnce();
  });

  it("does not wait for a turn whose claim Go refused", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    const claimed = h.go.hold("begin");
    const claim = owner.claim(turn);
    claimed({ status: "refused", code: "TASK_CAPACITY_REACHED" });
    await claim;
    h.close();
    await flush();
    expect(h.ended).toHaveBeenCalledOnce();
  });

  it.each(["settle", "refuse"] as const)(
    "ends its wait when the answer of a %s is lost, and sends nothing again",
    async (method) => {
      const h = build();
      const owner = h.turns.owner();
      const turn = await admitted(owner);
      await owner.claim(turn);
      if (method === "settle") await owner.start(turn);
      h.close();
      h.go.hold(method)(lost);
      await expect(
        method === "settle"
          ? owner.settle(turn, completed)
          : owner.refuse(turn, "TASK_SURFACE_UNREACHABLE"),
      ).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      await flush();
      expect(h.ended).toHaveBeenCalledOnce();
      expect(h.go.sent.filter((sent) => sent === method)).toHaveLength(1);
      expect(owner.held("thread")).toBe(true);
    },
  );

  it("keeps waiting after a lost claim until the run's end is reported", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    h.go.hold("begin")(lost);
    await expect(owner.claim(turn)).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
    h.close();
    await flush();
    expect(h.ended).not.toHaveBeenCalled();
    await expect(owner.settle(turn, completed)).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    await flush();
    expect(h.ended).toHaveBeenCalledOnce();
    // Then only what Go still owes is asked.
    expect(h.go.sent).toEqual(["receive", "admit", "begin", "drain"]);
  });

  it.each(["settle", "refuse"] as const)(
    "says at Quit that the answer of a %s was lost, however long before",
    async (method) => {
      const h = build();
      const owner = h.turns.owner();
      const turn = await admitted(owner);
      await owner.claim(turn);
      if (method === "settle") await owner.start(turn);
      h.go.hold(method)(lost);
      await expect(
        method === "settle"
          ? owner.settle(turn, completed)
          : owner.refuse(turn, "TASK_SURFACE_UNREACHABLE"),
      ).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      // A later turn that ends well takes nothing from it.
      const next = await started(owner, "next");
      await owner.settle(next, completed);
      await expect(h.turns.close()).resolves.toEqual({
        tasks: new Set(["thread", "next"]),
        unconfirmed: true,
      });
    },
  );

  it("marks a thread as each call that writes its task leaves and ends", async () => {
    const h = build();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    expect(h.turns.mark("thread")).toBe(0);
    let seen = 0;
    // The mark moved since the last look.
    const moved = () => {
      const now = h.turns.mark("thread");
      const before = seen;
      seen = now;
      return now > before;
    };
    for (const [method, call] of [
      ["begin", () => owner.claim(turn)],
      ["start", () => owner.start(turn)],
      ["settle", () => owner.settle(turn, completed)],
    ] as const) {
      const give = h.go.hold(method);
      const answer = call();
      expect(moved(), method).toBe(true);
      give();
      await answer;
      expect(moved(), method).toBe(true);
    }
    expect(h.turns.mark("other")).toBe(0);
  });
});
