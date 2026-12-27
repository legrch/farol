import { describe, expect, it, vi } from "vitest";
import { admissionFixture } from "../../../tests/support/desktop-admission";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import {
  createConfigurationHost,
  type ConfigurationHostPorts,
  type HostConfigurationCommand,
} from "./host";

// These scripted ports cover command routing, refusal order and admission
// handling only. They do not qualify a real Codex App Server, a native
// filesystem, a live provider or a production profile.
const sha = (character: string) => character.repeat(64);
const verifiedAt = "2026-11-23T10:00:00.000Z";

const hostRecord = {
  executablePath: "/fixture/codex",
  executableSha256: sha("a"),
  version: "1.0.0",
  protocol: "codex-app-server/v2",
  schemaSha256: sha("b"),
  verifiedAt,
  localVerification: {
    executableSha256: sha("a"),
    schemaSha256: sha("b"),
    buildId: fixtureBuildId,
    verifiedAt,
  },
  liveVerification: {
    model: "gpt-6-astra",
    executableSha256: sha("a"),
    schemaSha256: sha("b"),
    buildId: fixtureBuildId,
    dynamicTool: "farol_ping",
    verifiedAt,
  },
} as const;

type SettingsOptions = Readonly<{
  codex?: object | null;
  revision?: number;
  workspace?: object;
}>;

function settings(options: SettingsOptions = {}) {
  const base = guidedSettingsFixture();
  return ProductSettingsSchema.parse({
    ...base,
    revision: options.revision ?? base.revision,
    computer: {
      ...base.computer,
      workspaces: [{ ...base.computer.workspaces[0], ...options.workspace }],
    },
    nativeHosts: {
      generation: 1,
      codex: options.codex === undefined ? hostRecord : options.codex,
      taskRoute: null,
    },
  });
}

function ready(options?: SettingsOptions) {
  return { status: "ready", settings: settings(options) } as const;
}

type Snapshot = ReturnType<typeof ready> | { status: "error"; error: string };
const unavailableSnapshot: Snapshot = {
  status: "error",
  error: "SETTINGS_READ_FAILED",
};

function command(value: object): HostConfigurationCommand {
  return value as HostConfigurationCommand;
}

// One scene scripts every port; tests change only what the branch under test
// reads. `events` records the call order of the effects that matter.
function scene() {
  const events: string[] = [];
  const state: {
    snapshot: Snapshot;
    agentActive: boolean;
    connectorRunning: boolean;
    goCore: unknown;
  } = {
    snapshot: ready(),
    agentActive: false,
    connectorRunning: false,
    goCore: null,
  };
  const failure = (error: string): ProductConfigurationResult =>
    ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot:
        state.snapshot.status === "ready"
          ? state.snapshot
          : { status: "error", error: "SETTINGS_READ_FAILED" },
    });
  const okResult = (extra: object = {}) => ({
    ok: true,
    snapshot: state.snapshot,
    ...extra,
  });
  const configuration = {
    snapshot: vi.fn(() => state.snapshot),
    clearCodexTaskRoute: vi.fn(async () => okResult()),
    clearCodexHost: vi.fn(async () => okResult()),
    recordCodexHostFailure: vi.fn(async (..._arguments: unknown[]) => {
      events.push("recordCodexHostFailure");
      return okResult();
    }),
    recordCodexHost: vi.fn(async (..._arguments: unknown[]) => {
      events.push("recordCodexHost");
      return okResult();
    }),
  };
  const selectedCodexExecutable = vi.fn(async () => "/fixture/picked");
  const verifyCodexExecutable = vi.fn(async (..._arguments: unknown[]) => {
    events.push("verify");
    return okResult();
  });
  const desktopAdmission = admissionFixture({}).desktopAdmission;
  const boundary = {
    configuration: () => configuration,
    desktopGoCore: () => state.goCore,
    desktopAdmission,
    // Go's change of the document, as what each command asks of it.
    authorityCommands: {
      change: async (_command: unknown, kind: string) =>
        kind === "clearCodexRoute"
          ? configuration.clearCodexTaskRoute()
          : configuration.clearCodexHost(),
    },
    connectorRunning: () => state.connectorRunning,
    configurationFailure: failure,
    codexAgentOperationActive: vi.fn(() => state.agentActive),
    selectedCodexExecutable,
    e2eCodexExecutable: vi.fn((): string | undefined => undefined),
    verifyCodexExecutable,
    reverifyDiscoveredCandidate: vi.fn(async (..._arguments: unknown[]) => ({
      path: "/fixture/candidate",
      sha256: sha("c"),
    })),
    discoverExecutables: vi.fn(async (..._arguments: unknown[]) => ({
      candidates: [],
      searched: ["/fixture/bin"],
    })),
  };
  // One test-only cast admits partial owners. A port a test did not script
  // fails when called instead of hiding an effect.
  const handler = createConfigurationHost(
    boundary as unknown as ConfigurationHostPorts,
  );
  const run = (value: object) => handler.configureAdmittedHost(command(value));
  return {
    run,
    events,
    state,
    boundary,
    configuration,
    desktopAdmission,
    selectedCodexExecutable,
    verifyCodexExecutable,
    okResult,
  };
}

