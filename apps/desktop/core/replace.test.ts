import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EngineState } from "../../../src/pkg/ipc/runtime";
import { StartAbandoned } from "../bridge/abandon";
import { BridgeError } from "../bridge/client";
import { createCell } from "../host/cell";
import { createSequence } from "../host/sequence";
import { createReplacement, type Engine } from "./replace";

// The order of a restart over the real policy and the real startup sequence.
// The engines and the owners behind the steps are fakes that write down what
// they were asked; tests/contract/engine-restart.test.ts runs real engines.

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

const STEPS = [
  "forget",
  "discard",
  "start",
  "put",
  "settings",
  "facts",
  "records",
  "tasks",
  "context",
  "folders",
] as const;
type Step = (typeof STEPS)[number];
/** Those with a new engine that has to be closed again. */
const WITH_ENGINE = STEPS.slice(3);

const EXIT = { exitCode: null, signal: "SIGKILL", forced: false } as const;
const died = () => new BridgeError("unknown", "backend_unavailable");

type Core = Engine & Readonly<{ id: number }>;
type Made = {
  /** Whether the exit is seen where a close ends it. */
  seen: boolean;
  lose: () => void;
  end: (seen?: boolean) => void;
  core: Core;
};

function build() {
  const log: string[] = [];
  const engines: Made[] = [];
  const flags = { quitting: false, updating: false, lease: false, busy: false };
  // The steps after which the engine is not known to hold the facts.
  const untold = new Set<Step>();
  // What happens inside a step, once.
  const during = new Map<Step, () => void>();
  let exited: () => void = () => undefined;
  // A start that goes on until it is told what came of it.
  let slow: Promise<unknown> | null = null;

  function engine(): Made {
    const id = engines.length + 1;
    const lost: (() => void)[] = [];
    const ended: Parameters<Engine["onEnded"]>[0][] = [];
    let over = false;
    const made: Made = {
      seen: true,
      lose: () => lost.forEach((listener) => listener()),
      end: (seen = true) => {
        over = true;
        const terminal = seen ? EXIT : "unobserved";
        ended.forEach((listener) => listener({ terminal }));
      },
      core: {
        id,
        onLost: (listener) => lost.push(listener),
        onEnded: (listener) => ended.push(listener),
        discard: async () => {
          step("discard", id);
          if (!over) made.end(made.seen);
        },
      },
    };
    engines.push(made);
    return made;
  }

  function step(name: Step, id?: number): void {
    log.push(id === undefined ? name : `${name}:${id}`);
    const act = during.get(name);
    during.delete(name);
    act?.();
  }

  const sequence = createSequence(() => flags.quitting);
  const cell = createCell<EngineState>("running");
  const restarts = createCell(0);
  const changed = vi.fn();
  const replacement = createReplacement<Core>({
    conditions: {
      now: () => Date.now(),
      quitting: () => flags.quitting,
      updating: () => flags.updating,
      leaseHeld: () => flags.lease,
    },
    sequence,
    state: {
      ...cell,
      set: (next) => {
        log.push(`state:${next}`);
        cell.set(next);
      },
    },
    restarts,
    changed,
    after: (ms, run) => void setTimeout(run, ms),
    steps: {
      withdraw: (old) => void log.push(`withdraw:${old.id}`),
      pending: () => flags.busy,
      forget: (old) => step("forget", old.id),
      start: async (spawning, onExited) => {
        exited = onExited;
        step("start");
        spawning();
        if (slow) return (await slow) as null;
        return engine().core;
      },
      put: async (next) => step("put", next.id),
      settings: async () => step("settings"),
      facts: async () => {
        step("facts");
        return !untold.has("facts");
      },
      records: async () => step("records"),
      tasks: async () => step("tasks"),
      context: async () => {
        step("context");
        return !untold.has("context");
      },
      folders: async () => {
        step("folders");
        return true;
      },
      resume: (settled) => void log.push(`resume:${settled}`),
    },
  });
  return {
    replacement,
    sequence,
    untold,
    slowly: (start: Promise<unknown> | null) => void (slow = start),
    engine,
    log,
    engines,
    flags,
    during,
    changed,
    state: cell.get,
    restarts: restarts.get,
    exited: () => exited(),
    /** Lets time pass, and gives what was written down in it. */
    after: async (ms: number) => {
      const from = log.length;
      await vi.advanceTimersByTimeAsync(ms);
      return log.slice(from);
    },
    starts: () => log.filter((entry) => entry === "start").length,
    /** The first engine, over a startup that finished. */
    up: () => {
      const first = engine();
      replacement.follow(first.core);
      replacement.startupFinished();
      return first;
    },
  };
}

