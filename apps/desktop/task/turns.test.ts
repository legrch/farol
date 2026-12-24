// What the desktop adds to Go's turns, over a bridge that answers as told: the
// one connection, and the wait Quit holds for every claimed turn. What a turn
// writes to its task is Go's and is tested there.
import { describe, expect, it, vi } from "vitest";

import { admitted, scriptedLink, started } from "../../../tests/support/link";
import type { RouteTurnCallbacks } from "../bridge/route";
import type { Replay } from "../provider/owner";
import type { RouteTurnLink } from "../provider/remote";
import {
  startRouteBRuntime,
  type RouteBConversationSurface,
} from "../runtime/route";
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
    leftSummary: () => false,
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
      leftSummary: () => false,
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

// Two Go cores, one after the other. Each scripted one counts its turns and
// epochs from 1, as a new Go process does.
describe("a Go core that replaced another", () => {
  function core() {
    const go = scriptedLink();
    let callbacks!: RouteTurnCallbacks;
    return {
      ...go,
      callbacks: () => callbacks,
      connect: (heard: RouteTurnCallbacks): RouteTurnLink => {
        callbacks = heard;
        return go.link;
      },
    };
  }

  function twoCores() {
    const before = core();
    const after = core();
    let current = before;
    const connect = vi.fn((heard: RouteTurnCallbacks) =>
      current.connect(heard),
    );
    const stop = vi.fn(async () => "cancelled" as const);
    // The threads whose summary page of the old core still runs.
    const pages = new Set<string>();
    const turns = createRouteTurns({
      connect,
      closeUnderWay: () => null,
      leftSummary: (thread) => pages.has(thread),
      desktop: { stop, tasksChanged: () => undefined },
    });
    const replace = () => {
      current = after;
      turns.replace();
    };
    return { before, after, connect, stop, pages, turns, replace };
  }

  const unknown = "FAROL_TURN_STATE_UNKNOWN";
  const replay: Replay = {
    key: "1".repeat(64),
    binding: "b".repeat(64),
    unreadable: false,
    calls: [],
    outputs: [],
  };

  it("never takes the end of the old core's turn 1 for its own turn 1", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "old");
    h.replace();
    const now = await started(owner, "new");
    const settle = vi.spyOn(h.after.link, "settle");
    expect(now).not.toBe(old);

    await expect(owner.settle(old, completed)).rejects.toThrow(unknown);
    expect(settle).not.toHaveBeenCalled();
    expect(owner.held("new")).toBe(true);
    expect(h.turns.turn("new")).not.toBe("none");

    await owner.settle(now, completed);
    // Both cores number their first turn 1.
    expect(settle).toHaveBeenCalledExactlyOnceWith(1, completed);
    expect(owner.held("new")).toBe(false);
  });

  it("asks no core anything about a turn of the old one", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "old");
    h.replace();
    await started(owner, "new");
    const sent = [h.before.sent.length, h.after.sent.length];
    const issue = { entropy: "1".repeat(16), digest: "c".repeat(64) };
    for (const [name, call] of Object.entries({
      admit: () => owner.admit(old, "1".repeat(64)),
      abandon: () => owner.abandon(old),
      claim: () => owner.claim(old),
      start: () => owner.start(old),
      call: () => owner.call(old, issue),
      output: () => owner.output(old, replay),
      deliver: () => owner.deliver(old, true),
      broken: () => owner.broken(old),
      finish: () => owner.finish(old, 1),
      end: () => owner.end(old, "lost", 1),
      refuse: () => owner.refuse(old, "TASK_SURFACE_UNREACHABLE"),
      settle: () => owner.settle(old, completed),
    })) {
      await expect(call(), name).rejects.toThrow(unknown);
    }
    expect([h.before.sent.length, h.after.sent.length]).toEqual(sent);
  });

  it("names its epochs apart from the old core's for a Cancel and a Stop", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "thread");
    const oldEpoch = h.turns.turn("thread") as number;
    const oldStop = h.before.callbacks().stop;
    h.replace();
    // The old page ended, and the same thread takes a turn of the new core.
    await owner.settle(old, completed).catch(() => undefined);
    await started(owner, "thread");
    const epoch = h.turns.turn("thread") as number;
    expect(epoch).not.toBe(oldEpoch);
    const cancel = vi.spyOn(h.after.link, "cancel");

    // A Cancel taken for the old turn reaches no turn of the new core.
    await expect(h.turns.cancel("thread", oldEpoch)).resolves.toBe(
      "unavailable",
    );
    expect(cancel).not.toHaveBeenCalled();
    await expect(h.turns.cancel("thread", epoch)).resolves.toBe("cancelled");
    expect(cancel).toHaveBeenCalledExactlyOnceWith("thread", 1);

    // Each core asks to stop its epoch 1.
    await expect(oldStop("thread", 1)).resolves.toBe("outcome_unknown");
    expect(h.stop).not.toHaveBeenCalled();
    await expect(h.after.callbacks().stop("thread", 1)).resolves.toBe(
      "cancelled",
    );
    expect(h.stop).toHaveBeenCalledExactlyOnceWith(
      "thread",
      epoch,
      expect.anything(),
    );
  });

  it("gives no number to a late answer of the old core", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const claiming = await admitted(owner, "claiming");
    const begin = h.before.hold("begin");
    const claim = owner.claim(claiming);
    const receive = h.before.hold("receive");
    const received = admitted(owner, "received");
    h.replace();
    receive();
    begin();
    await expect(received).rejects.toThrow(unknown);
    await expect(claim).rejects.toThrow(unknown);
    // Only its claimed turn may have a page, so only that thread is held.
    expect(owner.held("received")).toBe(false);
    expect(owner.held("claiming")).toBe(true);
  });

  it("tells each host of the old core's turns once that its end is unknown", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const heard = vi.fn();
    owner.watch(heard);
    const old = await started(owner, "old");
    const late = h.before.callbacks();
    h.replace();
    expect(heard).toHaveBeenCalledExactlyOnceWith(old, 1, unknown);

    const now = await started(owner, "new");
    late.ended(1, 1, "FAROL_TURN_EXPIRED");
    expect(heard).toHaveBeenCalledOnce();
    h.after.callbacks().ended(1, 1, "FAROL_TURN_EXPIRED");
    expect(heard).toHaveBeenLastCalledWith(now, 1, "FAROL_TURN_EXPIRED");
  });

  it("holds the thread of an old page until that page ends", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "thread");
    // A turn that was never claimed has no page.
    await admitted(owner, "waiting");
    h.replace();
    expect(owner.held("thread")).toBe(true);
    expect(owner.held("waiting")).toBe(false);
    await expect(
      owner.receive({
        thread: "thread",
        identity: "2".repeat(64),
        key: "2".repeat(64),
        binding: "b".repeat(64),
        mentions: [],
      }),
    ).resolves.toEqual({ kind: "refused", code: "FAROL_PROVIDER_BUSY" });
    await expect(owner.summarize("thread")).resolves.toEqual({
      kind: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
    expect(h.after.sent).toEqual([]);

    await expect(owner.settle(old, completed)).rejects.toThrow(unknown);
    expect(owner.held("thread")).toBe(false);
    await started(owner, "thread");
    expect(h.after.sent).toEqual(["receive", "admit", "begin", "start"]);
  });

  it("does not end its own summary with the old core's of the same thread", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    await owner.summarize("thread");
    h.replace();
    expect(owner.held("thread")).toBe(true);
    await expect(owner.summarize("thread")).resolves.toMatchObject({
      kind: "refused",
    });
    await expect(owner.summarized("thread")).rejects.toThrow(unknown);
    expect(owner.held("thread")).toBe(false);
    expect(h.after.sent).toEqual([]);

    await owner.summarize("thread");
    expect(owner.held("thread")).toBe(true);
    await owner.summarized("thread");
    expect(owner.held("thread")).toBe(false);
    expect(h.after.sent).toEqual(["summarize", "summarized"]);
  });

  it("holds the thread of an old summary until its page ends, though the summary was given up before", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    await owner.summarize("thread");
    h.pages.add("thread");
    // The old core ends: the compaction gives up and its end is never answered.
    h.before.hold("summarized")(lost);
    await expect(owner.summarized("thread")).rejects.toThrow(unknown);
    h.replace();

    expect(owner.held("thread")).toBe(true);
    await expect(
      owner.receive({
        thread: "thread",
        identity: "3".repeat(64),
        key: "3".repeat(64),
        binding: "b".repeat(64),
        mentions: [],
      }),
    ).resolves.toEqual({ kind: "refused", code: "FAROL_PROVIDER_BUSY" });
    await expect(owner.summarize("thread")).resolves.toEqual({
      kind: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
    expect(h.after.sent).toEqual([]);

    h.pages.delete("thread");
    expect(owner.held("thread")).toBe(false);
    await started(owner, "thread");
    expect(h.after.sent).toEqual(["receive", "admit", "begin", "start"]);
  });

  it("names an old page that still runs for its task's Cancel", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "turn");
    h.pages.add("summary");
    h.replace();
    expect(h.turns.turn("turn")).toBe("left");
    expect(h.turns.turn("summary")).toBe("left");
    await owner.settle(old, completed).catch(() => undefined);
    h.pages.clear();
    expect(h.turns.turn("turn")).toBe("none");
    expect(h.turns.turn("summary")).toBe("none");
  });

  it("passes by what a page showed before the replacement", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    await started(owner, "open");
    const ended = await started(owner, "ended");
    await owner.settle(ended, completed);
    const [open, over, other] = ["open", "ended", "other"].map(h.turns.mark);
    h.replace();
    expect(h.turns.mark("open")).not.toBe(open);
    expect(h.turns.mark("ended")).not.toBe(over);
    // No turn ran there: what its page showed stands.
    expect(h.turns.mark("other")).toBe(other);
  });

  it("passes by what an old page shows after the replacement", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const old = await started(owner, "thread");
    h.replace();
    const shown = h.turns.mark("thread");
    expect(h.turns.mark("thread")).not.toBe(shown);
    await owner.settle(old, completed).catch(() => undefined);
    // The page ended: what the thread shows next counts again.
    const next = h.turns.mark("thread");
    expect(next).not.toBe(shown);
    expect(h.turns.mark("thread")).toBe(next);
  });

  it("lets an old page press Send no more", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const turn = await admitted(owner);
    await owner.claim(turn);
    const start = await owner.start(turn);
    if (start.kind !== "started") throw new Error("FIXTURE_NOT_STARTED");
    expect(start.sends!.open!()).toBe(true);
    h.replace();
    expect(start.sends!.open!()).toBe(false);
    await expect(start.sends!.ask()).resolves.toEqual({ kind: "lost" });
    expect(h.before.sent).not.toContain("grant");
  });

  it("answers Quit for the turns of the new core only", async () => {
    const h = twoCores();
    const owner = h.turns.owner();
    const ended = await started(owner, "ended");
    await started(owner, "open");
    h.before.hold("settle")(lost);
    await owner.settle(ended, completed).catch(() => undefined);
    h.replace();
    const now = await started(owner, "new");
    await owner.settle(now, completed);
    // The page of `open` still runs; no core can answer its end.
    await expect(h.turns.close()).resolves.toEqual({
      tasks: new Set(["new"]),
      unconfirmed: false,
    });
    expect(h.before.sent).not.toContain("drain");
    expect(h.after.sent.filter((method) => method === "drain")).toHaveLength(1);
  });

  it("ends a Quit that waited for a turn of the old core", async () => {
    const h = twoCores();
    await started(h.turns.owner());
    const ended = vi.fn();
    void h.turns.close().then(ended);
    await flush();
    expect(ended).not.toHaveBeenCalled();
    h.replace();
    await flush();
    expect(ended).toHaveBeenCalledExactlyOnceWith({
      tasks: new Set(),
      unconfirmed: false,
    });
  });

  it("connects nothing before the runtime took its owner", async () => {
    const h = twoCores();
    h.replace();
    expect(h.connect).not.toHaveBeenCalled();
    await started(h.turns.owner());
    expect(h.connect).toHaveBeenCalledOnce();
    expect(h.after.sent).not.toEqual([]);
  });

  it("serves a running host at the same address and token", async () => {
    const h = twoCores();
    let release!: () => void;
    const oldPage = new Promise<void>((resolve) => (release = resolve));
    const surface = (thread: string): RouteBConversationSurface => ({
      runReadonlyTask: async (_prompt, _attachments, observer) => {
        if (thread === "old") await oldPage;
        await observer.onTextDelta?.({
          sequence: 1,
          delta: thread,
          text: thread,
          observedCharacters: thread.length,
        });
        return {
          state: "completed",
          outputText: thread,
        } as Awaited<ReturnType<RouteBConversationSurface["runReadonlyTask"]>>;
      },
    });
    const runtime = await startRouteBRuntime({
      owner: h.turns.owner(),
      ready: () => true,
      compaction: {
        compact: async () => {
          throw new Error("FIXTURE_NOT_ASKED");
        },
      },
      surfaces: {
        admit: async (thread) => ({
          ok: true,
          open: async () => ({ ok: true, surface: surface(thread) }),
          release: () => undefined,
        }),
      },
    });
    const { baseUrl, token } = runtime.endpoint;
    const post = async (thread: string) => {
      const response = await fetch(`${baseUrl}/responses`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${token}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({
          model: "chatgpt",
          stream: true,
          store: false,
          input: [
            {
              type: "message",
              role: "user",
              content: [{ type: "input_text", text: "go" }],
            },
          ],
          tools: [],
          client_metadata: {
            session_id: thread,
            thread_id: thread,
            turn_id: `turn-${thread}`,
            root_turn_id: `turn-${thread}`,
          },
        }),
      });
      return response.text();
    };
    try {
      const old = post("old");
      await vi.waitFor(() => expect(h.before.sent).toContain("start"));
      h.replace();
      await expect(old).resolves.toContain(unknown);
      expect(runtime.owns("old")).toBe(true);

      const answer = post("new");
      release();
      await expect(answer).resolves.toContain("event: response.completed");
      await vi.waitFor(() => expect(runtime.owns("old")).toBe(false));
      // Only the new turn's own calls reached the new core.
      expect(h.after.sent.filter((method) => method === "settle")).toHaveLength(
        1,
      );
      expect(h.before.sent).not.toContain("settle");
    } finally {
      release();
      await runtime.close();
    }
  });
});
