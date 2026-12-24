import { describe, expect, it, vi } from "vitest";
import type { LedgerAnswer } from "../bridge/operation.ts";
import {
  createOperationLedger,
  ledgerFailure,
  type LedgerBridge,
} from "./ledger.ts";
import { recoveredOperations } from "./recover.ts";
import { ledgerBridge } from "../../../tests/support/ledger";

// The desktop's rules over a scripted Go ledger: which answer permits a Send and
// what an update and Quit are told.

const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const unknown = { status: "unknown", code: "X" } as const;
const refused = { status: "refused", code: "X" } as const;
const granted = (value: boolean) =>
  ({ status: "done", value: { granted: value } }) as never;

function ledger(script: Partial<LedgerBridge> = {}) {
  const go = ledgerBridge(script);
  return { go, owner: createOperationLedger(() => go) };
}

describe("the permit to send", () => {
  it.each([
    ["the call that stored the intent", granted(true), "done"],
    ["a repeated intent", granted(false), "unknown"],
    ["a lost answer", unknown, "unknown"],
    ["a refusal", refused, "refused"],
  ])("for %s is %s", async (_name, answer, status) => {
    const { go, owner } = ledger({ intent: async () => answer });
    expect((await owner.permit(id)).status).toBe(status);
    expect(go.intent).toHaveBeenCalledTimes(1);
  });

  it("is not given once Quit began, before or during the call", async () => {
    let answer!: (value: never) => void;
    const { go, owner } = ledger({
      intent: () => new Promise((resolve) => (answer = resolve)),
    });
    const under = owner.permit(id);
    owner.stop();
    answer(granted(true));
    expect(await under).toEqual({
      status: "unknown",
      code: expect.any(String),
    });
    expect((await owner.permit(id)).status).toBe("refused");
    expect((await owner.begin(id, "deep", "Farol")).status).toBe("refused");
    expect(go.intent).toHaveBeenCalledTimes(1);
    expect(go.begin).not.toHaveBeenCalled();
  });

  it("is refused without a core, and a thrown call is unknown", async () => {
    const without = createOperationLedger(() => null);
    expect((await without.permit(id)).status).toBe("refused");
    expect(await without.saved()).toBe(true);
    const { owner } = ledger({
      finish: async () => {
        throw new Error("anything");
      },
    });
    expect((await owner.finish(id, {} as never)).status).toBe("unknown");
  });

  it("names each failure to the owner", () => {
    expect(ledgerFailure(unknown)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
    expect(ledgerFailure({ status: "unknown", code: "any" })).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
    expect(ledgerFailure(refused)).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(
      ledgerFailure({
        status: "refused",
        code: "CHATGPT_TASK_PROMOTION_PENDING",
      }),
    ).toBe("CHATGPT_TASK_PROMOTION_PENDING");
  });
});

// Whether a journal takes changes after a restart is Go's rule. The desktop
// keeps no copy of it: it asks once and takes each answer as it comes.
describe("after a fresh start", () => {
  it("sends the next operation where Go reopened the journal", async () => {
    const { go, owner } = ledger();
    expect(await recoveredOperations(owner, false, true)).toEqual([]);
    expect((await owner.begin(id, "deep", "Farol")).status).toBe("done");
    expect(await owner.permit(id)).toEqual({ status: "done" });
    expect((await owner.finish(id, {} as never)).status).toBe("done");
    expect(go.recover.mock.calls).toEqual([[false, true]]);
  });

  it("permits nothing where Go kept it closed", async () => {
    const { owner } = ledger({
      begin: async () => refused,
      intent: async () => refused,
    });
    expect(await recoveredOperations(owner, false, true)).toEqual([]);
    expect((await owner.begin(id, "deep", "Farol")).status).toBe("refused");
    expect((await owner.permit(id)).status).toBe("refused");
  });
});

describe("after the engine was replaced", () => {
  // Of a recovery that nobody gave up.
  const live = () => undefined;

  // One owner over the core that is there, as boot builds it.
  function swapped(
    old: Partial<LedgerBridge>,
    next: Partial<LedgerBridge> = {},
  ) {
    const first = ledgerBridge(old);
    const second = ledgerBridge(next);
    let go = first;
    const owner = createOperationLedger(() => go);
    return { first, second, owner, swap: () => (go = second) };
  }

  it("recovers only after the admitted commands, whatever they still send", async () => {
    const { second, owner, swap } = swapped({});
    let proceed!: () => void;
    // An admitted command, between its page and its result.
    const command = owner.operation(
      async () => {
        await new Promise<void>((resolve) => (proceed = resolve));
        return (await owner.finish(id, {} as never)).status;
      },
      () => "refused",
    );
    swap();
    const reopened = owner.reopen(false, live);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(second.recover).not.toHaveBeenCalled();
    // Its result reaches a ledger that has recovered nothing yet, and Go
    // refuses it: the outcome stays unknown, and that doubt ends here.
    second.finish.mockResolvedValueOnce(refused as never);
    proceed();
    expect(await command).toBe("refused");
    await reopened;
    expect(second.finish.mock.invocationCallOrder[0]).toBeLessThan(
      second.recover.mock.invocationCallOrder[0]!,
    );
    await owner.seal(Date.now() + 1_000, Promise.resolve());
  });

  // The recovery of an engine that was given up on meets the next one here.
  it.each([
    ["while a command still ran", 0],
    ["between the two journals", 1],
    ["while the last one was read", 2],
  ])("ends without a word once it was given up on %s", async (_name, asked) => {
    let given = false;
    let end = () => {};
    const ends = () => new Promise<void>((resolve) => (end = resolve));
    const { second, owner, swap } = swapped(
      { finish: async () => unknown },
      {
        recover: async () => {
          if (second.recover.mock.calls.length === asked) await ends();
          return { status: "done", value: [] };
        },
      },
    );
    await owner.finish(id, {} as never);
    swap();
    const command =
      asked === 0
        ? owner.operation(ends, () => undefined)
        : Promise.resolve(undefined);
    const reopened = owner.reopen(false, () => {
      if (given) throw new Error("GIVEN_UP");
    });
    await new Promise((resolve) => setTimeout(resolve, 0));
    given = true;
    end();
    await expect(reopened).rejects.toThrow("GIVEN_UP");
    await command;
    expect(second.recover).toHaveBeenCalledTimes(asked);
    // What the old engine left unproven stays so for the next recovery.
    expect(await owner.saved()).toBe(false);
  });

  it("counts nothing of a call the old engine answered late", async () => {
    let answer!: (value: typeof unknown) => void;
    const { second, owner, swap } = swapped({
      finish: () => new Promise((resolve) => (answer = resolve)),
    });
    const late = owner.finish(id, {} as never);
    swap();
    const reopened = owner.reopen(false, live);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(second.recover).not.toHaveBeenCalled();
    answer(unknown);
    expect(await late).toEqual(unknown);
    await reopened;
    expect(second.recover.mock.calls).toEqual([
      [false, false],
      [true, false],
    ]);
    expect(second.finish).not.toHaveBeenCalled();
    expect(await owner.saved()).toBe(true);
    await owner.seal(Date.now() + 1_000, Promise.resolve());
  });

  it.each([
    ["the shared journal", false, unknown],
    ["the shared journal", false, refused],
    ["the deep tests", true, unknown],
    ["the deep tests", true, refused],
  ])(
    "stays unproven where %s was not recovered (deep %s): %o",
    async (_name, deep, failed) => {
      const { owner, swap } = swapped(
        { finish: async () => unknown },
        {
          recover: async (asked) =>
            asked === deep ? failed : { status: "done", value: [] },
        },
      );
      await owner.finish(id, {} as never);
      swap();
      const answers = await owner.reopen(false, live);
      expect(answers[deep ? "deep" : "task"]).toEqual(failed);
      await expect(
        owner.seal(Date.now() + 1_000, Promise.resolve()),
      ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    },
  );

  // A fresh start over a stored intent answers done and takes no change. That
  // is Go's to keep: the desktop forgets its own doubt and permits nothing.
  it("forgets a refused result and opens nothing Go keeps closed", async () => {
    const { second, owner, swap } = swapped(
      { finish: async () => refused },
      { begin: async () => refused, intent: async () => refused },
    );
    await owner.finish(id, {} as never);
    swap();
    await owner.reopen(true, live);
    expect(second.recover.mock.calls).toEqual([
      [false, true],
      [true, true],
    ]);
    expect((await owner.begin(id, "deep", "Farol")).status).toBe("refused");
    expect((await owner.permit(id)).status).toBe("refused");
    await owner.seal(Date.now() + 1_000, Promise.resolve());
  });

  it.each([
    ["an unknown answer", "acknowledge", unknown],
    ["a refused result", "finish", refused],
  ] as const)(
    "keeps %s that the new engine gave while it recovered",
    async (_name, step, failed) => {
      let recovered!: () => void;
      const { second, owner, swap } = swapped(
        {},
        {
          // The shared journal's recovery is held; the deep one answers at once.
          recover: (deep) =>
            deep
              ? Promise.resolve({ status: "done", value: [] })
              : new Promise(
                  (resolve) =>
                    (recovered = () => resolve({ status: "done", value: [] })),
                ),
          [step]: async () => failed,
        },
      );
      swap();
      const reopened = owner.reopen(false, live);
      await new Promise((resolve) => setTimeout(resolve, 0));
      await (step === "finish"
        ? owner.finish(id, {} as never)
        : owner.acknowledge(null, id));
      recovered();
      await reopened;
      expect(second[step]).toHaveBeenCalledTimes(1);
      // A refused result holds back Quit alone; an unknown one an update too.
      expect(await owner.saved()).toBe(failed === refused);
      await expect(
        owner.seal(Date.now() + 1_000, Promise.resolve()),
      ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    },
  );

  it("gives back nothing that Quit claimed", async () => {
    const { second, owner, swap } = swapped({});
    owner.stop();
    swap();
    await owner.reopen(false, live);
    expect((await owner.permit(id)).status).toBe("refused");
    expect(second.intent).not.toHaveBeenCalled();
  });
});

describe("what an update is told", () => {
  it("is saved for a run that never reached the ledger", async () => {
    const { go, owner } = ledger({ recover: async () => refused });
    await owner.recover(false, false);
    expect(await owner.saved()).toBe(true);
    expect(go.read).not.toHaveBeenCalled();
  });

  it.each([
    ["done", { status: "done", value: null }, true],
    ["lost", unknown, false],
    ["refused", refused, false],
  ])("follows a %s read once it was reached", async (_name, read, saved) => {
    const { owner } = ledger({ read: async () => read as never });
    await owner.recover(false, false);
    expect(await owner.saved()).toBe(saved);
  });

  it.each(["begin", "finish", "acknowledge", "recover"] as const)(
    "never shows a lost %s as clean",
    async (name) => {
      const { owner } = ledger({ [name]: async () => unknown });
      const run = owner[name] as (
        ...values: unknown[]
      ) => Promise<LedgerAnswer<never>>;
      await run(null, id);
      expect(await owner.saved()).toBe(false);
      await expect(
        owner.seal(Date.now() + 1_000, Promise.resolve()),
      ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    },
  );

  it("waits for the call under way", async () => {
    let answer!: (value: never) => void;
    const { owner } = ledger({
      finish: () => new Promise((resolve) => (answer = resolve)),
    });
    void owner.finish(id, {} as never);
    const saved = vi.fn();
    const asked = owner.saved().then(saved);
    await Promise.resolve();
    expect(saved).not.toHaveBeenCalled();
    answer({ status: "done", value: {} } as never);
    await asked;
    expect(saved).toHaveBeenCalledWith(true);
  });
});

describe("Quit", () => {
  it("lets a result leave behind the tasks' saves and then sends nothing", async () => {
    const { go, owner } = ledger();
    let saved!: () => void;
    const sealed = owner.seal(
      Date.now() + 1_000,
      new Promise<void>((resolve) => (saved = resolve)),
    );
    expect((await owner.finish(id, {} as never)).status).toBe("done");
    saved();
    await sealed;
    expect((await owner.finish(id, {} as never)).status).toBe("refused");
    expect(go.finish).toHaveBeenCalledTimes(1);
  });

  it("tells when the other saves and every admitted command have ended", async () => {
    const { owner } = ledger();
    let finish!: () => void;
    let saved!: () => void;
    void owner.operation(
      () => new Promise<void>((resolve) => (finish = resolve)),
      () => undefined,
    );
    let ended = false;
    const waiting = owner
      .ended(
        Date.now() + 1_000,
        new Promise<void>((resolve) => (saved = resolve)),
      )
      .then(() => (ended = true));
    finish();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(ended).toBe(false);
    saved();
    await waiting;
  });

  it("does not take a command unfinished at the deadline, or failed saves, as ended", async () => {
    const { owner } = ledger();
    await expect(
      owner.ended(Date.now() + 1_000, Promise.reject(new Error("tasks"))),
    ).rejects.toThrow("tasks");
    const held = ledger().owner;
    void held.operation(
      () => new Promise(() => undefined),
      () => undefined,
    );
    await expect(
      held.ended(Date.now() + 20, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
  });

  it("is unconfirmed when a call is unanswered at the deadline", async () => {
    const { owner } = ledger({ finish: () => new Promise(() => undefined) });
    void owner.finish(id, {} as never);
    await expect(
      owner.seal(Date.now() + 20, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
  });

  it("waits for an admitted command between its calls, then admits none", async () => {
    const { owner, go } = ledger();
    let proceed!: () => void;
    const command = owner.operation(
      async () => {
        await new Promise<void>((resolve) => (proceed = resolve));
        return (await owner.finish(id, {} as never)).status;
      },
      () => "refused",
    );
    owner.stop();
    const closed = vi.fn();
    const sealed = owner
      .seal(Date.now() + 1_000, Promise.resolve())
      .then(closed);
    const refused = vi.fn(async () => "ran");
    expect(await owner.operation(refused, () => "refused")).toBe("refused");
    expect(refused).not.toHaveBeenCalled();
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(closed).not.toHaveBeenCalled();
    proceed();
    expect(await command).toBe("done");
    await sealed;
    expect(go.finish).toHaveBeenCalledTimes(1);
  });

  it("fails Quit for a command that does not end and for a refused result", async () => {
    const held = ledger().owner;
    void held.operation(
      () => new Promise<void>(() => undefined),
      () => undefined,
    );
    await expect(held.seal(Date.now() + 20, Promise.resolve())).rejects.toThrow(
      "CHATGPT_TASK_JOURNAL_FAILED",
    );

    const { owner } = ledger({
      finish: async () => ({ status: "refused", code: "X" }),
    });
    await owner.finish(id, {} as never);
    await expect(
      owner.seal(Date.now() + 1_000, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
  });

  it("waits for every call it sends, whenever it is made", async () => {
    for (let tick = 0; tick < 16; tick += 1) {
      let answer!: (value: never) => void;
      let sent = false;
      const { owner } = ledger({
        finish: () => new Promise((resolve) => (answer = resolve)),
        acknowledge: () => {
          sent = true;
          return new Promise(() => undefined);
        },
      });
      void owner.finish(id, {} as never);
      const closed = vi.fn();
      void owner
        .seal(Date.now() + 40, Promise.resolve())
        .then(closed, () => undefined);
      await new Promise((resolve) => setTimeout(resolve, 0));
      answer({ status: "done", value: {} } as never);
      for (let passed = 0; passed < tick; passed += 1) await null;
      void owner.acknowledge(null, id);
      await new Promise((resolve) => setTimeout(resolve, 0));
      if (sent) expect(closed, `tick ${tick}`).not.toHaveBeenCalled();
    }
  });

  it("drives no page for a check stored while Quit claimed", async () => {
    let answer!: (value: never) => void;
    const { owner } = ledger({
      begin: () => new Promise((resolve) => (answer = resolve)),
    });
    const preparing = owner.begin(id, "deep", "Farol");
    owner.stop();
    answer({ status: "done", value: {} } as never);
    expect(await preparing).toEqual({
      status: "unknown",
      code: "CHATGPT_TASK_JOURNAL_FAILED",
    });
  });

  it("keeps the failure of the saves beside it", async () => {
    const { owner } = ledger();
    await expect(
      owner.seal(Date.now() + 1_000, Promise.reject(new Error("tasks"))),
    ).rejects.toThrow("tasks");
  });

  it("fails Quit for a result that another owner of Go refused", async () => {
    const { owner } = ledger();
    const lost = { status: "refused", code: "X" } as const;
    expect(await owner.kept(async () => lost)).toEqual(lost);
    await expect(
      owner.seal(Date.now() + 1_000, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    const send = vi.fn(async () => lost);
    expect((await owner.kept(send)).status).toBe("refused");
    expect(send).not.toHaveBeenCalled();
  });

  it("counts a write of another owner as its own", async () => {
    let answer!: (value: typeof unknown) => void;
    const { go, owner } = ledger();
    const owed = owner.owed(
      () => new Promise<typeof unknown>((resolve) => (answer = resolve)),
    );
    const saved = owner.saved();
    answer(unknown);
    expect(await owed).toEqual(unknown);
    // Its lost answer is this ledger's: no update and no clean Quit follow.
    expect(await saved).toBe(false);
    expect(go.read).toHaveBeenCalledTimes(1);
    await expect(
      owner.seal(Date.now() + 1_000, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    const send = vi.fn(async () => unknown);
    expect((await owner.owed(send)).status).toBe("refused");
    expect(send).not.toHaveBeenCalled();
  });
});
