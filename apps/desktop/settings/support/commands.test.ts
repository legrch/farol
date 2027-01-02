import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { scriptedSupportPorts } from "../../../../tests/support/support-configuration-ports";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import { ExportUnsentError } from "../../engine/bridge/computer/evidence";
import {
  createConfigurationSupport,
  type ConfigurationSupportPorts,
  type SupportConfigurationCommand,
} from "./commands";
import { openAdmission } from "../../../../tests/support/desktop-admission";

// These scripted ports cover command routing, refusal order, capture order and
// report assembly only. They do not qualify a real shell, a native save dialog,
// a native filesystem, a ChatGPT page, a live provider or a production profile.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-24T10:00:00.000Z"));
});
afterEach(() => {
  vi.useRealTimers();
});

const readySnapshot = {
  status: "ready",
  settings: ProductSettingsSchema.parse(guidedSettingsFixture()),
} as const;
const errorSnapshot = {
  status: "error",
  error: "SETTINGS_READ_FAILED",
} as const;
type Snapshot = typeof readySnapshot | typeof errorSnapshot;

const buildIdentity = {
  schema: 1,
  product: "Farol",
  version: "9.9.9",
  bundleId: "io.github.legrch.farol",
  updateChannel: "local-preview-only",
  builtAt: "2026-11-24T09:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  buildId: fixtureBuildId,
} as const;

const ownLog = {
  writer: "1795514400000-00000000-0000-4000-8000-000000000001",
  counters: {
    unmappedCodes: 1,
    writeFailures: 2,
    droppedEntries: 3,
    unrecordedUncertainEntries: 4,
    rejectedMetadata: 5,
    recentRejections: [],
  },
  activeLifecycleIds: ["00000000-0000-4000-8000-000000000002"],
};

function command(value: object): SupportConfigurationCommand {
  return value as SupportConfigurationCommand;
}

function failureOf(result: ProductConfigurationResult) {
  return result.ok ? null : result.error;
}

type Route = NonNullable<ReturnType<ConfigurationSupportPorts["chatGptRoute"]>>;

function scene(overrides: Partial<ConfigurationSupportPorts> = {}) {
  const events: string[] = [];
  // What was said of the sign-in, as the change took it.
  const stated: unknown[] = [];
  const state: {
    snapshot: Snapshot;
    runtimeState: "starting" | "ready";
    runtime: { identity: string } | null;
    route: Route | null;
    signInCheck: ReturnType<ConfigurationSupportPorts["setupSignInCheck"]>;
    authorityChanging: boolean;
    connection: {
      runtime: ReturnType<ConfigurationSupportPorts["connectionRuntime"]>;
      transport: ReturnType<ConfigurationSupportPorts["connectionTransport"]>;
    };
    target: string | null | Error;
    tasks: readonly unknown[];
  } = {
    snapshot: readySnapshot,
    runtimeState: "ready",
    runtime: { identity: "runtime-1" },
    route: null,
    signInCheck: null,
    authorityChanging: false,
    connection: { runtime: "running", transport: "recent_transport" },
    target: "/fixture/support.json",
    tasks: [{}, {}, {}],
  };
  const failure = (error: string): ProductConfigurationResult => {
    events.push(`failure:${error}`);
    return ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: errorSnapshot,
    });
  };
  const okParsable = (extra: object = {}) => ({
    ok: true,
    snapshot: state.snapshot,
    ...extra,
  });
  const configuration = {
    snapshot: vi.fn(() => {
      events.push("snapshot");
      return state.snapshot;
    }),
    updateClaude: vi.fn(async (_choice: unknown, _revision: number) =>
      okParsable(),
    ),
    updateGeneral: vi.fn(async (..._arguments: unknown[]) => {
      events.push("updateGeneral");
      return okParsable();
    }),
    setSetupJourney: vi.fn(
      async (_input: unknown, signIn: () => unknown): Promise<unknown> => {
        events.push("setSetupJourney");
        stated.push(signIn());
        return okParsable();
      },
    ),
  };
  const openExternal = vi.fn(async (_url: string) => {
    events.push("openExternal");
  });
  const selectedSupportExportTarget = vi.fn(async () => {
    events.push("target");
    if (state.target instanceof Error) throw state.target;
    return state.target;
  });
  const productTasksState = vi.fn(() => {
    events.push("tasks");
    return { tasks: state.tasks };
  });
  // The log takes nothing here: the report goes out all the same.
  const flush = vi.fn(async (_deadlineMs?: number) => {
    events.push("flush");
    return false;
  });
  const own = vi.fn(() => {
    events.push("own");
    return ownLog;
  });
  const exportSupport = vi.fn(
    async (..._arguments: unknown[]): Promise<unknown> => {
      events.push("export");
      return {
        fileName: "support.json",
        bytes: 123,
        sha256: "c".repeat(64),
      };
    },
  );
  const supportWithoutCore = vi.fn(
    async (..._arguments: unknown[]): Promise<never> => {
      events.push("export-without-core");
      return {
        fileName: "support.json",
        bytes: 123,
        sha256: "c".repeat(64),
      } as never;
    },
  );
  const taskSurfaceFailures = new Map<string, string>();
  const observeSignInStatus = vi.fn(async () => {
    events.push("observe");
    return {
      state: "authenticated" as const,
      binding: { documentGeneration: 1, sequence: 2 },
    };
  });
  const isCurrentSignInStatus = vi.fn((..._arguments: unknown[]) => true);
  const route = {
    observeSignInStatus,
    isCurrentSignInStatus,
  } as unknown as Route;
  const admission = openAdmission({
    engineDown: () => false,
  });
  const ports = scriptedSupportPorts({
    configuration: () => configuration as never,
    configurationFailure: failure as never,
    openExternal,
    selectedSupportExportTarget,
    productTasksState,
    operationsStore: () => ({ flush, own }) as never,
    desktopGoCore: () => ({ exportSupport }) as never,
    supportWithoutCore,
    buildIdentity,
    runtimeState: () => state.runtimeState,
    runtime: () => state.runtime,
    taskSurfaceFailures,
    chatGptRoute: () => state.route,
    setupSignInCheck: () => state.signInCheck,
    desktopAdmission: admission,
    authorityChanging: () => state.authorityChanging,
    connectionRuntime: () => state.connection.runtime,
    connectionTransport: () => state.connection.transport,
    ...overrides,
  });
  const handler = createConfigurationSupport(ports);
  return {
    events,
    stated,
    state,
    configuration,
    openExternal,
    exportSupport,
    supportWithoutCore,
    own,
    route,
    observeSignInStatus,
    isCurrentSignInStatus,
    admission,
    handler,
    run: (value: object) => handler.configureAdmittedSupport(command(value)),
  };
}