const whole = (old: number, next: number) => [
  `forget:${old}`,
  `discard:${old}`,
  "start",
  `put:${next}`,
  "settings",
  "facts",
  "records",
  "tasks",
  "context",
  "folders",
  "state:restarted",
  "resume:true",
];

describe("the restart of a lost engine", () => {
  it("does everything once, in this order", async () => {
    const h = build();
    const first = h.up();
    first.lose();
    // Admission is closed by the state, before anything else.
    expect(h.log).toEqual(["state:restarting", "withdraw:1"]);
    first.end();
    await h.after(0);
    expect(h.log).toEqual(["state:restarting", "withdraw:1", ...whole(1, 2)]);
    expect(h.restarts()).toBe(1);
    expect(h.sequence.confirmed()).toBe(true);
    // The window is told each time, and for a while that the engine is back.
    expect(h.changed).toHaveBeenCalledTimes(2);
    expect(await h.after(10_000)).toEqual(["state:running"]);
    expect(h.changed).toHaveBeenCalledTimes(3);
  });

  it("does nothing in a run that loses no engine", async () => {
    const h = build();
    const first = h.up();
    expect(vi.getTimerCount()).toBe(0);
    // A Quit closes it, which is no loss.
    h.flags.quitting = true;
    first.lose();
    first.end();
    await h.after(60_000);
    expect(h.log).toEqual([]);
    expect(h.changed).not.toHaveBeenCalled();
  });

  // So no press of the button ends an engine whose tasks still run, and nothing
  // has to be asked of them before a lost one is started again.
  it("starts nothing for the owner while an engine runs", async () => {
    const h = build();
    h.up();
    h.replacement.retry();
    expect(await h.after(600_000)).toEqual([]);
    expect(h.state()).toBe("running");
  });

  it("starts nothing before the end of the old one was seen", async () => {
    const h = build();
    const first = h.up();
    first.lose();
    expect(await h.after(600_000)).toEqual([]);
    first.end(false);
    expect(h.state()).toBe("stopped");
    expect(await h.after(600_000)).toEqual([]);
    // Nor for the owner: the old process may still write.
    h.replacement.retry();
    expect(await h.after(600_000)).toEqual([]);
    first.end();
    expect(h.state()).toBe("restarting");
    expect(await h.after(0)).toEqual(whole(1, 2));
  });

  it("waits for work that is still open, and not without an end", async () => {
    const h = build();
    const first = h.up();
    h.flags.busy = true;
    first.lose();
    first.end();
    expect(await h.after(20_000)).toEqual([]);
    h.flags.busy = false;
    expect(await h.after(100)).toEqual(whole(1, 2));

    h.flags.busy = true;
    h.engines[1]!.lose();
    h.engines[1]!.end();
    expect(await h.after(40_000)).toEqual(["state:stopped"]);
    // The owner's button is one more start.
    h.flags.busy = false;
    h.replacement.retry();
    expect(h.state()).toBe("restarting");
    expect(await h.after(0)).toEqual(whole(2, 3));
  });

  it("restarts with a window that cannot be told", async () => {
    const h = build();
    const first = h.up();
    h.changed.mockImplementation(() => {
      throw new Error("Object has been destroyed");
    });
    first.lose();
    first.end();
    await h.after(0);
    expect(h.state()).toBe("restarted");
  });
});

it.each(["facts", "context"] as const)(
  "counts an engine that does not hold the facts after %s as a failed one",
  async (step) => {
    const h = build();
    const first = h.up();
    h.untold.add(step);
    first.lose();
    first.end();
    await h.after(0);
    expect(h.log).toContain("discard:2");
    expect(h.log).not.toContain("state:restarted");
    h.untold.clear();
    await h.after(600_000);
    expect(h.log).toContain("state:restarted");
  },
);

