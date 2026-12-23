import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type MockInstance,
} from "vitest";
import { desktopCoreArtifactRoot } from "../dev-core-layout.ts";
import {
  DesktopGoCore,
  startDesktopGoCore,
  type DesktopCoreSelection,
} from "./host.ts";
import {
  AttestedCore,
  type CoreArtifactDeclaration,
} from "../bridge/attested.ts";
import type { BrowserDriver } from "../bridge/browser.ts";
import { startupArguments } from "../bridge/launch.ts";
import { BridgeError, type Client } from "../bridge/client.ts";
import { CORE_QUALIFICATION_BUDGET_MS } from "../bridge/core-resources.ts";
import type {
  Json,
  Outcome,
  ChatReadIntentAccountApprove,
} from "../bridge/wire.ts";
import { defaultSettings } from "../../../src/apps/desktop/settings/rules";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import shellFixture from "../../../tests/fixtures/shell-launch.json";

// Source-only composition tests: artifact bytes, provisioning, launch and RPC
// are explicit doubles. Authority/Computer adapters and artifact parsing are real.
// No native executable, profile, Electron main, provider or model is exercised.
const ports = vi.hoisted(() => ({
  declaration: "",
  open: vi.fn(() => 41),
  close: vi.fn(),
  provision: vi.fn(),
  existing: vi.fn(),
  qualify: vi.fn(),
  resources: vi.fn(async (..._args: unknown[]) => undefined),
  runtime: vi.fn(async (..._args: unknown[]) => ({
    path: "/synthetic/Farol.app",
    device: "11",
    inode: "22",
  })),
  spawn: vi.fn(() => {
    throw new Error("Real child creation is forbidden in this fixture");
  }),
  legacyRead: vi.fn(() => {
    throw new Error("TypeScript fallback is forbidden for a selected Go host");
  }),
}));
vi.mock("node:fs", async (original) => {
  const actual = await original<typeof import("node:fs")>();
  return {
    ...actual,
    default: {
      ...actual,
      openSync: ports.open,
      closeSync: ports.close,
      fstatSync: () => ({
        isFile: () => true,
        nlink: 1n,
        size: BigInt(Buffer.byteLength(ports.declaration)),
        mtimeNs: 1n,
        ctimeNs: 1n,
      }),
      readSync: (_fd: number, buffer: Buffer) =>
        buffer.write(ports.declaration, "utf8"),
    },
  };
});
vi.mock("node:child_process", async (original) => ({
  ...(await original<typeof import("node:child_process")>()),
  spawn: ports.spawn,
}));
vi.mock("../bridge/storage.ts", () => ({
  openNativeProfileStorage: ports.provision,
  openExistingNativeProfileStorage: ports.existing,
}));
vi.mock("../bridge/profile.ts", () => ({
  qualifyProfileLaunch: ports.qualify,
}));
vi.mock("../bridge/core-resources.ts", async (original) => ({
  ...(await original<typeof import("../bridge/core-resources.ts")>()),
  verifyCoreResources: ports.resources,
}));
vi.mock("../bridge/shell-runtime.ts", () => ({
  attestShellRuntime: ports.runtime,
}));
vi.mock("../../../src/modules/computer/infra/native/readonly", () => ({
  NativeReadonlyWorkspace: class {
    execute = ports.legacyRead;
  },
}));

const context = {
  profileId: "00000000-0000-4000-8000-00000000000a",
  backendGeneration: "backend-one",
};
const artifact: CoreArtifactDeclaration = {
  schema: "farol-core-artifact/1",
  build: {
    buildId: "a".repeat(64),
    sourceSHA: "b".repeat(40),
    sourceTreeDigest: "c".repeat(64),
    platform: { goos: "darwin", goarch: "arm64" },
  },
  binary: { path: "bin/farol-core", size: 128, sha256: "d".repeat(64) },
};
const methods = [
  "computer.settings.document.publish",
  "chat.turn",
  "computer.workspace.read",
] as const;
type Fault = (method: string, outcome: Outcome) => Outcome;

function ownerSettings(): ProductSettings {
  let id = 0;
  const settings = defaultSettings(
    () => `00000000-0000-4000-8000-${String(++id).padStart(12, "0")}`,
  );
  return ProductSettingsSchema.parse({
    ...settings,
    revision: 23,
    computer: {
      ...settings.computer,
      generation: 7,
      workspaces: [
        {
          workspaceId: "00000000-0000-4000-8000-0000000000f1",
          root: "/synthetic/work",
          label: "Selected work",
          access: "read",
          excludedPaths: [],
          rootIdentity: { device: "11", inode: "22" },
          gitHistoryApproved: false,
          accessCheck: null,
        },
      ],
    },
  });
}