describe("onboarding.open-help", () => {
  it.each([
    [
      "setup-guide",
      "https://github.com/legrch/farol/blob/main/docs/setup-connection.md",
    ],
    ["tunnels", "https://platform.openai.com/settings/organization/tunnels"],
    ["api-keys", "https://platform.openai.com/settings/organization/api-keys"],
    ["chatgpt", "https://chatgpt.com/plugins"],
  ])(
    "opens the fixed HTTPS destination for %s once",
    async (destination, url) => {
      const s = scene();
      const result = await s.run({ kind: "onboarding.open-help", destination });
      expect(result).toEqual({ ok: true, snapshot: readySnapshot });
      expect(s.openExternal).toHaveBeenCalledExactlyOnceWith(url);
      expect(s.events).toEqual(["openExternal", "snapshot"]);
    },
  );

  it("refuses an invalid destination without opening anything", async () => {
    const s = scene();
    const result = await s.run({
      kind: "onboarding.open-help",
      destination: "file:///arbitrary/document.html",
    });
    expect(failureOf(result)).toBe("ONBOARDING_HELP_OPEN_FAILED");
    expect(s.openExternal).not.toHaveBeenCalled();
    expect(s.events).toEqual(["failure:ONBOARDING_HELP_OPEN_FAILED"]);
  });

  it("reports a refused external open once, without a snapshot or retry", async () => {
    const s = scene({
      openExternal: vi.fn(async () => {
        throw new Error("refused");
      }),
    });
    const result = await s.run({
      kind: "onboarding.open-help",
      destination: "setup-guide",
    });
    expect(failureOf(result)).toBe("ONBOARDING_HELP_OPEN_FAILED");
    expect(s.events).toEqual(["failure:ONBOARDING_HELP_OPEN_FAILED"]);
  });
});

it("asks the settings writer once for the displayed revision and the complete Claude choice", async () => {
  const s = scene();
  const choice = {
    enabled: true,
    folders: [{ workspaceId: "folder", access: "read" }],
    commands: "workspace",
  };
  const result = await s.run({ kind: "claude", revision: 9, choice });
  expect(s.configuration.updateClaude).toHaveBeenCalledExactlyOnceWith(
    choice,
    9,
  );
  expect(result).toEqual({ ok: true, snapshot: readySnapshot });
});