describe("a loss at another time", () => {
  it("is only noted until startup has finished", async () => {
    const h = build();
    const first = h.engine();
    h.replacement.follow(first.core);
    first.lose();
    first.end();
    // A startup that fails over it never says that it finished.
    expect(await h.after(60_000)).toEqual([]);
    expect(h.state()).toBe("restarting");
    h.replacement.startupFinished();
    expect(await h.after(0)).toEqual(whole(1, 2));
  });

  it("follows another one, each with its own wait", async () => {
    const h = build();
    const first = h.up();
    first.lose();
    first.end();
    await h.after(0);
    h.engines[1]!.lose();
    h.engines[1]!.end();
    expect(await h.after(1_999)).toEqual([]);
    expect(await h.after(1)).toEqual(whole(2, 3));
    expect(h.restarts()).toBe(2);
    // The word of the first restart does not end that of the second.
    expect(await h.after(8_000)).toEqual([]);
    expect(await h.after(2_000)).toEqual(["state:running"]);
  });

  it.each(WITH_ENGINE)("costs one attempt during %s", async (name) => {
    const h = build();
    const first = h.up();
    h.during.set(name, () => {
      h.engines[1]!.lose();
      h.engines[1]!.end();
    });
    first.lose();
    first.end();
    expect(await h.after(0)).toEqual([
      ...whole(1, 2).slice(0, STEPS.indexOf(name) + 1),
      "withdraw:2",
      "discard:2",
    ]);
    expect(h.state()).toBe("restarting");
    expect(h.restarts()).toBe(0);
    expect(await h.after(2_000)).toEqual(whole(2, 3));
  });
});

describe("a step that fails", () => {
  it.each(WITH_ENGINE)(
    "closes the new engine after %s and tries again",
    async (name) => {
      const h = build();
      const first = h.up();
      h.during.set(name, () => {
        throw new Error("STEP_FAILED");
      });
      first.lose();
      first.end();
      expect(await h.after(0)).toEqual([
        ...whole(1, 2).slice(0, STEPS.indexOf(name) + 1),
        "discard:2",
      ]);
      expect(h.restarts()).toBe(0);
      expect(await h.after(1_999)).toEqual([]);
      expect(await h.after(1)).toEqual(whole(2, 3));
    },
  );

  it.each(["forget", "discard", "start"] as const)(
    "stops for the owner where %s is refused",
    async (name) => {
      const h = build();
      const first = h.up();
      h.during.set(name, () => {
        throw new Error("REFUSED");
      });
      first.lose();
      first.end();
      expect(await h.after(600_000)).toEqual([
        ...whole(1, 2).slice(0, STEPS.indexOf(name) + 1),
        "state:stopped",
      ]);
      expect(h.engines).toHaveLength(1);
      h.replacement.retry();
      expect(await h.after(0)).toEqual(whole(1, 2));
    },
  );

  it("starts again after a child that died in its start", async () => {
    const h = build();
    const first = h.up();
    h.during.set("start", () => {
      throw died();
    });
    first.lose();
    first.end();
    expect(await h.after(1_999)).toEqual(["forget:1", "discard:1", "start"]);
    expect(await h.after(1)).toEqual(whole(1, 2));
  });

  it("waits for the end of a child that was given up on in its start", async () => {
    const h = build();
    const first = h.up();
    h.during.set("start", () => {
      throw new BridgeError("unknown", "backend_terminal_unobserved");
    });
    first.lose();
    first.end();
    await h.after(600_000);
    expect(h.state()).toBe("stopped");
    expect(h.starts()).toBe(1);
    // Quit does not confirm over it.
    expect(h.sequence.confirmed()).toBe(false);
    h.exited();
    expect(h.state()).toBe("restarting");
    expect((await h.after(2_000)).at(-1)).toBe("resume:true");
    expect(h.sequence.confirmed()).toBe(true);
  });

  it("goes on where the end of a new engine was seen after all in a step", async () => {
    const h = build();
    const first = h.up();
    h.during.set("records", () => {
      const next = h.engines[1]!;
      next.lose();
      next.end(false);
      next.end();
      throw new Error("STEP_FAILED");
    });
    first.lose();
    first.end();
    expect((await h.after(10_000)).at(-1)).toBe("resume:true");
    expect(h.state()).toBe("restarted");
    expect(h.starts()).toBe(2);
    expect(h.sequence.confirmed()).toBe(true);
  });

  it("starts nothing beside a new engine whose end was not seen", async () => {
    const h = build();
    const first = h.up();
    h.during.set("records", () => {
      h.engines[1]!.seen = false;
      throw new Error("STEP_FAILED");
    });
    first.lose();
    first.end();
    await h.after(600_000);
    h.replacement.retry();
    await h.after(600_000);
    expect(h.state()).toBe("stopped");
    expect(h.starts()).toBe(1);
    expect(h.sequence.confirmed()).toBe(false);
  });

  it("gives up after three starts, until the owner asks", async () => {
    const h = build();
    const first = h.up();
    const fail = () => {
      h.during.set("start", fail);
      throw died();
    };
    h.during.set("start", fail);
    first.lose();
    first.end();
    await h.after(60_000);
    expect(h.starts()).toBe(3);
    expect(h.state()).toBe("stopped");
    h.during.clear();
    h.replacement.retry();
    // Once: a second press while it starts is none.
    h.replacement.retry();
    await h.after(0);
    expect(h.starts()).toBe(4);
    expect(h.state()).toBe("restarted");
  });
});

