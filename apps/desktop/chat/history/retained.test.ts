import { describe, expect, it, vi } from "vitest";
import type { RetainedAnswer } from "../../engine/bridge/chat/retained.ts";
import type { ChatTaskFinish } from "../../engine/bridge/wire.ts";
import { createRetainedConversation, type RetainedBridge } from "./retained.ts";

// The desktop's side over a scripted Go: what is shown after each answer and
// what Quit are told. The record's rules are Go's.

const address = "https://chatgpt.com/c/12345678-abcd";
const failed = "CHATGPT_CONVERSATION_STATE_FAILED";
const operationId = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const done = (
  view: "new" | "retained" | "unavailable",
  extra: object = {},
): RetainedAnswer => ({
  status: "done",
  value: {
    view,
    continuity: view === "new" ? "not_observed" : view,
    ...extra,
  },
});
const unknown: RetainedAnswer = { status: "unknown", code: failed };
const refused: RetainedAnswer = { status: "refused", code: failed };

type Finish = (keep: boolean) => Promise<RetainedAnswer | null>;
// The command that finishes the task, as each scene scripts it.
const finishing = new WeakMap<object, Finish>();
const retain = (
  owner: ReturnType<typeof createRetainedConversation>,
  outcome: ChatTaskFinish["state"] = "completed",
) => owner.retain(outcome, finishing.get(owner) ?? (async () => refused));

function saved(script: Partial<RetainedBridge> & { retain?: Finish } = {}) {
  const go = {
    recover: vi.fn(script.recover ?? (async () => done("new"))),
    retain: vi.fn<Finish>(script.retain ?? (async () => done("retained"))),
    remove: vi.fn(script.remove ?? (async () => done("new"))),
  };
  const owner = createRetainedConversation(() => go);
  finishing.set(owner, go.retain);
  return { go, owner };
}

const shown = (owner: ReturnType<typeof createRetainedConversation>) => [
  owner.view(),
  owner.continuity(),
  owner.refusal(),
];
const nothing = ["unavailable", "unavailable", failed];

describe("a conversation that the start could not restore", () => {
  it.each([
    ["refused", refused, 1],
    ["unknown", unknown, 1],
    ["new", done("new"), 0],
    ["set aside", done("new", { setAside: true }), 0],
  ] as const)("is said where the answer is %s", async (_, answer, times) => {
    const unread = vi.fn();
    const go = { recover: async () => answer, remove: async () => refused };
    const owner = createRetainedConversation(() => go, undefined, unread);
    expect(await owner.recover(null)).toBeNull();
    expect(unread).toHaveBeenCalledTimes(times);
    // Only the start opens a page without it.
    await owner.remove();
    await owner.reopen(null, () => undefined);
    expect(unread).toHaveBeenCalledTimes(times);
  });

  it("is not said where there was no engine to ask", async () => {
    const unread = vi.fn();
    const owner = createRetainedConversation(() => null, undefined, unread);
    expect(await owner.recover(null)).toBeNull();
    expect(owner.view()).toBe("unavailable");
    expect(unread).not.toHaveBeenCalled();
  });
});

