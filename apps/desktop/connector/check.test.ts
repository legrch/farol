import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  ProductSettings,
  SeparateAppVerificationScope,
} from "../../../src/pkg/product-settings/contract";
import { separateAppVerificationScopeCurrent } from "../../../src/pkg/product-settings/verification";
import { currentConnectorAttachment } from "./wait";
import { connectorVerificationProof } from "./proof";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import { connectorCheckHost } from "../../../tests/support/connector-check-ports";
import { ConnectionCheckRefusal, connectionCheckDigest } from "./connection";
import {
  connectorAppBindingCurrent,
  createConnectorCheck,
  type ConnectorAppVerificationBinding,
} from "./check";
import {
  openAdmission,
  openFacts,
} from "../../../tests/support/desktop-admission";

// The explicit check coordinator is scripted: its own claim/prepare/advance
// protocol is tested with the coordinator. This file covers what the host adds
// around it, namely refusal order, admission reservations, the late reads
// across each await, and publication of the attachment after a first check.
type RunArguments = [
  { kind: string; operationId: string; taskId: string },
  unknown,
  () => Promise<unknown>,
];
const run = vi.hoisted(() => ({
  impl: null as null | ((...values: unknown[]) => Promise<unknown>),
}));
vi.mock("./connection", async (original) => ({
  ...(await original<object>()),
  runExplicitConnectionCheck: (...values: unknown[]) => run.impl!(...values),
}));

const operationId = "0311add3-b03c-4f89-b916-aea6a0a39242";
const challengeValue = "00000000-0000-4000-8000-000000000003";
const receiptSha256 = "f".repeat(64);
const command = {
  kind: "connector.test-connection" as const,
  operationId,
  taskId: "",
};

/** The settings of an app whose attachment has not been proven yet, or one that
 * already has it. */
function settingsFor(mode: "pending" | "attached") {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  connector.appVerificationPending = false;
  settings.setup.connect.outcomeUnknown = false;
  if (mode === "pending") {
    connector.attachment = null;
    connector.challenge = {
      value: challengeValue,
      challengeSha256: connectionCheckDigest(challengeValue),
      runtimeGeneration: connector.runtime!.runtimeGeneration,
      computerGeneration: 1,
      buildId: fixtureBuildId,
      preparedAt: "2026-01-01T00:00:00.000Z",
    };
  } else {
    connector.challenge = null;
  }
  return settings;
}

function build(mode: "pending" | "attached" = "pending") {
  const settings = settingsFor(mode);
  const connector = settings.connectors.secureMcp;
  const events: string[] = [];
  const binding = {
    buildId: fixtureBuildId,
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: String(connector.generation),
  };
  type Receipt = { binding: typeof binding; challengeSha256: string };
  type Proof = {
    binding: typeof binding;
    receiptSha256: string;
    receipt?: Receipt & { workspaceId: string };
    catalogueReceipt?: Receipt & { workspaceCount: number };
  };
  const proofFor = (
    challengeSha256: string,
    workspaceId: string | null,
  ): Proof => ({
    binding,
    receiptSha256,
    ...(workspaceId === null
      ? { catalogueReceipt: { binding, challengeSha256, workspaceCount: 0 } }
      : { receipt: { binding, challengeSha256, workspaceId } }),
  });
  const state = {
    settings: settings as typeof settings,
    observed: { binding } as Record<string, unknown>,
    snapshotStatus: "ready" as "ready" | "error",
    quitAfterObserve: false,
  };
  const authenticated = {
    state: "authenticated" as const,
    binding: { sequence: 1, documentGeneration: 1 },
  };
  const route = {
    open: vi.fn(async () => ({ status: "opened" as const })),
    composerHoldsContent: vi.fn(async () => false),
    openTemporaryChat: vi.fn(async () => ({ status: "opened" as const })),
    captureManualTaskTarget: vi.fn(() => () => true),
    hasPendingReadinessDocument: vi.fn(() => false),
    observeSignInStatus: vi.fn(async () => authenticated),
    isCurrentSignInStatus: (value: unknown) => value === authenticated,
    captureConnectionCheckDocument: vi.fn(() => ({
      identity: "retained-physical-document",
      current: () => true,
    })),
    runReadonlyTask: vi.fn(async () => ({ state: "completed", code: null })),
  };
  const core = {
    backendAvailable: true,
    observeComputerConnectorVerification: vi.fn(async () => state.observed),
    claimConnectionCheck: vi.fn(),
    prepareConnectionCheck: vi.fn(),
    advanceConnectionCheck: vi.fn(),
    observeConnectionCheck: vi.fn(),
  };
  const owner = {
    snapshot: vi.fn(() =>
      state.snapshotStatus === "ready"
        ? { status: "ready" as const, settings: state.settings }
        : { status: "error" as const, error: "SETTINGS_READ_FAILED" },
    ),
    // Go's answers: the attachment it records and the claim it is asked about.
    attach: vi.fn(async (_body: Record<string, unknown>) => {
      events.push("attachment-recorded");
      const settings = state.settings.connectors.secureMcp;
      return {
        result: { ok: true, snapshot: owner.snapshot() },
        answer: {
          status: "done",
          evidence: {
            runtimeGeneration: settings.runtime!.runtimeGeneration,
            computerGeneration: "1",
            workspaceId: fixtureWorkspaceId,
            challengeSha256:
              settings.challenge?.challengeSha256 ??
              settings.attachment!.challengeSha256,
            receiptSha256,
          },
        },
      };
    }),
    attempted: vi.fn(async (_body: Record<string, unknown>) => ({
      result: { ok: true, snapshot: owner.snapshot() },
      answer: { status: "done", attempted: false },
    })),
    custody: vi.fn(
      (call: "attach" | "attempted", body: Record<string, unknown>): unknown =>
        owner[call](body),
    ),
    recordSecureMcpChallenge: vi.fn(async (input: Record<string, unknown>) => {
      events.push("challenge-minted");
      connector.challenge = {
        value: String(input.challenge),
        challengeSha256: connectionCheckDigest(String(input.challenge)),
        runtimeGeneration: String(input.runtimeGeneration),
        computerGeneration: Number(input.computerGeneration),
        buildId: String(input.buildId),
        preparedAt: "2026-01-01T00:00:00.000Z",
      };
      return { ok: true, snapshot: owner.snapshot() };
    }),
  };
  const runtime = {
    isRunning: vi.fn(() => true),
    hasUnresolvedEffect: vi.fn(() => false),
    getTunnelObservation: vi.fn(() => null as { state: string } | null),
  };
  const facts = openFacts();
  const admission = openAdmission(
    {
      chatGptReadonlyTask: () => false,
      directChatStart: () => false,
      chatGptAttachmentTask: () => false,
      workspaceEdit: () => false,
      codexAgent: () => false,
      hostCheck: () => false,
      connectorStart: () => false,
      engineRestart: () => false,
      engineDown: () => false,
    },
    facts,
  );
  const reservations: string[] = [];
  const reserveAdmitted = admission.reserveAdmitted.bind(admission);
  vi.spyOn(admission, "reserveAdmitted").mockImplementation((kind, purpose) => {
    reservations.push(kind);
    return reserveAdmitted(kind, purpose);
  });
  const window = { isDestroyed: vi.fn(() => false) };
  const connection = {
    sample: vi.fn(async () => ({ sampled: true })),
  };
  const fixture: Record<string, unknown> = {
    configuration: owner,
    secureMcpConnectorRuntime: runtime,
    desktopGoCore: core,
    chatGptRoute: route,
    window,
    selectedTaskId: "",
    liveTaskRoutes: new Map(),
    desktopAdmission: admission,
    buildIdentity: { buildId: fixtureBuildId },
    randomUUID: () => "00000000-0000-4000-8000-0000000000aa",
    connectorVerificationProof,
    configurationFailure: (error: string) => ({ ok: false, error }),
    embeddedBrowserEnabled: () => true,
    connectorConnection: connection,
    currentConnectionStatus: vi.fn(),
  };
  const check = createConnectorCheck(connectorCheckHost(fixture));
  /** Maps a refusal thrown by the capture as the coordinator does. */
  run.impl = async (...values: unknown[]) => {
    const [cmd, , capture] = values as RunArguments;
    try {
      await capture();
    } catch (error) {
      if (error instanceof ConnectionCheckRefusal)
        return {
          state: "refused",
          operationId: cmd.operationId,
          code: error.code,
        };
      throw error;
    }
    // Go retains the receipt once a first check is verified.
    state.observed = proofFor(
      connector.challenge?.challengeSha256 ??
        connector.attachment!.challengeSha256,
      settings.computer.workspaces.length === 0 ? null : fixtureWorkspaceId,
    );
    return {
      state: "verified",
      operationId: cmd.operationId,
      receiptDigest: "d".repeat(64),
      retained: false,
    };
  };
  const replaceSettings = (change: (next: typeof settings) => void) => {
    const next = structuredClone(state.settings);
    change(next);
    state.settings = next;
  };
  return {
    check,
    fixture,
    replaceSettings,
    settings,
    connector,
    owner,
    runtime,
    core,
    route,
    window,
    connection,
    admission,
    facts,
    reservations,
    events,
    state,
    proofFor,
    binding,
  };
}
type Fixture = ReturnType<typeof build>;