function transport(fault?: Fault) {
  const events: string[] = [];
  const replies: Outcome[] = [];
  let closePoll: (() => void) | undefined;
  let stopPoll: (() => void) | undefined;
  let closeDocumentWait: (() => void) | undefined;
  let stopDocumentWait: (() => void) | undefined;
  let announce: ((state: Json) => void) | undefined;
  let states = 0;
  let latest: Record<string, Json> | undefined;
  let publications = 0;
  let endRoutePoll: (() => void) | undefined;
  let quiesced = false;
  const request = vi.fn<Client["request"]>(
    async (method, body, options = {}) => {
      events.push(method);
      const input = body as Record<string, Json>;
      let data: Json;
      switch (method) {
        case "chat.browser.next":
          if (quiesced) {
            data = {};
            break;
          }
          return new Promise<Outcome>((resolve, reject) => {
            closePoll = () =>
              reject(new BridgeError("unavailable", "client_closed"));
            stopPoll = () =>
              resolve({
                status: "ok",
                requestId: options.id!,
                context,
                data: {},
              });
          });
        case "chat.route.next":
          return new Promise<Outcome>((resolve) => {
            endRoutePoll = () =>
              resolve({
                status: "ok",
                requestId: options.id!,
                context,
                data: {},
              });
          });
        case "computer.settings.document.next": {
          const quiet: Outcome = {
            status: "unavailable",
            code: "settings_document_quiet",
            requestId: options.id!,
            context,
          };
          if (quiesced) return quiet;
          // As Go: a state newer than the one named is answered at once.
          if (
            latest &&
            BigInt(String(latest.sequence)) > BigInt(String(input.after))
          )
            return {
              status: "ok",
              requestId: options.id!,
              context,
              data: latest,
            };
          return new Promise<Outcome>((resolve, reject) => {
            closeDocumentWait = () =>
              reject(new BridgeError("unavailable", "client_closed"));
            stopDocumentWait = () => resolve(quiet);
            announce = (state) => {
              latest = state as Record<string, Json>;
              resolve({
                status: "ok",
                requestId: options.id!,
                context,
                data: state,
              });
            };
          });
        }
        case "core.fresh.close":
          quiesced = true;
          stopPoll?.();
          stopDocumentWait?.();
          data = { drained: true };
          break;
        case "core.retirement.prepare":
          quiesced = true;
          stopPoll?.();
          stopDocumentWait?.();
          data = { handoffId: input.handoffId!, receiptDigest: "d".repeat(64) };
          break;
        case "core.retirement.ack":
          data = { ...input, ackDigest: "a".repeat(64) };
          break;
        case "computer.settings.document.publish":
          data = {
            status: "done",
            state: {
              sequence: String(++states),
              served: "granted",
              publication: {
                fence: "9",
                storeRevision: "41",
                settingsRevision: "23",
                generation: "7",
                approvalDigest: "e".repeat(64),
                publishOperationId: `publication-${++publications}`,
              },
            },
          };
          latest = (data as { state: Record<string, Json> }).state;
          break;
        case "chat.turn":
          data = {
            ownerId: "owner-desktop",
            sessionId: input.sessionId!,
            taskId: input.taskId!,
            taskEpoch: "1",
            participantId: "go-created-participant",
            turnId: input.turnId!,
            generation: "1",
            admissionOperationId: options.operationId!,
            storeRevision: "42",
          };
          break;
        case "computer.workspace.read":
          data = {
            ...input,
            text: "Selected file\n",
            bytes: "14",
            sha256: "f".repeat(64),
          };
          break;
        case "computer.settings.list":
          data = {
            ...input,
            root: { path: "/synthetic/work", device: "1", inode: "2" },
            entries: ["note.md", "folder/"],
            truncated: false,
          };
          break;
        case "computer.settings.snapshot":
          data = {
            ...input,
            root: { path: "/synthetic/work", device: "1", inode: "2" },
            bytes: 5,
            sha256: "b".repeat(64),
          };
          break;
        case "computer.settings.search":
          data = {
            ...input,
            root: { path: "/synthetic/work", device: "1", inode: "2" },
            matches: [
              {
                path: "note.md",
                line: "1",
                text: "retained",
                truncated: false,
              },
            ],
            resultLimited: false,
            scanLimited: false,
          };
          break;
        case "computer.settings.delivery.apply":
        case "computer.settings.delivery.observe": {
          const edit = input.request as Record<string, Json> | undefined;
          const pending = edit
            ? {
                backend: "go-owner-v2",
                operationId: options.operationId!,
                profileId: context.profileId,
                workspaceId: edit.workspaceId!,
                relativePath: edit.relativePath!,
                computerGeneration: (edit.publication as Record<string, Json>)
                  .generation!,
                beforeSHA256: edit.expectedSHA256!,
                submittedAt: "2026-10-04T00:00:00.123456789Z",
              }
            : (input.pending as Record<string, Json>);
          data = {
            state: "offered",
            pending,
            receiptId: "delivery-receipt",
            retention: "durable",
            result: {
              operationId: pending.operationId!,
              workspaceId: pending.workspaceId!,
              computerGeneration: pending.computerGeneration!,
              phase: "completed",
              publication: "durable",
              receipt: {
                operation: "edit",
                relativePath: pending.relativePath!,
                bytes: "8",
                replacements: 1,
                beforeSHA256: pending.beforeSHA256!,
                afterSHA256: "c".repeat(64),
              },
            },
          };
          break;
        }
        case "computer.settings.delivery.ack":
          data = {
            receiptId: input.receiptId!,
            pending: input.pending!,
            acknowledged: true,
          };
          break;
        case "chat.readintent.account.approve":
          data = {
            admission: input.admission!,
            approvalId: "go-account-approval",
            principalKey: input.confirmedPrincipalKey!,
          };
          break;
        case "chat.readintent.account.revoke":
          data = { admission: input.admission! };
          break;
        default:
          throw new Error(`Unexpected RPC: ${method}`);
      }
      const outcome: Outcome = {
        status: "ok",
        requestId: options.id!,
        ...(options.operationId ? { operationId: options.operationId } : {}),
        context,
        data,
      };
      const reply = fault ? fault(method, outcome) : outcome;
      replies.push(reply);
      return reply;
    },
  );
  const close = vi.fn(async () => {
    events.push("client.close");
    closePoll?.();
    closeDocumentWait?.();
  });
  const closeAndObserve = vi
    .fn<Client["closeAndObserve"]>()
    .mockResolvedValue(
      Object.freeze({ exitCode: 0, signal: null, forced: false }),
    );
  // Deliberately only the host-facing Client port; no constructor/child pipes.
  const client = {
    request,
    close,
    closeAndObserve,
    verifiedContext: context,
    verifiedCapabilities: Object.freeze([
      "core.status",
      "computer.settings.inspect",
      "computer.settings.list",
      "computer.settings.search",
      "computer.settings.snapshot",
      "chat.archive.list",
      "chat.archive.read",
    ]),
  } as unknown as Client;
  return {
    client,
    request,
    close,
    closeAndObserve,
    events,
    replies,
    endRoutePoll: () => endRoutePoll?.(),
    // Go announces that nothing is served any more.
    withdraw: () => announce?.({ sequence: String(++states), served: "none" }),
  };
}

