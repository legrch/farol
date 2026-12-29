import { describe, expect, it, vi } from "vitest";
import { createCleanups } from "../host/quit/cleanups";
import { connectorCells, recoveryCells, signInCells } from "../host/state";
import {
  assembleConfiguration,
  type ConfigurationAssemblyPorts,
} from "./assembly";
import { createAuthorityCommands } from "./computer/authority";
import { createConfigurationDispatch } from "./dispatch";
import { createConfigurationRequest } from "./request";
import { createOperationLedger } from "../chat/task/ledger";
import { createPreparedTasks } from "../chat/task/prepared";
import { preparedBridge } from "../../../tests/support/prepared";
import { openAdmission } from "../../../tests/support/desktop-admission";
import {
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each part is built, and from what.
vi.mock("./dispatch", async (original) => {
  const real = await original<typeof import("./dispatch")>();
  return {
    ...real,
    createConfigurationDispatch: vi.fn(real.createConfigurationDispatch),
  };
});
vi.mock("./request", async (original) => {
  const real = await original<typeof import("./request")>();
  return {
    ...real,
    createConfigurationRequest: vi.fn(real.createConfigurationRequest),
  };
});

function fixture(
  options: Readonly<{
    settings?: boolean;
    ports?: object;
  }> = {},
) {
  const stagingCleanups = createCleanups();
  const connectorState = connectorCells();
  const desktopAdmission = openAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    workspaceEdit: () => false,
    connectorStart: () => false,
    engineRestart: () => false,
    engineDown: () => false,
  });
  const configuration =
    options.settings === false
      ? null
      : ({ snapshot: () => ({ status: "error" }) } as never);
  const failure = (error: string) => ({
    ok: false,
    error,
    snapshot: { status: "error" },
  });
  const change = vi.fn(async () => ({
    status: "refused" as const,
    code: "AUTHORITY_CHANGE_IN_PROGRESS",
  }));
  const ports = {
    connector: {},
    connectorState,
    recovery: recoveryCells(),
    signIn: signInCells(),
    env: {},
    configuration: () => configuration,
    authorityCommands: createAuthorityCommands({
      configuration: () => configuration,
      configurationFailure: failure as never,
      authority: { change },
    }),
    desktopAuthority: {
      change,
      changing: () => false,
      guide: { submit: vi.fn(), answered: vi.fn() },
    },
    desktopGoCore: () => null,
    desktopAdmission,
    operationsStore: () =>
      ({ begin: async () => null, finish: async () => {} }) as never,
    preparedTasks: createPreparedTasks(() => preparedBridge(), stagingCleanups),
    configurationFailure: failure,
    directChatStart: () => null,
    goReadonlyConversation: () => null,
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
    readonlyAccountCommands: {},
    lostChat: { answer: () => null },
    operationLedger: createOperationLedger(() => null),
    ...options.ports,
  } as unknown as ConfigurationAssemblyPorts;
  return {
    connectorState,
    desktopAdmission,
    change,
    stagingCleanups,
    host: assembleConfiguration(ports),
  };
}

// A desktop whose owner may preview a file. Go refuses the file itself, so that
// only what the desktop asks is judged here.
function previewing() {
  const settings = guidedSettingsFixture();
  const core = {
    connection: {
      seen: undefined as { running: boolean; starting: boolean } | undefined,
      resume: async () => ({}),
    },
    prepareReadonlyTask: vi.fn(async () => ({
      status: "refused",
      code: "CHATGPT_PROMPT_TOO_LARGE",
    })),
  };
  const pick = vi.fn(async () => "notes.md");
  const made = fixture({
    ports: {
      configuration: () => ({
        snapshot: () => ({ status: "ready", settings }),
      }),
      desktopGoCore: () => core,
      chatGptRoute: () => ({}),
      chatGptConversationAdmissionFailure: () => null,
      pendingChatGptReadonlyTask: () => null,
      retainedConversation: { mark: () => 1, holds: () => true },
      buildIdentity: { buildId: "build" },
      selectedWorkspaceFile: pick,
      readonlyAccountConfirmations: new WeakMap(),
    },
  });
  return {
    ...made,
    core,
    pick,
    preview: () =>
      made.host.configureProduct({
        kind: "chatgpt.prepare-readonly-task",
        workspaceId: fixtureWorkspaceId,
      }),
  };
}

