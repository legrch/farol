import { afterEach, describe, expect, it, vi } from "vitest";
import { createConnectorCommands } from "../../connector/command";
import { openAdmission } from "../../../../tests/support/desktop-admission";
import { settings } from "../../../../tests/renderer/fixture";
import { identity } from "../../../../tests/support/setup";
import { ConnectionBridge } from "./connection.ts";
import type { Client } from "../client.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import type {
  ComputerConnectorObserved,
  ComputerConnectorReport,
  Context,
  Json,
  Outcome,
  SettingsDocumentState,
} from "../wire.ts";

// A scripted peer: no core, pipe or file. What the connection client asks, what
// it makes of each answer and what it asks after a lost one.
const peer: Context = { profileId: "profile", backendGeneration: "backend" };

afterEach(() => vi.useRealTimers());

type Call = Readonly<{
  method: string;
  body: Json;
  operationId?: string | undefined;
  timeoutMs: number;
  answer: (data: unknown, outcome?: Partial<Outcome>) => void;
  late: (data: unknown) => void;
  fail: (error: unknown) => void;
}>;

function harness() {
  const calls: Call[] = [];
  let alive = true;
  const client = {
    get verifiedContext() {
      if (!alive) throw new BridgeError("unavailable", "backend_unavailable");
      return peer;
    },
    request: ((
      method: string,
      body: Json,
      options: {
        id: string;
        operationId?: string;
        timeoutMs: number;
        late?: (outcome: Outcome) => void;
      },
    ) =>
      new Promise((resolve, reject) => {
        const outcome = (data: unknown, over?: Partial<Outcome>) =>
          ({
            status: "ok",
            requestId: options.id,
            ...(options.operationId
              ? { operationId: options.operationId }
              : {}),
            context: peer,
            data,
            ...over,
          }) as Outcome;
        calls.push({
          method,
          body,
          operationId: options.operationId,
          timeoutMs: options.timeoutMs,
          answer: (data, over) => resolve(outcome(data, over)),
          late: (data) => options.late?.(outcome(data)),
          fail: reject,
        });
      })) as Client["request"],
  };
  let refreshed = 0;
  const connection = new ConnectionBridge(client, {
    refresh: async () => {
      refreshed += 1;
    },
  });
  const of = (method: string) =>
    calls.filter((item) => item.method === `computer.${method}`);
  return {
    connection,
    calls,
    of,
    refreshed: () => refreshed,
    end: () => {
      alive = false;
    },
  };
}

const state = (sequence: string): SettingsDocumentState => ({
  sequence,
  document: JSON.stringify({ revision: Number(sequence) }),
  served: "none",
});
const seen = (
  sequence: string,
  over: Partial<ComputerConnectorObserved> = {},
): ComputerConnectorObserved => ({
  sequence,
  running: false,
  unresolved: false,
  starting: false,
  busy: false,
  reserved: false,
  restoring: false,
  keepsStopping: false,
  restarts: [],
  reports: [],
  ...over,
});
const report = (sequence: string): ComputerConnectorReport => ({
  sequence,
  binding: {
    buildId: "a".repeat(64),
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  },
  computerGeneration: "2",
  connectorGeneration: "1",
  code: "CONNECTOR_TUNNEL_EXITED",
});
const started = (status = "done", code?: string) => ({
  status,
  ...(code ? { code } : {}),
  state: state("3"),
});
const settle = async () => {
  for (let turn = 0; turn < 40; turn += 1) await Promise.resolve();
};
// A command ends with one read of what it left.
const readBack = async (
  h: ReturnType<typeof harness>,
  over: Partial<ComputerConnectorObserved> = {},
) => {
  await settle();
  h.of("connector.observe").at(-1)!.answer(seen("1", over));
};

function setupCommands(h: ReturnType<typeof harness>) {
  const busy = () => false;
  return createConnectorCommands({
    connection: () => h.connection,
    desktopAdmission: openAdmission({
      engineDown: busy,
    }),
    operationsStore: () => ({ record() {} }) as never,
    setStartInFlight: () => {},
    observeStatus: () => {},
    configurationFailure: (error, connectorAttempt) => ({
      ok: false,
      error,
      snapshot: { status: "ready", settings: settings() },
      ...(connectorAttempt ? { connectorAttempt } : {}),
    }),
  });
}