type Scene = ReturnType<typeof scene>;

async function occupied(s: Scene) {
  return s.desktopAdmission.reserveAdmitted("codex-host-task");
}

describe("host.select-codex", () => {
  it("refuses first while a Codex task is active", async () => {
    const s = scene();
    s.state.agentActive = true;
    expect(await s.run({ kind: "host.select-codex" })).toMatchObject({
      ok: false,
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    expect(s.selectedCodexExecutable).not.toHaveBeenCalled();
  });

  it.each([
    ["cancelled", "CODEX_HOST_PICKER_CANCELLED"],
    ["invalid", "CODEX_HOST_SELECTION_INVALID"],
  ] as const)(
    "stops a %s selection before verification",
    async (kind, code) => {
      const s = scene();
      s.selectedCodexExecutable.mockResolvedValue(kind as never);
      expect(await s.run({ kind: "host.select-codex" })).toMatchObject({
        ok: false,
        error: code,
      });
      expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
    },
  );

  it("verifies exactly the selected executable and returns its result", async () => {
    const s = scene();
    const result = await s.run({ kind: "host.select-codex" });
    expect(result).toMatchObject({ ok: true });
    expect(s.verifyCodexExecutable).toHaveBeenCalledExactlyOnceWith(
      { kind: "host.select-codex" },
      "/fixture/picked",
    );
  });
});

describe("host.discover-codex", () => {
  it("refuses an invalid E2E executable without discovering", async () => {
    const s = scene();
    s.boundary.e2eCodexExecutable.mockReturnValue("invalid");
    expect(await s.run({ kind: "host.discover-codex" })).toMatchObject({
      ok: false,
      error: "CODEX_HOST_SELECTION_INVALID",
    });
    expect(s.boundary.discoverExecutables).not.toHaveBeenCalled();
  });

  it("reports an empty discovery for the E2E seam without scanning the host", async () => {
    const s = scene();
    s.boundary.e2eCodexExecutable.mockReturnValue("/fixture/e2e-codex");
    expect(await s.run({ kind: "host.discover-codex" })).toMatchObject({
      ok: true,
      evidence: {
        kind: "host.codex-discovery",
        candidates: [],
        searched: [],
      },
    });
    expect(s.boundary.discoverExecutables).not.toHaveBeenCalled();
  });

  it("returns read-only discovery evidence without verifying anything", async () => {
    const s = scene();
    expect(await s.run({ kind: "host.discover-codex" })).toMatchObject({
      ok: true,
      evidence: { searched: ["/fixture/bin"] },
    });
    expect(s.boundary.discoverExecutables).toHaveBeenCalledExactlyOnceWith(
      "codex",
      s.boundary.desktopGoCore(),
    );
    expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
  });

  it("says in the evidence that a search was not finished", async () => {
    const s = scene();
    s.boundary.discoverExecutables.mockResolvedValue({
      candidates: [],
      searched: [],
      incomplete: true,
    } as never);
    expect(await s.run({ kind: "host.discover-codex" })).toMatchObject({
      ok: true,
      evidence: { kind: "host.codex-discovery", incomplete: true },
    });
  });

  it("classifies a discovery failure", async () => {
    const s = scene();
    s.boundary.discoverExecutables.mockRejectedValue(new Error("boom"));
    expect(await s.run({ kind: "host.discover-codex" })).toMatchObject({
      ok: false,
      error: "CODEX_HOST_DISCOVERY_FAILED",
    });
  });
});

describe("host.select-discovered-codex", () => {
  const select = { kind: "host.select-discovered-codex", path: "/fixture/x" };

  it("verifies nothing when the search for the candidate fails", async () => {
    const s = scene();
    s.boundary.reverifyDiscoveredCandidate.mockRejectedValue(new Error("boom"));
    expect(await s.run(select)).toMatchObject({
      ok: false,
      error: "CODEX_HOST_DISCOVERY_FAILED",
    });
    expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
  });

  it("refuses first while a Codex task is active", async () => {
    const s = scene();
    s.state.agentActive = true;
    expect(await s.run(select)).toMatchObject({
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    expect(s.boundary.reverifyDiscoveredCandidate).not.toHaveBeenCalled();
  });

  it.each([
    ["stale", "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"],
    ["declined", "CODEX_HOST_PICKER_CANCELLED"],
  ] as const)("refuses a %s candidate", async (outcome, code) => {
    const s = scene();
    s.boundary.reverifyDiscoveredCandidate.mockResolvedValue(outcome as never);
    expect(await s.run(select)).toMatchObject({ ok: false, error: code });
    expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
  });

  it("treats a candidate without a digest as stale", async () => {
    const s = scene();
    s.boundary.reverifyDiscoveredCandidate.mockResolvedValue({
      path: "/fixture/candidate",
    } as never);
    expect(await s.run(select)).toMatchObject({
      error: "CODEX_HOST_DISCOVERY_CANDIDATE_STALE",
    });
    expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
  });

  it("verifies the re-verified candidate bound to its digest", async () => {
    const s = scene();
    expect(await s.run(select)).toMatchObject({ ok: true });
    expect(s.boundary.reverifyDiscoveredCandidate).toHaveBeenCalledWith(
      "codex",
      "/fixture/x",
    );
    expect(s.verifyCodexExecutable).toHaveBeenCalledExactlyOnceWith(
      select,
      "/fixture/candidate",
      { canonicalPath: "/fixture/candidate", sha256: sha("c") },
    );
  });
});

describe("host.verify-codex", () => {
  it("refuses first while a Codex task is active", async () => {
    const s = scene();
    s.state.agentActive = true;
    expect(await s.run({ kind: "host.verify-codex" })).toMatchObject({
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    expect(s.configuration.snapshot).not.toHaveBeenCalled();
  });

  it.each([
    ["unreadable settings", unavailableSnapshot],
    ["no selected host", ready({ codex: null })],
  ] as const)("refuses %s as not configured", async (_name, snapshot) => {
    const s = scene();
    s.state.snapshot = snapshot;
    expect(await s.run({ kind: "host.verify-codex" })).toMatchObject({
      error: "CODEX_HOST_NOT_CONFIGURED",
    });
    expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
  });

  it("re-verifies the saved executable path", async () => {
    const s = scene();
    expect(await s.run({ kind: "host.verify-codex" })).toMatchObject({
      ok: true,
    });
    expect(s.verifyCodexExecutable).toHaveBeenCalledExactlyOnceWith(
      { kind: "host.verify-codex" },
      "/fixture/codex",
    );
  });

  it.each(["host.select-codex", "host.verify-codex", "host.remove-codex"])(
    "%s opens nothing while the connector runs",
    async (kind) => {
      const s = scene();
      s.state.connectorRunning = true;
      expect(await s.run({ kind })).toMatchObject({
        error: "CONNECTOR_STOP_REQUIRED",
      });
      expect(s.selectedCodexExecutable).not.toHaveBeenCalled();
      expect(s.verifyCodexExecutable).not.toHaveBeenCalled();
      expect(s.configuration.clearCodexHost).not.toHaveBeenCalled();
    },
  );
});

describe("host.clear-codex-tasks", () => {
  it("refuses while the host lane is occupied", async () => {
    const s = scene();
    const held = await occupied(s);
    expect(await s.run({ kind: "host.clear-codex-tasks" })).toMatchObject({
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(s.configuration.clearCodexTaskRoute).not.toHaveBeenCalled();
    held.release();
  });

  it("clears the route and returns the parsed result", async () => {
    const s = scene();
    expect(await s.run({ kind: "host.clear-codex-tasks" })).toMatchObject({
      ok: true,
    });
    expect(s.configuration.clearCodexTaskRoute).toHaveBeenCalledOnce();
  });
});

describe("host.remove-codex", () => {
  it("refuses while a Codex task is active", async () => {
    const s = scene();
    s.state.agentActive = true;
    expect(await s.run({ kind: "host.remove-codex" })).toMatchObject({
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    expect(s.configuration.clearCodexHost).not.toHaveBeenCalled();
  });

  it("clears the saved host and returns the parsed result", async () => {
    const s = scene();
    expect(await s.run({ kind: "host.remove-codex" })).toMatchObject({
      ok: true,
    });
    expect(s.configuration.clearCodexHost).toHaveBeenCalledOnce();
  });
});
