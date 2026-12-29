import { admissionFixture } from "../support/desktop-admission";
import fs from "node:fs";
import vm from "node:vm";
import { Client } from "@modelcontextprotocol/client";
import { InMemoryTransport } from "@modelcontextprotocol/server";
import { expect, it, vi } from "vitest";
import {
  runExplicitConnectionCheck,
  ConnectionCheckRefusal,
  connectionCheckDigest,
  type ExplicitConnectionCheck,
} from "../../apps/desktop/connector/connection.ts";
import { prepareConnectorCheckDocument } from "../../apps/desktop/browser/readiness.ts";
import { createConnectorCheck } from "../../apps/desktop/connector/check.ts";
import { createConnectorVerify } from "../../apps/desktop/connector/verify.ts";
import { connectorCheckHost } from "../support/connector-check-ports.ts";
import { connectorVerifyHost } from "../support/connector-verify-ports.ts";
import { connectorVerificationProof } from "../../apps/desktop/connector/proof.ts";
import { currentConnectorAttachment } from "../../apps/desktop/connector/wait.ts";
import { BridgeError } from "../../apps/desktop/bridge/errors.ts";
import { ComputerBridge } from "../../apps/desktop/mcp/engine/computer.ts";
import { createGoComputerMcpServer } from "../../apps/desktop/mcp/server.ts";
import { selectedConnectorApp } from "../../apps/desktop/ipc/configuration/selected.ts";
import { connectorWorkspaceSelection } from "../../apps/desktop/ipc/configuration/choice.ts";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../apps/desktop/ipc/configuration/contract.ts";
import type { ChatGptTaskObserver } from "../../apps/desktop/chatgpt/turn/observer.ts";
import type {
  ComputerCheckPrepareRequest,
  ComputerCheckAdvanceRequest,
  ComputerCheckObserveResponse,
} from "../../apps/desktop/bridge/wire.ts";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding.ts";

