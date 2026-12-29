import { describe, expect, it } from "vitest";
import { validate } from "../../bridge/wire";
import { supportHostFacts, type SupportHostPorts } from "./facts";

// Scripted ports only: no Electron, core, tunnel or updater.
const canary = "CANARY /Users/owner/notes --token sk-live-1 owner@example.test";
const sha = "d".repeat(64);
const end = {
  at: "2026-12-23T10:00:00.000Z",
  source: "go-backend",
  phase: "active",
  event: "child-close",
  code: "backend_child_closed",
  state: "observed",
  exitCode: null,
  signal: "SIGKILL",
  forced: false,
} as const;

function facts(change: Partial<Record<keyof SupportHostPorts, unknown>> = {}) {
  return supportHostFacts({
    systemVersion: () => "15.1.0",
    engine: () => ({ binary: { path: canary, sha256: sha } }),
    update: () => ({
      phase: "ready",
      version: "0.2.8",
      blockedBy: "UPDATE_BROWSER_OPEN",
      deferred: false,
      notes: canary,
    }),
    tunnel: () => ({
      current: true,
      running: false,
      unresolved: true,
      runtimeGeneration: canary,
      exit: { exited: true, code: 1 },
    }),
    ends: () => [{ ...end, hostLifetimeId: canary }],
    ...change,
  } as never);
}

describe("what only the desktop knows of a fault", () => {
  it("names each closed fact and nothing beside them", () => {
    expect(facts()).toEqual({
      osVersion: "15.1.0",
      engineSha256: sha,
      update: {
        phase: "ready",
        version: "0.2.8",
        blockedBy: "UPDATE_BROWSER_OPEN",
      },
      tunnel: {
        current: true,
        running: false,
        unresolved: true,
        exited: true,
        exitCode: 1,
      },
      ends: [
        {
          at: end.at,
          source: end.source,
          phase: end.phase,
          event: end.event,
          code: end.code,
          state: end.state,
          signal: "SIGKILL",
          forced: false,
        },
      ],
    });
  });

  it("leaves out whatever is not a closed word", () => {
    const planted = facts({
      systemVersion: () => canary,
      engine: () => ({ binary: { sha256: canary } }),
      update: () => ({ phase: "failed", code: canary, version: canary }),
      tunnel: () => ({
        current: true,
        running: false,
        unresolved: false,
        exit: { exited: true, signal: canary },
      }),
      ends: () => [{ ...end, code: canary }, end],
    });
    expect(JSON.stringify(planted)).not.toContain("CANARY");
    expect(planted.ends).toHaveLength(1);
    expect(planted.update).toEqual({ phase: "failed" });
  });

  it("keeps the rest when one owner cannot answer", () => {
    const broken = () => {
      throw new Error(canary);
    };
    expect(
      facts({
        systemVersion: broken,
        engine: broken,
        update: broken,
        tunnel: () => null,
        ends: broken,
      }),
    ).toEqual({});
  });

  it("never says running of a tunnel nobody read now", () => {
    const tunnel = () => ({
      current: false,
      running: true,
      wasRunning: true,
      unresolved: false,
    });
    expect(facts({ tunnel }).tunnel).toEqual({
      current: false,
      wasRunning: true,
      unresolved: false,
    });
  });

  it("is a request the wire takes", () => {
    expect(validate("SupportUpdate", facts().update)).toBe(true);
    expect(validate("SupportTunnel", facts().tunnel)).toBe(true);
    expect(validate("SupportEnd", facts().ends![0])).toBe(true);
  });
});