describe("configuration assembly", () => {
  it.each(["done", "unknown"])(
    "observes a %s guide without changing a pending stop or resuming",
    async (state) => {
      const operationId = "22222222-2222-4222-8222-222222222222";
      const command = {
        kind: "computer.guide-folder",
        workspaceId: fixtureWorkspaceId,
        operationId,
        observe: true,
      };
      const resume = vi.fn(async () => ({}));
      const operationsStore = vi.fn();
      const ask = vi.fn(async () => {
        expect(made.desktopAdmission.configurationRequests).toBe(1);
        expect(made.host.connectorStops.answered()).toBe(state === "unknown");
        return {
          status: "done",
          answer: {
            status: "done",
            operationId,
            state,
            reconnected: false,
            leftStopped: false,
          },
        };
      });
      const made = fixture({
        ports: {
          desktopGoCore: () => ({
            documents: { ask },
            connection: { resume },
            backendAvailable: false,
          }),
          operationsStore,
          configuration: () => ({
            snapshot: () => ({
              status: "ready",
              settings: guidedSettingsFixture(),
            }),
          }),
          configurationFailure: (error: string) => ({
            ok: false,
            error,
            snapshot: { status: "error", error: "SETTINGS_CORRUPT" },
          }),
        },
      });
      if (state === "done")
        await made.host.connectorStops.around(command, async () => ({
          ok: false,
          error: "SETTINGS_WRITE_FAILED",
          snapshot: { status: "error", error: "SETTINGS_CORRUPT" },
        }));
      const result = await made.host.configureProduct(command);
      expect(result.ok).toBe(state === "done");
      expect(result.guide).toMatchObject({ operationId, state });
      expect(made.host.connectorStops.answered()).toBe(state === "unknown");
      expect(made.desktopAdmission.configurationRequests).toBe(0);
      expect(ask).toHaveBeenCalledOnce();
      expect(resume).not.toHaveBeenCalled();
      expect(operationsStore).not.toHaveBeenCalled();

      await expect(
        made.host.configureProduct({ ...command, access: "read" }),
      ).resolves.toMatchObject({ error: "SETTINGS_INPUT_INVALID" });
      expect(resume).toHaveBeenCalledExactlyOnceWith({ kind: "answered" });
      expect(ask).toHaveBeenCalledOnce();
    },
  );

  it("builds nothing until a command arrives, then each part once", async () => {
    vi.mocked(createConfigurationDispatch).mockClear();
    vi.mocked(createConfigurationRequest).mockClear();
    const made = fixture({ settings: false });
    expect(createConfigurationDispatch).not.toHaveBeenCalled();
    expect(createConfigurationRequest).not.toHaveBeenCalled();
    expect(made.host.credentialRecovery()).toBeNull();
    await made.host.configureProduct({ kind: "model.rollback" });
    await made.host.configureProduct({ kind: "model.rollback" });
    expect(createConfigurationDispatch).toHaveBeenCalledTimes(1);
    expect(createConfigurationRequest).toHaveBeenCalledTimes(1);
  });

  it("refuses a command while the settings are not there", async () => {
    const made = fixture({ settings: false });
    expect(
      await made.host.configureProduct({ kind: "model.rollback" }),
    ).toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
      snapshot: { status: "error" },
    });
  });

  it("cancels the launch resume on an owner's connector command only", async () => {
    const made = fixture({ settings: false });
    await made.host.configureProduct({ kind: "model.rollback" });
    expect(made.connectorState.startupResumeCancelled.get()).toBe(false);
    await made.host.configureProduct({ kind: "connector.stop" });
    expect(made.connectorState.startupResumeCancelled.get()).toBe(true);
  });

  it("asks Go once for an authority change, counted as a request, and shows its answer", async () => {
    const made = fixture();
    made.change.mockImplementation(async () => {
      expect(made.desktopAdmission.configurationRequests).toBe(1);
      return { status: "refused", code: "CONNECTOR_STOP_REQUIRED" };
    });
    const command = {
      kind: "computer.remove-workspace",
      workspaceId: fixtureWorkspaceId,
    };
    expect(await made.host.configureProduct(command)).toEqual({
      ok: false,
      error: "CONNECTOR_STOP_REQUIRED",
      snapshot: { status: "error" },
    });
    expect(made.change).toHaveBeenCalledExactlyOnceWith(command, {
      change: {
        kind: "remove",
        now: expect.any(String),
        input: JSON.stringify({ workspaceId: fixtureWorkspaceId }),
      },
    });
    expect(made.desktopAdmission.configurationRequests).toBe(0);
  });

  it("asks nothing of a desktop that quits", async () => {
    const made = fixture();
    made.desktopAdmission.beginQuit();
    expect(
      await made.host.configureProduct({
        kind: "computer.remove-workspace",
        workspaceId: fixtureWorkspaceId,
      }),
    ).toMatchObject({ ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" });
    expect(made.change).not.toHaveBeenCalled();
  });

  // The predicate is the assembled one, over what the desktop holds and sees.
  describe.each<[string, (made: ReturnType<typeof previewing>) => void]>([
    [
      "runs",
      (made) =>
        made.connectorState.runtime.set({ isRunning: () => true } as never),
    ],
    [
      "is started by this window",
      (made) => made.connectorState.startInFlight.set(new Promise(() => {})),
    ],
    [
      "is started by Go itself",
      (made) => {
        made.core.connection.seen = { running: false, starting: true };
      },
    ],
  ])("a file preview while a connector %s", (_state, serves) => {
    it("is refused before the picker", async () => {
      const made = previewing();
      serves(made);
      expect(await made.preview()).toMatchObject({
        ok: false,
        error: "CONNECTOR_STOP_REQUIRED",
      });
      expect(made.pick).not.toHaveBeenCalled();
      expect(made.core.prepareReadonlyTask).not.toHaveBeenCalled();
    });

    it("is refused after a picker it began under", async () => {
      const made = previewing();
      made.pick.mockImplementation(async () => {
        serves(made);
        return "notes.md";
      });
      expect(await made.preview()).toMatchObject({
        ok: false,
        error: "CONNECTOR_STOP_REQUIRED",
      });
      expect(made.pick).toHaveBeenCalledTimes(1);
      expect(made.core.prepareReadonlyTask).not.toHaveBeenCalled();
    });
  });

  it("asks Go for a file preview while no connector serves", async () => {
    const made = previewing();
    made.core.connection.seen = { running: false, starting: false };
    expect(await made.preview()).toMatchObject({
      ok: false,
      error: "CHATGPT_PROMPT_TOO_LARGE",
    });
    expect(made.core.prepareReadonlyTask).toHaveBeenCalledTimes(1);
  });
});
