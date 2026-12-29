import { afterEach, describe, expect, it, vi } from "vitest";
import { followGuide } from "./guide.ts";
import { SettingsDocuments } from "./settings.ts";
import type { Client } from "../client.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import type { Context, Json, Outcome, SettingsDocumentState } from "../wire.ts";
import { lateCore } from "../../../../tests/support/late-core";

// A scripted peer: no core, pipe or file. What the document bridge asks, what
// it makes of each answer and which states it shows.
const peer: Context = { profileId: "profile", backendGeneration: "backend" };

afterEach(() => vi.useRealTimers());

type Call = Readonly<{
  method: string;
  body: Json;
  id: string;
  operationId?: string | undefined;
  late?: ((outcome: Outcome) => void) | undefined;
  answer: (outcome: Partial<Outcome>) => void;
  fail: (error: unknown) => void;
}>;

function harness() {
  const calls: Call[] = [];
  const served: string[] = [];
  const shown: string[] = [];
  let announced = 0;
  const client = {
    verifiedContext: peer,
    request: ((
      method: string,
      body: Json,
      options: {
        id: string;
        operationId?: string;
        late?: (outcome: Outcome) => void;
      },
    ) =>
      new Promise((resolve, reject) => {
        calls.push({
          method,
          body,
          id: options.id,
          operationId: options.operationId,
          late: options.late,
          answer: (outcome) =>
            resolve({
              status: "ok",
              requestId: options.id,
              ...(options.operationId
                ? { operationId: options.operationId }
                : {}),
              context: peer,
              ...outcome,
            } as Outcome),
          fail: reject,
        });
      })) as Client["request"],
  };
  const documents = new SettingsDocuments(client, (state) =>
    served.push(state.sequence),
  );
  const follow = () =>
    documents.follow(
      (state) => shown.push(state.sequence),
      () => (announced += 1),
    );
  const call = (method: string) =>
    calls.filter((item) => item.method === `computer.settings.${method}`);
  return {
    client,
    documents,
    calls,
    call,
    served,
    shown,
    follow,
    announced: () => announced,
  };
}

const state = (sequence: string): SettingsDocumentState => ({
  sequence,
  document: JSON.stringify({ revision: Number(sequence) }),
  served: "none",
});
const done = (sequence: string) => ({
  data: { status: "done", state: state(sequence) } as unknown as Json,
});
const settle = async () => {
  for (let turn = 0; turn < 20; turn += 1) await Promise.resolve();
};
const at = "2026-12-23T10:00:00.000Z";

