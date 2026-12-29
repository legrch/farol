import { admissionFixture } from "../support/desktop-admission";
import vm from "node:vm";
import { describe, expect, it, vi } from "vitest";
import { confirmSeparateAppVerificationAttempt } from "../../apps/desktop/connector/attempt";
import { selectedConnectorApp } from "../../apps/desktop/ipc/configuration/selected";
import { connectorWorkspaceSelection } from "../../apps/desktop/ipc/configuration/choice";
import { prepareConnectorCheckDocument } from "../../apps/desktop/browser/readiness";
import { currentConnectorAttachment } from "../../apps/desktop/connector/wait";
import { connectorVerificationProof } from "../../apps/desktop/connector/proof";
import { createConnectorPing } from "../../apps/desktop/connector/ping";
import { createConnectorVerify } from "../../apps/desktop/connector/verify";
import { appVerificationBegun } from "../support/app-verification";
import { connectorVerifyHost } from "../support/connector-verify-ports";
import type { ChatGptTaskObserver } from "../../apps/desktop/chatgpt/turn/observer";
import type { ComputerCustodyBegin } from "../../apps/desktop/bridge/wire";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";

// Execute the actual Ping and verify modules with synthetic ports,
// not an Electron, native-owner-dialog or provider witness. No source-string
// assertion of safety.
function fixture() {
  const settings = guidedSettingsFixture(),
    connector = settings.connectors.secureMcp;
  connector.attachment = null;
  connector.appVerificationPending = true;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: 1,
  };
  connector.challenge = {
    value: "00000000-0000-4000-8000-000000000003",
    challengeSha256: "c".repeat(64),
    runtimeGeneration: "b".repeat(64),
    computerGeneration: 1,
    buildId: fixtureBuildId,
    preparedAt: "2026-01-01T00:00:00.000Z",
  };
  settings.setup.connect.outcomeUnknown = true;
  const expected = {
    ownerAuthorized: true as const,
    appName: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: 1,
    computerGeneration: 1,
    runtimeGeneration: "b".repeat(64),
    buildId: fixtureBuildId,
    workspaceId: fixtureWorkspaceId,
    challengeSha256: "c".repeat(64),
  };
  const binding = {
    buildId: fixtureBuildId,
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const nativeConfirmation = vi.fn(
    async (_owner: unknown, _options: unknown) => ({ response: 0 }),
  );
  const claim = vi.fn(async (_body: object) => {}),
    send = vi.fn();
  const clearOld = vi.fn(async (_body: object) => {});
  // Go's owner of the app check: the claim, its withdrawal and the attachment.
  const custody = vi.fn(async (call: string, body: object) => {
    if (call === "begin") {
      const answer = appVerificationBegun(
        settings,
        fixtureBuildId,
        body as ComputerCustodyBegin,
      );
      return {
        result: {
          ok: answer.status === "done",
          error: answer.code,
          snapshot: { status: "ready", settings },
        },
        answer,
      };
    }
    if (call === "claim") await claim(body);
    if (call === "clear") {
      await clearOld(body);
      const { page } = body as { page: { state: string; code?: string } };
      if (page.state === "failed_before_submit")
        return {
          result: { ok: false, error: page.code },
          answer: { status: "refused", code: page.code, withdrawn: false },
        };
    }
    // No receipt ever arrives here: only a proof that already stands is answered.
    if (call === "attach" && connector.attachment === null)
      return {
        result: {
          ok: false,
          error: "CONNECTOR_ATTACHMENT_NOT_FOUND",
          snapshot: { status: "ready", settings },
        },
        answer: { status: "refused", code: "CONNECTOR_ATTACHMENT_NOT_FOUND" },
      };
    return {
      result: { ok: true, snapshot: { status: "ready", settings } },
      answer: {
        status: "done",
        evidence: {
          runtimeGeneration: "b".repeat(64),
          computerGeneration: "1",
          workspaceId: fixtureWorkspaceId,
          challengeSha256: "c".repeat(64),
          receiptSha256: "d".repeat(64),
        },
      },
    };
  });
  // No receipt ever arrives here, so Go confirms nothing.
  const confirm = vi.fn(async (_body: object) => ({
    result: {
      ok: false,
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      snapshot: { status: "ready", settings },
    },
    answer: {
      status: "unknown",
      code: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    },
  }));
  const readGo = vi.fn(async () => ({ binding }));
  const route = vi.fn(
    async (
      _prompt: string,
      _files: unknown[],
      hooks: ChatGptTaskObserver,
    ): Promise<{ state: string; code?: string }> => {
      await hooks.onDispatchIntent!();
      send();
      return { state: "outcome_unknown" };
    },
  );
  const dispose = vi.fn();
  const authenticated = {
    state: "authenticated" as const,
    binding: { sequence: 1, documentGeneration: 1 },
  };
  const ownerRoute = {
    open: vi.fn(async () => ({ status: "opened" as const })),
    observeSignInStatus: vi.fn(async () => authenticated),
    isCurrentSignInStatus: (value: unknown) => value === authenticated,
    hasPendingReadinessDocument: () => false,
    runReadonlyTask: route,
    composerHoldsContent: vi.fn(async () => false),
    openTemporaryChat: vi.fn(async () => ({ status: "opened" })),
    openOrdinaryChat: vi.fn(async () => ({ status: "opened" })),
  };
  const createRoute = vi.fn((_options: unknown) => ({
    runReadonlyTask: route,
    dispose,
    preload: vi.fn(async () => ({ status: "opened" })),
    observe: vi.fn(async () => ({ state: "authenticated" })),
  }));
  const context = vm.createContext(
    admissionFixture({
      Error,
      Object,
      URL,
      embeddedBrowserEnabled: () => true,
      configuration: {
        snapshot: () => ({ status: "ready", settings }),
        recordChatGptObservation: async () => ({ ok: true }),
        custody,
        confirm,
        refresh: async () => {},
      },
      chatGptRoute: ownerRoute,
      createManagedChatGptRoute: createRoute,
      chatGptHomeUrl: "https://chatgpt.com/",
      chatGptE2eOrigin: null,
      runtimeEnvironment: "owner-preview",
      randomUUID: () => "status-check-fixture",
      currentConnectorAttachment,
      connectorVerificationProof,
      prepareConnectorCheckDocument,
      chatGptWindowPresentationOption: () => ({
        windowPresentation: { mode: "hidden" },
      }),
      activeDesktopIdentity: {
        chatGptPartition: "persist:farol-owner-preview-chatgpt",
      },
      quitInProgress: false,
      process: { env: {} },
      secureMcpConnectorRuntime: {
        isRunning: () => true,
        getTunnelObservation: () => null,
        hasUnresolvedEffect: () => false,
      },
      desktopGoCore: {
        backendAvailable: true,
        observeComputerConnectorVerification: readGo,
        expectComputerConnectorStatusCheck: vi.fn(async () => {}),
      },
      window: { isDestroyed: () => false },
      dialog: { showMessageBox: nativeConfirmation },
      buildIdentity: { buildId: fixtureBuildId },
      chatGptTaskAdmission: false,
      connectorTaskAdmission: false,
      connectorConnection: { sample: vi.fn(async () => {}) },
      currentConnectionStatus: vi.fn(),
      configurationFailure: (error: string) => ({ ok: false, error }),
      chatGptTaskAdmissionReady: () => true,
      selectedConnectorApp,
      connectorWorkspaceSelection,
      confirmSeparateAppVerificationAttempt,
    }),
  );
  // The modules read Main's state from the same fixture, as Main lends it.
  const reservations: string[] = [];
  const reserve = context.desktopAdmission.reserveAdmitted.bind(
    context.desktopAdmission,
  );
  context.desktopAdmission.reserveAdmitted = (kind: string) => {
    reservations.push(kind);
    return reserve(kind);
  };
  const connectorPing = createConnectorPing({
    configuration: () => context.configuration,
    chatGptRoute: () => context.chatGptRoute,
    desktopAdmission: context.desktopAdmission,
    configurationFailure: context.configurationFailure,
    embeddedBrowserEnabled: context.embeddedBrowserEnabled,
  });
  const ping = vi.fn(connectorPing.ping);
  context.connectorPing = () => ({ ping });
  const verify = createConnectorVerify(connectorVerifyHost(context))
    .verifySecureMcpApp as (
    scope?: typeof expected,
  ) => Promise<{ ok: false; error: string }>;
  return {
    reservations,
    expected,
    settings,
    nativeConfirmation,
    claim,
    send,
    readGo,
    route,
    clearOld,
    verify,
    ping,
    context,
    binding,
    createRoute,
    ownerRoute,
    dispose,
  };
}

