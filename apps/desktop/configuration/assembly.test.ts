import { describe, expect, it, vi } from "vitest";
import { AuthorityTransitionReservation } from "../host/transition";
import { DesktopAdmission } from "../host/admission";
import { createCleanups } from "../host/cleanups";
import {
  authorityCells,
  connectorCells,
  recoveryCells,
  signInCells,
} from "../host/state";
import {
  assembleConfiguration,
  type ConfigurationAssemblyPorts,
} from "./assembly";
import { createConfigurationDispatch } from "./dispatch";
import { createConfigurationPipeline } from "./pipeline";
import { createOperationLedger } from "../chat/ledger";
import { createPreparedTasks } from "../chat/prepared";
import { done, preparedBridge } from "../../../tests/support/prepared";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each part is built, and from what.
vi.mock("./dispatch", async (original) => {
  const real = await original<typeof import("./dispatch")>();
  return {
    ...real,
    createConfigurationDispatch: vi.fn(real.createConfigurationDispatch),
  };
});
vi.mock("./pipeline", async (original) => {
  const real = await original<typeof import("./pipeline")>();
  return {
    ...real,
    createConfigurationPipeline: vi.fn(real.createConfigurationPipeline),
  };
});

function fixture(
  options: Readonly<{
    settings?: boolean;
    /** A staged attachment the owner has not sent yet. */
    attachment?: string;
    /** Go's prepared task; a removal that leaves a copy. */
    copiesStay?: boolean;
  }> = {},
) {
  const stagingCleanups = createCleanups();
  const connectorState = connectorCells();
  const authority = authorityCells();
  const desktopAdmission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
  const configuration =
    options.settings === false
      ? null
      : ({ snapshot: () => ({ status: "error" }) } as never);
  const seenKinds: (string | null)[] = [];
  const unused = vi.fn() as never;
  const ports = {
    connector: {
      computerMcpLifecycle: () => ({
        hasUnconfirmedStop: async () => false,
        beginStop: async () => {},
        confirmStop: async () => {},
      }),
      stopAndConfirmComputerMcp: unused,
    },
    connectorState,
    authority,
    recovery: recoveryCells(),
    signIn: signInCells(),
    env: {},
    configuration: () => configuration,
    // Read by the direct authority change while it holds the reservation.
    desktopGoCore: () => {
      const kind = authority.activeKind.get();
      if (kind !== null) seenKinds.push(kind);
      return null;
    },
    desktopAdmission,
    operationsStore: () =>
      ({ begin: async () => null, finish: async () => {} }) as never,
    statePaths: unused,
    preparedTasks: createPreparedTasks(
      () =>
        preparedBridge({
          cancel: async () => done({ removed: !options.copiesStay }),
        }),
      createOperationLedger(() => null),
      stagingCleanups,
    ),
    compiledGoCore: () => null,
    pendingChatGptAttachmentTask: () =>
      options.attachment === undefined
        ? null
        : { operationId: options.attachment },
    setPendingChatGptAttachmentTask: () => {},
    configurationFailure: (error: string) => ({
      ok: false,
      error,
      snapshot: { status: "error" },
    }),
    transitionRefusal: () => ({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
      snapshot: { status: "error" },
    }),
    codexAgentOperationActive: () => false,
    directChatStart: () => null,
    goReadonlyConversation: () => null,
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
    readonlyAccountCommands: {},
    operationLedger: createOperationLedger(() => null),
  } as unknown as ConfigurationAssemblyPorts;
  return {
    connectorState,
    authority,
    desktopAdmission,
    seenKinds,
    stagingCleanups,
    host: assembleConfiguration(ports),
  };
}

describe("configuration assembly", () => {
  it("builds nothing until a command arrives, then each part once", async () => {
    vi.mocked(createConfigurationDispatch).mockClear();
    vi.mocked(createConfigurationPipeline).mockClear();
    const made = fixture({ settings: false });
    expect(createConfigurationDispatch).not.toHaveBeenCalled();
    expect(createConfigurationPipeline).not.toHaveBeenCalled();
    expect(made.host.credentialRecovery()).toBeNull();
    await made.host.configureProduct({ kind: "model.status" });
    await made.host.configureProduct({ kind: "model.status" });
    expect(createConfigurationDispatch).toHaveBeenCalledTimes(1);
    expect(createConfigurationPipeline).toHaveBeenCalledTimes(1);
  });

  it("tells Quit of a discard that fails after its slot is cleared", async () => {
    const operationId = "00000000-0000-4000-8000-000000000001";
    const made = fixture({ attachment: operationId, copiesStay: true });
    expect(
      await made.host.configureProduct({
        kind: "chatgpt.cancel-attachment-task",
        operationId,
      }),
    ).toMatchObject({ ok: false, error: "CHATGPT_ATTACHMENT_STAGING_FAILED" });
    await expect(made.stagingCleanups.settled()).rejects.toThrow(
      "quit_attachment_cleanup_unconfirmed",
    );
  });

  it("refuses a command while the settings are not there", async () => {
    const made = fixture({ settings: false });
    expect(await made.host.configureProduct({ kind: "model.status" })).toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
      snapshot: { status: "error" },
    });
  });

  it("cancels the launch resume on an owner's connector command only", async () => {
    const made = fixture({ settings: false });
    await made.host.configureProduct({ kind: "model.status" });
    expect(made.connectorState.startupResumeCancelled.get()).toBe(false);
    await made.host.configureProduct({ kind: "connector.stop" });
    expect(made.connectorState.startupResumeCancelled.get()).toBe(true);
  });

  it("refuses an authority change while another transition holds the reservation", async () => {
    const made = fixture();
    const held = made.authority.transitions.tryReserve("agent-admission")!;
    expect(
      await made.host.configureProduct({
        kind: "computer.update-commands",
        commands: "none",
      }),
    ).toMatchObject({ ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" });
    expect(made.seenKinds).toEqual([]);
    expect(made.authority.transitions.current()).toBe("agent-admission");
    held.release();
  });

  it("holds the reservation and names the change until it fails, then frees both", async () => {
    const made = fixture();
    expect(made.authority.transitions).toBeInstanceOf(
      AuthorityTransitionReservation,
    );
    expect(
      await made.host.configureProduct({
        kind: "computer.update-commands",
        commands: "none",
      }),
    ).toMatchObject({ ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" });
    expect(made.seenKinds).toEqual(["computer.update-commands"]);
    expect(made.authority.activeKind.get()).toBeNull();
    expect(made.authority.transitions.current()).toBeNull();
    expect(made.desktopAdmission.configurationRequests).toBe(0);
  });
});
