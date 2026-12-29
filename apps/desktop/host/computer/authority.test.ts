import { describe, expect, it, vi } from "vitest";
import type { AuthorityLink } from "../../bridge/computer/authority";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import { createDesktopAuthority, type AuthorityEffect } from "./authority";

const rename = {
  kind: "computer.rename",
  name: "a",
} as ProductConfigurationCommand;
const effect = { change: { kind: "rename", now: "n", input: "{}" } };

function harness(answer: object = { status: "done", answer: { state: {} } }) {
  const order: string[] = [];
  const state = { told: true };
  const ask = vi.fn(async (method: string) => {
    order.push(method);
    return answer;
  });
  const warn = vi.fn();
  const authority = createDesktopAuthority({
    link: () => ({ ask }) as unknown as AuthorityLink,
    facts: {
      changed: async () => {
        order.push("facts");
        return state.told;
      },
    },
    warn,
  });
  return { authority, ask, order, state, warn };
}

describe("the desktop's change of the authority", () => {
  it("is asked once, after Go holds the facts, and is changing until answered", async () => {
    const h = harness();
    const seen: unknown[] = [];
    h.ask.mockImplementation(async (method: string) => {
      h.order.push(method);
      seen.push(h.authority.changing());
      return { status: "done", answer: { state: {} } };
    });
    await expect(h.authority.change(rename, effect)).resolves.toMatchObject({
      status: "done",
    });
    expect(h.order).toEqual(["facts", "computer.authority.change"]);
    expect(h.ask.mock.calls[0]?.slice(0, 2)).toEqual([
      "computer.authority.change",
      { command: JSON.stringify(rename), ...effect },
    ]);
    expect(seen).toEqual([true]);
    expect(h.authority.changing()).toBe(false);
  });

  it("asks nothing over facts Go does not hold", async () => {
    const h = harness();
    h.state.told = false;
    await expect(h.authority.change(rename, effect)).resolves.toEqual({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
    });
    await expect(h.authority.hold("update")).resolves.toMatchObject({
      held: false,
      status: "refused",
    });
    expect(h.ask).not.toHaveBeenCalled();
  });

  // A hold nobody waits for ends the way every other hold does.
  it("ends a hold granted too late", async () => {
    const h = harness();
    let late: ((answer: object) => void) | undefined;
    h.ask.mockImplementation((async (
      method: string,
      _body: unknown,
      _shapes: unknown,
      call: { late?: (answer: object) => void },
    ) => {
      h.order.push(method);
      if (method !== "computer.authority.hold") return { status: "done" };
      late = call.late;
      return { status: "unknown" };
    }) as never);
    await expect(h.authority.hold("update")).resolves.toMatchObject({
      held: false,
    });
    late!({ status: "done", id: "hold-1" });
    await vi.waitFor(() =>
      expect(h.order).toEqual([
        "facts",
        "computer.authority.hold",
        "computer.authority.release",
      ]),
    );
    expect(h.ask.mock.calls[1]?.slice(0, 2)).toEqual([
      "computer.authority.release",
      { id: "hold-1" },
    ]);
  });

  it("shows Go's own answer over a task of the connector", async () => {
    const h = harness({
      status: "refused",
      code: "CONNECTOR_STOP_REQUIRED",
      answer: { state: {} },
    });
    await expect(h.authority.change(rename, effect)).resolves.toMatchObject({
      status: "refused",
      code: "CONNECTOR_STOP_REQUIRED",
    });
    expect(h.ask).toHaveBeenCalledOnce();
    expect(h.authority.changing()).toBe(false);
  });

  it("leaves it to Go which of two changes goes on", async () => {
    const h = harness();
    let finish!: () => void;
    h.ask.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = () => resolve({ status: "done", answer: { state: {} } });
        }),
    );
    const first = h.authority.change(rename, effect);
    await vi.waitFor(() => expect(h.ask).toHaveBeenCalledOnce());
    h.ask.mockResolvedValueOnce({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
      answer: {
        state: {},
        heldBy: "authority-change",
        running: "computer.rename",
      },
    });
    await expect(h.authority.change(rename, effect)).resolves.toMatchObject({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(JSON.parse(h.warn.mock.calls[0]![1])).toEqual({
      requested: "computer.rename",
      heldBy: "authority-change",
      activeCommand: "computer.rename",
    });
    // The first one is still unanswered.
    expect(h.authority.changing()).toBe(true);
    finish();
    await first;
    expect(h.authority.changing()).toBe(false);
  });

  it("is over when the call throws", async () => {
    const h = harness();
    h.ask.mockRejectedValue(new Error("x"));
    await expect(h.authority.change(rename, effect)).rejects.toThrow("x");
    expect(h.authority.changing()).toBe(false);
  });
});