describe("a record that Go set aside", () => {
  // One engine, whose recover answers as the scene sets it.
  function setAside(first: RetainedAnswer = done("new", { setAside: true })) {
    let answer: Promise<RetainedAnswer> = Promise.resolve(first);
    const go = {
      recover: vi.fn(() => answer),
      remove: vi.fn(async () => unknown),
    };
    let engine: typeof go = go;
    const raised = vi.fn();
    const owner = createRetainedConversation(() => engine, raised);
    return {
      go,
      owner,
      raised,
      answers: (next: Promise<RetainedAnswer>) => (answer = next),
      replace: () => (engine = { ...go }),
    };
  }

  it("is told only once the window has it", async () => {
    const h = setAside();
    await h.owner.recover(null);
    expect(h.raised).toHaveBeenCalledTimes(1);
    // Nothing keeps it as told before the window read it.
    expect(h.go.recover).toHaveBeenCalledTimes(1);
    expect(shown(h.owner)).toEqual(["new", "not_observed", null]);
    await h.owner.told();
    await h.owner.told();
    expect(h.go.recover).toHaveBeenCalledTimes(2);
  });

  it("is asked again after a refusal", async () => {
    const h = setAside();
    await h.owner.recover(null);
    h.answers(Promise.resolve(refused));
    await h.owner.told();
    h.answers(Promise.resolve(done("new", { setAside: true })));
    await h.owner.told();
    await h.owner.told();
    expect(h.go.recover).toHaveBeenCalledTimes(3);
    // The telling shows nothing and leaves nothing unconfirmed.
    expect(shown(h.owner)).toEqual(["new", "not_observed", null]);
    expect(await h.owner.saved()).toBe(true);
  });

  it("is never asked again after an unknown acknowledgement", async () => {
    const h = setAside();
    await h.owner.recover(null);
    h.answers(Promise.resolve(unknown));
    await h.owner.told();
    await h.owner.told();
    expect(h.go.recover).toHaveBeenCalledTimes(2);
    expect(shown(h.owner)).toEqual(["new", "not_observed", null]);
    expect(await h.owner.saved()).toBe(true);
  });

  it("is told to no engine but the one that said it", async () => {
    const h = setAside();
    await h.owner.recover(null);
    h.replace();
    await h.owner.told();
    expect(h.go.recover).toHaveBeenCalledTimes(1);
  });

  it("is said again for a replaced engine, after its view is kept", async () => {
    const h = setAside();
    await h.owner.recover(null);
    await h.owner.told();
    await h.owner.reopen(null, () => undefined);
    expect(h.raised).toHaveBeenCalledTimes(2);
    let release = (_: RetainedAnswer) => {};
    h.answers(new Promise<RetainedAnswer>((resolve) => (release = resolve)));
    const telling = h.owner.told();
    await h.owner.remove();
    release(done("new", { setAside: true }));
    await telling;
    expect(shown(h.owner)).toEqual(nothing);
    h.answers(Promise.resolve(done("new")));
    await h.owner.told();
    expect(h.raised).toHaveBeenCalledTimes(2);
  });

  it("is waited for by Quit, which sends none after it closed", async () => {
    const h = setAside();
    await h.owner.recover(null);
    let release = (_: RetainedAnswer) => {};
    h.answers(new Promise<RetainedAnswer>((resolve) => (release = resolve)));
    const telling = h.owner.told();
    let sealed = false;
    const seal = h.owner
      .seal(Date.now() + 60_000, Promise.resolve())
      .then(() => (sealed = true));
    await new Promise((resolve) => setImmediate(resolve));
    expect(sealed).toBe(false);
    release(done("new"));
    await Promise.all([telling, seal]);
    await h.owner.told();
    expect(h.go.recover).toHaveBeenCalledTimes(2);
  });
});

describe("what is shown", () => {
  it("is nothing before Go answered", () => {
    expect(shown(saved().owner)).toEqual(nothing);
  });

  it("is what Go last answered, without asking again", async () => {
    const { go, owner } = saved({
      recover: async () => done("retained", { address }),
    });
    await expect(owner.recover(null)).resolves.toBe(address);
    expect(shown(owner)).toEqual(["retained", "retained", null]);
    expect(shown(owner)).toEqual(["retained", "retained", null]);
    expect(go.recover.mock.calls).toEqual([[null]]);
  });

  it("opens home where no address was answered", async () => {
    const { owner } = saved();
    await expect(owner.recover("http://127.0.0.1:1")).resolves.toBeNull();
    expect(shown(owner)).toEqual(["new", "not_observed", null]);
  });

  it.each([refused, unknown])(
    "is nothing after a start answered %o",
    async (answer) => {
      const { owner } = saved({ recover: async () => answer });
      await expect(owner.recover(null)).resolves.toBeNull();
      expect(shown(owner)).toEqual(nothing);
      // The start may have saved a record: an unknown answer is not clean.
      expect(await owner.saved()).toBe(answer.status === "refused");
    },
  );

  it("changes only when Go answers a change", async () => {
    let answer!: (value: RetainedAnswer) => void;
    const { owner } = saved({
      retain: () => new Promise((resolve) => (answer = resolve)),
    });
    await owner.recover(null);
    const under = retain(owner);
    expect(owner.view()).toBe("new");
    answer(done("retained"));
    await expect(under).resolves.toBe("retained");
    expect(owner.view()).toBe("retained");
  });

  // Its page was gone: that is this task's answer, not what lasts.
  it("returns a task's own answer and keeps the view's", async () => {
    const { owner } = saved({
      retain: async () => done("retained", { continuity: "unavailable" }),
    });
    await expect(retain(owner)).resolves.toBe("unavailable");
    expect(shown(owner)).toEqual(["retained", "retained", null]);
  });
});