let settings: ProductSettings;
let selection: DesktopCoreSelection;
let profileClose: ReturnType<typeof vi.fn>;
let start: MockInstance<AttestedCore["start"]>;
function shellSelection(): DesktopCoreSelection {
  const core = {
    ...structuredClone(artifact),
    binary: { ...artifact.binary, path: "farol-backend" },
  };
  const support = {
    ...structuredClone(shellFixture.declaration),
    core: structuredClone(core),
  };
  ports.declaration = JSON.stringify(core);
  return {
    ...selection,
    artifactRoot: "/synthetic/Farol.app/Contents/Resources/app",
    compiledArtifact: core,
    compiledResources: { synthetic: "independent-resource-selection" },
    compiledShell: {
      support,
      watchdogSource: Buffer.from(shellFixture.host.watchdogSource),
    },
  };
}
beforeEach(async () => {
  vi.clearAllMocks();
  // Host compatibility is explicit and independent of the machine running CI.
  vi.stubGlobal(
    "process",
    new Proxy(process, {
      get(target, key, receiver) {
        if (key === "platform") return "darwin";
        if (key === "arch") return "arm64";
        return Reflect.get(target, key, receiver) as unknown;
      },
    }),
  );
  settings = ownerSettings();
  selection = {
    previousHostDrainConfirmed: true,
    compiledArtifact: structuredClone(artifact),
    build: {
      schema: 1,
      product: "Farol",
      version: "0.1.0",
      bundleId: "io.github.legrch.farol",
      updateChannel: "local-preview-only",
      builtAt: "2026-10-03T00:00:00.000Z",
      sourceCommit: artifact.build.sourceSHA,
      sourceTreeDigest: artifact.build.sourceTreeDigest,
      sourceDirty: false,
      buildId: artifact.build.buildId,
    },
    artifactRoot: "/synthetic/artifact",
    stateRoot: "/synthetic/state",
    home: "/synthetic/home",
    settings: vi.fn(() => settings),
    browser: vi.fn(() => ({
      driver: Object.fromEntries(
        ["prepare", "verifySend", "send", "observe", "cancel", "dispose"].map(
          (method) => [
            method,
            vi.fn(async () => {
              throw new Error(`Unexpected physical operation: ${method}`);
            }),
          ],
        ),
      ) as unknown as BrowserDriver,
      withdraw: vi.fn(),
    })),
  };
  ports.declaration = JSON.stringify(artifact);
  ports.provision.mockReturnValue({
    profileId: context.profileId,
    root: "/synthetic/state/go-core",
    storeMode: "open",
    settingsMutations: true,
  });
  ports.existing.mockReturnValue({
    profileId: context.profileId,
    root: "/synthetic/state/go-core",
    storeMode: "open",
    settingsMutations: false,
  });
  profileClose = vi.fn(() => ({ state: "closed" as const }));
  ports.qualify.mockReturnValue({
    state: "qualified",
    profile: {
      beforeSpawn: vi.fn(() => ({ state: "qualified", binding: {} })),
      close: profileClose,
    },
  });
  start = vi
    .spyOn(AttestedCore.prototype, "start")
    .mockRejectedValue(new Error("Unconfigured synthetic core launch"));
  vi.spyOn(AttestedCore.prototype, "completeRetirement").mockResolvedValue();
});
afterEach(() => {
  expect(ports.spawn).not.toHaveBeenCalled();
  expect(ports.legacyRead).not.toHaveBeenCalled();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("normal Go host startup", () => {
  it("replaces a settled self-test manager after a connector binding change", () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const internal = host as unknown as {
      connector: unknown;
      selfTests: unknown;
      selfTestBinding: unknown;
      settingsMutationProfile: () => string;
      selfTestManager: () => unknown;
    };
    internal.settingsMutationProfile = () => "profile";
    const old = { canRetire: () => true };
    internal.selfTests = old;
    internal.selfTestBinding = { generation: 1 };
    internal.connector = { availableBinding: { generation: 2 } };
    expect(internal.selfTestManager()).not.toBe(old);
  });

  it("hands out one route turn bridge, whose polling ends with the core", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const turns = {
      stop: async () => "cancelled" as const,
      ended: () => undefined,
      tasksChanged: () => undefined,
      lost: () => undefined,
    };
    const bridge = host.connectRouteTurns(turns);
    expect(() => host.connectRouteTurns(turns)).toThrow(
      "ROUTE_TURNS_ALREADY_CONNECTED",
    );
    const polling = bridge.poll();
    await host.close();
    // The poll that was out is answered and no further one leaves.
    f.endRoutePoll();
    await polling;
    expect(f.events.filter((name) => name === "chat.route.next")).toHaveLength(
      1,
    );
  });

  it("hands out one context session bridge, closed with the core", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const callbacks = {
      ask: async () => ({}),
      view: () => undefined,
      lost: () => undefined,
    };
    const bridge = host.connectContextSession(callbacks);
    expect(() => host.connectContextSession(callbacks)).toThrow(
      "CONTEXT_SESSION_ALREADY_CONNECTED",
    );
    await host.close();
    await bridge.poll();
    expect(f.events).not.toContain("chat.session.next");
  });

  it("keeps an unresolved self-test manager on a connector binding change", () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const internal = host as unknown as {
      connector: unknown;
      selfTests: unknown;
      selfTestBinding: unknown;
      settingsMutationProfile: () => string;
      selfTestManager: () => unknown;
    };
    internal.settingsMutationProfile = () => "profile";
    const old = { canRetire: () => false };
    internal.selfTests = old;
    internal.selfTestBinding = { generation: 1 };
    internal.connector = { availableBinding: { generation: 2 } };
    expect(() => internal.selfTestManager()).toThrow(
      "self_test_original_unconfirmed",
    );
    expect(internal.selfTests).toBe(old);
  });
  it("withdraws backend availability when the original verified pipe ends without a new request", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    expect(host.backendAvailable).toBe(true);
    Object.defineProperty(f.client, "verifiedContext", {
      get: () => {
        throw new BridgeError("unavailable", "backend_unavailable");
      },
    });
    expect(host.backendAvailable).toBe(false);
    expect(host.backendAvailable).toBe(false);
    expect(f.request).not.toHaveBeenCalled();
    await host.close();
    expect(host.backendAvailable).toBe(false);
  });
  it.each([
    { sourceDirty: true },
    { buildId: "1".repeat(64) },
    { sourceCommit: "2".repeat(40) },
    { sourceTreeDigest: "3".repeat(64) },
  ])(
    "refuses independent host build mismatch %j before any resources",
    async (patch) => {
      await expect(
        startDesktopGoCore({
          ...selection,
          build: { ...selection.build, ...patch },
        }),
      ).rejects.toMatchObject({
        state: "refused",
        code: "core_host_build_mismatch",
      });
      expect(selection.settings).not.toHaveBeenCalled();
      expect(ports.open).not.toHaveBeenCalled();
      expect(ports.provision).not.toHaveBeenCalled();
      expect(ports.qualify).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    },
  );

  it.each(["goos", "goarch"] as const)(
    "refuses compiled platform %s mismatch before provisioning",
    async (field) => {
      const compiled = { ...artifact, build: { ...artifact.build } };
      if (field === "goos")
        compiled.build.platform = { goos: "linux", goarch: "arm64" };
      else compiled.build.platform = { goos: "darwin", goarch: "amd64" };
      await expect(
        startDesktopGoCore({
          ...selection,
          previousHostDrainConfirmed: true,
          compiledArtifact: compiled,
        }),
      ).rejects.toMatchObject({ code: "core_host_build_mismatch" });
      expect(ports.open).not.toHaveBeenCalled();
      expect(ports.provision).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    },
  );

  it.each(["build", "source", "tree", "path", "size", "digest"])(
    "refuses disk declaration %s mismatch against the independent compiled pin",
    async (field) => {
      const disk = {
        ...artifact,
        build: { ...artifact.build },
        binary: { ...artifact.binary },
      };
      if (field === "build")
        disk.build = { ...disk.build, buildId: "1".repeat(64) };
      if (field === "source")
        disk.build = { ...disk.build, sourceSHA: "2".repeat(40) };
      if (field === "tree")
        disk.build = { ...disk.build, sourceTreeDigest: "3".repeat(64) };
      if (field === "path")
        disk.binary = { ...disk.binary, path: "bin/other-core" };
      if (field === "size") disk.binary = { ...disk.binary, size: 129 };
      if (field === "digest")
        disk.binary = { ...disk.binary, sha256: "4".repeat(64) };
      ports.declaration = JSON.stringify(disk);
      await expect(startDesktopGoCore(selection)).rejects.toMatchObject({
        state: "refused",
        code: "core_host_artifact_mismatch",
      });
      expect(ports.open).toHaveBeenCalledTimes(1);
      expect(ports.close).toHaveBeenCalledExactlyOnceWith(41);
      expect(ports.provision).not.toHaveBeenCalled();
      expect(ports.qualify).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    },
  );

  it.each(["refused", "unknown"] as const)(
    "propagates selected Go startup %s once without a replacement or TS fallback",
    async (state) => {
      const failure = new BridgeError(state, "selected_go_failed");
      start.mockRejectedValue(failure);
      await expect(startDesktopGoCore(selection)).rejects.toBe(failure);
      expect(start).toHaveBeenCalledTimes(1);
      expect(start.mock.calls[0]![0]).toBe(15_000);
      expect(ports.provision).toHaveBeenCalledTimes(1);
      expect(profileClose).toHaveBeenCalledTimes(1);
    },
  );

  it("checks compiled resources before provisioning or spawning", async () => {
    const compiledResources = { synthetic: "independent-resource-selection" };
    const failure = new BridgeError("refused", "core_resources_unqualified");
    ports.resources.mockRejectedValueOnce(failure);
    await expect(
      startDesktopGoCore({ ...selection, compiledResources }),
    ).rejects.toBe(failure);
    expect(ports.resources).toHaveBeenCalledExactlyOnceWith(
      selection.artifactRoot,
      compiledResources,
      artifact,
      expect.any(Number),
      undefined,
    );
    expect(ports.provision).not.toHaveBeenCalled();
    expect(ports.qualify).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
  });

  // What the core answers to the publication at startup, in place of the fake's.
  function publishing(
    f: ReturnType<typeof transport>,
    answer: () => Partial<Outcome>,
  ) {
    const served = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const outcome = await served(method, body, options);
      if (method !== "computer.settings.document.publish") return outcome;
      const answered = { ...outcome, ...answer() };
      // A refusal of the request itself carries no answer.
      if (answered.status === "refused") delete answered.data;
      return answered;
    });
    start.mockResolvedValue(f.client);
  }

  it("keeps the host over a settings fault only Go finds and shows it", async () => {
    const f = transport();
    publishing(f, () => ({
      data: {
        status: "refused",
        code: "SETTINGS_UNAVAILABLE",
        state: { sequence: "1", served: "none", error: "SETTINGS_UNSAFE" },
      },
    }));
    const host = await startDesktopGoCore(selection);
    const shown: unknown[] = [];
    host.documents.follow((state) => shown.push(state.error));
    expect(shown).toEqual(["SETTINGS_UNSAFE"]);
    expect(selection.browser).toHaveBeenCalledTimes(1);
    await host.close();
  });

  it.each([
    [
      "an unknown publication",
      "unknown",
      {
        data: {
          status: "unknown",
          code: "SETTINGS_UNAVAILABLE",
          state: { sequence: "1", served: "none", error: "SETTINGS_UNSAFE" },
        },
      },
    ],
    [
      "a refusal of a document it shows",
      "refused",
      {
        data: {
          status: "refused",
          code: "SETTINGS_UNAVAILABLE",
          state: { sequence: "1", served: "none" },
        },
      },
    ],
    ["a request the core refused", "refused", { status: "refused" as const }],
    ["a crossed answer", "unknown", { requestId: "other" }],
  ])("ends the startup over %s", async (_name, state, answer) => {
    const f = transport();
    publishing(f, () => answer);
    await expect(startDesktopGoCore(selection)).rejects.toMatchObject({
      state,
      code: "computer_publication_failed",
    });
    expect(selection.browser).not.toHaveBeenCalled();
  });

  it("keeps the selected-read source absent by default", async () => {
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(selection);
    expect(start.mock.calls[0]![1]).not.toHaveProperty("codexRead");
    await host.close();
  });

  // Go serves the settings document and the live tasks of that directory only,
  // and the startup publication needs the document.
  it("always names the state directory to the core", async () => {
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(selection);
    const native = start.mock.calls[0]![1]!;
    expect(native.stateDirectory).toBe(selection.stateRoot);
    expect(startupArguments(native, native.codexRead).join(" ")).toContain(
      `--state-directory ${selection.stateRoot}`,
    );
    await host.close();
  });

  it("copies the trusted read pair before awaited qualification", async () => {
    const codexRead = { hostId: "codex" as const, trustedTemp: "/app/tmp" };
    const input = { ...selection, compiledResources: {}, codexRead };
    const f = transport();
    start.mockResolvedValue(f.client);
    ports.resources.mockImplementationOnce(async () => {
      codexRead.trustedTemp = "/other/tmp";
      input.codexRead = { hostId: "codex", trustedTemp: "/replacement/tmp" };
    });
    const host = await startDesktopGoCore(input);
    const native = start.mock.calls[0]![1]!;
    expect(native.codexRead).toEqual({
      hostId: "codex",
      trustedTemp: "/app/tmp",
    });
    expect(native.codexRead).not.toBe(codexRead);
    expect(Object.isFrozen(native.codexRead)).toBe(true);
    await host.close();
  });

  it("refuses a trusted-read accessor before resource or profile work", async () => {
    const get = vi.fn(() => {
      throw new Error("Accessor must remain uncalled");
    });
    Object.defineProperty(selection, "codexRead", { get });
    await expect(startDesktopGoCore(selection)).rejects.toMatchObject({
      code: "invalid_codex_read_launch",
    });
    expect(get).not.toHaveBeenCalled();
    expect(ports.resources).not.toHaveBeenCalled();
    expect(ports.provision).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
  });

  it.each(["refused", "unknown"] as const)(
    "does not replace a selected-read launch after %s startup",
    async (state) => {
      const failure = new BridgeError(state, "selected_go_failed");
      start.mockRejectedValue(failure);
      await expect(
        startDesktopGoCore({
          ...selection,
          codexRead: { hostId: "codex", trustedTemp: "/app/tmp" },
        }),
      ).rejects.toBe(failure);
      expect(start).toHaveBeenCalledTimes(1);
      expect(profileClose).toHaveBeenCalledTimes(1);
      expect(ports.legacyRead).not.toHaveBeenCalled();
    },
  );

  it("binds the qualified bundle and original host identifiers to one child", async () => {
    const input = shellSelection();
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(input);
    const native = start.mock.calls[0]![1]!;
    const payload = JSON.parse(Buffer.from(native.shellMetadata!).toString());
    expect(payload.BuildID).toBe(artifact.build.buildId);
    expect(payload.ProfileID).toBe(context.profileId);
    expect(payload.HostLifetimeID).toBe(native.hostLifetimeId);
    expect(payload.ChildLaunchID).toBe(native.childLaunchId);
    expect(payload.Support.ProtectedBundle).toEqual({
      Path: "/synthetic/Farol.app",
      Identity: { Device: "11", Inode: "22" },
    });
    expect(payload.Support.Backend.Path).toBe(
      "/synthetic/Farol.app/Contents/Resources/app/farol-backend",
    );
    expect(ports.runtime.mock.calls[0]![2]).toBe(
      ports.resources.mock.calls[0]![3],
    );
    expect(ports.resources.mock.invocationCallOrder[0]).toBeLessThan(
      ports.runtime.mock.invocationCallOrder[0]!,
    );
    expect(ports.runtime.mock.invocationCallOrder[0]).toBeLessThan(
      ports.provision.mock.invocationCallOrder[0]!,
    );
    expect(start).toHaveBeenCalledTimes(1);
    await host.close();
  });

  it("keeps the readable packaged route for a version-1 profile without Shell metadata", async () => {
    const input = shellSelection();
    ports.provision.mockReturnValueOnce({
      profileId: context.profileId,
      root: "/synthetic/state/go-core",
      storeMode: "open",
      settingsMutations: false,
    });
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(input);
    expect(ports.resources).toHaveBeenCalledTimes(1);
    expect(ports.runtime).toHaveBeenCalledTimes(1);
    expect(start).toHaveBeenCalledTimes(1);
    const native = start.mock.calls[0]![1]!;
    expect(native.storeMode).toBe("open");
    expect(native.settingsMutations).toBe(false);
    expect(Object.hasOwn(native, "shellMetadata")).toBe(false);
    expect(() => host.settingsMutationProfile()).toThrow(
      "host_mutation_storage_unavailable",
    );
    await host.close();
  });

  it.each([undefined, null])(
    "withholds selected Shell without resource closure: %s",
    async (compiledResources) => {
      const input = shellSelection();
      await expect(
        startDesktopGoCore({ ...input, compiledResources }),
      ).rejects.toThrow("shell_host_resources_missing");
      expect(ports.runtime).not.toHaveBeenCalled();
      expect(ports.provision).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    },
  );

  it("refuses a crossed Shell core before filesystem qualification", async () => {
    const input = shellSelection();
    const support = input.compiledShell!
      .support as typeof shellFixture.declaration;
    support.core.binary.sha256 = "9".repeat(64);
    await expect(startDesktopGoCore(input)).rejects.toThrow(
      "shell_support_binding_mismatch",
    );
    expect(ports.resources).not.toHaveBeenCalled();
    expect(ports.runtime).not.toHaveBeenCalled();
    expect(ports.provision).not.toHaveBeenCalled();
  });

  it("refuses an unpackaged Shell layout without provisioning", async () => {
    const input = shellSelection();
    await expect(
      startDesktopGoCore({ ...input, artifactRoot: "/synthetic/artifact" }),
    ).rejects.toThrow("shell_host_layout_mismatch");
    expect(ports.runtime).not.toHaveBeenCalled();
    expect(ports.provision).not.toHaveBeenCalled();
  });

  it("qualifies source Dev Shell from its launcher-owned protected resource layout", async () => {
    const input = shellSelection();
    const artifactRoot = desktopCoreArtifactRoot(
      "/synthetic/repo/_output/dev-core/Contents/Resources/app",
      "dev",
    );
    const appRoot = "/synthetic/repo/_output/dev-core";
    ports.runtime.mockResolvedValueOnce({
      path: appRoot,
      device: "11",
      inode: "22",
    });
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore({ ...input, artifactRoot });
    expect(ports.resources).toHaveBeenCalledWith(
      artifactRoot,
      input.compiledResources,
      expect.anything(),
      expect.any(Number),
      undefined,
    );
    expect(ports.runtime).toHaveBeenCalledWith(
      appRoot,
      input.compiledShell!.support,
      expect.any(Number),
      undefined,
    );
    expect(start).toHaveBeenCalledTimes(1);
    expect(start.mock.calls[0]![1]!.shellMetadata).toBeInstanceOf(Uint8Array);
    expect(host.shellAvailable).toBe(true);
    await host.close();
    expect(host.shellAvailable).toBe(false);
  });

  it.each(["dev", "preview"] as const)(
    "keeps packaged %s Shell checks mandatory with no failure fallback",
    async (environment) => {
      const input = shellSelection();
      const artifactRoot = desktopCoreArtifactRoot(
        input.artifactRoot,
        environment,
      );
      expect(artifactRoot).toBe(input.artifactRoot);
      const failure = new BridgeError("refused", "shell_runtime_unqualified");
      ports.runtime.mockRejectedValueOnce(failure);
      await expect(startDesktopGoCore({ ...input, artifactRoot })).rejects.toBe(
        failure,
      );
      expect(ports.provision).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    },
  );

  it("preserves runtime qualification refusal without launching a fallback", async () => {
    const input = shellSelection();
    const failure = new BridgeError("refused", "shell_runtime_unqualified");
    ports.runtime.mockRejectedValueOnce(failure);
    await expect(startDesktopGoCore(input)).rejects.toBe(failure);
    expect(ports.provision).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
  });

  // Measured: a busy packaged launch spent 2 s on qualification that takes
  // 0.3 s idle, and the former 2 s budget refused one launch in fifteen.
  it("gives resource and Shell qualification one startup budget, not two seconds", async () => {
    const input = shellSelection();
    const f = transport();
    start.mockResolvedValue(f.client);
    const before = performance.now();
    const host = await startDesktopGoCore(input);
    const deadline = ports.resources.mock.calls[0]![3] as number;
    // The deadline is created after `before`, so a correct host always gives
    // at least the full budget from `before`; setup time only adds to it. The
    // 1 ms only absorbs floating-point rounding. The old 2 s budget fails here.
    expect(deadline - before).toBeGreaterThanOrEqual(
      CORE_QUALIFICATION_BUDGET_MS - 1,
    );
    expect(deadline - performance.now()).toBeLessThanOrEqual(
      CORE_QUALIFICATION_BUDGET_MS,
    );
    expect(CORE_QUALIFICATION_BUDGET_MS).toBe(10_000);
    expect(ports.runtime.mock.calls[0]![2]).toBe(deadline);
    await host.close();
  });

  it("forwards the same passive observer and deadline to both qualification stages", async () => {
    const input = shellSelection();
    const f = transport();
    start.mockResolvedValue(f.client);
    const observer = vi.fn();
    const host = await startDesktopGoCore({
      ...input,
      onQualificationObservation: observer,
    });
    expect(ports.resources.mock.calls[0]![4]).toBe(observer);
    expect(ports.runtime.mock.calls[0]![3]).toBe(observer);
    expect(ports.runtime.mock.calls[0]![2]).toBe(
      ports.resources.mock.calls[0]![3],
    );
    expect(start).toHaveBeenCalledOnce();
    await host.close();
  });

  it("stops selected Shell at a failed resource check", async () => {
    const input = shellSelection();
    const failure = new BridgeError("refused", "core_resources_unqualified");
    ports.resources.mockRejectedValueOnce(failure);
    await expect(startDesktopGoCore(input)).rejects.toBe(failure);
    expect(ports.runtime).not.toHaveBeenCalled();
    expect(ports.provision).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
  });

  it("rejects a runtime identity for a different bundle", async () => {
    const input = shellSelection();
    ports.runtime.mockResolvedValueOnce({
      path: "/other/Farol.app",
      device: "11",
      inode: "22",
    });
    await expect(startDesktopGoCore(input)).rejects.toThrow(
      "shell_host_layout_mismatch",
    );
    expect(ports.provision).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
  });

  it.each([Buffer.alloc(0), Buffer.alloc(65537)])(
    "refuses an unbounded or empty watchdog before resource IO",
    async (watchdogSource) => {
      const input = shellSelection();
      await expect(
        startDesktopGoCore({
          ...input,
          compiledShell: { ...input.compiledShell!, watchdogSource },
        }),
      ).rejects.toThrow("invalid_shell_launch_metadata");
      expect(ports.resources).not.toHaveBeenCalled();
      expect(ports.runtime).not.toHaveBeenCalled();
      expect(ports.provision).not.toHaveBeenCalled();
    },
  );

  it("freezes the Shell source and support before asynchronous qualification", async () => {
    const input = shellSelection();
    const source = Buffer.from(input.compiledShell!.watchdogSource);
    ports.resources.mockImplementationOnce(async () => {
      input.compiledShell!.watchdogSource.fill(0);
      (
        input.compiledShell!.support as typeof shellFixture.declaration
      ).qualification.osBuild = "25A999";
    });
    const f = transport();
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(input);
    const payload = JSON.parse(
      Buffer.from(start.mock.calls[0]![1]!.shellMetadata!).toString(),
    );
    expect(payload.WatchdogSourceBase64).toBe(source.toString("base64"));
    expect(payload.Support.OSBuild).toBe(
      shellFixture.declaration.qualification.osBuild,
    );
    await host.close();
  });

  it("closes the original profile when selected watchdog source does not match", async () => {
    const input = shellSelection();
    input.compiledShell!.watchdogSource.fill(0);
    await expect(startDesktopGoCore(input)).rejects.toThrow(
      "invalid_shell_launch_metadata",
    );
    expect(profileClose).toHaveBeenCalledTimes(1);
    expect(start).not.toHaveBeenCalled();
  });

  it("publishes current settings before exposing the started host", async () => {
    const f = transport();
    start.mockImplementation(async (_deadline, native) => {
      f.events.push("start");
      native!.profile.beforeSpawn();
      return f.client;
    });
    const compiledResources = { synthetic: "independent-resource-selection" };
    const host = await startDesktopGoCore({ ...selection, compiledResources });
    expect(start.mock.calls[0]![1]).not.toHaveProperty("shellMetadata");
    expect(ports.runtime).not.toHaveBeenCalled();
    expect(ports.resources).toHaveBeenCalledExactlyOnceWith(
      selection.artifactRoot,
      compiledResources,
      artifact,
      expect.any(Number),
      undefined,
    );
    expect(f.events).toEqual([
      "start",
      ...methods.slice(0, 1),
      "chat.browser.next",
    ]);
    expect(selection.browser).toHaveBeenCalledExactlyOnceWith(context);
    expect(host.chat).toBeDefined();
    expect(ports.provision).toHaveBeenCalledExactlyOnceWith(
      selection.stateRoot,
      settings.computer.computerId,
    );
    expect(ports.qualify).toHaveBeenCalledExactlyOnceWith({
      profileId: context.profileId,
      root: "/synthetic/state/go-core",
      home: selection.home,
    });
    expect(start).toHaveBeenCalledWith(
      15_000,
      expect.objectContaining({
        ownerId: "owner-desktop",
        computerId: settings.computer.computerId,
        storeMode: "open",
        settingsMutations: true,
      }),
    );
    expect(profileClose).not.toHaveBeenCalled();
    await host.close();
    expect(f.close).toHaveBeenCalledTimes(1);
    await host.close();
    expect(f.close).toHaveBeenCalledTimes(1);
    expect(() => host.chat).toThrow("host_chat_unavailable");
  });

  it("withdraws physical assignments before pipe closure and preserves unknown cleanup", async () => {
    const f = transport();
    start.mockResolvedValue(f.client);
    const connection = selection.browser(context);
    const withdraw = vi.fn(() => f.events.push("browser.withdraw"));
    selection = { ...selection, browser: () => ({ ...connection, withdraw }) };
    const host = await startDesktopGoCore(selection);
    const close = f.close.getMockImplementation()!;
    const failure = new BridgeError("unknown", "backend_cleanup_unconfirmed");
    f.close.mockImplementation(async () => {
      await close();
      throw failure;
    });
    await expect(host.close()).rejects.toBe(failure);
    expect(f.events.slice(-2)).toEqual(["browser.withdraw", "client.close"]);
    await expect(host.close()).rejects.toBe(failure);
    expect(withdraw).toHaveBeenCalledTimes(1);
    expect(f.close).toHaveBeenCalledTimes(1);
    expect(() => host.chat).toThrow("host_chat_unavailable");
  });

  it("does not construct a browser after refused Go publication", async () => {
    const failure = new BridgeError("refused", "publication_refused");
    const f = transport((method, outcome) => {
      if (method === methods[0]) throw failure;
      return outcome;
    });
    start.mockResolvedValue(f.client);
    await expect(startDesktopGoCore(selection)).rejects.toMatchObject({
      state: "refused",
      code: "computer_publication_failed",
    });
    expect(selection.browser).not.toHaveBeenCalled();
    expect(f.events).not.toContain("chat.browser.next");
  });

  it("retains profile ownership with the client after an unknown launch handoff", async () => {
    const failure = new BridgeError("unknown", "backend_cleanup_unconfirmed");
    start.mockImplementation(async (_deadline, native) => {
      native!.profile.beforeSpawn();
      throw failure;
    });
    await expect(startDesktopGoCore(selection)).rejects.toBe(failure);
    expect(start).toHaveBeenCalledTimes(1);
    expect(ports.provision).toHaveBeenCalledTimes(1);
    expect(profileClose).not.toHaveBeenCalled();
  });

  it("closes the selected client after unknown startup publication without retrying", async () => {
    const failure = new BridgeError("unknown", "publication_lost");
    const f = transport((method, outcome) => {
      if (method === methods[0]) throw failure;
      return outcome;
    });
    start.mockImplementation(async (_deadline, native) => {
      native!.profile.beforeSpawn();
      return f.client;
    });
    await expect(startDesktopGoCore(selection)).rejects.toMatchObject({
      state: "unknown",
      code: "computer_publication_failed",
    });
    expect(f.events).toEqual([...methods.slice(0, 1), "client.close"]);
    expect(start).toHaveBeenCalledTimes(1);
    expect(profileClose).not.toHaveBeenCalled();
  });
});