describe("an owner's change that may not be saved", () => {
  const command = {
    kind: "computer.any",
  } as unknown as ProductConfigurationCommand;
  const change = (kind: string) => ({
    change: { kind, now: "n", input: "{}" },
  });
  const LOST = { status: "unknown" };
  const DONE = { status: "done", answer: { state: {} } };
  const FOUND = {
    status: "done",
    answer: { state: {}, codex: { evidence: {} } },
  };
  const answered = (status: string, withheld?: true) => ({
    status,
    code: "SETTINGS_WRITE_FAILED",
    answer: { state: { ...(withheld ? { withheld } : {}) } },
  });
  const probeFailed = (status: string, withheld?: true) => ({
    status,
    code: "SETTINGS_WRITE_FAILED",
    answer: {
      state: { ...(withheld ? { withheld } : {}) },
      codex: { code: "CODEX_HOST_PROBE_FAILED" },
    },
  });
  const choices = ["host.select-codex", "host.select-discovered-codex"];
  const checks = [...choices, "host.verify-codex"];
  const as = (kind: string) =>
    ({ kind }) as unknown as ProductConfigurationCommand;
  function setup() {
    const h = harness();
    const makes = (
      effect: AuthorityEffect,
      reply: object,
      asked: ProductConfigurationCommand = command,
    ) => {
      h.ask.mockResolvedValueOnce(reply as never);
      return h.authority.change(asked, effect);
    };
    const kinds = () => h.authority.unanswered().map(({ kind }) => kind);
    return { ...h, makes, kinds };
  }

  it("is named until his next change is made", async () => {
    const h = setup();
    expect(h.authority.unanswered()).toEqual([]);
    await h.makes(change("remove"), LOST);
    await h.makes(change("access"), LOST);
    expect(h.authority.unanswered()).toEqual([
      change("remove").change,
      change("access").change,
    ]);
    // Neither a check, nor a record of a failure, nor a refused change ends it.
    await h.makes({ verify: { workspaceId: "w" } }, DONE);
    await h.makes({ codex: {} }, probeFailed("done"));
    await h.makes(change("rename"), answered("refused"));
    expect(h.kinds()).toEqual(["remove", "access"]);
    await h.makes(change("rename"), DONE);
    expect(h.kinds()).toEqual([]);
    await h.makes(change("remove"), LOST);
    await h.makes({ add: { access: "read" } }, DONE);
    expect(h.kinds()).toEqual([]);
  });

  it("is that of the engine which answered, unless that one holds it", async () => {
    const h = setup();
    // A living engine answers, and nothing is told to the one after it.
    await h.makes(change("remove"), answered("unknown"));
    await h.makes(change("access"), answered("refused"));
    await h.makes(change("exclude"), { status: "refused", unrun: true });
    await h.makes({ verify: { workspaceId: "w" } }, LOST);
    await h.makes({ add: { access: "read" } }, LOST);
    expect(h.kinds()).toEqual([]);
    // What it withholds may be in its memory alone.
    await h.makes(change("remove"), answered("refused", true));
    await h.makes(change("access"), answered("unknown", true));
    expect(h.kinds()).toEqual(["remove", "access"]);
  });

  it("outlives another change that leaves access withheld", async () => {
    const h = setup();
    await h.makes(change("remove"), answered("refused", true));
    const withheld = { ...DONE, answer: { state: { withheld: true } } };
    await h.makes(change("access"), answered("refused", true));
    await h.makes(change("rename"), withheld);
    expect(h.kinds()).toEqual(["remove", "access"]);
    // Made at last, a change is open no longer, whatever another one withholds.
    const again = change("access");
    await h.makes({ change: { ...again.change, now: "later" } }, withheld);
    expect(h.kinds()).toEqual(["remove"]);
    await h.makes(change("remove"), DONE);
    expect(h.kinds()).toEqual([]);
  });

  // Before its answer nobody here knows what a choice of a Codex changed, so the
  // next engine is told of the one thing it may take away. The saved file may have
  // become another one too.
  it.each(checks)(
    "names a lost %s as an end of the Task route",
    async (kind) => {
      for (const reply of [
        LOST,
        answered("unknown", true),
        answered("refused", true),
      ]) {
        const h = setup();
        await h.makes({ codex: { path: "/c" } }, reply, as(kind));
        expect(h.authority.unanswered()).toEqual([
          { kind: "clearCodexRoute", now: expect.any(String), input: "{}" },
        ]);
        // The next choice that is made settles it, whatever is withheld besides.
        const withheld = {
          ...FOUND,
          answer: { ...FOUND.answer, state: { withheld: true } },
        };
        await h.makes({ codex: { path: "/d" } }, withheld, as(kind));
        expect(h.kinds()).toEqual([]);
      }
    },
  );

  it("names no choice that was answered, or that found no Codex", async () => {
    const h = setup();
    const chosen = as(choices[0]!);
    const codex = { codex: { path: "/c" } };
    await h.makes(codex, FOUND, chosen);
    await h.makes(codex, answered("refused"), chosen);
    await h.makes(codex, { status: "refused", unrun: true }, chosen);
    await h.makes(codex, probeFailed("unknown", true), chosen);
    await h.makes(codex, probeFailed("refused", true), chosen);
    expect(h.kinds()).toEqual([]);
  });

  it("is ended by a Codex that was found, as by any change of his", async () => {
    const h = setup();
    await h.makes(change("remove"), LOST);
    await h.makes({ codex: {} }, probeFailed("done"), as("host.verify-codex"));
    expect(h.kinds()).toEqual(["remove"]);
    await h.makes({ codex: {} }, FOUND, as("host.verify-codex"));
    expect(h.kinds()).toEqual([]);
  });

  it("is not ended by a change made while it was still asked", async () => {
    const h = setup();
    let lose!: (reply: object) => void;
    h.ask.mockImplementationOnce(
      () => new Promise((resolve) => (lose = resolve)) as never,
    );
    const asked = h.authority.change(command, change("remove"));
    await vi.waitFor(() => expect(h.ask).toHaveBeenCalledOnce());
    await h.makes(change("rename"), DONE);
    lose(LOST);
    await asked;
    expect(h.kinds()).toEqual(["remove"]);
  });
});

describe("the desktop's hold of the authority", () => {
  const granted = { status: "done", answer: { id: "hold-1" } };

  it("is released once", async () => {
    const h = harness(granted);
    const held = await h.authority.hold("update");
    if (!held.held) throw new Error("not held");
    await Promise.all([held.release(), held.release()]);
    expect(h.order).toEqual([
      "facts",
      "computer.authority.hold",
      "computer.authority.release",
    ]);
    expect(h.ask.mock.calls[1]?.slice(0, 2)).toEqual([
      "computer.authority.release",
      { id: "hold-1" },
    ]);
  });

  it("says who holds it where Go refused", async () => {
    const h = harness({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
      answer: { heldBy: "authority-change", running: "computer.rename" },
    });
    await expect(h.authority.hold("update")).resolves.toMatchObject({
      held: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(JSON.parse(h.warn.mock.calls[0]![1])).toEqual({
      requested: "update",
      heldBy: "authority-change",
      activeCommand: "computer.rename",
    });
  });
});