describe("a change that was not done", () => {
  it.each([refused, unknown])(
    "leaves nothing known after a record answered %o",
    async (answer) => {
      const { go, owner } = saved({ retain: async () => answer });
      await owner.recover(null);
      await expect(retain(owner)).resolves.toBe("unavailable");
      expect(shown(owner)).toEqual(nothing);
      expect(go.retain).toHaveBeenCalledTimes(1);
      expect(await owner.saved()).toBe(answer.status === "refused");
    },
  );

  it.each([
    ["the operation it dismissed", operationId, operationId],
    ["no operation", undefined, null],
  ])("answers a proven reset with %s", async (_name, named, dismissed) => {
    const { owner } = saved({
      remove: async () => ({
        status: "done",
        value: {
          view: "new",
          continuity: "not_observed",
          ...(named === undefined ? {} : { dismissed: named }),
        },
      }),
    });
    await owner.recover(null);
    await expect(owner.remove()).resolves.toEqual({ dismissed });
  });

  it.each([
    "CHATGPT_TASK_IN_PROGRESS",
    "CHATGPT_TASK_PREVIEW_PENDING",
    "CHATGPT_TASK_REQUIRES_REVIEW",
  ] as const)("passes through only a proven refusal of %s", async (code) => {
    for (const status of ["refused", "unknown"] as const) {
      const { owner, go } = saved({
        recover: async () => done("retained"),
        remove: async () => ({ status, code }),
      });
      await owner.recover(null);
      expect(await owner.remove()).toBe(status === "refused" ? code : null);
      expect(owner.view()).toBe(
        status === "refused" ? "retained" : "unavailable",
      );
      if (status === "unknown") expect(await owner.remove()).toBeNull();
      expect(go.remove).toHaveBeenCalledOnce();
    }
  });

  it("keeps the view after a reset that removed nothing", async () => {
    const { owner } = saved({
      recover: async () => done("retained"),
      remove: async () => refused,
    });
    await owner.recover(null);
    await expect(owner.remove()).resolves.toBeNull();
    expect(owner.view()).toBe("retained");
    expect(await owner.saved()).toBe(true);
  });

  it("waits for every call it sends, whenever it is made", async () => {
    for (let tick = 0; tick < 16; tick += 1) {
      let answer!: (value: RetainedAnswer) => void;
      let sent = false;
      const { owner } = saved({
        retain: () => new Promise((resolve) => (answer = resolve)),
        remove: () => {
          sent = true;
          return new Promise(() => undefined);
        },
      });
      void retain(owner);
      const closed = vi.fn();
      void owner
        .seal(Date.now() + 40, Promise.resolve())
        .then(closed, () => undefined);
      await new Promise((resolve) => setTimeout(resolve, 0));
      answer(done("retained"));
      for (let passed = 0; passed < tick; passed += 1) await null;
      void owner.remove();
      await new Promise((resolve) => setTimeout(resolve, 0));
      if (sent) expect(closed, `tick ${tick}`).not.toHaveBeenCalled();
    }
  });

  it("leaves nothing known after a reset that is not proven", async () => {
    const { owner } = saved({
      recover: async () => done("retained"),
      remove: async () => {
        throw new Error("anything");
      },
    });
    await owner.recover(null);
    await expect(owner.remove()).resolves.toBeNull();
    expect(shown(owner)).toEqual(nothing);
    expect(await owner.saved()).toBe(false);
    await expect(
      owner.seal(Date.now() + 1_000, Promise.resolve()),
    ).rejects.toThrow(failed);
  });

  it("is refused without a core, which is not unconfirmed", async () => {
    const owner = createRetainedConversation(() => null);
    await expect(owner.recover(null)).resolves.toBeNull();
    await expect(retain(owner)).resolves.toBe("unavailable");
    await expect(owner.remove()).resolves.toBeNull();
    expect(await owner.saved()).toBe(true);
  });
});