describe("the settings document bridge", () => {
  it("asks one change once and shows the document it answers", async () => {
    const h = harness();
    h.follow();
    const reply = h.documents.change("rename", at, '{"name":"a"}', 4);
    const [change] = h.call("document.change");
    expect(change!.body).toEqual({
      kind: "rename",
      now: at,
      input: '{"name":"a"}',
      revision: "4",
    });
    change!.answer(done("2"));
    await expect(reply).resolves.toEqual({
      status: "done",
      code: undefined,
    });
    expect(h.shown).toEqual(["2"]);
    expect(h.served).toEqual(["2"]);
    expect(h.call("document.change")).toHaveLength(1);
  });

  it("ignores a late answer behind a newer notice", async () => {
    const h = harness();
    h.follow();
    const reply = h.documents.change("rename", at, "{}");
    h.call("document.next")[0]!.answer({ data: state("5") as unknown as Json });
    await settle();
    h.call("document.change")[0]!.answer(done("3"));
    await expect(reply).resolves.toMatchObject({ status: "done" });
    // The older revision never replaces the newer one.
    expect(h.shown).toEqual(["5"]);
    expect(h.served).toEqual(["5"]);
    expect(h.announced()).toBe(1);
    // The next wait asks after the newest state shown.
    expect(h.call("document.next")[1]!.body).toMatchObject({ after: "5" });
  });

  it("names what a lost core left open, and says what this one withholds", async () => {
    const h = harness();
    expect(h.documents.withheld).toBeUndefined();
    const open = { kind: "remove", now: at, input: "{}" };
    const reply = h.documents.publish([open]);
    const [asked] = h.call("document.publish");
    expect(asked!.body).toEqual({ unanswered: [open] });
    asked!.answer({
      data: {
        status: "refused",
        code: "SETTINGS_UNAVAILABLE",
        state: { ...state("7"), withheld: true },
      } as unknown as Json,
    });
    await expect(reply).resolves.toMatchObject({ status: "refused" });
    expect(h.documents.withheld).toBe(true);
    const next = h.documents.publish();
    expect(h.call("document.publish")[1]!.body).toEqual({});
    h.call("document.publish")[1]!.answer(done("8"));
    await next;
    expect(h.documents.withheld).toBe(false);
    // More than one request takes: it says only that there are some.
    void h.documents.publish(Array.from({ length: 33 }, () => open));
    void h.documents.publish(
      Array.from({ length: 2 }, () => ({
        ...open,
        input: "x".repeat(300_000),
      })),
    );
    for (const { body } of h.call("document.publish").slice(2))
      expect(body).toEqual({ withheld: true });
    expect(h.call("document.publish")).toHaveLength(4);
  });

  it("shows what was answered before anyone followed", async () => {
    const h = harness();
    const reply = h.documents.publish();
    h.call("document.publish")[0]!.answer(done("7"));
    await reply;
    expect(h.served).toEqual(["7"]);
    expect(h.shown).toEqual([]);
    h.follow();
    expect(h.shown).toEqual(["7"]);
    expect(h.announced()).toBe(0);
    expect(() => h.follow()).toThrow("host_settings_store_unavailable");
  });

  it.each([
    [
      "a request that never left",
      (call: Call) => call.fail(new RequestNotSentError()),
      { status: "refused", code: "SETTINGS_UNAVAILABLE" },
    ],
    [
      "a core already gone",
      (call: Call) =>
        call.fail(new BridgeError("unavailable", "backend_unavailable")),
      { status: "refused", code: "SETTINGS_UNAVAILABLE" },
    ],
    [
      "a core lost during the change",
      (call: Call) =>
        call.fail(new BridgeError("unknown", "backend_unavailable")),
      { status: "unknown" },
    ],
    [
      "a passed deadline",
      (call: Call) =>
        call.fail(new BridgeError("unknown", "deadline_exceeded")),
      { status: "unknown" },
    ],
    [
      "another request's answer",
      (call: Call) => call.answer({ ...done("2"), requestId: "another" }),
      { status: "unknown" },
    ],
    [
      "an answer of another backend",
      (call: Call) =>
        call.answer({
          ...done("2"),
          context: { ...peer, backendGeneration: "next" },
        }),
      { status: "unknown" },
    ],
    [
      "an answer that is none",
      (call: Call) => call.answer({ data: { status: "done" } }),
      { status: "unknown" },
    ],
    [
      "an unknown outcome",
      (call: Call) => call.answer({ status: "unknown" }),
      { status: "unknown" },
    ],
    [
      "a refused frame",
      (call: Call) => call.answer({ status: "refused" }),
      { status: "refused", code: "SETTINGS_INPUT_INVALID" },
    ],
    [
      "a core that does not serve the method",
      (call: Call) => call.answer({ status: "unavailable" }),
      { status: "refused", code: "SETTINGS_UNAVAILABLE" },
    ],
  ])("answers %s without asking again", async (_name, respond, expected) => {
    const h = harness();
    const reply = h.documents.change("rename", at, "{}");
    respond(h.call("document.change")[0]!);
    await expect(reply).resolves.toEqual(expected);
    expect(h.calls).toHaveLength(1);
    expect(h.served).toEqual([]);
  });

  // The core already admitted that operation ID: nothing is known about it.
  it("never reads a repeated operation as nothing done", async () => {
    const h = harness();
    const reply = h.documents.publish();
    h.calls[0]!.answer({
      status: "refused",
      code: "settings_document_repeated",
    });
    await expect(reply).resolves.toEqual({ status: "unknown" });
  });

  // The key's owner: one request each, and only the question is a read.
  it("asks the key's owner once and reads what it answers", async () => {
    const h = harness();
    h.follow();
    const custody = (name: string) =>
      h.calls.filter((item) => item.method === `computer.custody.${name}`);
    const saved = h.documents.custody("configure", {
      tunnelId: "t",
    });
    expect(custody("configure")[0]!.operationId).toEqual(expect.any(String));
    custody("configure")[0]!.answer(done("2"));
    await expect(saved).resolves.toEqual({
      status: "done",
      code: undefined,
      recovery: null,
      stored: undefined,
      begun: undefined,
      evidence: undefined,
    });
    expect(h.shown).toEqual(["2"]);

    const begun = {
      scope: {
        tunnelId: "t",
        connectorGeneration: "1",
        computerGeneration: "1",
        runtimeGeneration: "b".repeat(64),
        challengeSha256: "a".repeat(64),
        buildId: "c".repeat(64),
        appName: "Farol",
      },
      prompt: "Go's text",
    };
    const asked = h.documents.custody("begin", { scope: begun.scope });
    expect(custody("begin")[0]!.body).toEqual({ scope: begun.scope });
    expect(custody("begin")[0]!.operationId).toBeUndefined();
    custody("begin")[0]!.answer({
      data: {
        status: "done",
        state: state("2"),
        begun,
      } as unknown as Json,
    });
    await expect(asked).resolves.toMatchObject({ status: "done", begun });

    const report = {
      scope: begun.scope,
      claim: "done",
      attempt: "claim-one",
      page: { state: "outcome_unknown", acknowledged: false, dispatched: true },
    } as const;
    const unanswered = h.documents.custody("clear", report);
    custody("clear")[0]!.answer(done("2"));
    await expect(unanswered).resolves.toMatchObject({ status: "unknown" });
    expect(custody("clear")).toHaveLength(1);
    const observed = h.documents.custody("clear", {
      ...report,
      attempt: "claim-two",
    });
    custody("clear")[1]!.answer({
      data: {
        status: "done",
        state: state("2"),
        withdrawn: false,
      } as unknown as Json,
    });
    await expect(observed).resolves.toMatchObject({
      status: "done",
      withdrawn: false,
    });

    // A consumed operation says nothing about the key, and a lost answer
    // leaves the recovery unsaid.
    for (const lose of [
      (call: Call) =>
        call.answer({ status: "unknown", code: "computer_custody_repeated" }),
      (call: Call) =>
        call.answer({ status: "refused", code: "computer_custody_repeated" }),
      (call: Call) =>
        call.fail(new BridgeError("unknown", "deadline_exceeded")),
    ]) {
      const reply = h.documents.custody("settle", {});
      lose(custody("settle").at(-1)!);
      await expect(reply).resolves.toEqual({ status: "unknown" });
    }
    expect(custody("settle")).toHaveLength(3);
    await expect(
      h.documents.custody("begin", { scope: 1 } as never),
    ).resolves.toEqual({ status: "refused", code: "SETTINGS_INPUT_INVALID" });
    expect(custody("begin")).toHaveLength(1);
  });

  it("refuses what the wire cannot carry, without a request", async () => {
    const h = harness();
    await expect(
      h.documents.change("rename", at, "x".repeat(1_100_000)),
    ).resolves.toEqual({ status: "refused", code: "SETTINGS_INPUT_INVALID" });
    expect(h.calls).toEqual([]);
  });

  // Another owner's read changes nothing, so it names no operation.
  it("asks a query once, without an operation", async () => {
    const h = harness();
    const reply = h.documents.ask(
      "computer.folder.cancel",
      { operationId: "held" },
      { body: "FolderCancelRequest", answer: "FolderAnswer" },
      { effect: false, timeoutMs: 1_000 },
    );
    expect(h.calls[0]!.operationId).toBeUndefined();
    h.calls[0]!.fail(new BridgeError("unknown", "bridge_timeout"));
    await expect(reply).resolves.toEqual({ status: "unknown" });
    expect(h.calls).toHaveLength(1);
  });

  it("reads what Go wrote during another call, beside the wait", async () => {
    const h = harness();
    await h.documents.refresh();
    expect(h.calls).toEqual([]);
    h.follow();
    const read = h.documents.refresh();
    const [wait, own] = h.call("document.next");
    expect(own!.body).toMatchObject({ after: "0" });
    own!.answer({ data: state("3") as unknown as Json });
    await read;
    expect(h.shown).toEqual(["3"]);
    expect(h.announced()).toBe(1);
    // A read that fails is left to the wait.
    const lost = h.documents.refresh();
    h.call("document.next")[2]!.fail(
      new BridgeError("unknown", "backend_unavailable"),
    );
    await lost;
    expect(h.documents.state).toBe("running");
    wait!.answer({ data: state("3") as unknown as Json });
    await settle();
    expect(h.announced()).toBe(1);
  });

  it("reads the settled state, and says where there is none", async () => {
    const h = harness();
    await expect(h.documents.settled()).resolves.toBe(false);
    expect(h.calls).toEqual([]);
    h.follow();
    const read = h.documents.settled();
    const own = h.call("document.next")[1]!;
    expect(own.body).toMatchObject({ after: "0", settled: true });
    own.answer({ data: state("3") as unknown as Json });
    await expect(read).resolves.toBe(true);
    expect(h.shown).toEqual(["3"]);
    const busy = h.documents.settled();
    h.call("document.next")[2]!.answer({
      status: "unavailable",
      code: "settings_document_unsettled",
    });
    await expect(busy).resolves.toBe(false);
    const lost = h.documents.settled();
    h.call("document.next")[3]!.fail(
      new BridgeError("unknown", "backend_unavailable"),
    );
    await expect(lost).resolves.toBe(false);
    expect(h.documents.state).toBe("running");
  });

  it("ends the wait quietly when the core retires", async () => {
    const h = harness();
    h.follow();
    h.call("document.next")[0]!.answer({
      status: "unavailable",
      code: "settings_document_quiet",
    });
    await settle();
    expect(h.documents.state).toBe("stopped");
    await h.documents.stop();
    expect(h.documents.state).toBe("stopped");
    expect(h.call("document.next")).toHaveLength(1);
  });

  it("keeps the shown document and waits no more when the core is lost", async () => {
    const h = harness();
    h.follow();
    h.call("document.next")[0]!.answer({ data: state("2") as unknown as Json });
    await settle();
    h.call("document.next")[1]!.fail(
      new BridgeError("unknown", "backend_unavailable"),
    );
    await settle();
    expect(h.documents.state).toBe("unknown");
    expect(h.shown).toEqual(["2"]);
    expect(h.call("document.next")).toHaveLength(2);
    await h.documents.stop();
    expect(h.documents.state).toBe("unknown");
  });

  // The client refused to write it, so nothing left and the read is pure.
  it("asks again for a wait that was never sent, after a pause", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.follow();
    // However long the client stays busy.
    for (let turn = 0; turn < 20; turn += 1) {
      h.call("document.next")[turn]!.fail(new RequestNotSentError());
      await settle();
      expect(h.call("document.next")).toHaveLength(turn + 1);
      await vi.advanceTimersByTimeAsync(100);
    }
    expect(h.documents.state).toBe("running");
    h.call("document.next")[20]!.answer({
      data: state("2") as unknown as Json,
    });
    await settle();
    expect(h.shown).toEqual(["2"]);
  });

  // The core's handlers were all taken: the read did not run. An effect so
  // answered is not asked again.
  it("asks again for a wait the core was too busy for, after a pause", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.follow();
    const busy = { status: "unavailable", code: "handler_backpressure" };
    h.call("document.next")[0]!.answer(busy as Partial<Outcome>);
    await settle();
    expect(h.call("document.next")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(100);
    h.call("document.next")[1]!.answer({
      data: state("2") as unknown as Json,
    });
    await settle();
    expect(h.shown).toEqual(["2"]);
    expect(h.documents.state).toBe("running");

    const effect = h.documents.publish();
    h.call("document.publish")[0]!.answer(busy as Partial<Outcome>);
    await expect(effect).resolves.toEqual({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
    });
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.call("document.publish")).toHaveLength(1);
  });

  it("ends as stopped when the stop comes during the pause", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.follow();
    h.call("document.next")[0]!.fail(new RequestNotSentError());
    await settle();
    const stopped = h.documents.stop();
    await vi.advanceTimersByTimeAsync(100);
    await stopped;
    expect(h.documents.state).toBe("stopped");
    expect(h.call("document.next")).toHaveLength(1);
  });

  it("asks a few times for a read after another call that was never sent", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.follow();
    // The wait is the first call; every later one is a read after a call.
    const reads = () => h.call("document.next").slice(1);
    const read = h.documents.refresh();
    reads()[0]!.fail(new RequestNotSentError());
    await vi.advanceTimersByTimeAsync(100);
    reads()[1]!.answer({ data: state("3") as unknown as Json });
    await read;
    expect(h.shown).toEqual(["3"]);
    let ended = false;
    const never = h.documents.refresh().then(() => (ended = true));
    for (let turn = 2; turn < 7; turn += 1) {
      expect(ended).toBe(false);
      reads()[turn]!.fail(new RequestNotSentError());
      await vi.advanceTimersByTimeAsync(100);
    }
    await never;
    expect(reads()).toHaveLength(7);
    expect(h.documents.state).toBe("running");
  });

  // Only the wait's own answer is a clean end: a retiring core must not be
  // acknowledged over one that never came.
  it.each([
    ["during", "before"],
    ["after", "during the pause after"],
  ])(
    "is unknown when the stop comes %s an unanswered wait expired",
    async (_name, when) => {
      vi.useFakeTimers();
      const h = harness();
      h.follow();
      let stopped: Promise<void> | undefined;
      if (when === "before") stopped = h.documents.stop();
      h.call("document.next")[0]!.fail(new ReadExpiredError());
      await settle();
      stopped ??= h.documents.stop();
      await vi.advanceTimersByTimeAsync(100);
      await stopped;
      expect(h.documents.state).toBe("unknown");
      expect(h.call("document.next")).toHaveLength(1);
    },
  );

  it("stops cleanly once a later wait was answered", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.follow();
    h.call("document.next")[0]!.fail(new ReadExpiredError());
    await settle();
    await vi.advanceTimersByTimeAsync(100);
    const stopped = h.documents.stop();
    h.call("document.next")[1]!.answer({
      status: "unavailable",
      code: "settings_document_quiet",
    });
    await stopped;
    expect(h.documents.state).toBe("stopped");
  });

  // The caller was told unknown and shows the old settings, and the next wait's
  // answer is then no newer than what is shown.
  it("tells the window of settings a late answer brought", async () => {
    const h = harness();
    h.follow();
    const reply = h.documents.change("rename", at, "{}");
    const change = h.call("document.change")[0]!;
    change.fail(new ReadExpiredError());
    await expect(reply).resolves.toEqual({ status: "unknown" });
    change.late!({
      status: "ok",
      requestId: change.id,
      operationId: change.operationId,
      context: peer,
      ...done("2"),
    } as Outcome);
    h.call("document.next")[0]!.answer({ data: state("2") as unknown as Json });
    await settle();
    expect(h.shown).toEqual(["2"]);
    expect(h.announced()).toBe(1);
  });

  it("stops after the wait in flight and asks for no other", async () => {
    const h = harness();
    h.follow();
    const stopped = h.documents.stop();
    h.call("document.next")[0]!.answer({ data: state("2") as unknown as Json });
    await stopped;
    expect(h.documents.state).toBe("stopped");
    expect(h.call("document.next")).toHaveLength(1);
    expect(() => h.follow()).toThrow("host_settings_store_unavailable");
  });
});