const failure = (error: string) => ({ ok: false, error });
/** The attachment publications. A check publishes under the connector
 * admission it already holds for its Send, so it reserves none of its own. */
const publications = (f: Fixture) => f.owner.attach.mock.calls.length;

afterEach(() => {
  vi.restoreAllMocks();
  run.impl = null;
});

type Json = Record<string, unknown>;

// Go judges the binding of an app check before the claim; what this process
// still asks of it for the page and the receipt has to answer the same.
// `modules/computer/domain/settings/binding_test.go` replays these rows too.
describe("the binding rules this process shares with Go", () => {
  const table = JSON.parse(
    readFileSync(
      new URL("../../../tests/fixtures/app-scope-cases.json", import.meta.url),
      "utf8",
    ),
  ) as {
    document: Json;
    scope: ConnectorAppVerificationBinding & { appName: string };
    bases: Record<string, Json>;
    cases: {
      name: string;
      base: string;
      set: Json;
      attachment: boolean;
      current: boolean;
      separate: boolean;
    }[];
  };

  it.each(table.cases)("$name", ({ base, set, ...answer }) => {
    const settings = structuredClone(table.document);
    for (const [path, value] of [
      ...Object.entries(table.bases[base]!),
      ...Object.entries(set),
    ]) {
      const names = path.split(".");
      const last = names.pop()!;
      const at = names.reduce((held, name) => held[name] as Json, settings);
      at[last] = structuredClone(value);
    }
    const saved = settings as unknown as ProductSettings;
    const separate: SeparateAppVerificationScope = {
      ...table.scope,
      ownerAuthorized: true,
    };
    const { buildId } = table.scope;
    expect({
      attachment: currentConnectorAttachment(saved, buildId) !== null,
      current: connectorAppBindingCurrent(saved, table.scope),
      separate: separateAppVerificationScopeCurrent(saved, separate, buildId),
    }).toEqual({
      attachment: answer.attachment,
      current: answer.current,
      separate: answer.separate,
    });
  });
});

