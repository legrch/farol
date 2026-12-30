import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it, vi } from "vitest";
import { commandAllowed } from "../../command/admission/allowed";
import { signInPresentation } from "../../chat/session/presentation";
import { computerSetup } from "./ready";
import { WindowController } from "../../window/controller";
import { ProductSettingsSchema } from "../../../ipc/configuration/contract";
import {
  bootstrap,
  fixture,
  settings,
  signInReply,
} from "../../../../../tests/renderer/fixture";

// Pure projections over real controller doubles. No host/provider acceptance.
const buildId = "3".repeat(64);
const runtimeGeneration = "a".repeat(64);
const workspaceId = "22222222-2222-4222-8222-222222222222";
const timestamp = "2026-10-02T20:00:00.000Z";
function configured() {
  const value = settings();
  value.computer.workspaces = [
    {
      workspaceId,
      root: "/approved/project",
      label: "Project",
      access: "read",
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "2" },
      accessCheck: {
        buildId,
        computerGeneration: 1,
        verifiedAt: timestamp,
        rootIdentity: { device: "1", inode: "2" },
      },
    },
  ];
  const witness = {
    profile: "farol",
    configRevision: 1,
    workspaceId,
    runtimeGeneration,
    buildId,
    protocol: "secure-mcp",
    verifiedAt: timestamp,
  };
  value.setup.computer.verified = witness;
  value.connectors.secureMcp = {
    ...value.connectors.secureMcp,
    tunnelId: "owner-tunnel",
    credential: "stored",
    tunnelClient: {
      executablePath: "/approved/tunnel",
      executableSha256: "b".repeat(64),
      version: "1.0.0",
      protocol: "openai-tunnel-client/v1",
      verifiedAt: timestamp,
    },
    runtime: {
      state: "ready",
      connectorGeneration: 1,
      computerGeneration: 1,
      runtimeGeneration,
      buildId,
      observedAt: timestamp,
    },
    confirmed: {
      tunnelId: "owner-tunnel",
      connectorGeneration: 1,
      confirmedAt: timestamp,
    },
  };
  return ProductSettingsSchema.parse(value);
}
async function snapshot(value = configured()) {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue({
    ...bootstrap(),
    configuration: published(value),
  });
  const c = new WindowController(f.api);
  try {
    await c.start();
    return c.getSnapshot();
  } finally {
    c.dispose();
  }
}
describe("current Computer setup projection", () => {
  it("uses the published connection for the tunnel light outside a hold", async () => {
    const current = await snapshot();
    const configuration = current.configuration;
    if (configuration?.status !== "ready" || !configuration.steps)
      throw new Error("Missing published steps");
    for (const steps of [
      undefined,
      { ...configuration.steps, connection: false },
    ]) {
      const setup = computerSetup({
        ...current,
        configuration: { ...configuration, steps },
      });
      expect(setup.runtimeCurrent).toBe(false);
      expect(setup.externalAccessVerified).toBe(true);
    }
  });

  it("keeps the light but grants nothing while a pending edit holds the steps", async () => {
    const value = configured();
    value.computer.pendingEdit = {
      workspaceId,
      operationId: "55555555-5555-4555-8555-555555555555",
      relativePath: "notes.md",
      computerGeneration: value.computer.generation,
      submittedAt: timestamp,
    };
    const current = await snapshot(value);
    expect(computerSetup(current)).toMatchObject({
      ready: false,
      localConnectionCurrent: false,
      runtimeCurrent: true,
      externalAccessVerified: true,
    });
    expect(commandAllowed(current, "setup.progress")).toBe(false);
    expect(
      computerSetup({ ...current, connectionRuntime: "stopped" })
        .runtimeCurrent,
    ).toBe(false);
  });

  it.each(["folders", "connection"] as const)(
    "uses the engine's %s answer even with saved evidence",
    async (step) => {
      const current = await snapshot();
      const configuration = current.configuration;
      if (configuration?.status !== "ready" || !configuration.steps)
        throw new Error("Missing published steps");
      const setup = computerSetup({
        ...current,
        configuration: {
          ...configuration,
          steps: { ...configuration.steps, [step]: false },
        },
      });
      expect(setup.ready).toBe(false);
      expect(setup.localConnectionCurrent).toBe(step !== "connection");
      expect(setup.externalAccessVerified).toBe(true);
    },
  );
  it("does not infer missing setup evidence from saved settings", async () => {
    const current = await snapshot();
    if (current.configuration?.status !== "ready")
      throw new Error("Missing configuration");
    const setup = computerSetup({
      ...current,
      configuration: { ...current.configuration, steps: undefined },
    });
    expect(setup.localConnectionCurrent).toBe(false);
    expect(setup.ready).toBe(false);
    expect(setup.externalAccessVerified).toBe(true);
  });
  it("verifies an empty catalogue without marking workspace access verified", async () => {
    const value = configured();
    const workspace = value.computer.workspaces[0]!;
    value.computer.workspaces = [];
    value.setup.computer.verified = null;
    const setup = computerSetup(await snapshot(value));
    expect(setup.ready).toBe(true);
    expect(setup.localConnectionCurrent).toBe(true);
    expect(setup.externalAccessVerified).toBe(true);
    value.computer.workspaces = [workspace];
    expect(computerSetup(await snapshot(value)).ready).toBe(false);
  });
  it("keeps an unconfirmed connection unverified with an empty workspace selection", async () => {
    const value = configured();
    value.computer.workspaces = [];
    value.setup.computer.verified = null;
    value.connectors.secureMcp.confirmed = null;
    const running = computerSetup(await snapshot(value));
    expect(running.ready).toBe(false);
    expect(running.externalAccessVerified).toBe(false);
    value.connectors.secureMcp.runtime = null;
    const stopped = computerSetup(await snapshot(value));
    expect(stopped.localConnectionCurrent).toBe(false);
  });
  it("external Computer readiness needs no embedded login", async () => {
    const current = await snapshot();
    const setup = computerSetup(current);
    expect(setup.ready).toBe(true);
    expect(signInPresentation(current).label).toBe("Sign-in not checked");
  });
  it("login alone never means Computer ready", async () => {
    const value = settings();
    value.setup.chatgpt.verified = configured().setup.computer.verified;
    const current = await snapshot(value);
    const setup = computerSetup(current);
    expect(setup.ready).toBe(false);
    expect(signInPresentation(current).label).toBe("Sign-in not checked");
  });
  it.each([
    "folder-build",
    "folder-generation",
    "folder-missing",
    "unchecked",
    "runtime-build",
    "connector-generation",
    "confirmed-tunnel",
    "unconfirmed",
  ])("does not reuse stale or mismatched readiness: %s", async (mismatch) => {
    const value = configured();
    const connector = value.connectors.secureMcp;
    if (mismatch === "folder-build")
      value.setup.computer.verified!.buildId = "e".repeat(64);
    if (mismatch === "folder-generation") value.computer.generation++;
    if (mismatch === "folder-missing")
      value.setup.computer.verified!.workspaceId =
        "44444444-4444-4444-8444-444444444444";
    if (mismatch === "unchecked")
      value.computer.workspaces[0]!.accessCheck = null;
    if (mismatch === "runtime-build")
      connector.runtime!.buildId = "e".repeat(64);
    if (mismatch === "connector-generation") connector.generation++;
    if (mismatch === "confirmed-tunnel")
      connector.confirmed!.tunnelId = "other-tunnel";
    if (mismatch === "unconfirmed") connector.confirmed = null;
    expect(computerSetup(await snapshot(value)).ready).toBe(false);
  });
  it("stays confirmed over another runtime and another build's check", async () => {
    const value = configured();
    value.connectors.secureMcp.runtime!.runtimeGeneration = "e".repeat(64);
    const setup = computerSetup(await snapshot(value));
    expect(setup.ready).toBe(true);
    expect(setup.externalAccessVerified).toBe(true);
  });
  it.each(["ready", "unreachable", "outcome_unknown"] as const)(
    "observes the published connection step for %s",
    async (state) => {
      const value = configured();
      value.connectors.secureMcp.runtime!.state = state;
      const setup = computerSetup(await snapshot(value));
      expect(setup.localConnectionCurrent).toBe(state === "ready");
    },
  );
  it("shows no local connection after the host records a stopped runtime", async () => {
    const value = configured();
    value.connectors.secureMcp.runtime = null;
    value.connectors.secureMcp.confirmed = null;
    const setup = computerSetup(await snapshot(value));
    expect(setup.ready).toBe(false);
    expect(setup.localConnectionCurrent).toBe(false);
  });
  it.each(["pending", "refused", "unknown"] as const)(
    "keeps independent optional Model/Chat browser %s separate from Computer",
    async (state) => {
      const current = await snapshot();
      for (const kind of [
        "model.rollback",
        "chatgpt.open-browser",
        "chatgpt.present-browser",
      ]) {
        const id = `settings:${kind}:`;
        const next = {
          ...current,
          intents: { [id]: { id, state, code: null } },
        };
        expect(computerSetup(next).ready).toBe(true);
        expect(commandAllowed(next, "connector.repair")).toBe(true);
      }
    },
  );
  it("keeps retained optional Chat readiness unknown without changing Computer evidence", async () => {
    const value = configured();
    value.setup.chatgpt.outcomeUnknown = true;
    const current = await snapshot(value);
    expect(computerSetup(current).ready).toBe(true);
    expect(signInPresentation(current).label).toBe("Outcome unknown");
    expect(commandAllowed(current, "connector.repair")).toBe(true);
    expect(commandAllowed(current, "chatgpt.verify")).toBe(false);
    expect(current.configuration).toEqual(published(value));
  });
  it.each([
    "chatgpt.open-sign-in",
    "chatgpt.verify",
    "general.update",
    "connector.repair",
    "computer.guide-folder",
    "unclassified",
  ])("preserves shared-writer or unclassified unknown: %s", async (kind) => {
    const current = await snapshot();
    const id = `settings:${kind}:`;
    const next = {
      ...current,
      intents: { [id]: { id, state: "unknown" as const, code: null } },
    };
    expect(computerSetup(next).ready).toBe(false);
    expect(commandAllowed(next, "connector.repair")).toBe(false);
    expect(commandAllowed(next, "model.rollback")).toBe(false);
  });
  it("lets the access check and Stop through a saved unknown file outcome, and nothing else", async () => {
    const value = configured();
    value.setup.computer.outcomeUnknown = true;
    const current = await snapshot(value);
    expect(commandAllowed(current, "computer.guide-folder", workspaceId)).toBe(
      true,
    );
    expect(commandAllowed(current, "connector.stop")).toBe(true);
    expect(
      commandAllowed(current, "computer.list-workspace", workspaceId),
    ).toBe(false);
    expect(commandAllowed(current, "connector.repair")).toBe(false);
    value.setup.connect.outcomeUnknown = true;
    const uncertain = await snapshot(value);
    expect(
      commandAllowed(uncertain, "computer.guide-folder", workspaceId),
    ).toBe(false);
  });

  it.each(["computer", "connect", "hosts", "verify"] as const)(
    "keeps actual owner uncertainty fenced: %s",
    async (step) => {
      const value = configured();
      value.setup[step].outcomeUnknown = true;
      expect(computerSetup(await snapshot(value)).ready).toBe(false);
    },
  );
  it("keeps an unknown rollback of the Codex block to itself", async () => {
    const current = await snapshot();
    const id = "settings:model.rollback:";
    const unknown = { id, state: "unknown" as const, code: null };
    const next = { ...current, intents: { [id]: unknown } };
    expect(commandAllowed(next, "model.rollback")).toBe(false);
    expect(commandAllowed(next, "connector.repair")).toBe(true);
    expect(commandAllowed(next, "computer.guide-folder", workspaceId)).toBe(
      true,
    );
    expect(commandAllowed(next, "computer.guide-folder", "missing")).toBe(
      false,
    );
    expect(next.intents[id]).toBe(unknown);
  });
  it("fails closed for missing retention, mismatched intent IDs and uncertain writer refusals", async () => {
    const current = await snapshot();
    const local = {
      id: "settings:model.rollback:",
      state: "unknown" as const,
      code: null,
    };
    expect(
      commandAllowed(current, "connector.repair", undefined, [local]),
    ).toBe(false);
    expect(
      computerSetup({ ...current, intents: { foreign: local } }).ready,
    ).toBe(false);
    expect(
      computerSetup({
        ...current,
        intents: {
          [local.id]: {
            ...local,
            state: "refused",
            code: "SETTINGS_WRITE_FAILED",
          },
        },
      }).ready,
    ).toBe(false);
    expect(
      computerSetup({
        ...current,
        intents: {
          "settings:model.rollback:foreign": {
            ...local,
            id: "settings:model.rollback:foreign",
          },
        },
      }).ready,
    ).toBe(false);
  });
  it.each(["pending", "unknown", "stale"])(
    "fences presentation and commands for %s",
    async (fence) => {
      const current = await snapshot();
      const next =
        fence === "stale"
          ? { ...current, status: "stale" as const }
          : {
              ...current,
              intents: {
                ...current.intents,
                foreign: {
                  id: "foreign",
                  state: fence as "pending" | "unknown",
                  code: null,
                },
              },
            };
      const setup = computerSetup(next);
      expect(setup.ready).toBe(false);
      expect(setup.localConnectionCurrent).toBe(false);
    },
  );
});

