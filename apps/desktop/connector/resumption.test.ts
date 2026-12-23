import { describe, expect, it, vi } from "vitest";
import { createUpdateAbortConnectorRecovery } from "./resumption";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";

const workspaceId = "00000000-0000-4000-8000-000000000002";
const at = "2026-10-01T01:00:00.000Z";
function configured(): ProductSettings {
  const pending = {
    visited: true,
    skipped: false,
    configured: true,
    reachable: "unknown",
    verified: null,
    needsAction: "Pending",
    unavailable: null,
    outcomeUnknown: false,
  };
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 9,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000001",
      generation: 7,
      name: "Fixture Mac",
      commands: "verification",
      workspaces: [
        {
          workspaceId,
          root: "/approved/workspace",
          label: "Approved",
          access: "read",
          excludedPaths: [],
          rootIdentity: { device: "5", inode: "98" },
        },
      ],
    },
    setup: {
      chatgpt: pending,
      connect: pending,
      hosts: pending,
      verify: pending,
      computer: {
        ...pending,
        reachable: "reachable",
        verified: {
          profile: "preview",
          configRevision: 7,
          workspaceId,
          runtimeGeneration: "fixture",
          buildId: "a".repeat(64),
          protocol: "workspace/v1",
          verifiedAt: at,
        },
      },
    },
    connectors: {
      secureMcp: {
        generation: 3,
        profile: "farol",
        credential: "stored",
        tunnelId: "tunnel_fixture",
        tunnelClient: {
          executablePath: "/selected/tunnel-client",
          executableSha256: "b".repeat(64),
          version: "1.0.0",
          protocol: "openai-tunnel-client/v1",
          verifiedAt: at,
        },
        runtime: {
          state: "ready",
          connectorGeneration: 3,
          computerGeneration: 7,
          runtimeGeneration: "c".repeat(64),
          buildId: "a".repeat(64),
          observedAt: at,
        },
        attachment: null,
      },
    },
  });
}
describe("confirmed same-session update abort recovery (injected connector, no live start)", () => {
  function recoveryFixture(wasRunning = true) {
    const before = configured();
    const stopped = structuredClone(before);
    stopped.revision++;
    stopped.connectors.secureMcp.runtime!.state = "unreachable";
    stopped.setup.connect.unavailable = "CONNECTOR_UPDATE_DRAINED";
    const events: string[] = [];
    const resume = vi.fn(async () => {
      events.push("resumed");
    });
    const recovery = createUpdateAbortConnectorRecovery({
      before: { status: "ready", settings: before },
      wasRunning,
      current: () => ({ status: "ready", settings: stopped }),
      releaseAdmission: async () => {
        events.push("released");
      },
      resumeConnector: resume,
    });
    return { before, stopped, events, resume, recovery };
  }

  it("restores a confirmed running connector once, after releasing all update admission", async () => {
    const f = recoveryFixture();
    f.recovery.recordDrained({ status: "ready", settings: f.stopped });
    const first = f.recovery.release();
    const second = f.recovery.release();
    expect(first).toBe(second);
    await first;
    expect(f.events).toEqual(["released", "resumed"]);
    expect(f.resume).toHaveBeenCalledOnce();
    expect(f.stopped.connectors.secureMcp.runtime!.state).toBe("unreachable");
  });
  it("does not start a previously idle process or an unconfirmed drain", async () => {
    const idle = recoveryFixture(false);
    idle.recovery.recordDrained({ status: "ready", settings: idle.stopped });
    await idle.recovery.release();
    expect(idle.resume).not.toHaveBeenCalled();
    const unconfirmed = recoveryFixture();
    await unconfirmed.recovery.release();
    expect(unconfirmed.resume).not.toHaveBeenCalled();
  });
  it.each(["revision", "runtime", "explicit-stop", "unknown"])(
    "preserves %s state instead of repairing it implicitly",
    async (change) => {
      const f = recoveryFixture();
      f.recovery.recordDrained({
        status: "ready",
        settings: structuredClone(f.stopped),
      });
      if (change === "revision") f.stopped.revision++;
      else if (change === "runtime")
        f.stopped.connectors.secureMcp.runtime!.runtimeGeneration = "d".repeat(
          64,
        );
      else if (change === "explicit-stop")
        f.stopped.connectors.secureMcp.runtime = null;
      else f.stopped.setup.connect.outcomeUnknown = true;
      await f.recovery.release();
      expect(f.events).toEqual(["released"]);
      expect(f.resume).not.toHaveBeenCalled();
    },
  );
  it("does not retry a refused recovery start", async () => {
    const f = recoveryFixture();
    f.recovery.recordDrained({ status: "ready", settings: f.stopped });
    f.resume.mockRejectedValueOnce(new Error("fixture start refused"));
    await expect(f.recovery.release()).rejects.toThrow("fixture start refused");
    await expect(f.recovery.release()).rejects.toThrow("fixture start refused");
    expect(f.resume).toHaveBeenCalledOnce();
  });
  it("never resumes a drained connector or retries release after a browser fence fails to release", async () => {
    const before = configured();
    const stopped = structuredClone(before);
    stopped.revision++;
    stopped.connectors.secureMcp.runtime!.state = "unreachable";
    stopped.setup.connect.unavailable = "CONNECTOR_UPDATE_DRAINED";
    const releaseAdmission = vi.fn(async () => {
      throw new Error("UPDATE_BROWSER_RELEASE_UNCONFIRMED");
    });
    const resumeConnector = vi.fn();
    const recovery = createUpdateAbortConnectorRecovery({
      before: { status: "ready", settings: before },
      wasRunning: true,
      current: () => ({ status: "ready", settings: stopped }),
      releaseAdmission,
      resumeConnector,
    });
    recovery.recordDrained({ status: "ready", settings: stopped });
    await expect(recovery.release()).rejects.toThrow(
      "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    );
    await expect(recovery.release()).rejects.toThrow(
      "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    );
    expect(releaseAdmission).toHaveBeenCalledOnce();
    expect(resumeConnector).not.toHaveBeenCalled();
  });
});