describe("connectorAppBindingCurrent", () => {
  function expected(f: Fixture): ConnectorAppVerificationBinding {
    return {
      tunnelId: f.connector.tunnelId!,
      connectorGeneration: f.connector.generation,
      computerGeneration: f.settings.computer.generation,
      runtimeGeneration: f.connector.runtime!.runtimeGeneration,
      challengeSha256: f.connector.challenge!.challengeSha256,
      buildId: fixtureBuildId,
      workspaceId: fixtureWorkspaceId,
      appName: "Farol Dev",
    };
  }

  it("accepts the exact binding, with or without the app name", () => {
    const f = build();
    expect(connectorAppBindingCurrent(f.settings, expected(f))).toBe(true);
    const { appName: _appName, ...withoutApp } = expected(f);
    expect(connectorAppBindingCurrent(f.settings, withoutApp)).toBe(true);
  });

  it.each([
    [
      "computer generation",
      (f: Fixture) => void (f.settings.computer.generation += 1),
    ],
    ["tunnel id", (f: Fixture) => void (f.connector.tunnelId = "other-tunnel")],
    [
      "connector generation",
      (f: Fixture) => void (f.connector.generation += 1),
    ],
    [
      "runtime generation",
      (f: Fixture) =>
        void (f.connector.runtime!.runtimeGeneration = "f".repeat(64)),
    ],
    [
      "runtime build",
      (f: Fixture) => void (f.connector.runtime!.buildId = "e".repeat(64)),
    ],
    [
      "challenge",
      (f: Fixture) =>
        void (f.connector.challenge!.challengeSha256 = "e".repeat(64)),
    ],
    [
      "selected app",
      (f: Fixture) => void (f.connector.chatgptApp!.name = "Other"),
    ],
    [
      "workspace selection",
      (f: Fixture) => void (f.settings.computer.workspaces = []),
    ],
  ])("rejects a changed %s", (_name, change) => {
    const f = build();
    const binding = expected(f);
    change(f);
    expect(connectorAppBindingCurrent(f.settings, binding)).toBe(false);
  });

  it("falls back to the current attachment's challenge once the challenge is consumed", () => {
    const f = build("attached");
    const binding: ConnectorAppVerificationBinding = {
      tunnelId: f.connector.tunnelId!,
      connectorGeneration: f.connector.generation,
      computerGeneration: f.settings.computer.generation,
      runtimeGeneration: f.connector.runtime!.runtimeGeneration,
      challengeSha256: f.connector.attachment!.challengeSha256,
      buildId: fixtureBuildId,
      workspaceId: fixtureWorkspaceId,
    };
    expect(connectorAppBindingCurrent(f.settings, binding)).toBe(true);
    expect(
      connectorAppBindingCurrent(f.settings, {
        ...binding,
        challengeSha256: "e".repeat(64),
      }),
    ).toBe(false);
  });
});

describe("checkSecureMcpAttachment", () => {
  it.each(["configuration", "secureMcpConnectorRuntime"])(
    "refuses a missing %s before reserving admission",
    async (name) => {
      const f = build();
      f.fixture[name] = null;
      expect(await f.check.checkSecureMcpAttachment()).toEqual(
        failure("SETTINGS_UNAVAILABLE"),
      );
      expect(f.reservations).toEqual([]);
    },
  );

  it("refuses while a connector task is running, and leaves that task's reservation alone", async () => {
    const f = build();
    const held = f.admission.reserveAdmitted("connector-task");
    f.reservations.length = 0;
    expect(await f.check.checkSecureMcpAttachment()).toEqual(
      failure("CONNECTOR_ALREADY_RUNNING"),
    );
    expect(f.reservations).toEqual([]);
    expect(f.admission.occupied("connector-task")).toBe(true);
    held.release();
  });

  it("holds connector admission while Go records and releases it afterwards", async () => {
    const f = build();
    let during: boolean | null = null;
    f.owner.attach.mockImplementationOnce((async () => {
      during = f.admission.occupied("connector-task");
      throw new Error("BRIDGE_THREW");
    }) as never);
    await expect(f.check.checkSecureMcpAttachment()).rejects.toThrow(
      "BRIDGE_THREW",
    );
    expect(during).toBe(true);
    expect(f.reservations).toEqual(["connector-task"]);
    expect(f.admission.occupied("connector-task")).toBe(false);
  });

  // Go reads the proof and judges it: the desktop only asks, with what it
  // alone knows.
  it("asks Go to record the attachment and returns its evidence", async () => {
    const f = build();
    const result = await f.check.checkSecureMcpAttachment(fixtureWorkspaceId);
    expect(f.owner.custody).toHaveBeenCalledExactlyOnceWith("attach", {
      wanted: { workspaceId: fixtureWorkspaceId },
    });
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.attachment",
        runtimeGeneration: f.connector.runtime!.runtimeGeneration,
        computerGeneration: 1,
        workspaceId: fixtureWorkspaceId,
        challengeSha256: f.connector.challenge!.challengeSha256,
        receiptSha256,
      },
    });
    expect(f.core.observeComputerConnectorVerification).not.toHaveBeenCalled();
  });

  it("names no folder, the checked binding and a stopped tunnel", async () => {
    const f = build();
    f.runtime.isRunning.mockReturnValue(false);
    await f.check.checkSecureMcpAttachment(null, {
      tunnelId: "tunnel",
      connectorGeneration: 2,
      computerGeneration: 3,
      runtimeGeneration: "runtime",
      challengeSha256: "digest",
      buildId: fixtureBuildId,
      workspaceId: null,
      appName: "Farol Dev",
    });
    expect(f.owner.custody).toHaveBeenCalledExactlyOnceWith("attach", {
      wanted: {},
      scope: {
        tunnelId: "tunnel",
        connectorGeneration: "2",
        computerGeneration: "3",
        runtimeGeneration: "runtime",
        challengeSha256: "digest",
        buildId: fixtureBuildId,
        appName: "Farol Dev",
      },
    });
  });

  it("returns Go's refusal, and reads an answer without evidence as none", async () => {
    const f = build();
    f.owner.attach.mockResolvedValueOnce({
      result: {
        ok: false,
        error: "CONNECTOR_ATTACHMENT_NOT_FOUND",
        snapshot: f.owner.snapshot(),
      },
      answer: { status: "refused" },
    } as never);
    expect(await f.check.checkSecureMcpAttachment()).toMatchObject(
      failure("CONNECTOR_ATTACHMENT_NOT_FOUND"),
    );
    f.owner.attach.mockResolvedValueOnce({
      result: { ok: true, snapshot: f.owner.snapshot() },
      answer: { status: "done" },
    } as never);
    expect(await f.check.checkSecureMcpAttachment()).toEqual(
      failure("CONNECTOR_ATTACHMENT_INVALID"),
    );
  });
});