describe("normal Go host read intents", () => {
  it("approves only on an explicit host call and retains the original Go receipt", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const read = await host.readForIntent(
      "preview",
      settings.computer.workspaces[0]!.workspaceId,
      "README.md",
    );
    expect(f.events).toEqual(methods);
    const request: ChatReadIntentAccountApprove = {
      admission: read.admission,
      confirmedPrincipalKey: "c".repeat(64),
      observation: {
        state: "observed",
        source: "provider-session-v1",
        principalKey: "c".repeat(64),
        observedAtMillis: "1",
        expiresAtMillis: "100",
      },
    };
    const receipt = await host.approveReadAccount(request);
    expect(await host.approveReadAccount(request)).toEqual(receipt);
    expect(receipt).toEqual({
      admission: read.admission,
      approvalId: "go-account-approval",
      principalKey: request.confirmedPrincipalKey,
    });
    const revoke = {
      admission: read.admission,
      approvalId: receipt.approvalId,
    };
    await host.revokeReadAccount(revoke);
    await host.revokeReadAccount(revoke);
    expect(f.events).toEqual([
      ...methods,
      "chat.readintent.account.approve",
      "chat.readintent.account.revoke",
    ]);
    await host.close();
    expect(() => host.approveReadAccount(request)).toThrow(
      "host_read_intent_unavailable",
    );
    expect(() => host.revokeReadAccount(revoke)).toThrow(
      "host_read_intent_unavailable",
    );
    expect(start).not.toHaveBeenCalled();
  });

  it("does not repeat an unknown explicit account confirmation", async () => {
    const failure = new BridgeError("unknown", "lost-account-approval");
    const f = transport((method, outcome) => {
      if (method === "chat.readintent.account.approve") throw failure;
      return outcome;
    });
    const host = new DesktopGoCore(f.client, () => settings);
    const read = await host.readForIntent(
      "preview",
      settings.computer.workspaces[0]!.workspaceId,
      "README.md",
    );
    const request: ChatReadIntentAccountApprove = {
      admission: read.admission,
      confirmedPrincipalKey: "c".repeat(64),
      observation: {
        state: "observed",
        source: "provider-session-v1",
        principalKey: "c".repeat(64),
        observedAtMillis: "1",
        expiresAtMillis: "100",
      },
    };
    await expect(host.approveReadAccount(request)).rejects.toBe(failure);
    await expect(host.approveReadAccount(request)).rejects.toBe(failure);
    expect(f.events).toEqual([...methods, "chat.readintent.account.approve"]);
    expect(ports.legacyRead).not.toHaveBeenCalled();
  });
  it("publishes, admits under what Go serves and maps the admission into the read", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    const workspaceId = settings.computer.workspaces[0]!.workspaceId;
    const observed = await host.readForIntent(
      "owner-file-selection",
      workspaceId,
      "README.md",
    );
    expect(f.events).toEqual([...methods]);
    const published = f.replies[0]!.data as {
      state: { publication: Record<string, Json> };
    };
    const admissionRequest = f.request.mock.calls[1]![1];
    expect(admissionRequest).toEqual({
      publication: published.state.publication,
      sessionId: expect.any(String),
      taskId: "owner-file-selection",
      turnId: expect.any(String),
      workspaceIds: [workspaceId],
    });
    expect(observed.admission).toEqual(f.replies[1]!.data);
    const {
      ownerId,
      sessionId,
      taskId,
      taskEpoch,
      participantId,
      turnId,
      generation,
    } = observed.admission;
    expect(f.request.mock.calls[2]![1]).toEqual({
      ownerId,
      sessionId,
      taskId,
      taskEpoch,
      participantId,
      turnId,
      generation,
      callId: expect.any(String),
      workspaceId,
      relativePath: "README.md",
    });
    expect(participantId).toBe("go-created-participant");
    expect(taskEpoch).toBe("1");
    expect(generation).toBe("1");
    expect(observed.result).toEqual({
      status: "ok",
      requestId: f.request.mock.calls[2]![2]!.id,
      context,
      data: f.replies[2]!.data,
    });
    expect(
      new Set(f.request.mock.calls.map(([, , options]) => options!.id)).size,
    ).toBe(3);
    expect(start).not.toHaveBeenCalled();
  });

  it.each(methods.slice(0, 2))(
    "does not replay or continue after unknown %s",
    async (failedMethod) => {
      const failure = new BridgeError("unknown", "acknowledgement_lost");
      const f = transport((method, outcome) => {
        if (method === failedMethod) throw failure;
        return outcome;
      });
      const host = new DesktopGoCore(f.client, () => settings);
      await expect(
        host.readForIntent("owner-file-selection", "work", "README.md"),
      ).rejects.toMatchObject({ state: "unknown" });
      const calls = f.request.mock.calls.length;
      expect(f.events).toEqual(
        methods.slice(0, methods.indexOf(failedMethod) + 1),
      );
      // Nothing is replayed: an unknown admission also keeps this host from
      // admitting again, whatever Go serves next.
      await expect(
        host.readForIntent("another-selection", "work", "README.md"),
      ).rejects.toBeDefined();
      expect(
        f.events.filter((method) => method === "chat.turn").length,
      ).toBeLessThanOrEqual(1);
      expect(f.events).not.toContain("computer.workspace.read");
      expect(calls).toBeGreaterThan(0);
      expect(start).not.toHaveBeenCalled();
    },
  );

  it.each(["admission", "context"])(
    "blocks a crossed %s ACK before reading, without retry",
    async (crossed) => {
      const f = transport((method, outcome) => {
        if (method !== methods[1]) return outcome;
        if (crossed === "context")
          return {
            ...outcome,
            context: { ...context, backendGeneration: "other-backend" },
          };
        return {
          ...outcome,
          data: {
            ...(outcome.data as Record<string, Json>),
            turnId: "other-turn",
          },
        };
      });
      const host = new DesktopGoCore(f.client, () => settings);
      await expect(
        host.readForIntent("owner-file-selection", "work", "README.md"),
      ).rejects.toMatchObject({ state: "unknown" });
      expect(f.events).toEqual(methods.slice(0, 2));
      // Go may publish again; the host admits no further read.
      await expect(
        host.readForIntent("another-selection", "work", "README.md"),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.events).toEqual([...methods.slice(0, 2), methods[0]]);
    },
  );

  it.each(["refused", "unknown", "unavailable"] as const)(
    "returns selected Go read %s without TS fallback or automatic replay",
    async (status) => {
      const f = transport((method, outcome) => {
        if (method !== methods[2]) return outcome;
        const { data: _data, ...envelope } = outcome;
        return { ...envelope, status, code: "selected_read_failed" };
      });
      const host = new DesktopGoCore(f.client, () => settings);
      const observed = await host.readForIntent(
        "owner-file-selection",
        "work",
        "README.md",
      );
      expect(observed.result).toMatchObject({
        status,
        code: "selected_read_failed",
        retry: "never",
      });
      expect(f.events).toEqual(methods);
      expect(start).not.toHaveBeenCalled();
    },
  );

  it("does not disclose a successful read belonging to a different participant", async () => {
    const f = transport((method, outcome) =>
      method === methods[2]
        ? {
            ...outcome,
            data: {
              ...(outcome.data as Record<string, Json>),
              participantId: "other-participant",
            },
          }
        : outcome,
    );
    const host = new DesktopGoCore(f.client, () => settings);
    const observed = await host.readForIntent(
      "owner-file-selection",
      "work",
      "README.md",
    );
    expect(observed.result).toMatchObject({
      status: "unknown",
      code: "crossed_computer_response",
      retry: "never",
    });
    expect(observed.result).not.toHaveProperty("data");
    expect(f.events).toEqual(methods);
  });

  it("returns an unknown lost read response without reissuing admission or read", async () => {
    const f = transport((method, outcome) => {
      if (method === methods[2])
        throw new BridgeError("unknown", "read_response_lost");
      return outcome;
    });
    const host = new DesktopGoCore(f.client, () => settings);
    const observed = await host.readForIntent(
      "owner-file-selection",
      "work",
      "README.md",
    );
    expect(observed.result).toMatchObject({
      status: "unknown",
      code: "read_response_lost",
      retry: "never",
    });
    expect(observed.result).not.toHaveProperty("data");
    expect(f.events).toEqual(methods);
    expect(start).not.toHaveBeenCalled();
  });
});