describe("a call of another owner over the document", () => {
  const operationId = "00000000-0000-4000-8000-0000000000aa";
  it("binds the folder change to its own operation and reads progress without adopting it as settings", async () => {
    const h = harness();
    const reply = followGuide(h.documents, {
      operationId,
      workspaceId: "work",
      generation: "7",
      connectorGeneration: "4",
      folderIds: ["work"],
      buildId: "a".repeat(64),
      credential: "missing",
    });
    expect(h.calls[0]!.operationId).toBe(operationId);
    h.calls[0]!.fail(new BridgeError("unknown", "response_timeout"));
    await settle();
    const read = h.calls[1]!;
    expect(read.method).toBe("computer.folder.guide.observe");
    expect(read.operationId).toBeUndefined();
    expect(read.body).toEqual({ operationId });
    read.answer({
      data: {
        status: "done",
        operationId,
        state: "done",
        reconnected: false,
        leftStopped: false,
      },
    });
    await expect(reply).resolves.toMatchObject({ answer: { state: "done" } });
    expect(h.served).toEqual([]);
    expect(h.calls).toHaveLength(2);
  });

  const cancel = (h: ReturnType<typeof harness>) =>
    h.documents.ask(
      "computer.folder.cancel",
      { operationId },
      { body: "FolderCancelRequest", answer: "FolderAnswer" },
      { effect: true, timeoutMs: 1000 },
    );

  it.each<[string, (call: Call) => void]>([
    ["was not written", (call) => call.fail(new RequestNotSentError())],
    [
      "found every handler taken",
      (call) =>
        call.answer({ status: "unavailable", code: "handler_backpressure" }),
    ],
  ])("says that a call which %s never reached it", async (_name, lose) => {
    const h = harness();
    const reply = cancel(h);
    lose(h.calls[0]!);
    await expect(reply).resolves.toStrictEqual({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
      unrun: true,
    });
  });

  it("says nothing of the kind about a lost answer", async () => {
    const h = harness();
    const reply = cancel(h);
    h.calls[0]!.fail(new BridgeError("unknown", "response_timeout"));
    await expect(reply).resolves.toStrictEqual({ status: "unknown" });
  });

  it.each([
    ["before the call left", "unavailable", { unrun: true }],
    ["during the call", "unknown", {}],
  ] as const)("says that the core went %s", async (_name, state, unrun) => {
    const h = harness();
    const reply = cancel(h);
    const gone = new BridgeError(state, "backend_unavailable");
    Object.defineProperty(h.client, "verifiedContext", {
      get() {
        throw gone;
      },
    });
    h.calls[0]!.fail(gone);
    await expect(reply).resolves.toMatchObject({ ...unrun, gone: true });
  });
});