describe("a task that ended after the seal", () => {
  it("leaves saves on Quit unconfirmed: its record was not sent", async () => {
    const { go, owner } = saved();
    await owner.seal(Date.now() + 1_000, Promise.resolve());
    await expect(retain(owner)).resolves.toBe("unavailable");
    // The task still ends; only its conversation is left as it is.
    expect(go.retain).toHaveBeenCalledExactlyOnceWith(false);
    expect(await owner.saved()).toBe(false);
    await expect(
      owner.seal(Date.now() + 1_000, Promise.resolve()),
    ).rejects.toThrow(failed);
  });
});

describe("a task that sent nothing", () => {
  it.each(["not_authenticated", "failed_before_submit"] as const)(
    "changes nothing shown and owes nothing after %s",
    async (outcome) => {
      for (const answer of [refused, unknown, done("unavailable")]) {
        const { go, owner } = saved({
          recover: async () => done("retained"),
          retain: async () => answer,
        });
        await owner.recover(null);
        await expect(retain(owner, outcome)).resolves.toBe(
          answer.status === "done" ? "unavailable" : "retained",
        );
        expect(shown(owner)).toEqual(["retained", "retained", null]);
        expect(go.retain).toHaveBeenCalledTimes(1);
        expect(await owner.saved()).toBe(true);
      }
    },
  );

  it("is not waited for by Quit, which its refusal does not fail", async () => {
    const { owner } = saved({
      retain: (keep) => (keep ? new Promise(() => {}) : Promise.resolve(null)),
    });
    void retain(owner, "failed_before_submit");
    await owner.seal(Date.now() + 1_000, Promise.resolve());
    await retain(owner, "failed_before_submit");
    expect(await owner.saved()).toBe(true);
  });
});

describe("an unknown change", () => {
  it("is final: no further change leaves", async () => {
    const { go, owner } = saved({
      recover: async () => done("retained"),
      retain: async () => unknown,
    });
    await owner.recover(null);
    await retain(owner);
    await expect(retain(owner)).resolves.toBe("unavailable");
    await expect(owner.remove()).resolves.toBeNull();
    expect(go.retain.mock.calls).toEqual([[true], [false]]);
    expect(go.remove).not.toHaveBeenCalled();
    expect(shown(owner)).toEqual(nothing);
    expect(await owner.saved()).toBe(false);
  });

  it("is what an answer without the conversation leaves", async () => {
    const { owner } = saved({ retain: async () => null });
    await owner.recover(null);
    await expect(retain(owner)).resolves.toBe("unavailable");
    expect(await owner.saved()).toBe(false);
  });

  it("is not replaced by an answer that comes after it", async () => {
    const answers: ((value: RetainedAnswer) => void)[] = [];
    const { owner } = saved({
      retain: () => new Promise((resolve) => answers.push(resolve)),
    });
    await owner.recover(null);
    const first = retain(owner);
    const second = retain(owner);
    answers[1]!(unknown);
    await second;
    answers[0]!(done("retained"));
    await expect(first).resolves.toBe("retained");
    expect(shown(owner)).toEqual(nothing);
  });
});

describe("Quit", () => {
  it("waits for the tasks and then for what they still keep", async () => {
    let end!: () => void;
    let answer!: (value: RetainedAnswer) => void;
    const { go, owner } = saved({
      retain: (keep) =>
        keep
          ? new Promise((resolve) => (answer = resolve))
          : Promise.resolve(null),
    });
    let sealed = false;
    const seal = owner
      .seal(Date.now() + 5_000, new Promise<void>((resolve) => (end = resolve)))
      .then(() => (sealed = true));
    // A task that finishes during the drain still has its record kept.
    const under = retain(owner);
    end();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(sealed).toBe(false);
    answer(done("retained"));
    await seal;
    await expect(under).resolves.toBe("retained");
    await expect(retain(owner)).resolves.toBe("unavailable");
    expect(go.retain.mock.calls).toEqual([[true], [false]]);
  });

  it("does not confirm a record unanswered at the deadline", async () => {
    const { owner } = saved({ retain: () => new Promise(() => {}) });
    void retain(owner);
    await expect(
      owner.seal(Date.now() + 20, Promise.resolve()),
    ).rejects.toThrow(failed);
  });

  it("passes on what failed before it", async () => {
    const { owner } = saved();
    await expect(
      owner.seal(Date.now() + 1_000, Promise.reject(new Error("TASKS"))),
    ).rejects.toThrow("TASKS");
  });
});