it("refuses unknown prior host drain before provisioning or child launch", async () => {
  await expect(
    startDesktopGoCore({ ...selection, previousHostDrainConfirmed: false }),
  ).rejects.toMatchObject({ code: "previous_host_drain_unconfirmed" });
  expect(start).not.toHaveBeenCalled();
  expect(ports.provision).not.toHaveBeenCalled();
});

it.each(["core.retirement.prepare", "core.retirement.ack"])(
  "never retries lost %s or calls the recorder",
  async (method) => {
    const fault = new BridgeError("unknown", "reply_lost");
    const f = transport((name, reply) => {
      if (name === method) throw fault;
      return reply;
    });
    start.mockResolvedValue(f.client);
    const host = await startDesktopGoCore(selection);
    await expect(host.close()).rejects.toBe(fault);
    await expect(host.close()).rejects.toBe(fault);
    expect(f.events.filter((name) => name === method)).toHaveLength(1);
    expect(AttestedCore.prototype.completeRetirement).not.toHaveBeenCalled();
    expect(f.close).toHaveBeenCalledTimes(1);
  },
);

it("retains recorder uncertainty across repeated host close", async () => {
  const f = transport();
  start.mockResolvedValue(f.client);
  const fault = new BridgeError("unknown", "recorder_lost");
  vi.mocked(AttestedCore.prototype.completeRetirement).mockRejectedValue(fault);
  const host = await startDesktopGoCore(selection);
  await expect(host.close()).rejects.toBe(fault);
  await expect(host.close()).rejects.toBe(fault);
  expect(AttestedCore.prototype.completeRetirement).toHaveBeenCalledTimes(1);
  expect(f.close).toHaveBeenCalledTimes(1);
});

