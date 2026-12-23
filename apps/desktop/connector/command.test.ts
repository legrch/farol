import { describe, expect, it, vi } from "vitest";
import {
  createConnectorCommands,
  type ConnectorCommandPorts,
  type SaveAndConnectCommand,
} from "./command";
import { openAdmission } from "../../../tests/support/desktop-admission";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";

// A scripted answer of Go's connection owner: what the window is told of it.
// No core, process or key.
const identity = {
  operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
  buildId: "3".repeat(64),
};
const save: SaveAndConnectCommand = {
  kind: "connector.save-and-connect",
  ...identity,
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
  const shown: { held: Held | null } = { held: null };
  const document = () => {
    const value = settings();
    if (shown.held) Object.assign(value.connectors.secureMcp, shown.held);
    return value;
  };
  const link = {
    start: vi.fn(),
    stop: vi.fn(),
    connect: vi.fn(),
  };
  const busy = () => false;
  const desktopAdmission = openAdmission({
    chatGptReadonlyTask: busy,
    directChatStart: busy,
    chatGptAttachmentTask: busy,
    workspaceEdit: busy,
    codexAgent: busy,
    hostCheck: busy,
    connectorStart: busy,
  });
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
      snapshot: { status: "ready", settings: document() },
      ...(connectorAttempt ? { connectorAttempt } : {}),
    }),
    observeStatus: (moment) => observed.push(moment),
  });
  return {
    commands,
    link,
    shown,
    desktopAdmission,
    inFlight,
    observed,
    gone: () => (core = () => null),
  };
}

const failure = (result: ProductConfigurationResult) =>
  result.ok ? "done" : result.error;

describe("the owner's connector commands", () => {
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
    expect(failure(await h.commands.stop())).toBe("CONNECTOR_ALREADY_RUNNING");
    held.release();
    expect(h.link.start).toHaveBeenCalledOnce();
    expect(h.link.stop).not.toHaveBeenCalled();
  });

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
  const answered = (
    status: "done" | "refused" | "unknown",
    step: string,
    more: object = {},
  ) => ({ status, ...more, answer: { status, step, state, ...more } });

  it("sends what was entered once and receipts both steps", async () => {
    const h = harness();
    h.link.connect.mockResolvedValue(
      answered("done", "complete", { evidence }),
    );
    const recovered = vi.fn();
    const result = await h.commands.saveAndConnect(save, recovered);
    expect(h.link.connect.mock.calls).toEqual([
      [{ tunnelId: "tunnel_fixture", key: "synthetic-private-key" }],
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
      "unknown",
      "connection",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ["saved", "unknown"],
    ],
  ] as const)(
    "receipts a %s end at %s",
    async (status, step, code, [credentials, connection]) => {
      const h = harness();
      h.link.connect.mockResolvedValue(answered(status, step, { code }));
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
      "connection",
      "saved",
      "unknown",
    ],
    [
      "a key still missing",
      missing,
      missing,
      "credentials",
      "unknown",
      "not-started",
    ],
    ["a replaced key", stored, stored, "credentials", "unknown", "not-started"],
    [
      "a key of another tunnel",
      missing,
      { credential: "stored", tunnelId: "tunnel_other" },
      "credentials",
      "unknown",
      "not-started",
    ],
  ])(
    "shows of a lost answer what %s settles",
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