// Account status is a window read; external Computer evidence has its own fence.
describe("embedded sign-in and external Computer are independent", () => {
  it.each(["authenticated", "signed_out", "unknown"] as const)(
    "%s current account state supersedes saved Ready without changing external readiness or command eligibility",
    async (state) => {
      const value = configured();
      value.setup.chatgpt.verified = {
        ...value.setup.computer.verified!,
        workspaceId: null,
      };
      const f = fixture();
      vi.mocked(f.api.bootstrap).mockResolvedValue({
        ...bootstrap(),
        configuration: published(value),
      });
      vi.mocked(f.api.configure).mockImplementation(async (command) =>
        command.kind === "chatgpt.observe-sign-in"
          ? signInReply(command, state)
          : {},
      );
      const c = new WindowController(f.api);
      try {
        await c.start();
        const before = computerSetup(c.getSnapshot());
        c.navigate({ area: "setup", setupStep: "signin" });
        await Promise.resolve();
        const after = computerSetup(c.getSnapshot());
        expect(signInPresentation(c.getSnapshot()).label).toBe(
          state === "authenticated"
            ? "Signed in"
            : state === "signed_out"
              ? "Signed out"
              : "Sign-in not checked",
        );
        expect(after.ready).toBe(true);
        expect(after.externalAccessVerified).toBe(true);
        expect(after.embeddedReady).toBe(before.embeddedReady);
        expect(commandAllowed(c.getSnapshot(), "connector.repair")).toBe(true);
      } finally {
        c.dispose();
      }
    },
  );
});
