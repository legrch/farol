import { describe, expect, it, vi } from "vitest";
import {
  createConnectorCommands,
  type ConnectorCommandPorts,
  type SaveAndConnectCommand,
} from "./command";
import { openAdmission } from "../../../tests/support/desktop-admission";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductConfigurationResult } from "../ipc/configuration/contract";

// A scripted answer of Go's connection owner: what the window is told of it.
// No core, process or key.
const identity = {
  operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
  buildId: "3".repeat(64),
};
const save: SaveAndConnectCommand = {
  kind: "connector.save-and-connect",
  ...identity,
  revision: 9,
  computerId: settings().computer.computerId,
  tunnelId: "tunnel_fixture",
  runtimeKey: "synthetic-private-key",
};
const evidence = {
  runtimeGeneration: "a".repeat(64),
  computerGeneration: "7",
  buildId: identity.buildId,
};
const state = { sequence: "1", document: "e30=", served: "none" };
const attempt = { requestId: "request", operationId: "operation" };

// What the shown document holds of the key: read before the command and after.
type Held = Readonly<{ credential: "stored" | "missing"; tunnelId: string }>;

function harness() {
  const readback = { available: true, computer: 1 };

  const profile = {
    buildId: identity.buildId,
    profileId: "p",
    backendGeneration: "core",
    runtimeId: "r",
    connectorGeneration: "4",
  };
  const shown: { held: Held | null } = { held: null };
  const document = () => {
    const value = settings();
    value.computer.generation = readback.computer;
    Object.assign(value.connectors.secureMcp, {
      generation: 4,
      tunnelId: save.tunnelId,
      credential: "stored",
      runtime: {
        state: "ready",
        runtimeGeneration: evidence.runtimeGeneration,
        connectorGeneration: 4,
        computerGeneration: readback.computer,
        buildId: identity.buildId,
        observedAt: "2026-10-10T00:00:00.000Z",
      },
    });
    if (shown.held) Object.assign(value.connectors.secureMcp, shown.held);
    return value;
  };
  const link = {
    session: { open: true, binding: profile },
    seen: {
      sequence: "1",
      running: true,
      unresolved: false,
      starting: false,
      busy: false,
      reserved: false,
      restoring: false,
      keepsStopping: false,
      restarts: [],
      reports: [],
      runtimeGeneration: evidence.runtimeGeneration,
    },
    start: vi.fn(),
    stop: vi.fn(),
    connect: vi.fn(),
  };
  const hurried = { count: 0 };
  const desktopAdmission = openAdmission(
    {
      engineDown: () => false,
    },
    undefined,
    () => {
      hurried.count += 1;
      return () => {
        hurried.count -= 1;
      };
    },
  );
  const inFlight: boolean[] = [];
  const observed: string[] = [];
  let core: ConnectorCommandPorts["connection"] = () => link;
  const commands = createConnectorCommands({
    connection: () => core(),
    desktopAdmission,
    setStartInFlight: (value) => inFlight.push(value !== null),
    operationsStore: () => ({ record() {} }) as never,
    configurationFailure: (error, connectorAttempt) => ({
      ok: false,
      error,
      snapshot: readback.available
        ? { status: "ready", settings: document() }
        : { status: "error", error: "SETTINGS_READ_FAILED" },
      ...(connectorAttempt ? { connectorAttempt } : {}),
    }),
    observeStatus: (moment) => observed.push(moment),
  });
  return {
    commands,
    readback,
    link,
    shown,
    desktopAdmission,
    hurried,
    inFlight,
    observed,
    gone: () => (core = () => null),
    replace: () => {
      const next = { ...link };
      core = () => next;
    },
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((settle) => (resolve = settle));
  return { promise, resolve };
}

const failure = (result: ProductConfigurationResult) =>
  result.ok ? "done" : result.error;

describe("the owner's connector commands", () => {
  it("hurries slow effects while a Stop runs, and for nothing else", async () => {
    const h = harness();
    // Counted here and judged below: a Stop keeps what its link throws.
    const during: number[] = [];
    h.link.start.mockImplementation(async () => {
      during.push(h.hurried.count);
      return { status: "refused" };
    });
    await h.commands.start(false);
    h.link.stop.mockImplementation(async () => {
      during.push(h.hurried.count);
      throw new Error("lost");
    });
    await h.commands.stop().catch(() => undefined);
    expect(during).toEqual([0, 1]);
    expect(h.hurried.count).toBe(0);
  });

  it("asks one start, holds the window's admission and tells the runtime", async () => {
    const h = harness();
    h.link.start.mockImplementation(async () => {
      expect(h.desktopAdmission.occupied("connector-task")).toBe(true);
      return { status: "done", answer: { status: "done", evidence, state } };
    });
    const result = await h.commands.start(false);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.runtime",
        state: "ready",
        computerGeneration: 7,
      },
    });
    expect(h.link.start.mock.calls).toEqual([["start"]]);
    expect(h.inFlight).toEqual([true, false]);
    expect(h.desktopAdmission.occupied("connector-task")).toBe(false);
  });

  it("asks a repair, and nothing while another command holds the window", async () => {
    const h = harness();
    h.link.start.mockResolvedValue({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(failure(await h.commands.start(true))).toBe(
      "AUTHORITY_CHANGE_IN_PROGRESS",
    );
    expect(h.link.start.mock.calls).toEqual([["repair"]]);
    const held = h.desktopAdmission.reserveAdmitted("connector-task");
    expect(failure(await h.commands.start(false))).toBe(
      "CONNECTOR_ALREADY_RUNNING",
    );
    held.release();
    expect(h.link.start).toHaveBeenCalledOnce();
  });

  it("tells the start limit by its own code, to Start, Repair and Save-and-connect", async () => {
    const h = harness();
    const limit = { status: "refused", code: "CONNECTOR_START_LIMIT" };
    h.link.start.mockResolvedValue(limit);
    expect(failure(await h.commands.start(false))).toBe(
      "CONNECTOR_START_LIMIT",
    );
    expect(failure(await h.commands.start(true))).toBe("CONNECTOR_START_LIMIT");
    // The time Go named for the next start reaches the window.
    const named = { ...limit, retryAtMillis: "1900000600000" };
    h.link.start.mockResolvedValue({ ...limit, answer: { ...named, state } });
    expect(await h.commands.start(false)).toMatchObject({
      error: "CONNECTOR_START_LIMIT",
      retryAtMillis: "1900000600000",
    });
    h.link.connect.mockResolvedValue({
      ...limit,
      answer: {
        ...named,
        step: "connection",
        credentials: "saved",
        connection: "refused",
        state,
      },
    });
    const saved = await h.commands.saveAndConnect(save, () => {});
    expect(failure(saved)).toBe("CONNECTOR_START_LIMIT");
    expect(saved).toMatchObject({ retryAtMillis: "1900000600000" });
    // A certain refusal: the key is saved and nothing was started.
    expect(saved.connectorSetup).toMatchObject({
      credentials: "saved",
      connection: "refused",
      stoppedAt: "connection",
      state: "refused",
      code: "CONNECTOR_START_LIMIT",
    });
  });

  it("asks the owner's Stop at once, whatever this window runs", async () => {
    const h = harness();
    h.link.stop.mockResolvedValue({ status: "done" });
    const held = h.desktopAdmission.reserveAdmitted("connector-task");
    expect((await h.commands.stop()).ok).toBe(true);
    expect(h.link.stop.mock.calls).toEqual([["owner"]]);
    // The other command still holds what it held.
    expect(h.desktopAdmission.occupied("connector-task")).toBe(true);
    held.release();
  });

  it("joins a second Stop, and starts nothing during one", async () => {
    const h = harness();
    const stop = deferred<object>();
    h.link.stop.mockReturnValueOnce(stop.promise);
    const held = h.desktopAdmission.reserveAdmitted("connector-task");
    const first = h.commands.stop();
    held.release();
    const second = h.commands.stop();
    expect(failure(await h.commands.start(false))).toBe(
      "CONNECTOR_ALREADY_RUNNING",
    );
    stop.resolve({ status: "done" });
    expect((await first).ok).toBe(true);
    expect((await second).ok).toBe(true);
    expect(h.link.stop).toHaveBeenCalledOnce();
    expect(h.link.start).not.toHaveBeenCalled();
    // The next one is a Stop of its own.
    h.link.stop.mockResolvedValueOnce({ status: "unknown" });
    expect(failure(await h.commands.stop())).toBe("CONNECTOR_STOP_UNCONFIRMED");
    expect(h.link.stop).toHaveBeenCalledTimes(2);
  });

  it("asks for the folder flow by its own words", async () => {
    const h = harness();
    h.link.stop.mockResolvedValue({ status: "done" });
    h.link.start.mockResolvedValue({
      status: "refused",
      code: "CONNECTOR_STOPPED_BY_OWNER",
    });
    expect((await h.commands.stop(true)).ok).toBe(true);
    expect(failure(await h.commands.start(false, true))).toBe(
      "CONNECTOR_STOPPED_BY_OWNER",
    );
    expect(h.link.stop.mock.calls).toEqual([["change"]]);
    expect(h.link.start.mock.calls).toEqual([["resume"]]);
  });

  it("sends the owner's Disconnect during the folder flow's Stop", async () => {
    const h = harness();
    const flows = deferred<object>();
    const his = deferred<object>();
    h.link.stop
      .mockReturnValueOnce(flows.promise)
      .mockReturnValueOnce(his.promise);
    const flow = h.commands.stop(true);
    const owner = h.commands.stop();
    // The flow's next one joins his.
    const joined = h.commands.stop(true);
    expect(h.link.stop.mock.calls).toEqual([["change"], ["owner"]]);
    flows.resolve({ status: "done" });
    expect((await flow).ok).toBe(true);
    expect(failure(await h.commands.start(false, true))).toBe(
      "CONNECTOR_ALREADY_RUNNING",
    );
    his.resolve({ status: "unknown" });
    expect(failure(await owner)).toBe("CONNECTOR_STOP_UNCONFIRMED");
    expect(await joined).toBe(await owner);
    expect(h.link.start).not.toHaveBeenCalled();
  });

  it("shows a successful start without runtime evidence", async () => {
    const h = harness();
    h.link.start.mockResolvedValue({
      status: "done",
      answer: { status: "done", state },
    });
    const start = await h.commands.start(false);
    expect(start.ok).toBe(true);
    expect(start).not.toHaveProperty("evidence");
  });

  it.each(["start", "repair", "save and connect"])(
    "asks Go's Stop while a %s is pending and ends both receipts",
    async (kind) => {
      const h = harness();
      const started = deferred<object>();
      const stopped = deferred<object>();
      h.link.start.mockReturnValueOnce(started.promise);
      h.link.connect.mockReturnValueOnce(started.promise);
      h.link.stop.mockReturnValueOnce(stopped.promise);
      const starting =
        kind === "save and connect"
          ? h.commands.saveAndConnect(save, () => {})
          : h.commands.start(kind === "repair");
      const stopping = h.commands.stop();
      // Go has the Stop before the start has answered anything.
      expect(h.link.stop.mock.calls).toEqual([["owner"]]);
      const answer = { status: "refused", code: "CONNECTOR_START_FAILED" };
      started.resolve({
        ...answer,
        answer: {
          ...answer,
          step: "connection",
          credentials: "saved",
          connection: "refused",
          state,
        },
      });
      await Promise.resolve();
      expect(h.desktopAdmission.occupied("connector-task")).toBe(true);
      stopped.resolve({ status: "done" });
      expect((await stopping).ok).toBe(true);
      const result = await starting;
      expect(failure(result)).toBe("CONNECTOR_START_FAILED");
      expect(result).not.toHaveProperty("connectorAttempt");
      expect(h.observed).toEqual(["stopping", "stopped", "stopped"]);
      expect(h.desktopAdmission.occupied("connector-task")).toBe(false);
    },
  );

  it.each([
    [undefined, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"],
    ["CONNECTOR_START_FAILED", "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"],
    ["SETTINGS_WRITE_FAILED", "SETTINGS_WRITE_FAILED"],
  ])("never reads an unknown start (%s) as a refusal", async (code, shown) => {
    const h = harness();
    h.link.start.mockResolvedValue({ status: "unknown", code });
    expect(failure(await h.commands.start(false))).toBe(shown);
    expect(h.link.start).toHaveBeenCalledOnce();
  });

  it("reads a start whose record Go refused as not saved", async () => {
    const h = harness();
    h.link.start.mockResolvedValue({
      status: "refused",
      code: "SETTINGS_WRITE_FAILED",
    });
    expect(failure(await h.commands.start(false))).toBe("SETTINGS_NOT_SAVED");
  });

  it("carries the identities of an open whose answer Go lost", async () => {
    const h = harness();
    h.link.start.mockResolvedValue({
      status: "unknown",
      code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      answer: { attempt: { ...attempt, unknown: true } },
    });
    expect(await h.commands.start(false)).toMatchObject({
      connectorAttempt: {
        method: "computer.connector.open",
        ...attempt,
        outcome: "unknown",
      },
    });
  });

  it("asks the owner's Stop once and looks at the status around it", async () => {
    const h = harness();
    h.link.stop.mockResolvedValueOnce({ status: "done" });
    expect((await h.commands.stop()).ok).toBe(true);
    expect(h.link.stop.mock.calls).toEqual([["owner"]]);
    expect(h.observed).toEqual(["stopping", "stopped"]);
    h.link.stop.mockResolvedValueOnce({ status: "unknown" });
    expect(failure(await h.commands.stop())).toBe("CONNECTOR_STOP_UNCONFIRMED");
  });

  it("says that the settings are unavailable without a core", async () => {
    const h = harness();
    h.gone();
    expect(failure(await h.commands.start(false))).toBe("SETTINGS_UNAVAILABLE");
    expect(failure(await h.commands.stop())).toBe("SETTINGS_UNAVAILABLE");
    expect(failure(await h.commands.saveAndConnect(save, () => {}))).toBe(
      "SETTINGS_UNAVAILABLE",
    );
  });
});

describe("save and connect as one command of Go", () => {
  const binding = {
    buildId: identity.buildId,
    profileId: "p",
    backendGeneration: "core",
    runtimeId: "r",
    connectorGeneration: "4",
  };
  const polling = { binding, state: "recent", observedAtMillis: "1234567" };
  const answered = (
    status: "done" | "refused" | "unknown",
    step: string,
    more: object = {},
  ) => ({
    status,
    ...more,
    answer: {
      status,
      step,
      state,
      credentials: "saved",
      connection: "connected",
      recoveryDisposition: "cleared",
      ...more,
    },
  });

  it("leaves a lost saved-key intention unknown and never guesses a credential change", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue({ status: "unknown" });
    const got = await h.commands.saveAndConnect(
      {
        ...save,
        runtimeKey: "",
        revision: 9,
        computerId: settings().computer.computerId,
      },
      vi.fn(),
    );
    expect(h.link.connect.mock.calls).toEqual([
      [
        {
          tunnelId: save.tunnelId,
          revision: "9",
          computerId: settings().computer.computerId,
        },
      ],
    ]);
    expect(got.connectorSetup).toMatchObject({
      state: "unknown",
      stoppedAt: "saved-connection",
      credentials: "not-started",
      connection: "unknown",
    });
  });

  it("does not accept an unchecked completion for this revision", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("done", "complete", { evidence }),
    );
    const got = await h.commands.saveAndConnect(
      { ...save, revision: 9, computerId: settings().computer.computerId },
      vi.fn(),
    );
    expect(got.connectorSetup).toMatchObject({
      state: "unknown",
      code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
    });
    expect(h.link.connect).toHaveBeenCalledTimes(1);
  });

  it("a local check never implies external verification or a key write", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("done", "saved-complete", {
        recoveryDisposition: "kept",
        credentials: "not-started",
        polling,
        checkedRuntime: evidence.runtimeGeneration,
        checkedComputer: "1",
      }),
    );
    const got = await h.commands.saveAndConnect(
      {
        ...save,
        runtimeKey: "",
        revision: 9,
        computerId: settings().computer.computerId,
      },
      vi.fn(),
    );
    expect(got).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.polling",
        computerGeneration: 1,
        state: "recent",
        runtimeGeneration: evidence.runtimeGeneration,
      },
      connectorSetup: {
        state: "completed",
        stoppedAt: "saved-complete",
        credentials: "not-started",
        connection: "connected",
        externalVerification: "not-proven",
      },
    });
    expect(h.link.connect).toHaveBeenCalledTimes(1);
  });

  it.each([
    "core",
    "settings",
    "generation",
    "session",
    "runtime",
    "missing generation",
  ] as const)(
    "keeps completion without crossed polling after a change of %s",
    async (change) => {
      const h = harness();
      h.link.connect.mockImplementation(async () => {
        if (change === "core") h.replace();
        if (change === "settings") h.readback.available = false;
        if (change === "session")
          h.link.session.binding.backendGeneration = "other";
        if (change === "generation") h.readback.computer = 2;
        if (change === "runtime")
          h.link.seen.runtimeGeneration = "e".repeat(64);
        return answered("done", "complete", {
          polling,
          checkedRuntime: evidence.runtimeGeneration,
          checkedComputer: change === "missing generation" ? undefined : "1",
        });
      });
      const got = await h.commands.saveAndConnect(save, vi.fn());
      expect(got).toMatchObject({
        ok: true,
        connectorSetup: {
          state: "completed",
          credentials: "saved",
          connection: "connected",
        },
      });
      expect(got).not.toHaveProperty("evidence");
    },
  );

  it.each(["health", "saved-health"])(
    "keeps a local start when %s fails",
    async (step) => {
      const h = harness();
      const credentials = step === "health" ? "saved" : "not-started";
      h.link.connect.mockResolvedValue(
        answered("refused", step, {
          credentials,
          connection: "connected",
          recoveryDisposition: step === "health" ? "cleared" : "kept",
          code: "CONNECTOR_POLLING_EXPIRED",
        }),
      );
      const result = await h.commands.saveAndConnect(
        { ...save, runtimeKey: step === "health" ? save.runtimeKey : "" },
        vi.fn(),
      );
      expect(result.connectorSetup).toMatchObject({
        state: "refused",
        stoppedAt: step,
        credentials,
        connection: "connected",
        externalVerification: "not-proven",
      });
    },
  );

  it("keeps the engine settlement only for an unanswered replacement Stop", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("unknown", "stop", {
        code: "CONNECTOR_STOP_UNCONFIRMED",
        credentials: "not-started",
        connection: "not-started",
        recoveryDisposition: "kept",
        stopSettles: true,
      }),
    );
    expect(
      (await h.commands.saveAndConnect(save, vi.fn())).connectorSetup,
    ).toMatchObject({ state: "unknown", stoppedAt: "stop", stopSettles: true });
  });

  it("sends what was entered once and receipts both steps", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("done", "complete", {
        polling,
        checkedRuntime: evidence.runtimeGeneration,
        checkedComputer: "1",
      }),
    );
    const recovered = vi.fn();
    const result = await h.commands.saveAndConnect(save, recovered);
    expect(h.link.connect.mock.calls).toEqual([
      [
        {
          revision: "9",
          computerId: settings().computer.computerId,
          tunnelId: "tunnel_fixture",
          key: "synthetic-private-key",
        },
      ],
    ]);
    expect(result.connectorSetup).toMatchObject({
      state: "completed",
      stoppedAt: "complete",
      credentials: "saved",
      connection: "connected",
      code: null,
    });
    expect(JSON.stringify(result)).not.toContain("synthetic-private-key");
    expect(recovered.mock.calls).toEqual([[null]]);
  });

  it.each([
    ["connection", "SETTINGS_NOT_SAVED_KEY_SAVED"],
    ["credentials", "SETTINGS_NOT_SAVED"],
  ])("says what a write refused at %s had saved", async (step, shown) => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("refused", step, {
        code: step === "connection" ? shown : "SETTINGS_WRITE_FAILED",
        credentials: step === "connection" ? "saved" : "refused",
        connection: step === "connection" ? "refused" : "not-started",
      }),
    );
    const result = await h.commands.saveAndConnect(save, () => {});
    expect(failure(result)).toBe(shown);
    expect(result.connectorSetup).toMatchObject({
      stoppedAt: step,
      code: shown,
    });
  });

  it("names the key change it means to settle", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(answered("done", "complete"));
    await h.commands.saveAndConnect(
      {
        ...save,
        recovery: { generation: 3, revision: 9, tunnelId: null },
      },
      () => {},
    );
    expect(h.link.connect.mock.calls[0]![0]).toEqual({
      tunnelId: "tunnel_fixture",
      key: "synthetic-private-key",
      revision: "9",
      computerId: settings().computer.computerId,
      recovery: { generation: "3", revision: "9" },
    });
  });

  it.each([
    [
      "refused",
      "credential-admission",
      "AUTHORITY_CHANGE_IN_PROGRESS",
      ["not-started", "not-started"],
    ],
    [
      "refused",
      "credential-admission",
      "AUTHORITY_STOP_UNFINISHED",
      ["not-started", "not-started"],
    ],
    [
      "unknown",
      "credentials",
      "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
      ["unknown", "not-started"],
    ],
    [
      "refused",
      "connection-admission",
      "AUTHORITY_CHANGE_IN_PROGRESS",
      ["saved", "not-started"],
    ],
    ["refused", "connection", "CONNECTOR_DOCTOR_FAILED", ["saved", "refused"]],
    [
      "refused",
      "connection",
      "CONNECTOR_RUNTIME_UNREACHABLE",
      ["saved", "refused"],
    ],
    [
      "unknown",
      "connection",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ["saved", "unknown"],
    ],
  ] as const)(
    "receipts a %s end at %s",
    async (status, step, code, [credentials, connection]) => {
      const h = harness();
      h.link.connect.mockResolvedValue(
        answered(status, step, {
          code,
          credentials,
          connection,
          recoveryDisposition:
            credentials === "not-started" ? "kept" : "cleared",
        }),
      );
      const recovered = vi.fn();
      const result = await h.commands.saveAndConnect(save, recovered);
      expect(result.connectorSetup).toMatchObject({
        state: status,
        stoppedAt: step,
        credentials,
        connection,
        code,
      });
      expect(failure(result)).toBe(code);
      expect(recovered).toHaveBeenCalledTimes(
        step === "credential-admission" ? 0 : 1,
      );
    },
  );

  it("reports neither step started when the request never left", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue({ status: "refused" });
    expect(
      (await h.commands.saveAndConnect(save, () => {})).connectorSetup,
    ).toMatchObject({
      stoppedAt: "credential-admission",
      credentials: "not-started",
      connection: "not-started",
    });
  });

  it("keeps an answer that never came unknown", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue({ status: "unknown" });
    const recovered = vi.fn();
    expect(
      (await h.commands.saveAndConnect(save, recovered)).connectorSetup,
    ).toMatchObject({
      state: "unknown",
      code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
    });
    expect(recovered).not.toHaveBeenCalled();
    expect(h.link.connect).toHaveBeenCalledOnce();
  });

  const missing: Held = { credential: "missing", tunnelId: "tunnel_fixture" };
  const stored: Held = { credential: "stored", tunnelId: "tunnel_fixture" };
  it.each<[string, Held, Held, string, string, string]>([
    [
      "a key that appeared for this tunnel",
      missing,
      stored,
      "credentials",
      "unknown",
      "unknown",
    ],
    [
      "a key still missing",
      missing,
      missing,
      "credentials",
      "unknown",
      "unknown",
    ],
    ["a replaced key", stored, stored, "credentials", "unknown", "unknown"],
    [
      "a key of another tunnel",
      missing,
      { credential: "stored", tunnelId: "tunnel_other" },
      "credentials",
      "unknown",
      "unknown",
    ],
  ])(
    "keeps a lost save unknown despite %s",
    async (_name, before, after, stoppedAt, credentials, connection) => {
      const h = harness();
      h.shown.held = before;
      h.link.connect.mockImplementation(async () => {
        h.shown.held = after;
        return { status: "unknown" };
      });
      expect(
        (await h.commands.saveAndConnect(save, () => {})).connectorSetup,
      ).toMatchObject({
        state: "unknown",
        stoppedAt,
        credentials,
        connection,
        code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
      });
      expect(h.link.connect).toHaveBeenCalledOnce();
    },
  );

  it("keeps the saved key of a connect whose start a Stop withdrew", async () => {
    const h = harness();
    const connect = deferred<object>();
    h.link.connect.mockReturnValueOnce(connect.promise);
    h.link.stop.mockResolvedValueOnce({ status: "done" });
    const connecting = h.commands.saveAndConnect(save, () => {});
    const stopping = h.commands.stop();
    connect.resolve(
      answered("refused", "connection", {
        connection: "refused",
        code: "CONNECTOR_START_FAILED",
      }),
    );
    expect((await stopping).ok).toBe(true);
    expect((await connecting).connectorSetup).toMatchObject({
      state: "refused",
      stoppedAt: "connection",
      credentials: "saved",
      connection: "refused",
      code: "CONNECTOR_START_FAILED",
    });
  });

  it("asks nothing of Go while a command holds the window", async () => {
    const h = harness();
    const held = h.desktopAdmission.reserveAdmitted("connector-task");
    expect(
      (await h.commands.saveAndConnect(save, () => {})).connectorSetup,
    ).toMatchObject({
      stoppedAt: "credential-admission",
      code: "CONNECTOR_ALREADY_RUNNING",
    });
    held.release();
    expect(h.link.connect).not.toHaveBeenCalled();
  });
});