describe("after the engine was replaced", () => {
  // Of a recovery that nobody gave up.
  const live = () => undefined;

  it("reads the record again and lets changes leave", async () => {
    const { go, owner } = saved({ retain: async () => unknown });
    await owner.recover(null);
    const mark = owner.mark();
    await retain(owner);
    expect(await owner.saved()).toBe(false);
    go.recover.mockResolvedValueOnce(done("retained"));
    await owner.reopen("http://127.0.0.1:1", live);
    expect(go.recover.mock.calls).toEqual([[null], ["http://127.0.0.1:1"]]);
    expect(shown(owner)).toEqual(["retained", "retained", null]);
    expect(await owner.saved()).toBe(true);
    await owner.remove();
    expect(go.remove).toHaveBeenCalledTimes(1);
    // A preview made beside the old engine is not sent.
    expect(owner.holds(mark)).toBe(false);
  });

  it.each([refused, unknown])(
    "stays unconfirmed where the new one answered %o",
    async (answer) => {
      const { go, owner } = saved({ retain: async () => unknown });
      await retain(owner);
      go.recover.mockResolvedValueOnce(answer);
      await owner.reopen(null, live);
      expect(shown(owner)).toEqual(nothing);
      expect(await owner.saved()).toBe(false);
      expect(await owner.remove()).toBeNull();
      expect(go.remove).not.toHaveBeenCalled();
    },
  );

  // Go reads once for a run: a repeat answers done with what it then knows,
  // which after a failed read is nothing and proves nothing.
  it("stays unconfirmed over a done answer that read no record", async () => {
    const { go, owner } = saved({ retain: async () => unknown });
    await retain(owner);
    go.recover.mockResolvedValueOnce(unknown);
    await owner.reopen(null, live);
    go.recover.mockResolvedValueOnce(
      done("unavailable", { refusal: failed }) as never,
    );
    await owner.reopen(null, live);
    expect(shown(owner)).toEqual(nothing);
    expect(await owner.saved()).toBe(false);
    expect(await owner.remove()).toBeNull();
    expect(go.remove).not.toHaveBeenCalled();
  });

  // A preview's mark is old also where nothing was left unconfirmed.
  it("shows nothing where the new one refused a clean record", async () => {
    const { go, owner } = saved();
    await owner.recover(null);
    const mark = owner.mark();
    go.recover.mockResolvedValueOnce(refused);
    await owner.reopen(null, live);
    expect(shown(owner)).toEqual(nothing);
    expect(owner.holds(mark)).toBe(false);
    expect(await owner.saved()).toBe(true);
  });

  it("asks and keeps nothing once it was given up on", async () => {
    let given = false;
    const current = () => {
      if (given) throw new Error("GIVEN_UP");
    };
    const answers: ((value: RetainedAnswer) => void)[] = [];
    const held = () =>
      new Promise<RetainedAnswer>((resolve) => answers.push(resolve));
    const { go, owner } = saved({ retain: held });
    const late = retain(owner);
    const waiting = owner.reopen(null, current);
    given = true;
    answers[0]!(done("retained"));
    await late;
    await expect(waiting).rejects.toThrow("GIVEN_UP");
    expect(go.recover).not.toHaveBeenCalled();

    given = false;
    const kept = shown(owner);
    go.recover.mockImplementationOnce(held);
    const asked = owner.reopen(null, current);
    await new Promise((resolve) => setTimeout(resolve, 0));
    given = true;
    answers[1]!(unknown);
    await expect(asked).rejects.toThrow("GIVEN_UP");
    expect(shown(owner)).toEqual(kept);
    expect(await owner.saved()).toBe(true);
  });

  it("asks only after the old engine's late answer", async () => {
    let answer!: (value: RetainedAnswer) => void;
    const { go, owner } = saved({
      retain: () => new Promise((resolve) => (answer = resolve)),
    });
    const late = retain(owner);
    const reopened = owner.reopen(null, live);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(go.recover).not.toHaveBeenCalled();
    answer(unknown);
    await expect(late).resolves.toBe("unavailable");
    await reopened;
    expect(shown(owner)).toEqual(["new", "not_observed", null]);
    expect(await owner.saved()).toBe(true);
    expect(go.retain).toHaveBeenCalledTimes(1);
  });
});