describe("general.update", () => {
  const update = {
    kind: "general.update",
    openAtLaunch: "activity",
    sidebarDefault: "compact",
    activityDetail: "detailed",
  };

  it("forwards exactly the three general fields once and returns the parsed result", async () => {
    const s = scene();
    const result = await s.run({ ...update, extra: "ignored" });
    expect(result).toEqual({ ok: true, snapshot: readySnapshot });
    expect(s.configuration.updateGeneral).toHaveBeenCalledExactlyOnceWith({
      openAtLaunch: "activity",
      sidebarDefault: "compact",
      activityDetail: "detailed",
    });
  });

  it("passes a service refusal through unchanged", async () => {
    const s = scene();
    s.configuration.updateGeneral.mockResolvedValueOnce({
      ok: false,
      error: "SETTINGS_INPUT_INVALID",
      snapshot: errorSnapshot,
    } as never);
    expect(failureOf(await s.run(update))).toBe("SETTINGS_INPUT_INVALID");
  });

  it("does not catch a service failure or retry it", async () => {
    const s = scene();
    s.configuration.updateGeneral.mockRejectedValueOnce(new Error("FIXTURE"));
    await expect(s.run(update)).rejects.toThrow("FIXTURE");
    expect(s.configuration.updateGeneral).toHaveBeenCalledTimes(1);
  });

  it("rejects a malformed service result instead of returning it", async () => {
    const s = scene();
    s.configuration.updateGeneral.mockResolvedValueOnce({ ok: "yes" } as never);
    await expect(s.run(update)).rejects.toThrow();
  });
});

describe("setup.progress", () => {
  const dismissed = {
    kind: "setup.progress",
    currentStep: "verify",
    dismissed: true,
  };

  const seen = {
    state: "authenticated",
    binding: { documentGeneration: 1, sequence: 2 },
    check: null,
  };

  it("records a step without reading the sign-in page when not dismissed", async () => {
    const s = scene();
    s.state.route = s.route;
    const result = await s.run({ ...dismissed, dismissed: false });
    expect(result).toEqual({ ok: true, snapshot: readySnapshot });
    expect(s.configuration.setSetupJourney).toHaveBeenCalledTimes(1);
    expect(s.configuration.setSetupJourney.mock.calls[0]![0]).toEqual({
      currentStep: "verify",
      dismissed: false,
    });
    expect(s.observeSignInStatus).not.toHaveBeenCalled();
    expect(s.stated).toEqual([null]);
  });

  it("reads the existing sign-in document once, before the journal write", async () => {
    const s = scene();
    s.state.route = s.route;
    s.state.signInCheck = {
      buildId: fixtureBuildId,
      binding: { documentGeneration: 1, sequence: 1 },
    };
    await s.run(dismissed);
    expect(s.events).toEqual(["observe", "setSetupJourney"]);
    expect(s.observeSignInStatus).toHaveBeenCalledTimes(1);
    expect(s.stated).toEqual([{ ...seen, check: s.state.signInCheck }]);
    expect(s.isCurrentSignInStatus).toHaveBeenCalledWith(
      expect.objectContaining({ state: "authenticated" }),
    );
  });

  it.each(["signed_out", "unknown"] as const)(
    "states a page that is %s as it is and judges nothing",
    async (state) => {
      const s = scene();
      s.state.route = s.route;
      s.observeSignInStatus.mockResolvedValueOnce({
        state,
        binding: null,
      } as never);
      await s.run(dismissed);
      expect(s.stated).toEqual([{ state, binding: null, check: null }]);
    },
  );

  it.each([
    { runtime: "stopped", transport: "recent_transport" },
    { runtime: "running", transport: "action_required" },
  ] as const)(
    "states nothing for a connection that is $runtime, $transport after the read",
    async (connection) => {
      const s = scene();
      s.state.route = s.route;
      let answer!: (value: never) => void;
      s.observeSignInStatus.mockReturnValueOnce(
        new Promise<never>((done) => {
          answer = done;
        }),
      );
      const sent = s.run(dismissed);
      s.state.connection = connection;
      answer({ state: "authenticated", binding: seen.binding } as never);
      await sent;
      expect(s.stated).toEqual([null]);
    },
  );

  it("returns the refusal of the service", async () => {
    const s = scene();
    s.state.route = s.route;
    s.configuration.setSetupJourney.mockResolvedValueOnce({
      ok: false,
      error: "SETUP_INCOMPLETE",
      snapshot: errorSnapshot,
    });
    expect(failureOf(await s.run(dismissed))).toBe("SETUP_INCOMPLETE");
  });

  it("states nothing after a failed sign-in read", async () => {
    const s = scene();
    s.state.route = s.route;
    s.observeSignInStatus.mockRejectedValueOnce(new Error("page"));
    await s.run(dismissed);
    expect(s.observeSignInStatus).toHaveBeenCalledTimes(1);
    expect(s.stated).toEqual([null]);
    expect(s.isCurrentSignInStatus).not.toHaveBeenCalled();
  });

  it("states nothing without a route", async () => {
    const s = scene();
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
  });

  it("captures the route and check before awaiting the observation", async () => {
    const s = scene();
    s.state.route = s.route;
    s.observeSignInStatus.mockImplementationOnce(async () => {
      s.state.route = {} as Route;
      return {
        state: "authenticated" as const,
        binding: { documentGeneration: 1, sequence: 2 },
      };
    });
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
    expect(s.isCurrentSignInStatus).not.toHaveBeenCalled();
  });

  it("states nothing when the sign-in check changed after capture", async () => {
    const s = scene();
    s.state.route = s.route;
    s.state.signInCheck = null;
    s.observeSignInStatus.mockImplementationOnce(async () => {
      s.state.signInCheck = {
        buildId: fixtureBuildId,
        binding: { documentGeneration: 1, sequence: 3 },
      };
      return {
        state: "authenticated" as const,
        binding: { documentGeneration: 1, sequence: 4 },
      };
    });
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
  });

  it("states nothing when the observation is no longer the route's current one", async () => {
    const s = scene();
    s.state.route = s.route;
    s.isCurrentSignInStatus.mockReturnValueOnce(false);
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
  });

  it.each([
    [
      "the runtime is not ready",
      (s: ReturnType<typeof scene>) => {
        s.state.runtimeState = "starting";
      },
    ],
    [
      "the desktop is closing",
      (s: ReturnType<typeof scene>) => {
        s.admission.beginQuit();
      },
    ],
    [
      "a connector task is admitted",
      (s: ReturnType<typeof scene>) => {
        s.admission.reserveAdmitted("connector-task");
      },
    ],
    [
      "an authority change is active",
      (s: ReturnType<typeof scene>) => {
        s.state.authorityChanging = true;
      },
    ],
  ])("states nothing when %s", async (_label, disturb) => {
    const s = scene();
    s.state.route = s.route;
    disturb(s);
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
  });

  it("reads the live admission and authority state when the change takes the sign-in", async () => {
    const s = scene();
    s.state.route = s.route;
    s.configuration.setSetupJourney.mockImplementationOnce(
      async (_input, signIn) => {
        // The state moves after the observation was captured and before the
        // service takes it under its own lock.
        s.state.runtimeState = "starting";
        s.stated.push(signIn());
        return { ok: true, snapshot: readySnapshot };
      },
    );
    await s.run(dismissed);
    expect(s.stated).toEqual([null]);
  });
});