describe("testConnectionCommand refusals before any claim", () => {
  it.each(["desktopGoCore", "configuration"])(
    "refuses a missing %s without reserving or reaching the coordinator",
    async (name) => {
      const f = build();
      f.fixture[name] = null;
      run.impl = vi.fn();
      expect(await f.check.testConnectionCommand(command)).toEqual(
        failure("CONNECTION_CHECK_HOST_NOT_READY"),
      );
      expect(run.impl).not.toHaveBeenCalled();
      expect(f.reservations).toEqual([]);
      expect(f.connection.sample).not.toHaveBeenCalled();
    },
  );

  it.each(["chatgpt-task", "connector-task"] as const)(
    "refuses while %s is held, before Go's first claim, leaving that hold alone",
    async (kind) => {
      const f = build();
      const held = f.admission.reserveAdmitted(kind);
      f.reservations.length = 0;
      run.impl = vi.fn();
      expect(await f.check.testConnectionCommand(command)).toEqual(
        failure("CHATGPT_TASK_IN_PROGRESS"),
      );
      expect(run.impl).not.toHaveBeenCalled();
      expect(f.reservations).toEqual([]);
      expect(f.admission.occupied(kind)).toBe(true);
      held.release();
    },
  );
});

describe("testConnectionCommand admission and sampling", () => {
  it.each([
    ["selected-task", "manual-diagnostic"],
    ["setup", null],
  ] as const)(
    "reserves both routes before the coordinator runs, with purpose for %s",
    async (origin, purpose) => {
      const f = build();
      let seen: unknown[] | null = null;
      run.impl = async (...values: unknown[]) => {
        seen = [
          f.admission.occupied("chatgpt-task"),
          f.admission.occupied("connector-task"),
          f.admission.connectorTaskAdmissionPurpose,
        ];
        return {
          state: "refused",
          operationId: (values[0] as { operationId: string }).operationId,
          code: "CONNECTION_CHECK_BLOCKED",
        };
      };
      await f.check.testConnectionCommand(command, origin);
      expect(seen).toEqual([true, true, purpose]);
      expect(f.reservations).toEqual(["chatgpt-task", "connector-task"]);
    },
  );

  it("claims and sends nothing while Go holds tasks off", async () => {
    const f = build();
    const leave = vi.fn(async () => undefined);
    const enter = vi.spyOn(f.facts, "enter").mockResolvedValueOnce({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    const coordinator = vi.fn(run.impl!);
    run.impl = coordinator;
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("AUTHORITY_CHANGE_IN_PROGRESS"),
    );
    expect(coordinator).not.toHaveBeenCalled();
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(f.owner.attach).not.toHaveBeenCalled();
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
    expect(f.admission.occupied("connector-task")).toBe(false);
    // The next check is admitted, and leaves its entry as it ends.
    enter.mockResolvedValueOnce({ entered: true, leave });
    expect(await f.check.testConnectionCommand(command)).toMatchObject({
      ok: true,
    });
    await vi.waitFor(() => expect(leave).toHaveBeenCalledOnce());
  });

  it("releases both and samples the connection afterwards, reporting its status", async () => {
    const f = build();
    let heldAtSample: boolean | null = null;
    f.connection.sample.mockImplementation((async () => {
      heldAtSample =
        f.admission.occupied("chatgpt-task") ||
        f.admission.occupied("connector-task");
      return { sampled: true };
    }) as never);
    await f.check.testConnectionCommand(command);
    await vi.waitFor(() =>
      expect(f.fixture.currentConnectionStatus).toHaveBeenCalled(),
    );
    expect(heldAtSample).toBe(false);
    expect(f.fixture.currentConnectionStatus).toHaveBeenCalledExactlyOnceWith({
      sampled: true,
    });
  });

  it("releases both, samples and rethrows when the coordinator throws", async () => {
    const f = build();
    run.impl = async () => {
      throw new Error("COORDINATOR_THREW");
    };
    await expect(f.check.testConnectionCommand(command)).rejects.toThrow(
      "COORDINATOR_THREW",
    );
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
    expect(f.admission.occupied("connector-task")).toBe(false);
    expect(f.connection.sample).toHaveBeenCalledOnce();
  });

  it.each(["resolves", "rejects"] as const)(
    "publishes the result while the Send is still running and releases admission only after it %s",
    async (ending) => {
      const f = build();
      let finish!: () => void;
      f.route.runReadonlyTask.mockImplementation(
        () =>
          new Promise((resolve, reject) => {
            finish = () =>
              ending === "resolves"
                ? resolve({ state: "completed", code: null })
                : reject(new Error("PAGE_GONE"));
          }) as never,
      );
      const inner = run.impl!;
      run.impl = async (...values: unknown[]) => {
        const [, , capture] = values as RunArguments;
        const browser = (await capture()) as {
          send(prompt: string, observer: object): Promise<unknown>;
        };
        // The coordinator verified on the receipt and returns with the Send
        // still pending; nobody awaits it.
        void browser.send("prompt", {}).catch(() => undefined);
        return inner(...values);
      };
      const result = await f.check.testConnectionCommand(command);
      // Published to the caller, evidence and attachment included.
      expect(result).toMatchObject({
        ok: true,
        evidence: { kind: "connector.connection-check" },
      });
      expect(f.owner.attach).toHaveBeenCalledOnce();
      // The turn is still running: no other task may overlap it.
      expect(f.admission.occupied("chatgpt-task")).toBe(true);
      expect(f.admission.occupied("connector-task")).toBe(true);
      expect(f.connection.sample).not.toHaveBeenCalled();
      // The attachment was written under the admission the check held, with no
      // admission of its own.
      expect(f.reservations).toEqual(["chatgpt-task", "connector-task"]);
      finish();
      await vi.waitFor(() =>
        expect(f.admission.occupied("chatgpt-task")).toBe(false),
      );
      expect(f.admission.occupied("connector-task")).toBe(false);
      await vi.waitFor(() =>
        expect(f.connection.sample).toHaveBeenCalledOnce(),
      );
    },
  );

  it("does not let a failing sample change the result or reject", async () => {
    const f = build("attached");
    f.connection.sample.mockRejectedValue(new Error("SAMPLE_FAILED"));
    run.impl = async (...values: unknown[]) => ({
      state: "verified",
      operationId,
      receiptDigest: "d".repeat(64),
      retained: true,
      ...(values.length === 0 ? {} : {}),
    });
    expect(await f.check.testConnectionCommand(command)).toMatchObject({
      ok: true,
    });
    await Promise.resolve();
    expect(f.fixture.currentConnectionStatus).not.toHaveBeenCalled();
  });
});

describe("testConnectionCommand prerequisites inside the first claim", () => {
  async function refused(f: Fixture, taskId = command.taskId) {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const result = await f.check.testConnectionCommand({ ...command, taskId });
    return { result, logged: error.mock.calls.map((call) => String(call[0])) };
  }
  const prerequisites = failure("CONNECTION_CHECK_PREREQUISITES_REQUIRED");

  it.each([
    [
      "the embedded browser is off",
      (f: Fixture) => void (f.fixture.embeddedBrowserEnabled = () => false),
      "CONNECTION_CHECK_HOST_NOT_READY",
    ],
    [
      "the desktop is closing",
      (f: Fixture) => void f.admission.beginQuit(),
      "CONNECTION_CHECK_HOST_NOT_READY",
    ],
    [
      "the selected task changed",
      (f: Fixture) => void (f.fixture.selectedTaskId = "other-task"),
      "CONNECTION_CHECK_HOST_NOT_READY",
    ],
    [
      "there is no browser route",
      (f: Fixture) => void (f.fixture.chatGptRoute = null),
      "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    ],
    [
      "the window is gone",
      (f: Fixture) => void (f.fixture.window = null),
      "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    ],
    [
      "the window is destroyed",
      (f: Fixture) => void f.window.isDestroyed.mockReturnValue(true),
      "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    ],
    [
      "Settings are unavailable",
      (f: Fixture) => void (f.state.snapshotStatus = "error"),
      "CONNECTION_CHECK_HOST_NOT_READY",
    ],
    [
      "no app is selected",
      (f: Fixture) => void (f.connector.chatgptApp = undefined as never),
      "CONNECTOR_APP_TARGET_REQUIRED",
    ],
    [
      "there is no tunnel",
      (f: Fixture) => void (f.connector.tunnelId = null),
      "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
    ],
    [
      "the runtime is unreachable",
      (f: Fixture) => void (f.connector.runtime!.state = "unreachable"),
      "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    ],
    [
      "the runtime outcome is unknown",
      (f: Fixture) => void (f.connector.runtime!.state = "outcome_unknown"),
      "CONNECTION_CHECK_SETUP_UNRESOLVED",
    ],
    [
      "the runtime is another build",
      (f: Fixture) => void (f.connector.runtime!.buildId = "e".repeat(64)),
      "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    ],
    [
      "a stopped connection left no runtime record",
      (f: Fixture) => {
        f.connector.runtime = null as never;
        f.runtime.isRunning.mockReturnValue(false);
      },
      "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    ],
    [
      "the runtime is not running",
      (f: Fixture) => void f.runtime.isRunning.mockReturnValue(false),
      "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    ],
    [
      "a stopped client waits for an unconfirmed Setup step",
      (f: Fixture) => {
        f.settings.setup.connect.outcomeUnknown = true;
        f.runtime.isRunning.mockReturnValue(false);
      },
      "CONNECTION_CHECK_SETUP_UNRESOLVED",
    ],
    [
      "a stopped client waits for its tunnel's outcome",
      (f: Fixture) => {
        f.runtime.getTunnelObservation.mockReturnValue({
          state: "outcome_unknown",
        });
        f.runtime.isRunning.mockReturnValue(false);
      },
      "CONNECTION_CHECK_SETUP_UNRESOLVED",
    ],
    [
      "the runtime has an unresolved effect",
      (f: Fixture) => void f.runtime.hasUnresolvedEffect.mockReturnValue(true),
      "CONNECTION_CHECK_SETUP_UNRESOLVED",
    ],
  ])("refuses with the matching cause when %s", async (_name, change, code) => {
    const f = build();
    change(f);
    const { result, logged } = await refused(f);
    expect(result).toEqual(failure(code));
    expect(
      logged.some((line) => line.startsWith("FAROL_CONNECTION_CHECK_REFUSED")),
    ).toBe(true);
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(f.core.observeComputerConnectorVerification).not.toHaveBeenCalled();
  });

  it.each([
    [
      "build=false",
      (f: Fixture) => void (f.connector.runtime!.buildId = "e".repeat(64)),
    ],
    [
      "computer=false",
      (f: Fixture) => void (f.connector.runtime!.computerGeneration += 1),
    ],
    [
      "connector=false",
      (f: Fixture) => void (f.connector.runtime!.connectorGeneration += 1),
    ],
    [
      "running=false",
      (f: Fixture) => void f.runtime.isRunning.mockReturnValue(false),
    ],
    [
      "unresolved=true",
      (f: Fixture) => void f.runtime.hasUnresolvedEffect.mockReturnValue(true),
    ],
  ])("names %s in a ready runtime's refusal", async (field, change) => {
    const f = build();
    change(f);
    const { logged } = await refused(f);
    const line = logged.find((entry) =>
      entry.startsWith("FAROL_CONNECTION_CHECK_REFUSED runtime "),
    );
    expect(line).toContain("state=ready");
    expect(line).toContain(field);
  });

  // Ping binds no document: it opens a fresh Temporary chat on the route it
  // was started on, as a best effort, and sends in whatever chat results.
  async function prepared(f: Fixture, origin?: "setup", taskId = "") {
    let browser: { prepareDocument: () => Promise<unknown> } | null = null;
    run.impl = async (...values: unknown[]) => {
      browser = (await (values as RunArguments)[2]()) as never;
      return {
        state: "refused",
        operationId,
        code: "CONNECTION_CHECK_BLOCKED",
      };
    };
    await f.check.testConnectionCommand({ ...command, taskId }, origin);
    expect(browser).not.toBeNull();
    return browser!.prepareDocument();
  }

  it("uses the selected task's own browser route, not the Setup route", async () => {
    const f = build();
    const taskRoute = {
      ...f.route,
      openTemporaryChat: vi.fn(async () => ({ status: "opened" as const })),
    };
    (f.fixture.liveTaskRoutes as Map<string, unknown>).set("task-a", taskRoute);
    f.fixture.selectedTaskId = "task-a";
    await prepared(f, undefined, "task-a");
    expect(taskRoute.openTemporaryChat).toHaveBeenCalledOnce();
    expect(f.route.openTemporaryChat).not.toHaveBeenCalled();
  });

  it("keeps the Setup route for Setup even while a task is selected", async () => {
    const f = build();
    f.fixture.selectedTaskId = "task-a";
    await prepared(f, "setup", "task-a");
    expect(f.route.openTemporaryChat).toHaveBeenCalledOnce();
  });

  // The owner's unsent text or attachment must never be left behind by a
  // navigation: nothing is navigated, cleared or sent, and the draft is reported.
  it("does not navigate or send when the current composer holds a draft or attachment", async () => {
    const f = build();
    f.route.composerHoldsContent.mockResolvedValue(true);
    let browser: { prepareDocument: () => Promise<unknown> } | null = null;
    run.impl = async (...values: unknown[]) => {
      browser = (await (values as RunArguments)[2]()) as never;
      return {
        state: "refused",
        operationId,
        code: "CONNECTION_CHECK_BLOCKED",
      };
    };
    await f.check.testConnectionCommand(command);
    await expect(browser!.prepareDocument()).rejects.toMatchObject({
      code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    });
    expect(f.route.composerHoldsContent).toHaveBeenCalledWith(
      expect.any(String),
    );
    expect(f.route.openTemporaryChat).not.toHaveBeenCalled();
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
  });

  it("opens a fresh Temporary chat only after finding the composer empty", async () => {
    const f = build();
    const order: string[] = [];
    f.route.composerHoldsContent.mockImplementation(async () => {
      order.push("read");
      return false;
    });
    f.route.openTemporaryChat.mockImplementation(async () => {
      order.push("navigate");
      return { status: "opened" } as never;
    });
    await prepared(f);
    expect(order).toEqual(["read", "navigate"]);
  });

  it("goes on in the current chat when a fresh Temporary chat cannot be opened", async () => {
    const f = build();
    f.route.openTemporaryChat.mockRejectedValue(new Error("navigation failed"));
    await expect(prepared(f)).resolves.toMatchObject({
      documentDigest: expect.any(String),
    });
    f.route.openTemporaryChat.mockResolvedValue({
      status: "unreachable",
    } as never);
    await expect(prepared(f)).resolves.toMatchObject({
      documentDigest: expect.any(String),
    });
  });

  it.each([
    [
      "an unresolved Setup connect",
      (f: Fixture) => void (f.settings.setup.connect.outcomeUnknown = true),
    ],
    [
      "a pending app verification",
      (f: Fixture) => void (f.connector.appVerificationPending = true),
    ],
  ])(
    "names %s as unresolved, not as a check still running",
    async (_name, change) => {
      const f = build();
      change(f);
      const result = await f.check.testConnectionCommand(command);
      expect(result).toEqual(failure("CONNECTION_CHECK_SETUP_UNRESOLVED"));
      expect(
        f.core.observeComputerConnectorVerification,
      ).not.toHaveBeenCalled();
    },
  );

  it("refuses a retained proof for a workspace other than the selection", async () => {
    const f = build("attached");
    f.state.observed = f.proofFor("c".repeat(64), "other-workspace");
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OWNER_CHANGED"),
    );
  });

  it("refuses when the challenge already holds a claim of the app check", async () => {
    const f = build();
    f.owner.attempted.mockResolvedValue({
      result: { ok: true, snapshot: f.owner.snapshot() },
      answer: { status: "done", attempted: true },
    });
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_ALREADY_ATTEMPTED"),
    );
    expect(f.owner.attempted).toHaveBeenCalledExactlyOnceWith({
      challengeSha256: f.connector.challenge!.challengeSha256,
    });
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
  });

  it("does not ask for a claim when Go already holds the proof", async () => {
    const f = build("attached");
    f.state.observed = f.proofFor(
      f.connector.attachment!.challengeSha256,
      fixtureWorkspaceId,
    );
    await f.check.testConnectionCommand(command);
    expect(f.owner.attempted).not.toHaveBeenCalled();
  });

  it("mints a fresh challenge against the live runtime when Go holds no proof and the old one is gone", async () => {
    const f = build("attached");
    await f.check.testConnectionCommand(command);
    expect(f.owner.recordSecureMcpChallenge).toHaveBeenCalledExactlyOnceWith({
      challenge: "00000000-0000-4000-8000-0000000000aa",
      runtimeGeneration: f.connector.runtime!.runtimeGeneration,
      computerGeneration: 1,
      buildId: fixtureBuildId,
    });
  });

  it("does not mint when the existing challenge is still current", async () => {
    const f = build();
    await f.check.testConnectionCommand(command);
    expect(f.owner.recordSecureMcpChallenge).not.toHaveBeenCalled();
  });

  it.each([
    ["refuses", async () => ({ ok: false, error: "SETTINGS_WRITE_FAILED" })],
    [
      "answers with unavailable Settings",
      async () => ({
        ok: true,
        snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
      }),
    ],
  ])(
    "refuses with prerequisites when minting a challenge %s",
    async (_name, mint) => {
      const f = build("attached");
      f.owner.recordSecureMcpChallenge.mockImplementation(mint as never);
      const { result } = await refused(f);
      expect(result).toEqual(prerequisites);
    },
  );

  it("refuses with prerequisites when the minted challenge is not for this runtime", async () => {
    const f = build("attached");
    f.owner.recordSecureMcpChallenge.mockImplementation((async () => {
      f.connector.challenge = {
        value: "stale",
        challengeSha256: "s".repeat(64),
        runtimeGeneration: "someone-else",
        computerGeneration: 1,
        buildId: fixtureBuildId,
        preparedAt: "2026-01-01T00:00:00.000Z",
      };
      return { ok: true, snapshot: f.owner.snapshot() };
    }) as never);
    const { result } = await refused(f);
    expect(result).toEqual(prerequisites);
  });

  it("selects bootstrap with the challenge value when Go holds no proof", async () => {
    const f = build();
    let browser: { selection: Record<string, unknown> } | null = null;
    run.impl = async (...values: unknown[]) => {
      browser = (await (values as RunArguments)[2]()) as never;
      return {
        state: "refused",
        operationId,
        code: "CONNECTION_CHECK_BLOCKED",
      };
    };
    await f.check.testConnectionCommand(command);
    expect(browser!.selection).toEqual({
      mode: "bootstrap",
      appName: "Farol Dev",
      model: "temporary-instant",
      tunnelId: f.connector.tunnelId,
      computerGeneration: "1",
      workspaceId: fixtureWorkspaceId,
      challengeDigest: connectionCheckDigest(challengeValue),
      challenge: challengeValue,
    });
  });

  it("selects status without the challenge value when Go already holds the proof", async () => {
    const f = build("attached");
    f.state.observed = f.proofFor(
      f.connector.attachment!.challengeSha256,
      fixtureWorkspaceId,
    );
    let browser: { selection: Record<string, unknown> } | null = null;
    run.impl = async (...values: unknown[]) => {
      browser = (await (values as RunArguments)[2]()) as never;
      return {
        state: "refused",
        operationId,
        code: "CONNECTION_CHECK_BLOCKED",
      };
    };
    await f.check.testConnectionCommand(command);
    expect(browser!.selection).toMatchObject({
      mode: "status",
      challengeDigest: f.connector.attachment!.challengeSha256,
    });
    expect(browser!.selection).not.toHaveProperty("challenge");
  });

  // Deliberately changed from the earlier characterization, which pinned the
  // defect: with folders configured but none currently verified, the capture
  // fell back to a workspace yet compared its binding with the strict selection
  // (undefined), so the check's own currency test always refused as
  // owner-changed and no explicit check could ever be sent. The capture and the
  // currency test now share one fallback (connectorCheckWorkspace).
  describe("folders configured but none currently verified", () => {
    /** Runs the capture and reports the selection it made. */
    async function observe(
      f: Fixture,
    ): Promise<{ selection: Record<string, unknown> }> {
      let seen: { selection: Record<string, unknown> } | null = null;
      run.impl = async (...values: unknown[]) => {
        const browser = (await (values as RunArguments)[2]()) as {
          selection: Record<string, unknown>;
        };
        seen = { selection: browser.selection };
        return {
          state: "refused",
          operationId,
          code: "CONNECTION_CHECK_BLOCKED",
        };
      };
      const result = await f.check.testConnectionCommand(command);
      expect(result).toEqual(failure("CONNECTION_CHECK_BLOCKED"));
      return seen!;
    }
    const unverified = (f: Fixture) =>
      void (f.settings.setup.computer.verified!.configRevision = 999);

    it("passes the currency check and reaches dispatch with the fallback workspace", async () => {
      const f = build();
      unverified(f);
      const seen = await observe(f);
      expect(seen.selection).toMatchObject({ workspaceId: fixtureWorkspaceId });
      expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
    });

    it("falls back to the first configured folder when the verified one is gone", async () => {
      const f = build();
      f.settings.setup.computer.verified = null;
      const seen = await observe(f);
      expect(seen.selection).toMatchObject({ workspaceId: fixtureWorkspaceId });
    });
  });

  it("selects an empty catalogue without a workspace id", async () => {
    const f = build();
    f.settings.computer.workspaces = [];
    let browser: { selection: Record<string, unknown> } | null = null;
    run.impl = async (...values: unknown[]) => {
      browser = (await (values as RunArguments)[2]()) as never;
      return {
        state: "refused",
        operationId,
        code: "CONNECTION_CHECK_BLOCKED",
      };
    };
    await f.check.testConnectionCommand(command);
    expect(browser!.selection).toMatchObject({ mode: "bootstrap" });
    expect(browser!.selection).not.toHaveProperty("workspaceId");
  });
});

describe("testConnectionCommand after the coordinator", () => {
  it.each([
    ["refused", "CONNECTION_CHECK_BLOCKED"],
    ["unknown", "CONNECTION_CHECK_OUTCOME_UNKNOWN"],
  ] as const)(
    "returns the coordinator's %s code and publishes nothing",
    async (state, code) => {
      const f = build();
      run.impl = async () => ({ state, operationId, code });
      expect(await f.check.testConnectionCommand(command)).toEqual(
        failure(code),
      );
      expect(publications(f)).toBe(0);
    },
  );

  it("publishes the attachment once after a first verified check, then reports it", async () => {
    const f = build();
    const result = await f.check.testConnectionCommand(command);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.connection-check",
        operationId,
        receiptSha256: "d".repeat(64),
        retained: false,
      },
    });
    expect(f.owner.attach).toHaveBeenCalledOnce();
    expect(publications(f)).toBe(1);
  });

  it("puts what the check did at each step into its evidence", async () => {
    const f = build();
    const steps = {
      temporary: "not_temporary",
      model: "other_model",
      personalization: "unavailable",
    } as const;
    const impl = run.impl!;
    run.impl = async (...values: unknown[]) => ({
      ...((await impl(...values)) as Record<string, unknown>),
      steps,
    });
    const result = await f.check.testConnectionCommand(command);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.connection-check",
        retained: false,
        steps,
      },
    });
  });

  it("reports success without recording an attachment when no folder is currently verified", async () => {
    const f = build();
    f.settings.setup.computer.verified!.configRevision = 999;
    const result = await f.check.testConnectionCommand(command);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.connection-check",
        operationId,
        retained: false,
        attachmentRecorded: false,
      },
    });
    expect(f.owner.attach).not.toHaveBeenCalled();
    expect(publications(f)).toBe(0);
  });

  it("records the attachment as before when the strict selection exists", async () => {
    const f = build();
    const result = await f.check.testConnectionCommand(command);
    expect(result).toMatchObject({ ok: true });
    expect(result).not.toHaveProperty("evidence.attachmentRecorded");
    expect(f.owner.attach).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        wanted: { workspaceId: fixtureWorkspaceId },
      }),
    );
    expect(publications(f)).toBe(1);
  });

  it("answers unknown, not success, when the fallback workspace changes before publication", async () => {
    const f = build();
    f.settings.setup.computer.verified = null;
    f.settings.computer.workspaces.push({
      ...structuredClone(f.settings.computer.workspaces[0]!),
      workspaceId: "second-workspace",
    });
    const dispatch = run.impl!;
    run.impl = async (...values: unknown[]) => {
      const verified = await dispatch(...values);
      // The first folder is removed after Go verified it: the fallback is now
      // another folder, so the verified workspace is no longer the owner's.
      f.replaceSettings((next) => void next.computer.workspaces.shift());
      return verified;
    };
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
    );
    expect(f.owner.attach).not.toHaveBeenCalled();
  });

  it("records nothing when a folder is inserted before the captured fallback", async () => {
    const f = build();
    f.settings.setup.computer.verified = null;
    const dispatch = run.impl!;
    run.impl = async (...values: unknown[]) => {
      const verified = await dispatch(...values);
      f.replaceSettings((next) =>
        next.computer.workspaces.unshift({
          ...structuredClone(next.computer.workspaces[0]!),
          workspaceId: "inserted-workspace",
        }),
      );
      return verified;
    };
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
    );
    expect(f.owner.attach).not.toHaveBeenCalled();
  });

  it("records nothing when the verification is repointed to another folder before publication", async () => {
    const f = build();
    f.settings.setup.computer.verified!.configRevision = 999;
    f.settings.computer.workspaces.push({
      ...structuredClone(f.settings.computer.workspaces[0]!),
      workspaceId: "second-workspace",
    });
    const dispatch = run.impl!;
    run.impl = async (...values: unknown[]) => {
      const verified = await dispatch(...values);
      f.replaceSettings((next) => {
        next.setup.computer.verified!.configRevision = next.computer.generation;
        next.setup.computer.verified!.workspaceId = "second-workspace";
      });
      return verified;
    };
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
    );
    expect(f.owner.attach).not.toHaveBeenCalled();
  });

  it("never publishes again for a retained result of an earlier check", async () => {
    const f = build();
    run.impl = async () => ({
      state: "verified",
      operationId,
      receiptDigest: "d".repeat(64),
      retained: true,
    });
    expect(await f.check.testConnectionCommand(command)).toMatchObject({
      ok: true,
      evidence: { retained: true },
    });
    expect(f.owner.attach).not.toHaveBeenCalled();
    expect(publications(f)).toBe(0);
  });

  it("answers unknown, not success, when the reply was lost and nothing was captured", async () => {
    const f = build();
    run.impl = async () => ({
      state: "verified",
      operationId,
      receiptDigest: "d".repeat(64),
      retained: false,
    });
    // Neither the binding nor the workspace was ever captured.
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
    );
    expect(f.owner.attach).not.toHaveBeenCalled();
  });

  it.each([
    [
      "Go core",
      (f: Fixture) => void (f.fixture.desktopGoCore = { other: true }),
    ],
    [
      "Settings owner",
      (f: Fixture) =>
        void (f.fixture.configuration = { snapshot: f.owner.snapshot }),
    ],
  ])(
    "answers unknown and publishes nothing when the %s changed during the check",
    async (_name, change) => {
      const f = build();
      const inner = run.impl!;
      run.impl = async (...values: unknown[]) => {
        const result = await inner(...values);
        change(f);
        return result;
      };
      expect(await f.check.testConnectionCommand(command)).toEqual(
        failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
      );
      expect(f.owner.attach).not.toHaveBeenCalled();
    },
  );

  it("keeps a failed attachment write a failed write, and any other refusal unknown", async () => {
    const f = build();
    f.owner.attach.mockResolvedValueOnce({
      result: {
        ok: false,
        error: "SETTINGS_WRITE_FAILED",
        snapshot: f.owner.snapshot(),
      },
      answer: { status: "unknown" },
    } as never);
    expect(await f.check.testConnectionCommand(command)).toEqual(
      failure("SETTINGS_WRITE_FAILED"),
    );
    const g = build();
    g.owner.attach.mockResolvedValueOnce({
      result: {
        ok: false,
        error: "CONNECTOR_ATTACHMENT_NOT_FOUND",
        snapshot: g.owner.snapshot(),
      },
      answer: { status: "refused" },
    } as never);
    expect(await g.check.testConnectionCommand(command)).toEqual(
      failure("CONNECTION_CHECK_OUTCOME_UNKNOWN"),
    );
  });

  it("does not repeat the publication or the check when the same command is observed again", async () => {
    const f = build();
    const first = await f.check.testConnectionCommand(command);
    expect(first).toMatchObject({ ok: true });
    run.impl = async () => ({
      state: "verified",
      operationId,
      receiptDigest: "d".repeat(64),
      retained: true,
    });
    expect(await f.check.testConnectionCommand(command)).toMatchObject({
      ok: true,
      evidence: { retained: true },
    });
    expect(f.owner.attach).toHaveBeenCalledOnce();
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
  });
});