describe("the connection client", () => {
  it("keeps the saved key and the uncertain start through the command", async () => {
    const h = harness();
    const commands = setupCommands(h);
    const work = commands.saveAndConnect(
      {
        ...identity,
        kind: "connector.save-and-connect",
        revision: 1,
        computerId: "00000000-0000-4000-8000-000000000001",
        tunnelId: "tunnel",
        runtimeKey: "fixture",
      },
      () => {},
    );
    await settle();
    const code = "CONNECTOR_STOP_UNCONFIRMED";
    h.of("connector.connect")[0]!.answer({
      status: "unknown",
      code,
      step: "connection",
      credentials: "saved",
      connection: "unknown",
      recoveryDisposition: "cleared",
      state: state("3"),
    });
    await readBack(h);
    expect(await work).toMatchObject({
      ok: false,
      error: code,
      connectorSetup: {
        state: "unknown",
        stoppedAt: "connection",
        credentials: "saved",
        connection: "unknown",
        code,
      },
    });
    expect(h.of("connector.connect")).toHaveLength(1);
  });

  for (const kind of ["start", "connect"] as const) {
    it.each([
      ["success", "done", false, "done", "done"],
      ["settled", "unknown", true, "done", "CONNECTOR_START_FAILED"],
      [
        "unmarked",
        "unknown",
        false,
        "done",
        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ],
      [
        "unconfirmed",
        "unknown",
        true,
        "unknown",
        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ],
      ["still running", "done", false, "unknown", "done"],
    ] as const)(
      kind + " readback during Stop: %s",
      async (_name, status, flag, stopStatus, want) => {
        const h = harness();
        const commands = setupCommands(h);
        const work =
          kind === "start"
            ? commands.start(false)
            : commands.saveAndConnect(
                {
                  ...identity,
                  kind: "connector.save-and-connect",
                  revision: 1,
                  computerId: "00000000-0000-4000-8000-000000000001",
                  tunnelId: "tunnel",
                  runtimeKey: "fixture",
                },
                () => {},
              );
        await settle();
        h.of("connector." + kind)[0]!.answer({
          ...started(status),
          ...(kind === "connect"
            ? {
                step: status === "done" ? "complete" : "connection",
                recoveryDisposition: "cleared",
                credentials: "saved",
                connection: status === "done" ? "connected" : "unknown",
                ...(status === "done"
                  ? {
                      checkedRuntime: "b".repeat(64),
                      checkedComputer: "7",
                      polling: {
                        binding: report("1").binding,
                        state: "recent",
                        observedAtMillis: "1234567",
                      },
                    }
                  : {}),
              }
            : {}),
          ...(status === "done"
            ? {
                evidence: {
                  runtimeGeneration: "b".repeat(64),
                  computerGeneration: "7",
                  buildId: identity.buildId,
                },
              }
            : {
                code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
                attempt: {
                  requestId: "78a7c890-5bb3-4f89-9d79-a7b3b148fa28",
                  operationId: identity.operationId,
                  unknown: true,
                },
                ...(flag ? { stopSettles: true } : {}),
              }),
        });
        await settle();
        const held = h.of("connector.observe")[0]!;
        expect(held).toBeDefined();
        const stopping = commands.stop();
        await settle();
        h.of("connector.stop")[0]!.answer({
          status: stopStatus,
          state: state("4"),
        });
        await settle();
        h.of("connector.observe")[1]!.answer(seen("4"));
        expect((await stopping).ok).toBe(stopStatus === "done");
        held.answer(seen("3"));
        const result = await work;
        expect(result.ok ? "done" : result.error).toBe(want);
        if (status === "done" && stopStatus !== "done" && kind === "start")
          expect(result).toHaveProperty("evidence");
        else expect(result).not.toHaveProperty("evidence");
        if (want === "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN")
          expect(result).toHaveProperty("connectorAttempt");
        else expect(result).not.toHaveProperty("connectorAttempt");
        if (kind === "connect") {
          expect(result.connectorSetup).toMatchObject({
            credentials: "saved",
            connection: result.ok
              ? "connected"
              : want === "CONNECTOR_START_FAILED"
                ? "refused"
                : "unknown",
          });
          if (want === "CONNECTOR_START_FAILED")
            expect(result.connectorSetup).not.toHaveProperty(
              "connectorAttempt",
            );
        }
        expect(h.of("connector." + kind)).toHaveLength(1);
        expect(h.of("connector.stop")).toHaveLength(1);
      },
    );
  }

  it("asks one start once and reads what it left", async () => {
    const h = harness();
    const reply = h.connection.start("repair");
    expect(h.calls).toHaveLength(1);
    expect(h.calls[0]).toMatchObject({
      method: "computer.connector.start",
      body: { kind: "repair" },
      timeoutMs: 30000,
    });
    expect(h.calls[0]!.operationId).toBeDefined();
    h.calls[0]!.answer(started("refused", "CONNECTOR_ALREADY_RUNNING"));
    await readBack(h);
    await expect(reply).resolves.toMatchObject({
      status: "refused",
      code: "CONNECTOR_ALREADY_RUNNING",
    });
    expect(h.refreshed()).toBe(1);
    expect(h.of("connector.start")).toHaveLength(1);
  });

  it.each([
    ["done", "connection"],
    ["unknown", "complete"],
    ["refused", "complete"],
  ])("rejects inconsistent setup %s at %s", async (status, step) => {
    const h = harness();
    const reply = h.connection.connect({
      revision: "1",
      computerId: "desktop",
      tunnelId: "tunnel",
    });
    h.calls[0]!.answer({
      status,
      step,
      credentials: "saved",
      recoveryDisposition: "cleared",
      connection: "connected",
      state: state("3"),
    });
    await readBack(h);
    await expect(reply).resolves.toEqual({ status: "unknown" });
    expect(h.of("connector.connect")).toHaveLength(1);
  });

  it("marks what the folder flow asks", () => {
    const h = harness();
    void h.connection.start("resume");
    void h.connection.stop("change");
    expect(h.calls.map(({ body }) => body)).toEqual([
      { kind: "start", resume: true },
      { kind: "owner", resume: true },
    ]);
  });

  it("reads progress after losing Connect without issuing another command", async () => {
    const h = harness();
    const reply = h.connection.connect({
      tunnelId: "tunnel",
      revision: "7",
      computerId: "desktop",
    });
    expect(h.calls[0]?.body).toEqual({
      tunnelId: "tunnel",
      revision: "7",
      computerId: "desktop",
      afterStops: "0",
    });
    h.calls[0]!.fail(new BridgeError("unknown", "response_timeout"));
    await settle();
    expect(h.of("connector.observe")).toHaveLength(1);
    h.of("connector.observe")[0]!.answer(
      seen("5", {
        running: true,
        step: "complete",
        outcome: "done",
        ownerStops: "2",
      }),
    );
    await expect(reply).resolves.toEqual({ status: "unknown" });
    expect(h.connection.seen).toMatchObject({
      step: "complete",
      outcome: "done",
      ownerStops: "2",
    });
    expect(h.of("connector.connect")).toHaveLength(1);
  });

  it("reads the state after a lost answer and never asks again", async () => {
    const h = harness();
    const reply = h.connection.start("start");
    h.calls[0]!.fail(new BridgeError("unknown", "response_timeout"));
    await settle();
    expect(h.of("connector.observe")).toHaveLength(1);
    expect(h.of("connector.observe")[0]).toMatchObject({
      body: { after: "0" },
    });
    expect(h.of("connector.observe")[0]!.operationId).toBeUndefined();
    h.of("connector.observe")[0]!.answer(seen("4", { running: true }));
    await expect(reply).resolves.toEqual({ status: "unknown" });
    expect(h.connection.seen).toMatchObject({ running: true });
    expect(h.of("connector.start")).toHaveLength(1);
  });

  it.each([
    ["a repeated operation", "computer_connection_repeated", "unknown"],
    ["an answer Go could not give", undefined, "unknown"],
  ])("keeps %s unknown", async (_name, code, status) => {
    const h = harness();
    const reply = h.connection.stop("owner");
    h.calls[0]!.answer(undefined, {
      status: status as Outcome["status"],
      ...(code ? { code } : {}),
    });
    await settle();
    await readBack(h);
    await expect(reply).resolves.toEqual({ status: "unknown" });
    expect(h.of("connector.stop")).toHaveLength(1);
  });

  it("calls a command that never left a refusal", async () => {
    const h = harness();
    const reply = h.connection.start("start");
    h.calls[0]!.fail(new RequestNotSentError());
    await expect(reply).resolves.toEqual({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
      unrun: true,
    });
    expect(h.calls).toHaveLength(1);
  });

  it("waits past the client's own wait for the same answer", async () => {
    const h = harness();
    const reply = h.connection.connect({
      revision: "1",
      computerId: "desktop",
      tunnelId: "tunnel_1",
      key: "secret",
    });
    h.calls[0]!.fail(new ReadExpiredError());
    await settle();
    h.calls[0]!.late({
      status: "done",
      step: "complete",
      credentials: "saved",
      recoveryDisposition: "cleared",
      connection: "connected",
      state: state("3"),
    });
    await readBack(h);
    await expect(reply).resolves.toMatchObject({
      status: "done",
      answer: { step: "complete" },
    });
    expect(h.of("connector.connect")).toHaveLength(1);
  });

  it("is unknown when the core ends under a long command", async () => {
    vi.useFakeTimers();
    const h = harness();
    const reply = h.connection.start("start");
    h.calls[0]!.fail(new ReadExpiredError());
    await settle();
    h.end();
    await vi.advanceTimersByTimeAsync(500);
    await expect(reply).resolves.toEqual({ status: "unknown", gone: true });
    expect(h.calls).toHaveLength(1);
  });

  it("bounds a Stop with a deadline to it", async () => {
    vi.useFakeTimers({ now: 1_000_000 });
    const h = harness();
    const reply = h.connection.stop("quit", 1_005_000);
    expect(h.calls[0]).toMatchObject({
      body: { kind: "quit", deadlineMillis: "1005000" },
      timeoutMs: 7000,
    });
    h.calls[0]!.answer({ status: "done", state: state("2") });
    await readBack(h);
    await expect(reply).resolves.toMatchObject({ status: "done" });
  });

  it("sends the events of the host in their order", async () => {
    const h = harness();
    const slept = h.connection.signal("sleep");
    const woke = h.connection.signal("wake");
    await settle();
    expect(h.calls.map((item) => item.body)).toEqual([{ kind: "sleep" }]);
    h.calls[0]!.answer({ status: "done" });
    await settle();
    expect(h.calls.map((item) => item.body)).toEqual([
      { kind: "sleep" },
      { kind: "wake" },
    ]);
    h.calls[1]!.answer({ status: "done" });
    await expect(slept).resolves.toMatchObject({ status: "done" });
    await expect(woke).resolves.toMatchObject({ status: "done" });
  });

  it("sends an event that never left again, before the next one", async () => {
    vi.useFakeTimers({ now: 1_000_000 });
    const h = harness();
    const woke = h.connection.signal("wake");
    const slept = h.connection.signal("sleep");
    await vi.advanceTimersByTimeAsync(0);
    h.calls[0]!.fail(new RequestNotSentError());
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.calls.map((item) => item.body)).toEqual([
      { kind: "wake" },
      { kind: "wake" },
    ]);
    h.calls[1]!.answer({ status: "done" });
    await expect(woke).resolves.toMatchObject({ status: "done" });
    await vi.advanceTimersByTimeAsync(0);
    expect(h.calls[2]!.body).toEqual({ kind: "sleep" });
    // An ended core is asked nothing more.
    h.end();
    h.calls[2]!.fail(new RequestNotSentError());
    await expect(slept).resolves.toMatchObject({ unrun: true, gone: true });
    await vi.advanceTimersByTimeAsync(5_000);
    expect(h.calls).toHaveLength(3);
  });

  it("holds the newest state and gives each report once", async () => {
    vi.useFakeTimers({ now: 1_000_000 });
    const h = harness();
    const states: string[] = [];
    const reports: string[] = [];
    h.connection.follow(
      (value) => states.push(value.sequence),
      (value) => reports.push(value.sequence),
    );
    expect(h.calls[0]).toMatchObject({
      method: "computer.connector.observe",
      body: { after: "0", deadlineMillis: "1014000" },
    });
    h.calls[0]!.answer(seen("2", { reports: [report("1")] }));
    await settle();
    expect(h.calls[1]).toMatchObject({ body: { after: "2" } });
    h.calls[1]!.answer(seen("5", { reports: [report("1"), report("2")] }));
    await settle();
    expect(states).toEqual(["2", "5"]);
    expect(reports).toEqual(["1", "2"]);
    // A state that did not move is asked about again only after a pause.
    h.calls[2]!.answer(seen("5"));
    await settle();
    expect(h.calls).toHaveLength(3);
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.calls).toHaveLength(4);
    const ended = h.connection.unfollow();
    h.calls[3]!.fail(new BridgeError("unknown", "client_closed"));
    await ended;
    expect(h.calls).toHaveLength(4);
  });

  it("goes on over a listener that throws, whichever it is", async () => {
    vi.useFakeTimers({ now: 1_000_000 });
    const h = harness();
    const heard: string[] = [];
    const lost = (value: { sequence: string }) => {
      heard.push(value.sequence);
      throw new Error("Object has been destroyed");
    };
    h.connection.follow(lost, lost);
    h.calls[0]!.answer(seen("2", { reports: [report("1"), report("2")] }));
    await settle();
    // Both reports and the state were given, and the next one is asked for.
    expect(heard).toEqual(["1", "2", "2"]);
    expect(h.calls[1]).toMatchObject({ body: { after: "2" } });
    h.calls[1]!.answer(seen("3", { running: true }));
    await settle();
    expect(heard.at(-1)).toBe("3");
    expect(h.connection.seen).toMatchObject({ running: true });
    expect(h.calls).toHaveLength(3);
  });

  it("keeps what Go last showed once the core is gone", async () => {
    const h = harness();
    const read = h.connection.read();
    h.calls[0]!.answer(seen("1", { running: true }));
    await expect(read).resolves.toMatchObject({ running: true });
    h.end();
    expect(h.connection.seen).toMatchObject({ running: true });
  });

  const session = {
    binding: report("1").binding,
    open: true,
  } as const;

  it("shows one session object per answer, only as long as it is shown", async () => {
    const h = harness();
    expect(h.connection.session).toBeUndefined();
    const look = async (over: Partial<ComputerConnectorObserved>) => {
      const read = h.connection.read();
      h.calls
        .at(-1)!
        .answer(seen(String(h.calls.length), { running: true, ...over }));
      await read;
    };
    await look({ session });
    const first = h.connection.session;
    expect(first).toEqual(session);
    expect(Object.isFrozen(first!.binding)).toBe(true);
    await look({ session, busy: true });
    expect(h.connection.session).toBe(first);
    // Open and not running: a start under way, or a close of unknown outcome.
    await look({ session, running: false });
    expect(h.connection.session).toBeUndefined();
    await look({
      session: { ...session, open: false, ended: "owner" },
      running: false,
    });
    expect(h.connection.session).toMatchObject({
      open: false,
      ended: "owner",
    });
    expect(h.connection.session).not.toBe(first);
    await look({});
    expect(h.connection.session).toBeUndefined();
  });

  it.each(["profileId", "backendGeneration"] as const)(
    "shows no session of another %s",
    async (field) => {
      const h = harness();
      const read = h.connection.read();
      h.calls[0]!.answer(
        seen("1", {
          running: true,
          session: {
            ...session,
            binding: { ...session.binding, [field]: "other" },
          },
        }),
      );
      await read;
      expect(h.connection.session).toBeUndefined();
    },
  );

  it("shows no session once the core is gone", async () => {
    const h = harness();
    const read = h.connection.read();
    h.calls[0]!.answer(seen("1", { session, running: true }));
    await read;
    expect(h.connection.session).toBeDefined();
    h.end();
    expect(h.connection.session).toBeUndefined();
  });
});

describe("whether the connector ran", () => {
  it("holds while a lost client is recovered, until a Stop of the owner is done", async () => {
    const h = harness();
    expect(h.connection.ran).toBeUndefined();
    let sequence = 0;
    const asks = async (work: Promise<unknown>, running: boolean) => {
      h.calls.at(-1)!.answer(started());
      await settle();
      sequence += 1;
      h.of("connector.observe")
        .at(-1)!
        .answer(seen(String(sequence), { running }));
      await work;
    };
    await asks(h.connection.start("start"), true);
    expect(h.connection.ran).toBe(true);
    const read = h.connection.read();
    sequence += 1;
    h.calls.at(-1)!.answer(seen(String(sequence), { starting: true }));
    await read;
    expect(h.connection.ran).toBe(true);
    await asks(h.connection.stop("owner"), false);
    expect(h.connection.ran).toBe(false);
  });
});