// The one call that ends a check: Go waits for the proof before it answers.
describe("the end of a check on the pipe", () => {
  const scope = {
    tunnelId: "t",
    connectorGeneration: "1",
    computerGeneration: "1",
    runtimeGeneration: "b".repeat(64),
    challengeSha256: "a".repeat(64),
    buildId: "c".repeat(64),
    appName: "Farol",
  };
  const evidence = {
    runtimeGeneration: scope.runtimeGeneration,
    computerGeneration: "1",
    challengeSha256: scope.challengeSha256,
    receiptSha256: "d".repeat(64),
  };
  const answer = ({ method }: { method: string }) => ({
    status: "done",
    state: state("2"),
    ...(method.startsWith("computer.custody.") ? { evidence } : {}),
  });

  it.each([
    ["confirm", 74_000, "done"],
    ["confirm", 76_000, "unknown"],
    ["attach", 14_000, "done"],
    ["attach", 17_000, "unknown"],
  ] as const)(
    "waits its own time for %s answered after %i ms: %s, asked once",
    async (call, after, status) => {
      const { client, asked } = await lateCore(peer, after, answer);
      vi.useFakeTimers();
      const documents = new SettingsDocuments(client, () => undefined);
      const reply = documents.custody(call, { scope });
      await vi.advanceTimersByTimeAsync(80_000);
      await expect(reply).resolves.toMatchObject({ status });
      // A call that ran out only has the client ask whether the core still lives.
      expect(
        asked.map(({ method }) => method).filter((it) => it !== "core.status"),
      ).toEqual([`computer.custody.${call}`]);
      expect(asked[0]!.params.body).toEqual({ scope });
    },
  );

  it("lets another command through while Go waits", async () => {
    const { client, asked } = await lateCore(
      peer,
      (method) => (method === "computer.custody.confirm" ? 40_000 : 10),
      answer,
    );
    vi.useFakeTimers();
    const documents = new SettingsDocuments(client, () => undefined);
    const waiting = documents.custody("confirm", { scope });
    const change = documents.change("rename", at, "{}");
    await vi.advanceTimersByTimeAsync(0);
    expect(asked.map(({ method }) => method)).toEqual([
      "computer.custody.confirm",
      "computer.settings.document.change",
    ]);
    await vi.advanceTimersByTimeAsync(100);
    await expect(change).resolves.toMatchObject({ status: "done" });
    await vi.advanceTimersByTimeAsync(40_000);
    await expect(waiting).resolves.toMatchObject({ status: "done" });
  });

  it("answers unknown at once where the connection to Go is closed", async () => {
    const { client, asked } = await lateCore(peer, 74_000, answer);
    vi.useFakeTimers();
    const documents = new SettingsDocuments(client, () => undefined);
    const waiting = documents.custody("confirm", { scope });
    await vi.advanceTimersByTimeAsync(1_000);
    const closed = client.close().catch(() => undefined);
    // No time passes: a Quit does not wait for the answer.
    await expect(waiting).resolves.toEqual({ status: "unknown" });
    expect(asked).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(80_000);
    await closed;
  });
});
