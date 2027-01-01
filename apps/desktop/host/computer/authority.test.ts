import { describe, expect, it, vi } from "vitest";
import { SettingsDocuments } from "../../engine/bridge/computer/settings";
import type { Client } from "../../engine/bridge/client";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import { createDesktopAuthority } from "./authority";

const rename = {
  kind: "computer.rename",
  name: "a",
} as ProductConfigurationCommand;
const effect = { change: { kind: "rename", now: "n", input: '{"name":"a"}' } };

function harness(answer: object = { status: "done", answer: { state: {} } }) {
  const order: string[] = [];
  const ask = vi.fn(async (method: string) => {
    order.push(method);
    return answer;
  });
  const warn = vi.fn();
  // Each engine has its own link.
  const engine = () =>
    ({ ask, refresh: async () => {} }) as unknown as SettingsDocuments;
  const state = { told: true, link: engine() };
  const authority = createDesktopAuthority({
    link: () => state.link,
    facts: {
      changed: async () => {
        order.push("facts");
        return state.told;
      },
    },
    warn,
  });
  return { authority, ask, order, state, warn, engine };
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
    await expect(h.authority.hold("check")).resolves.toMatchObject({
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
    await expect(h.authority.hold("check")).resolves.toMatchObject({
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

describe("the record sent to the next engine", () => {
  it("binds the request and a late answer to the operation on the wire", async () => {
    const h = harness();
    let late!: (answer: object) => void;
    h.ask.mockImplementationOnce((async (
      _method: string,
      _body: unknown,
      _shapes: unknown,
      call: { late: (answer: object) => void; operationId: string },
    ) => {
      late = call.late;
      expect(h.authority.unanswered().body.operations).toEqual([
        {
          sent: 1,
          engine: 1,
          operationId: call.operationId,
          change: { command: JSON.stringify(rename), ...effect },
        },
      ]);
      return { status: "unknown" };
    }) as never);
    await h.authority.change(rename, effect);
    const evidence = h.authority.unanswered();
    const id = evidence.body.operations![0]!.operationId;
    expect(evidence.body.operations![0]?.receipt).toEqual({
      answered: 2,
      status: "unknown",
    });
    late({ status: "refused", state: { withheld: true } });
    evidence.settle({ ids: [id], overflow: false });
    const fresh = h.authority.unanswered();
    expect(fresh.body.operations).toMatchObject([
      { receipt: { answered: 3, status: "refused", withheld: true } },
    ]);
    fresh.settle({ ids: [id], overflow: false });
    expect(h.authority.unanswered().body).toEqual({});
  });
  it("forgets only matching ids from the accepted publication", async () => {
    const h = harness({ status: "unknown" });
    await h.authority.change(rename, effect);
    const first = h.authority.unanswered();
    h.state.link = h.engine();
    await h.authority.change(rename, effect);
    const second = h.authority.unanswered().body.operations![1]!;
    expect(second.engine).toBe(2);
    first.settle({
      ids: [first.body.operations![0]!.operationId, second.operationId],
      overflow: false,
    });
    expect(h.authority.unanswered().body.operations).toEqual([second]);
    expect(h.ask).toHaveBeenCalledTimes(2);
  });
  it("carries an unreadable frame as overflow", async () => {
    const h = harness({ status: "unknown" });
    await h.authority.change(rename, {
      change: { kind: "rename", now: "n", input: "" },
    });
    expect(h.authority.unanswered().body).toEqual({ withheld: true });
  });
  it.each(["grant", "keep"])(
    "retains a successful %s as operation 33",
    async (kind) => {
      const h = harness({
        status: "done",
        answer: { state: { withheld: false } },
      });
      for (let i = 0; i < 32; i++) await h.authority.change(rename, effect);
      if (kind === "keep")
        await h.authority.change(
          { kind: "computer.keep-settings" },
          { change: { kind: "keep", now: "n", input: "{}" } },
        );
      else
        await h.authority.change(
          { kind: "computer.add-workspace", selectionId: "s" },
          { add: { selectionId: "s" } },
        );
      const body = h.authority.unanswered().body;
      expect(body.withheld).toBeUndefined();
      expect(body.operations).toHaveLength(32);
      expect(body.operations?.at(-1)).toMatchObject({
        sent: 65,
        receipt: { status: "done", answered: 66, withheld: false },
      });
    },
  );
  it("keeps the newest receipt when two requests exceed the byte budget together", async () => {
    const h = harness({ status: "unknown" });
    const large = { change: { ...effect.change, input: "x".repeat(300000) } };
    await h.authority.change(rename, large);
    await h.authority.change(rename, large);
    const body = h.authority.unanswered().body;
    expect(body.barrier).toEqual({ engine: 1, order: 2 });
    expect(body.operations).toHaveLength(1);
    expect(body.operations?.[0]).toMatchObject({
      sent: 3,
      receipt: { answered: 4, status: "unknown" },
    });
  });
  it("bounds the request count and the encoded bytes", async () => {
    const h = harness({ status: "unknown" });
    for (let i = 0; i < 32; i++) await h.authority.change(rename, effect);
    expect(h.authority.unanswered().body.operations).toHaveLength(32);
    await h.authority.change(
      { kind: "computer.remove-workspace", workspaceId: "folder" },
      {
        change: {
          kind: "remove",
          now: "n",
          input: JSON.stringify({ workspaceId: "folder" }),
        },
      },
    );
    const compacted = h.authority.unanswered();
    expect(compacted.body).toMatchObject({
      withheld: true,
      barrier: { engine: 1, order: 2 },
    });
    expect(compacted.body.operations).toHaveLength(32);
    expect(compacted.body.operations?.at(-1)).toMatchObject({
      change: { change: { kind: "remove" } },
      sent: 65,
      receipt: { answered: 66, status: "unknown" },
    });
    await h.authority.change(rename, {
      change: { ...effect.change, input: "x".repeat(524288) },
    });
    expect(h.authority.unanswered().body.operations).toEqual(
      compacted.body.operations,
    );
    compacted.settle({
      ids: compacted.body.operations!.map((op) => op.operationId),
      overflow: true,
    });
    expect(h.authority.unanswered().body).toEqual({
      withheld: true,
      barrier: { engine: 1, order: 67 },
    });
  });
});

const keep = { kind: "computer.keep-settings" } as const;
const keeping = { change: { kind: "keep", now: "n", input: "{}" } };
const saved = { status: "done", answer: { state: { withheld: false } } };

describe("a guided withdrawal", () => {
  const request = {
    operationId: "operation",
    workspaceId: "folder",
    generation: "1",
    connectorGeneration: "1",
    folderIds: ["folder"],
    buildId: "a".repeat(64),
    credential: "missing",
    access: "read",
    commands: "none",
    gitHistoryApproved: false,
  } as const;
  const answer = {
    status: "done",
    operationId: request.operationId,
    reconnected: false,
    leftStopped: false,
    saved: false,
  } as const;
  it.each(["count", "bytes"])(
    "keeps a pending withdrawal across %s pressure, a concurrent keep and a late answer",
    async (limit) => {
      const h = harness(saved);
      let finish!: (value: object) => void;
      h.ask.mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      const pending = h.authority.guide.submit(request);
      await vi.waitFor(() => expect(h.ask).toHaveBeenCalledOnce());
      const padding =
        limit === "count"
          ? effect
          : {
              change: {
                ...effect.change,
                input: effect.change.input.padEnd(523600),
              },
            };
      for (let i = 0; i < (limit === "count" ? 31 : 1); i++)
        await h.authority.change(rename, padding);
      expect(h.authority.unanswered().body.operations).toHaveLength(
        limit === "count" ? 32 : 2,
      );
      await h.authority.change(keep, keeping);
      const during = h.authority.unanswered().body;
      expect(during.operations).toHaveLength(limit === "count" ? 32 : 2);
      expect(during.operations?.[0]?.guide).toEqual(request);
      expect(during.operations?.at(-1)?.change?.change?.kind).toBe("keep");
      expect(during.withheld).toBeUndefined();
      finish({
        status: "done",
        answer: { ...answer, state: "unknown", step: "stop" },
      });
      await pending;
      const evidence = h.authority.unanswered();
      const ops = evidence.body.operations!;
      expect(ops[0]!.receipt!.answered).toBeGreaterThan(ops.at(-1)!.sent);
      h.state.link = h.engine();
      await h.authority.change(keep, keeping);
      expect(h.authority.unanswered().body.operations?.at(-1)).toMatchObject({
        engine: 2,
        receipt: { status: "done", withheld: false },
      });
    },
  );

  it("bounds discarded pending requests even with a concurrent keep", async () => {
    const h = harness({ status: "unknown" });
    let finish!: (value: object) => void;
    h.ask.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    const pending = h.authority.guide.submit(request);
    await vi.waitFor(() => expect(h.ask).toHaveBeenCalledOnce());
    for (let i = 0; i < 31; i++) await h.authority.change(rename, effect);
    h.ask.mockResolvedValue(saved);
    await h.authority.change(keep, keeping);
    finish({
      status: "done",
      answer: { ...answer, state: "unknown", step: "stop" },
    });
    await pending;
    const first = h.authority.unanswered();
    expect(first.body.barrier).toEqual({ engine: 1, order: 1 });
    expect(first.body.operations?.at(-1)).toMatchObject({
      engine: 1,
      sent: 64,
      receipt: { status: "done" },
    });
    h.state.link = h.engine();
    await h.authority.change(keep, keeping);
    const second = h.authority.unanswered();
    expect(second.body.barrier).toEqual(first.body.barrier);
    expect(second.body.operations?.at(-1)).toMatchObject({
      engine: 2,
      sent: 66,
      receipt: { status: "done" },
    });
    second.settle({
      ids: second.body.operations!.map((op) => op.operationId),
      overflow: true,
    });
    expect(h.authority.unanswered().body).toEqual({});
  });

  it("keeps a step-less admission answer through an absent observation and two replacements", async () => {
    const admission = {
      ...answer,
      state: "unknown",
      code: "SETTINGS_WRITE_FAILED",
      workspaceId: request.workspaceId,
    };
    const h = harness(saved);
    h.ask.mockResolvedValueOnce({ status: "done", answer: admission });
    await h.authority.guide.submit({
      ...request,
      access: "write",
      commands: "workspace",
      previousCommands: "none",
      commandGeneration: "0",
      gitHistoryApproved: true,
    });
    h.authority.guide.observe(
      h.state.link,
      request.operationId,
    )({ ...answer, state: "unknown" });
    // Script the two replacement engines at the document publication boundary.
    const publish = async (result: {
      status: string;
      code?: string;
      settled?: { ids: string[]; overflow: boolean };
    }) => {
      const peer = { profileId: "profile", backendGeneration: "replacement" };
      const send = vi.fn(
        async (
          _method: string,
          _body: unknown,
          options: { id: string; operationId: string },
        ) => ({
          status: "ok",
          requestId: options.id,
          operationId: options.operationId,
          context: peer,
          data: { state: { sequence: "1", served: "none" }, ...result },
        }),
      );
      const link = new SettingsDocuments(
        {
          verifiedContext: peer,
          request: send as unknown as Client["request"],
        },
        () => {},
      );
      h.state.link = link;
      const reply = await link.publish(h.authority.unanswered());
      expect(reply).toMatchObject({ status: result.status });
      expect(send).toHaveBeenCalledOnce();
      return send.mock.calls[0]![1];
    };
    const first = await publish({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
    });
    expect(first).toMatchObject({
      operations: [
        { receipt: { status: "done", answered: 2, guide: admission } },
      ],
    });
    h.state.link = h.engine();
    await h.authority.change(keep, keeping);
    const ids = h.authority
      .unanswered()
      .body.operations!.map((op) => op.operationId);
    const second = await publish({
      status: "done",
      settled: { ids, overflow: false },
    });
    expect(second).toMatchObject({
      operations: [
        { receipt: { guide: admission } },
        { engine: 2, receipt: { status: "done", withheld: false } },
      ],
    });
    expect(h.authority.unanswered().body).toEqual({});
  });

  it("records a lost reply when only an absent observation comes back", async () => {
    const h = harness({
      status: "done",
      answer: { ...answer, state: "unknown" },
    });
    h.ask.mockResolvedValueOnce({ status: "unknown" });
    await h.authority.guide.submit(request);
    expect(h.authority.unanswered().body.operations?.[0]?.receipt).toEqual({
      status: "unknown",
      answered: 2,
    });
  });

  it("carries the guide before dispatch and attaches only its own observations", async () => {
    const h = harness();
    h.ask.mockImplementationOnce(async () => {
      expect(h.authority.unanswered().body.operations).toEqual([
        {
          engine: 1,
          sent: 1,
          operationId: request.operationId,
          guide: request,
        },
      ]);
      return { status: "unknown", gone: true };
    });
    await h.authority.guide.submit(request);
    const sent = h.authority.unanswered();
    const answered = h.authority.guide.observe(
      h.state.link,
      request.operationId,
    );
    answered({
      ...answer,
      state: "done",
      operationId: "other",
    });
    expect(h.authority.unanswered().body).toEqual(sent.body);
    answered({ ...answer, state: "done" });
    expect(h.authority.unanswered().body.operations).toMatchObject([
      { receipt: { guide: { state: "done" } } },
    ]);
    expect(h.ask).toHaveBeenCalledOnce();
  });
  it("keeps the original terminal order across late and foreign refreshes", async () => {
    const h = harness({ status: "done", answer: { ...answer, state: "done" } });
    await h.authority.guide.submit(request);
    const first = h.authority.unanswered();
    const late = h.authority.guide.observe(h.state.link, request.operationId);
    await h.authority.change(rename, effect);
    late({ ...answer, state: "running" });
    late({ ...answer, state: "done" });
    h.state.link = h.engine();
    const foreign = h.authority.guide.observe(
      h.state.link,
      request.operationId,
    );
    foreign({ ...answer, state: "unknown" });
    expect(h.authority.unanswered().body.operations![0]).toBe(
      first.body.operations![0],
    );
    first.settle({ ids: [request.operationId], overflow: false });
    expect(h.authority.unanswered().body.operations).toHaveLength(1);
  });

  it("ignores an answer from a replacement even while the guide is open", async () => {
    const h = harness({ status: "unknown", gone: true });
    await h.authority.guide.submit(request);
    const first = h.authority.unanswered();
    h.state.link = h.engine();
    const foreign = h.authority.guide.observe(
      h.state.link,
      request.operationId,
    );
    foreign({ ...answer, state: "done" });
    expect(h.authority.unanswered().body).toEqual(first.body);
  });

  it.each(["settled", "overflow"])(
    "refuses a second dispatch after %s",
    async (reason) => {
      const h = harness({
        status: "done",
        answer: { ...answer, state: "done" },
      });
      await h.authority.guide.submit(request);
      if (reason === "settled")
        h.authority
          .unanswered()
          .settle({ ids: [request.operationId], overflow: false });
      else
        for (let i = 0; i < 32; i++) await h.authority.change(rename, effect);
      expect(
        h.authority
          .unanswered()
          .body.operations?.some(
            (item) => item.operationId === request.operationId,
          ),
      ).toBeFalsy();
      h.state.link = h.engine();
      h.ask.mockClear();
      await expect(h.authority.guide.submit(request)).resolves.toMatchObject({
        status: "refused",
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
      });
      expect(h.ask).not.toHaveBeenCalled();
    },
  );

  it("sends nothing without current facts", async () => {
    const h = harness();
    h.state.told = false;
    await h.authority.guide.submit(request);
    expect(h.ask).not.toHaveBeenCalled();
    expect(h.authority.unanswered().body).toEqual({});
  });
});

describe("the desktop's hold of the authority", () => {
  const granted = { status: "done", answer: { id: "hold-1" } };

  it("is released once", async () => {
    const h = harness(granted);
    const held = await h.authority.hold("check");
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

  it("says why where Go refused", async () => {
    const h = harness({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    await expect(h.authority.hold("check")).resolves.toMatchObject({
      held: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
  });
});