describe("support.export", () => {
  const exportCommand = { kind: "support.export" };

  function sentBody(s: ReturnType<typeof scene>) {
    return s.exportSupport.mock.calls[0]![0] as Record<string, unknown>;
  }

  it("refuses a cancelled save before reading anything", async () => {
    const s = scene();
    s.state.target = null;
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_CANCELLED");
    expect(s.events).toEqual(["target", "failure:SUPPORT_EXPORT_CANCELLED"]);
  });

  it("reports a failed target selection as an export failure", async () => {
    const s = scene();
    s.state.target = new Error("SUPPORT_EXPORT_E2E_TARGET_INVALID");
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_FAILED");
    expect(s.exportSupport).not.toHaveBeenCalled();
  });

  it("sends once only what Go does not know", async () => {
    const s = scene();
    const result = await s.run(exportCommand);
    expect(s.events).toEqual([
      "target",
      "flush",
      "own",
      "tasks",
      "export",
      "snapshot",
    ]);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "support.exported",
        fileName: "support.json",
        bytes: 123,
        sha256: "c".repeat(64),
      },
    });
    const { electron, chrome } = process.versions;
    expect(s.exportSupport).toHaveBeenCalledTimes(1);
    expect(sentBody(s)).toEqual({
      target: "/fixture/support.json",
      generatedAt: "2026-11-24T10:00:00.000Z",
      build: buildIdentity,
      runtimeState: "ready",
      runtimeIdentity: "runtime-1",
      nativeFilesystem: true,
      nativeAgent: false,
      liveProvider: false,
      node: process.versions.node,
      ...(electron === undefined ? {} : { electron }),
      ...(chrome === undefined ? {} : { chrome }),
      tasksTotal: 3,
      tasksRunning: 0,
      tasksWaiting: 0,
      tasksFailed: 0,
      writer: ownLog.writer,
      ...ownLog.counters,
      activeLifecycles: [{ id: ownLog.activeLifecycleIds[0] }],
    });
  });

  it("says what the runtime, the capabilities and the tasks are now", async () => {
    const s = scene({
      taskSurfaceFailures: new Map([["task-a", "TASK_SURFACE_FAILED"]]),
    });
    s.state.runtimeState = "starting";
    s.state.runtime = null;
    await s.run(exportCommand);
    expect(sentBody(s)).toMatchObject({
      runtimeState: "starting",
      nativeAgent: false,
      liveProvider: false,
      tasksFailed: 1,
    });
    expect(sentBody(s)).not.toHaveProperty("runtimeIdentity");
  });

  it("asks for a report while the settings are unavailable", async () => {
    const s = scene();
    s.state.snapshot = errorSnapshot;
    await s.run(exportCommand);
    expect(s.exportSupport).toHaveBeenCalledTimes(1);
  });

  it("says nothing of a missing core where the core wrote", async () => {
    const result = await scene().run(exportCommand);
    expect(result).toMatchObject({ ok: true });
    expect(result).not.toHaveProperty("evidence.withoutCore");
  });

  it("answers without settings where main holds no settings object", async () => {
    const s = scene({ configuration: () => null, desktopGoCore: () => null });
    await expect(s.run(exportCommand)).resolves.toMatchObject({
      ok: true,
      snapshot: errorSnapshot,
      evidence: { kind: "support.exported", fileName: "support.json" },
    });
  });

  it("has the bundled executable write where there is no core", async () => {
    const s = scene({ desktopGoCore: () => null });
    const result = await s.run(exportCommand);
    expect(result).toMatchObject({
      ok: true,
      evidence: { kind: "support.exported", withoutCore: true },
    });
    expect(s.supportWithoutCore).toHaveBeenCalledTimes(1);
    expect(s.exportSupport).not.toHaveBeenCalled();
  });

  it("has it write what never left for the core, and only that", async () => {
    const s = scene();
    s.exportSupport.mockRejectedValueOnce(new ExportUnsentError());
    await expect(s.run(exportCommand)).resolves.toMatchObject({
      ok: true,
      evidence: { withoutCore: true },
    });
    expect(s.supportWithoutCore).toHaveBeenCalledTimes(1);
    expect(s.supportWithoutCore.mock.calls[0]![0]).toBe(
      s.exportSupport.mock.calls[0]![0],
    );
    for (const code of [
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
      "SUPPORT_EXPORT_FAILED",
      "SUPPORT_EXPORT_UNSAFE",
    ]) {
      s.exportSupport.mockRejectedValueOnce(new Error(code));
      await s.run(exportCommand);
    }
    expect(s.supportWithoutCore).toHaveBeenCalledTimes(1);
  });

  it.each([
    "SUPPORT_EXPORT_TOO_LARGE",
    "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    "SUPPORT_EXPORT_FAILED",
  ])("tells %s of a run without a core", async (code) => {
    const s = scene({ desktopGoCore: () => null });
    s.supportWithoutCore.mockRejectedValueOnce(new Error(code));
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe(code);
    expect(s.supportWithoutCore).toHaveBeenCalledTimes(1);
  });

  it("names an oversized report and nothing else", async () => {
    const s = scene();
    s.exportSupport.mockRejectedValueOnce(
      new Error("SUPPORT_EXPORT_TOO_LARGE"),
    );
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_TOO_LARGE");
    expect(s.exportSupport).toHaveBeenCalledTimes(1);
  });

  it("tells a write that may have happened as unknown and does not ask again", async () => {
    const s = scene();
    s.exportSupport.mockRejectedValueOnce(
      new Error("SUPPORT_EXPORT_OUTCOME_UNKNOWN"),
    );
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_OUTCOME_UNKNOWN");
    expect(s.exportSupport).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["an unsafe target", new Error("SUPPORT_EXPORT_UNSAFE")],
    ["a failure without a code", new Error("request_timeout")],
    ["a non-error value", "SUPPORT_EXPORT_TOO_LARGE"],
  ])("shows %s as a failure and does not ask again", async (_label, thrown) => {
    const s = scene();
    s.exportSupport.mockRejectedValueOnce(thrown);
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_FAILED");
    expect(s.exportSupport).toHaveBeenCalledTimes(1);
  });

  it("takes a malformed receipt for a file that may be there", async () => {
    const s = scene();
    s.exportSupport.mockResolvedValueOnce({
      fileName: "nested/support.json",
      bytes: 123,
      sha256: "c".repeat(64),
    });
    const result = await s.run(exportCommand);
    expect(failureOf(result)).toBe("SUPPORT_EXPORT_OUTCOME_UNKNOWN");
  });
});