it("aborts a later Electron startup failure after browser connection without retirement", async () => {
  const f = transport();
  start.mockResolvedValue(f.client);
  const host = await startDesktopGoCore(selection);
  expect(host.chat).toBeDefined();
  await host.abortStartup();
  await host.abortStartup();
  await host.close();
  expect(f.events).not.toContain("core.retirement.prepare");
  expect(f.events).not.toContain("core.retirement.ack");
  expect(AttestedCore.prototype.completeRetirement).not.toHaveBeenCalled();
  expect(f.close).toHaveBeenCalledTimes(1);
});

it("preserves unknown post-connect startup cleanup on later Quit", async () => {
  const f = transport();
  start.mockResolvedValue(f.client);
  const host = await startDesktopGoCore(selection);
  const original = f.close.getMockImplementation()!;
  const failure = new BridgeError("unknown", "startup_cleanup_lost");
  f.close.mockImplementation(async () => {
    await original();
    throw failure;
  });
  await expect(host.abortStartup()).rejects.toBe(failure);
  await expect(host.close()).rejects.toBe(failure);
  expect(f.events).not.toContain("core.retirement.prepare");
  expect(AttestedCore.prototype.completeRetirement).not.toHaveBeenCalled();
  expect(f.close).toHaveBeenCalledTimes(1);
});