// Execute the ACTUAL connector check and verify modules, plus
// actual coordinator/readiness/parser seams. Go IPC, Electron and Settings persistence are scripted ports here;
// native Store and real public socket qualification remain separate gates.
const checkSource = fs.readFileSync(
  new URL("../../apps/desktop/connector/check.ts", import.meta.url),
  "utf8",
);
const originalId = "0311add3-b03c-4f89-b916-aea6a0a39242";
const checkId = "49a0cb44-5c67-4aae-9b56-41db024507d3";
const digest = "d".repeat(64);
const command: ExplicitConnectionCheck = {
  kind: "connector.test-connection",
  operationId: originalId,
  taskId: "",
};
function fixture(mode: "bootstrap" | "status" = "bootstrap", empty = false) {
  const settings = guidedSettingsFixture();
  if (empty) settings.computer.workspaces = [];
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  connector.challenge = {
    value: "00000000-0000-4000-8000-000000000003",
    challengeSha256: connectionCheckDigest(
      "00000000-0000-4000-8000-000000000003",
    ),
    runtimeGeneration: "b".repeat(64),
    computerGeneration: 1,
    buildId: fixtureBuildId,
    preparedAt: "2026-01-01T00:00:00.000Z",
  };
  if (mode === "bootstrap") connector.attachment = null;
  else
    connector.attachment = {
      ...connector.attachment!,
      challengeSha256: connector.challenge.challengeSha256,
      workspaceId: empty ? null : fixtureWorkspaceId,
    };
  connector.appVerificationPending = false;
  settings.setup.connect.outcomeUnknown = false;
  settings.setup.journey.dismissed = true; // historical setup completion is not current attachment
  const events: string[] = [];
  // Without the connector's call the engine settles the check as unknown at the
  // first read after the Send.
  let phase: ComputerCheckObserveResponse["phase"] = "claimed";
  let first = true,
    receiptAvailable = false;
  let sends = 0;
  let armedCheckId: string | undefined;
  const authenticated = {
    state: "authenticated" as const,
    binding: { sequence: 1, documentGeneration: 1 },
  };
  const route = {
    open: async () => ({ status: "opened" as const }),
    composerHoldsContent: vi.fn(async () => false),
    // Ping opens a fresh Temporary chat as a best effort and binds no document.
    openTemporaryChat: vi.fn(async () => {
      events.push("temporary-document");
      return { status: "opened" as const };
    }),
    hasPendingReadinessDocument: () => false,
    observeSignInStatus: vi.fn(async () => authenticated),
    isCurrentSignInStatus: (value: unknown) => value === authenticated,
    captureConnectionCheckDocument: vi.fn(() => ({
      identity: "retained-physical-document",
      current: () => true,
    })),
    runReadonlyTask: vi.fn(
      async (
        prompt: string,
        attachments: unknown[],
        observer: ChatGptTaskObserver,
      ) => {
        events.push("browser");
        expect(attachments).toEqual([]);
        expect(observer.connectionCheck).toBe(true);
        expect(prompt).toContain(
          mode === "status" ? "with no arguments" : "bootstrap-original",
        );
        // The nonce of a status check stays with Go and this process.
        expect(prompt).not.toContain(checkId);
        await observer.onDispatchIntent!();
        sends++;
        events.push("send");
        await observer.onSendAcknowledged!();
        receiptAvailable = true;
        expect(await observer.readConnectorReceipt!()).toBe(true);
        return { state: "completed", code: null };
      },
    ),
  };
  const binding = {
    buildId: fixtureBuildId,
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  // The proof Go holds once the check is verified; a bootstrap check holds none
  // before that.
  const retained = {
    binding,
    receiptSha256: "e".repeat(64),
    ...(empty
      ? {
          catalogueReceipt: {
            binding,
            challengeSha256: connector.challenge.challengeSha256,
            workspaceCount: 0,
          },
        }
      : {
          receipt: {
            binding,
            challengeSha256: connector.challenge.challengeSha256,
            workspaceId: fixtureWorkspaceId,
          },
        }),
  };
  const proof = {
    binding,
    receiptSha256: "e".repeat(64),
    ...(mode === "bootstrap"
      ? {}
      : empty
        ? {
            catalogueReceipt: {
              binding,
              challengeSha256: connector.challenge.challengeSha256,
              workspaceCount: 0,
            },
          }
        : {
            receipt: {
              binding,
              challengeSha256: connector.challenge.challengeSha256,
              workspaceId: fixtureWorkspaceId,
            },
          }),
  };
  const core = {
    backendAvailable: true,
    observeComputerConnectorVerification: vi.fn(async () =>
      phase === "verified" ? retained : proof,
    ),
    claimConnectionCheck: vi.fn(async () => {
      events.push("claim");
      const fresh = first;
      first = false;
      return { operationId: originalId, phase, first: fresh };
    }),
    prepareConnectionCheck: vi.fn(
      async (input: ComputerCheckPrepareRequest) => {
        events.push("prepare");
        phase = "prepared";
        expect(input.mode).toBe(mode);
        const prompt =
          mode === "status"
            ? "computer_connection_status ONCE with no arguments ({})"
            : "bootstrap-original";
        return {
          operationId: originalId,
          phase,
          mode,
          ...(mode === "status" ? { checkId } : {}),
          ...(empty ? {} : { workspaceId: fixtureWorkspaceId }),
          prompt,
          promptDigest: connectionCheckDigest(prompt),
          scopeDigest: digest,
          documentDigest: input.documentDigest,
        };
      },
    ),
    advanceConnectionCheck: vi.fn(
      async (input: ComputerCheckAdvanceRequest) => {
        events.push(input.stage);
        phase =
          input.stage === "dispatch"
            ? "dispatch_intent"
            : input.stage === "sent"
              ? "send_acknowledged"
              : "refused_before_send";
        if (input.stage === "dispatch" && mode === "status")
          armedCheckId = checkId;
        return {
          operationId: originalId,
          phase,
          ...(input.stage === "report"
            ? {
                outcome: "refused" as const,
                code:
                  input.page?.code === "CHATGPT_PAGE_UNREACHABLE"
                    ? ("CHATGPT_ROUTE_UNAVAILABLE" as const)
                    : (input.page?.code ??
                      ("CONNECTION_CHECK_PREREQUISITES_REQUIRED" as const)),
              }
            : {}),
          sendAuthorized: input.stage === "dispatch",
        };
      },
    ),
    observeConnectionCheck: vi.fn(
      async (): Promise<ComputerCheckObserveResponse> => {
        if (phase === "send_acknowledged")
          phase = receiptAvailable ? "verified" : "outcome_unknown";
        return {
          operationId: originalId,
          phase,
          ...(phase === "claimed"
            ? {}
            : { mode, ...(mode === "status" ? { checkId } : {}) }),
          ...(phase === "verified"
            ? { receiptDigest: digest, attachment: "recorded" }
            : {}),
          delivery: "not_recorded",
          outcome:
            phase === "verified"
              ? "verified"
              : phase === "refused_before_send"
                ? "refused"
                : phase === "dispatch_intent"
                  ? "observe"
                  : "unknown",
          ...(phase === "refused_before_send"
            ? { code: "CONNECTION_CHECK_BLOCKED" as const }
            : {}),
          settling: phase === "dispatch_intent",
        };
      },
    ),
  };
  const snapshot = () => ({ status: "ready" as const, settings });
  // Go records the attachment before it ends the check; this process shows it.
  const refresh = vi.fn(async () => {
    events.push("settings");
    expect(phase).toBe("verified");
  });
  // Whether Go was asked about an app check.
  const beginAsked = vi.fn();
  const custody = vi.fn(async (call: string) => ({
    ...(call === "begin" && beginAsked()),
    result: { ok: true, snapshot: snapshot() },
    answer: {
      status: "done",
      evidence: {
        runtimeGeneration: "b".repeat(64),
        computerGeneration: "1",
        workspaceId: empty ? undefined : fixtureWorkspaceId,
        challengeSha256: "c".repeat(64),
        receiptSha256: digest,
      },
    },
  }));
  const context = vm.createContext(
    admissionFixture({
      runExplicitConnectionCheck,
      ConnectionCheckRefusal,
      connectionCheckDigest,
      prepareConnectorCheckDocument,
      connectorVerificationProof,
      currentConnectorAttachment,
      randomUUID: () => originalId,
      selectedConnectorApp,
      connectorWorkspaceSelection,
      ProductConfigurationResultSchema,
      desktopGoCore: core,
      configuration: { snapshot, custody, refresh },
      chatGptRoute: route,
      window: { isDestroyed: () => false },
      selectedTaskId: "",
      liveTaskRoutes: new Map(),
      embeddedBrowserEnabled: () => true,
      chatGptTaskAdmissionReady: () => true,
      chatGptTaskAdmission: false,
      connectorTaskAdmission: false,
      quitInProgress: false,
      buildIdentity: { buildId: fixtureBuildId },
      runtimeEnvironment: "test",
      secureMcpConnectorRuntime: {
        isRunning: () => true,
        getTunnelObservation: () => null,
        hasUnresolvedEffect: () => false,
      },
      connectorConnection: { sample: async () => {} },
      currentConnectionStatus: () => {},
      configurationFailure: (error: string) => ({
        ok: false,
        error,
        snapshot: snapshot(),
      }),
    }),
  );
  // The module reads Main's state from the same fixture, as Main lends it. The
  // attachment publication is the module's own: it is counted by the connector
  // admission it reserves after the check released its own two.
  const reservations: string[] = [];
  const reserve = context.desktopAdmission.reserveAdmitted.bind(
    context.desktopAdmission,
  );
  context.desktopAdmission.reserveAdmitted = (
    kind: string,
    purpose?: unknown,
  ) => {
    reservations.push(kind);
    return reserve(kind, purpose);
  };
  const check = createConnectorCheck(connectorCheckHost(context));
  context.connectorCheck = () => check;
  const verify = createConnectorVerify(connectorVerifyHost(context));
  const run = check.testConnectionCommand as (
    input: ExplicitConnectionCheck,
  ) => Promise<ProductConfigurationResult>;
  return {
    run: () => run(command),
    context,
    route,
    core,
    settings,
    events,
    // Each verified check shows the settings Go wrote, once.
    published: () => refresh.mock.calls.length,
    custody,
    beginAsked,
    sends: () => sends,
    runSetup: () =>
      verify.verifySecureMcpApp() as Promise<ProductConfigurationResult>,
    // As ObserveStatus of domain/connector: a call without an ID counts once the
    // Send is recorded, one with an ID only where it is the armed one.
    providerStatus: (id?: string) => {
      const counts =
        id === undefined ? phase === "send_acknowledged" : id === armedCheckId;
      if (!counts || armedCheckId === undefined) return { binding };
      receiptAvailable = true;
      return { binding, checkId: armedCheckId };
    },
  };
}

it.each([
  ["no argument after the Send", undefined, "after", true],
  ["no argument before the Send is recorded", undefined, "before", false],
  ["the armed ID", checkId, "after", true],
  ["another ID", originalId, "after", false],
] as const)(
  "existing-attachment Setup Verify over a provider status call with %s",
  async (_name, suppliedId, when, counts) => {
    const f = fixture("status");
    f.settings.connectors.secureMcp.challenge = null;
    expect(
      currentConnectorAttachment(f.settings, fixtureBuildId),
    ).not.toBeNull();
    // Actual Setup/Main + coordinator + public MCP tool. Go persistence and
    // arming are scripted ports; boot race tests qualify the Go slot contract.
    const server = createGoComputerMcpServer(
      new ComputerBridge({
        request: async () => {
          throw Error("unexpected workspace IO");
        },
      }),
      {
        ownerId: "owner",
        sessionId: "session",
        taskId: "task",
        taskEpoch: "1",
        participantId: "participant",
        turnId: "turn",
        generation: "1",
      },
      { profileId: "profile", backendGeneration: "backend" },
      {
        connectionStatus: { observe: async (id) => f.providerStatus(id) },
      },
    );
    const client = new Client({
      name: "setup-status-regression",
      version: "1.0.0",
    });
    const [ct, st] = InMemoryTransport.createLinkedPair();
    await Promise.all([client.connect(ct), server.connect(st)]);
    let sends = 0;
    try {
      f.route.runReadonlyTask.mockImplementation(
        async (prompt, _attachments, observer) => {
          expect(prompt).toContain("computer_connection_status");
          expect(prompt).not.toContain(checkId);
          const call = () =>
            client.callTool({
              name: "computer_connection_status",
              arguments:
                suppliedId === undefined ? {} : { checkId: suppliedId },
            });
          await observer.onDispatchIntent!();
          sends++;
          if (when === "before") await call();
          await observer.onSendAcknowledged!();
          if (when === "after") await call();
          expect(await observer.readConnectorReceipt!()).toBe(counts);
          return { state: "completed", code: null };
        },
      );
      const result = await f.runSetup();
      expect(result).toMatchObject(
        counts
          ? {
              ok: true,
              evidence: { kind: "connector.connection-check", retained: false },
            }
          : { ok: false, error: "CONNECTION_CHECK_OUTCOME_UNKNOWN" },
      );
      expect(sends).toBe(1);
      // A verified check shows Go's record once and asks for none.
      expect(f.published()).toBe(counts ? 1 : 0);
      expect(f.core.prepareConnectionCheck).toHaveBeenCalledWith(
        expect.objectContaining({ mode: "status" }),
      );
      // Repeated observation of this original operation cannot Send again.
      expect(await f.run()).toMatchObject(
        counts
          ? { ok: true, evidence: { retained: true } }
          : { ok: false, error: "CONNECTION_CHECK_OUTCOME_UNKNOWN" },
      );
      expect(sends).toBe(1);
    } finally {
      await client.close();
      await server.close();
    }
  },
);
it.each(["bootstrap", "status"] as const)(
  "a signed out page ends a %s check as signed out, with nothing sent",
  async (mode) => {
    const f = fixture(mode);
    f.route.runReadonlyTask.mockResolvedValue({
      state: "not_authenticated",
      code: "CHATGPT_SIGN_IN_REQUIRED",
    } as never);
    expect(await f.run()).toMatchObject({
      ok: false,
      error: "CHATGPT_SIGN_IN_REQUIRED",
    });
    expect(f.sends()).toBe(0);
    expect(f.events).toContain("report");
    expect(f.events).not.toContain("settings");
  },
);
it("Setup verification keeps its main browser route while a task is selected", async () => {
  const f = fixture("status");
  f.settings.connectors.secureMcp.challenge = null;
  f.context.selectedTaskId = "selected-task";
  // No task browser is available: Setup must retain its own route.
  expect(await f.runSetup()).toMatchObject({ ok: true });
  expect(f.sends()).toBe(1);
  // Go recorded the attachment itself: this process asks for no record.
  expect(f.published()).toBe(1);
  expect(f.custody).not.toHaveBeenCalledWith("attach", expect.anything());
});
it("real Main dispatch selects the new explicit handler, not Deep Test or repair", () => {
  // The dispatcher lives in apps/desktop/configuration/dispatch.ts, inside its
  // factory; Main keeps a thin wrapper under the same name.
  const dispatchSource = fs.readFileSync(
    "apps/desktop/configuration/dispatch.ts",
    "utf8",
  );
  const start = dispatchSource.indexOf(
    "async function configureAdmittedProduct(",
  );
  const end = dispatchSource.indexOf(
    "\n  return {\n    configureProduct",
    start,
  );
  if (start < 0 || end < 0)
    throw Error("Missing active configuration dispatcher");
  expect(dispatchSource.slice(start, end)).toContain(
    'if (command.kind === "connector.test-connection")\n      return connectorCheck().testConnectionCommand(command);',
  );
  expect(checkSource).not.toContain("verifySecureMcpApp(");
  expect(checkSource).not.toContain('kind: "connector.repair"');
});
it("Main refuses before Send when connector start remains unresolved", async () => {
  const f = fixture("bootstrap");
  f.context.secureMcpConnectorRuntime = {
    isRunning: () => true,
    getTunnelObservation: () => null,
    hasUnresolvedEffect: () => true,
  };
  f.core.claimConnectionCheck.mockRejectedValueOnce(
    new BridgeError("refused", "CONNECTION_CHECK_SETUP_UNRESOLVED"),
  );
  expect(await f.run()).toMatchObject({
    ok: false,
    error: "CONNECTION_CHECK_SETUP_UNRESOLVED",
  });
  expect(f.sends()).toBe(0);
  expect(f.published()).toBe(0);
  // Nothing was recorded, so there is no attempt to refuse and no page to open.
  expect(f.events).toEqual([]);
});
it.each([false, true])(
  "Main bootstraps without attachment, empty catalogue=%s, one Send and later Settings",
  async (empty) => {
    const f = fixture("bootstrap", empty);
    expect(f.settings.setup.journey.dismissed).toBe(true);
    expect(f.settings.connectors.secureMcp.attachment).toBeNull();
    expect(await f.run()).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.connection-check",
        operationId: originalId,
        retained: false,
      },
    });
    expect(f.sends()).toBe(1);
    expect(f.published()).toBe(1);
    expect(f.events.indexOf("claim")).toBeLessThan(
      f.events.indexOf("temporary-document"),
    );
    expect(f.events.indexOf("dispatch")).toBeLessThan(f.events.indexOf("send"));
    expect(f.events.indexOf("sent")).toBeLessThan(f.events.indexOf("settings"));
    const input = f.core.prepareConnectionCheck.mock.calls[0]![0];
    expect(input.challenge).toBe(
      f.settings.connectors.secureMcp.challenge!.value,
    );
    // Go names the folder of the check itself.
    expect(input).not.toHaveProperty("workspaceId");
    expect(input.documentDigest).toBe(
      connectionCheckDigest("retained-physical-document"),
    );
  },
);
it("Main status uses the new Go-owned nonce and never a bootstrap fuse or old status helper", async () => {
  const f = fixture("status");
  expect(await f.run()).toMatchObject({ ok: true });
  expect(f.beginAsked).not.toHaveBeenCalled();
  expect(f.sends()).toBe(1);
  expect(f.core.prepareConnectionCheck.mock.calls[0]![0]).not.toHaveProperty(
    "challenge",
  );
});
it.each(["legacy-claim", "pending-original"])(
  "Main %s preserves source custody and performs no Send",
  async (kind) => {
    const f = fixture();
    // Go finds the claim before it stores an attempt.
    if (kind === "legacy-claim")
      f.core.claimConnectionCheck.mockRejectedValueOnce(
        new BridgeError("refused", "CONNECTION_CHECK_ALREADY_ATTEMPTED"),
      );
    if (kind === "pending-original") {
      f.settings.setup.connect.outcomeUnknown = true;
      f.core.claimConnectionCheck.mockRejectedValueOnce(
        new BridgeError("refused", "CONNECTION_CHECK_SETUP_UNRESOLVED"),
      );
    }
    expect(await f.run()).toMatchObject({
      ok: false,
      // An unconfirmed Setup step is persistent: name it, never "still finishing".
      ...(kind === "pending-original"
        ? { error: "CONNECTION_CHECK_SETUP_UNRESOLVED" }
        : kind === "legacy-claim"
          ? { error: "CONNECTION_CHECK_ALREADY_ATTEMPTED" }
          : {}),
    });
    expect(f.beginAsked).not.toHaveBeenCalled();
    expect(f.sends()).toBe(0);
    expect(f.published()).toBe(0);
    expect(f.context.chatGptTaskAdmission).toBe(false);
    expect(f.context.connectorTaskAdmission).toBe(false);
  },
);
it("lost Main reply observes original result without resolving a new page or publishing Settings again", async () => {
  const f = fixture();
  expect(await f.run()).toMatchObject({ ok: true });
  f.context.chatGptRoute = null;
  f.context.selectedTaskId = "different";
  expect(await f.run()).toMatchObject({
    ok: true,
    evidence: { retained: true, operationId: originalId },
  });
  expect(f.sends()).toBe(1);
  expect(f.published()).toBe(1);
  expect(f.route.openTemporaryChat).toHaveBeenCalledTimes(1);
});
// Go's claim supersedes every unsettled earlier attempt, so Main must refuse a
// second check BEFORE it claims while the first is still live (for example
// after a renderer reload). Otherwise the newcomer settles the live check as
// unknown and is then refused itself.
it("a second check while one is live is refused before any Go claim", async () => {
  const f = fixture("status");
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const original = f.route.runReadonlyTask.getMockImplementation()!;
  f.route.runReadonlyTask.mockImplementationOnce(async (...args) => {
    await gate;
    return original(...args);
  });
  const live = f.run();
  await vi.waitFor(() =>
    expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1),
  );
  expect(await f.run()).toMatchObject({
    ok: false,
    error: "CHATGPT_TASK_IN_PROGRESS",
  });
  expect(f.core.claimConnectionCheck).toHaveBeenCalledTimes(1);
  release();
  expect(await live).toMatchObject({ ok: true });
  expect(f.sends()).toBe(1);
  expect(f.context.chatGptTaskAdmission).toBe(false);
  expect(f.context.connectorTaskAdmission).toBe(false);
});
it("two checks started together claim in Go only once", async () => {
  const f = fixture("status");
  const [first, second] = await Promise.all([f.run(), f.run()]);
  expect(first).toMatchObject({ ok: true });
  expect(second).toMatchObject({
    ok: false,
    error: "CHATGPT_TASK_IN_PROGRESS",
  });
  expect(f.core.claimConnectionCheck).toHaveBeenCalledTimes(1);
  expect(f.sends()).toBe(1);
});
it("a check refuses before claiming while another ChatGPT task holds admission", async () => {
  const f = fixture("status");
  f.context.chatGptTaskAdmission = true;
  expect(await f.run()).toMatchObject({
    ok: false,
    error: "CHATGPT_TASK_IN_PROGRESS",
  });
  expect(f.core.claimConnectionCheck).not.toHaveBeenCalled();
  // The other task still owns its admission; the refused check never released it.
  expect(f.context.chatGptTaskAdmission).toBe(true);
});