describe("actual separate-check desktop admission", () => {
  it("pings a current attachment after consuming its one-shot challenge", async () => {
    const f = fixture();
    const original = guidedSettingsFixture();
    const connector = f.settings.connectors.secureMcp;
    connector.challenge = null;
    connector.attachment = original.connectors.secureMcp.attachment;
    connector.appVerificationPending = false;
    f.settings.setup.connect = original.setup.connect;
    f.route.mockImplementation(async (prompt, _files, hooks) => {
      expect(prompt).toBe("farol test");
      expect(hooks.ping).toBe(true);
      f.send();
      return { state: "send_requested" };
    });
    expect(await f.verify()).toEqual({
      ok: true,
      snapshot: { status: "ready", settings: f.settings },
    });
    expect(f.ping).toHaveBeenCalledTimes(1);
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.claim).not.toHaveBeenCalled();
    expect(f.reservations).toEqual(["chatgpt-task"]);
    expect(connector.attachment).toEqual(
      original.connectors.secureMcp.attachment,
    );
    expect(connector.challenge).toBeNull();
  });

  it("runs an explicit fresh check by navigating the retained browser", async () => {
    const f = fixture();
    f.context.connectorConnection.sample.mockImplementation(async () => {
      expect(f.context.connectorTaskAdmission).toBe(false);
    });
    f.settings.setup.connect.outcomeUnknown = false;
    f.settings.connectors.secureMcp.appVerificationPending = false;
    expect(await f.verify()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.createRoute).not.toHaveBeenCalled();
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.context.connectorConnection.sample).toHaveBeenCalledTimes(2);
    expect(f.context.connectorTaskAdmission).toBe(false);
    expect(f.ownerRoute.openTemporaryChat).toHaveBeenCalledTimes(1);
    expect(f.dispose).not.toHaveBeenCalled();
  });

  it("joins an earlier observation before requesting a post-check sample", async () => {
    const f = fixture();
    let finishPrevious!: () => void;
    const previous = new Promise<void>((resolve) => {
      finishPrevious = resolve;
    });
    f.context.connectorConnection.sample
      .mockReturnValueOnce(previous)
      .mockResolvedValue(undefined);
    f.settings.setup.connect.outcomeUnknown = false;
    f.settings.connectors.secureMcp.appVerificationPending = false;
    await f.verify();
    expect(f.context.connectorConnection.sample).toHaveBeenCalledTimes(1);
    expect(f.context.connectorTaskAdmission).toBe(false);
    finishPrevious();
    await previous;
    await Promise.resolve();
    expect(f.context.connectorConnection.sample).toHaveBeenCalledTimes(2);
  });

  it("does not dispatch an explicit check after its challenge lifetime changes", async () => {
    const f = fixture();
    f.settings.setup.connect.outcomeUnknown = false;
    f.settings.connectors.secureMcp.runtime!.runtimeGeneration = "f".repeat(64);
    expect(await f.verify()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_NOT_READY",
    });
    expect(f.createRoute).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });
  it("keeps legacy Test fenced without opening a native approval", async () => {
    const f = fixture();
    expect(await f.verify()).toEqual({
      ok: false,
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.nativeConfirmation).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });
  it("rejects IPC consent alone and defaults the native prompt to Cancel", async () => {
    const f = fixture();
    expect(await f.verify(f.expected)).toEqual({
      ok: false,
      error: "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
    });
    expect(f.nativeConfirmation.mock.calls[0]?.[1]).toMatchObject({
      defaultId: 0,
      cancelId: 0,
      buttons: ["Cancel", "Test in ChatGPT"],
    });
    expect(f.route).not.toHaveBeenCalled();
    expect(f.claim).not.toHaveBeenCalled();
  });
  it("rechecks the Go owner after native approval before permitting one claimed dispatch", async () => {
    const f = fixture();
    f.nativeConfirmation.mockResolvedValue({ response: 1 });
    expect(await f.verify(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.readGo).toHaveBeenCalledTimes(2);
    expect(f.claim).toHaveBeenCalledTimes(1);
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.clearOld).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        page: expect.objectContaining({ state: "outcome_unknown" }),
      }),
    );
    expect(f.settings.setup.connect.outcomeUnknown).toBe(true);
    expect(f.ownerRoute.openTemporaryChat).toHaveBeenCalledTimes(1);
    expect(f.createRoute).not.toHaveBeenCalled();
    expect(f.dispose).not.toHaveBeenCalled();
  });
  it("does not dispatch after scope drift during native approval", async () => {
    const f = fixture();
    f.nativeConfirmation.mockImplementation(async () => {
      f.settings.connectors.secureMcp.generation++;
      return { response: 1 };
    });
    expect(await f.verify(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });
  it("does not dispatch into a different Go owner after approval", async () => {
    const f = fixture();
    f.nativeConfirmation.mockResolvedValue({ response: 1 });
    f.readGo
      .mockResolvedValueOnce({ binding: f.binding })
      .mockResolvedValueOnce({
        binding: { ...f.binding, backendGeneration: "changed" },
      });
    expect(await f.verify(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });
  it("keeps the legacy UNKNOWN after a positive pre-submit refusal of the separate route", async () => {
    const f = fixture();
    f.nativeConfirmation.mockResolvedValue({ response: 1 });
    f.route.mockResolvedValue({
      state: "failed_before_submit",
      code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    });
    expect(await f.verify(f.expected)).toMatchObject({
      error: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    });
    expect(f.send).not.toHaveBeenCalled();
    // Go is asked about the settings and leaves the mark, which is not its own.
    expect(f.clearOld).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        claim: "none",
        page: expect.objectContaining({ state: "failed_before_submit" }),
      }),
    );
    expect(f.settings.setup.connect.outcomeUnknown).toBe(true);
    expect(f.settings.connectors.secureMcp.appVerificationPending).toBe(true);
    expect(f.dispose).not.toHaveBeenCalled();
  });
});