describe("normal host Go Settings mutation route", () => {
  it("uses the captured owner publication, retains exact profile and observes after withdrawal", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings, undefined, true);
    await host.publishCurrent();
    host.documents.follow(() => {});
    expect(host.settingsMutationProfile()).toBe(context.profileId);
    const workspaceId = settings.computer.workspaces[0]!.workspaceId;
    const result = await host.editSettingsWorkspace(
      "00000000-0000-4000-8000-00000000000e",
      7,
      workspaceId,
      "note.md",
      "b".repeat(64),
      "old",
      "new",
    );
    expect(result.result?.phase).toBe("completed");
    await expect(
      host.editSettingsWorkspace(
        "00000000-0000-4000-8000-00000000000e",
        7,
        workspaceId,
        "note.md",
        "b".repeat(64),
        "old",
        "new",
      ),
    ).rejects.toBeDefined();
    const waits = () =>
      f.events.filter((name) => name.endsWith("document.next")).length;
    const waited = waits();
    f.withdraw();
    await vi.waitFor(() => expect(waits()).toBe(waited + 1));
    const before = f.events.length;
    const read = result.pending;
    expect(await host.observeSettingsMutation(read)).toEqual(result);
    const calls = f.request.mock.calls.length;
    expect(() =>
      host.observeSettingsMutation({ ...read, profileId: "another-profile" }),
    ).toThrow("host_mutation_profile_crossed");
    expect(f.request).toHaveBeenCalledTimes(calls);
    // Each delivery call ends with one read of what Go wrote meanwhile.
    expect(f.events.slice(before)).toEqual([
      "computer.settings.delivery.observe",
      "computer.settings.document.next",
    ]);
    expect(f.events.slice(0, 4)).toEqual([
      "computer.settings.document.publish",
      "computer.settings.document.next",
      "computer.settings.delivery.apply",
      "computer.settings.document.next",
    ]);
    expect(ports.legacyRead).not.toHaveBeenCalled();
    await host.close();
  });
  it("does not enable writes for a legacy profile or infer readiness from settings", async () => {
    const f = transport();
    const host = new DesktopGoCore(f.client, () => settings);
    expect(() => host.settingsMutationProfile()).toThrow(
      "host_mutation_storage_unavailable",
    );
    expect(() =>
      host.editSettingsWorkspace(
        "edit",
        7,
        "work",
        "note.md",
        "b".repeat(64),
        "old",
        "new",
      ),
    ).toThrow("host_mutation_storage_unavailable");
    expect(f.request).not.toHaveBeenCalled();
    await host.close();
  });
});

// Fresh admission has its own current-session drain, never a previous ACK.
it("starts a fresh session under MCP exclusion with the qualified mutation storage", async () => {
  const f = transport();
  start.mockResolvedValueOnce(f.client);
  const host = await startDesktopGoCore({
    ...selection,
    startupPurpose: "fresh",
    withInactiveMcp: async (start) => start(),
    previousHostDrainConfirmed: false,
  });
  expect(start.mock.calls[0]?.[1]).toMatchObject({
    startupMode: "fresh",
    previousHostDrainConfirmed: false,
    settingsMutations: true,
  });
  await host.close();
  expect(f.events).toContain("core.fresh.close");
  expect(f.events).not.toContain("core.retirement.prepare");
  expect(AttestedCore.prototype.completeRetirement).not.toHaveBeenCalled();
  expect(f.closeAndObserve).toHaveBeenCalledOnce();
  expect(host.limitedSession).toBe(false);
});