// The client gives an engine that still reads its time again, so the start only
// takes long; see bridge/reading.ts.
it("counts a successor that reads for long as one start and no failure", async () => {
  const h = build();
  const first = h.up();
  let settle!: (value: unknown) => void;
  h.slowly(new Promise((resolve) => (settle = resolve)));
  first.lose();
  first.end();
  await h.after(5 * 60_000);
  expect(h.state()).toBe("restarting");
  const next = h.engine();
  settle(next.core);
  await h.after(0);
  expect(h.state()).toBe("restarted");
  expect(h.starts()).toBe(1);
  expect(h.restarts()).toBe(1);
  // The next loss waits as after one start.
  h.slowly(null);
  next.lose();
  next.end();
  await h.after(1_999);
  expect(h.starts()).toBe(1);
  await h.after(1);
  expect(h.state()).toBe("restarted");
  expect(h.starts()).toBe(2);
});

describe("Quit and an update", () => {
  // Nothing can come during `forget`, which does not wait.
  it.each(STEPS.slice(1))(
    "end it at %s, with one engine at most",
    async (name) => {
      const h = build();
      const first = h.up();
      h.during.set(name, () => {
        h.flags.quitting = true;
      });
      first.lose();
      first.end();
      expect(await h.after(600_000)).toEqual(
        whole(1, 2).slice(0, STEPS.indexOf(name) + 1),
      );
      expect(h.starts()).toBeLessThanOrEqual(1);
      expect(h.restarts()).toBe(0);
      // Quit waits for the step in flight, and closes what is in the cell.
      expect(h.sequence.running()).toBe(false);
      expect(h.sequence.confirmed()).toBe(true);
    },
  );

  it.each([
    ["with nothing left", null, true],
    ["with something that may be left", new StartAbandoned(false), false],
  ])("end a start that was given up %s", async (_name, failure, confirmed) => {
    const h = build();
    const first = h.up();
    let settle!: (value: unknown) => void;
    h.slowly(new Promise((resolve) => (settle = resolve)));
    first.lose();
    first.end();
    expect((await h.after(60_000)).at(-1)).toBe("start");
    h.flags.quitting = true;
    settle(failure && Promise.reject(failure));
    // Nothing is put in the cell, and no time passes.
    expect(await h.after(0)).toEqual([]);
    expect(h.sequence.running()).toBe(false);
    expect(h.sequence.confirmed()).toBe(confirmed);
    expect(await h.after(600_000)).toEqual([]);
    expect(h.starts()).toBe(1);
  });

  it("puts an engine in the cell that came up under a Quit", async () => {
    const h = build();
    const first = h.up();
    h.during.set("start", () => {
      // After the spawn was allowed.
      queueMicrotask(() => {
        h.flags.quitting = true;
      });
    });
    first.lose();
    first.end();
    expect((await h.after(600_000)).slice(2)).toEqual(["start", "put:2"]);
  });

  it("end the wait for open work and the wait between two starts", async () => {
    const open = build();
    const first = open.up();
    open.flags.busy = true;
    first.lose();
    first.end();
    await open.after(1_000);
    open.flags.quitting = true;
    expect(await open.after(600_000)).toEqual([]);
    expect(open.sequence.confirmed()).toBe(true);

    const between = build();
    const other = between.up();
    between.during.set("start", () => {
      throw died();
    });
    other.lose();
    other.end();
    await between.after(1_000);
    between.flags.quitting = true;
    await between.after(600_000);
    expect(between.starts()).toBe(1);
  });

  it.each(["updating", "lease"] as const)(
    "keep a restart waiting while %s holds the app",
    async (flag) => {
      const h = build();
      const first = h.up();
      h.flags[flag] = true;
      first.lose();
      first.end();
      expect(await h.after(5_000)).toEqual([]);
      h.flags[flag] = false;
      // One that comes as late as the spawn gives the start back.
      h.during.set("start", () => {
        h.flags[flag] = true;
      });
      expect(await h.after(5_000)).toEqual(["forget:1", "discard:1", "start"]);
      expect(h.engines).toHaveLength(1);
      h.flags[flag] = false;
      expect((await h.after(1_000)).at(-1)).toBe("resume:true");
      expect(h.state()).toBe("restarted");
    },
  );
});