it("waits for the quiesced Settings poll before closing the fresh child pipe", async () => {
  const f = transport();
  const original = f.request.getMockImplementation()!;
  let deliver!: () => void;
  let delivered = false;
  f.request.mockImplementation((method, body, options) => {
    if (method !== "computer.settings.document.next")
      return original(method, body, options);
    return new Promise<Outcome>((resolve) => {
      deliver = () => {
        delivered = true;
        resolve({
          status: "unavailable",
          code: "settings_document_quiet",
          requestId: options!.id!,
          context,
        });
      };
    });
  });
  // Real IPC would exit nonzero if EOF cancels a still-writing poll worker.
  f.closeAndObserve.mockImplementation(async () => ({
    exitCode: delivered ? 0 : 1,
    signal: null,
    forced: false,
  }));
  const host = new DesktopGoCore(
    f.client,
    () => settings,
    undefined,
    true,
    undefined,
    false,
    true,
  );
  host.documents.follow(() => {});
  const closing = host.close();
  void closing.catch(() => undefined);
  await vi.waitFor(() => expect(f.events).toContain("core.fresh.close"));
  const closedBeforeReply = f.closeAndObserve.mock.calls.length;
  deliver();
  await expect(closing).resolves.toBeUndefined();
  expect(closedBeforeReply).toBe(0);
  expect(f.closeAndObserve).toHaveBeenCalledOnce();
  expect(
    f.events.filter((method) => method === "core.fresh.close"),
  ).toHaveLength(1);
  expect(host.close()).toBe(closing);
});

it("waits for the updater's poll before quiescing the core", async () => {
  const f = transport();
  const original = f.request.getMockImplementation()!;
  let deliver!: () => void;
  f.request.mockImplementation((method, body, options) => {
    if (method !== "release.update.next")
      return original(method, body, options);
    f.events.push(method);
    return new Promise<Outcome>((resolve) => {
      deliver = () =>
        resolve({ status: "ok", requestId: options!.id!, context, data: {} });
    });
  });
  const host = new DesktopGoCore(
    f.client,
    () => settings,
    undefined,
    true,
    undefined,
    false,
    true,
  );
  const poll = host.updates.request("release.update.next", {}, {});
  const closing = host.close();
  await new Promise((resolve) => setImmediate(resolve));
  expect(f.events).not.toContain("core.fresh.close");
  expect(f.closeAndObserve).not.toHaveBeenCalled();
  deliver();
  await expect(poll).resolves.toMatchObject({ status: "ok" });
  await closing;
  expect(f.events).toContain("core.fresh.close");
  await expect(
    host.updates.request("release.update.status", {}),
  ).rejects.toMatchObject({ code: "backend_unavailable" });
  expect(f.events).not.toContain("release.update.status");
});

it("forwards qualified Shell resources in fresh admission without a prior drain ACK", async () => {
  const f = transport();
  start.mockResolvedValueOnce(f.client);
  const host = await startDesktopGoCore({
    ...shellSelection(),
    startupPurpose: "fresh",
    previousHostDrainConfirmed: false,
    withInactiveMcp: async (start) => start(),
  });
  const native = start.mock.calls[0]![1]!;
  expect(native.startupMode).toBe("fresh");
  expect(native.settingsMutations).toBe(true);
  expect(native.shellMetadata).toBeDefined();
  const payload = JSON.parse(Buffer.from(native.shellMetadata!).toString());
  expect(payload.HostLifetimeID).toBe(native.hostLifetimeId);
  expect(payload.ChildLaunchID).toBe(native.childLaunchId);
  expect(host.limitedSession).toBe(false);
  await host.close();
  expect(f.events).toContain("core.fresh.close");
  expect(f.events).not.toContain("core.retirement.prepare");
});

it("refuses fresh startup before artifact IO without the current MCP exclusion", async () => {
  await expect(
    startDesktopGoCore({
      ...selection,
      startupPurpose: "fresh",
      previousHostDrainConfirmed: false,
    }),
  ).rejects.toMatchObject({ code: "fresh_mcp_owner_unconfirmed" });
  expect(start).not.toHaveBeenCalled();
  expect(ports.provision).not.toHaveBeenCalled();
});
it.each(["drain", "terminal", "nonzero", "signal"] as const)(
  "keeps fresh %s uncertainty unconfirmed without retry",
  async (phase) => {
    const f = transport((method, outcome) =>
      method === "core.fresh.close" && phase === "drain"
        ? {
            ...outcome,
            status: "unknown",
            code: "FRESH_SESSION_DRAIN_UNCONFIRMED",
          }
        : outcome,
    );
    if (phase !== "drain")
      f.closeAndObserve.mockResolvedValueOnce({
        exitCode: phase === "nonzero" ? 1 : phase === "signal" ? null : 0,
        signal: phase === "signal" ? "SIGTERM" : null,
        forced: phase === "terminal",
      });
    start.mockResolvedValueOnce(f.client);
    const host = await startDesktopGoCore({
      ...selection,
      startupPurpose: "fresh",
      withInactiveMcp: async (start) => start(),
      previousHostDrainConfirmed: false,
    });
    await expect(host.close()).rejects.toMatchObject({
      code:
        phase === "drain"
          ? "fresh_session_drain_unconfirmed"
          : "fresh_session_terminal_unconfirmed",
    });
    expect(
      f.events.filter((method) => method === "core.fresh.close"),
    ).toHaveLength(1);
    expect(AttestedCore.prototype.completeRetirement).not.toHaveBeenCalled();
  },
);

it("reads only the current fresh history observation without an effect or replay", async () => {
  const f = transport();
  f.request.mockResolvedValueOnce({
    status: "ok",
    requestId: "fresh-status",
    context,
    data: { interruptedCommand: true },
  });
  const host = new DesktopGoCore(
    f.client,
    () => settings,
    undefined,
    true,
    undefined,
    false,
    true,
  );
  await expect(host.interruptedCommand()).resolves.toBe(true);
  expect(f.request).toHaveBeenCalledWith("core.fresh.status", {});
  expect(f.request).toHaveBeenCalledTimes(1);
  f.request.mockResolvedValueOnce({
    status: "ok",
    requestId: "bad-status",
    context,
    data: { interruptedCommand: "true" },
  });
  await expect(host.interruptedCommand()).rejects.toThrow(
    "invalid_fresh_status",
  );
  expect(f.request).toHaveBeenCalledTimes(2);
  const legacy = new DesktopGoCore(f.client, () => settings);
  await expect(legacy.interruptedCommand()).resolves.toBe(false);
  expect(f.request).toHaveBeenCalledTimes(2);
});

it("aborts the new core if fresh marker preservation fails after native admission", async () => {
  const f = transport();
  f.closeAndObserve.mockImplementation(async () => {
    // The real Client closes inherited pipes while observing exit. This port
    // double must also wake the retained browser poll on an abort without drain.
    await f.close();
    return { exitCode: 0, signal: null, forced: false };
  });
  start.mockResolvedValueOnce(f.client);
  const failure = Error("archive-refused-fixture");
  await expect(
    startDesktopGoCore({
      ...selection,
      startupPurpose: "fresh",
      previousHostDrainConfirmed: false,
      withInactiveMcp: async (start) => {
        await start();
        throw failure;
      },
    }),
  ).rejects.toBe(failure);
  expect(f.closeAndObserve).toHaveBeenCalledOnce();
  expect(f.events).not.toContain("core.retirement.prepare");
  expect(f.events).not.toContain("core.fresh.close");
});
