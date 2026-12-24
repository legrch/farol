import { describe, expect, it, vi } from "vitest";
import type { SettingsDocuments } from "../bridge/settings";
import type { probeCodexHost } from "../provider/probe";
import { recheckCodexHost } from "./recheck";

const digest = "a".repeat(64);
const chosen = {
  executablePath: "/fixture/codex",
  executableSha256: digest,
} as const;
const probed = {
  executablePath: "/fixture/codex",
  executableSha256: digest,
  version: "1.2.3",
  protocol: "codex-app-server/v2",
  schemaSha256: "b".repeat(64),
  taskSource: { handoff: null, followup: null },
  taskControls: { messageLacking: true },
  capabilities: ["never sent"],
};

function engine(unproven: SettingsDocuments["unproven"]) {
  const prove = vi.fn(() => Promise.resolve({ status: "done" as const }));
  const probe = vi.fn(() =>
    Promise.resolve(
      probed as unknown as Awaited<ReturnType<typeof probeCodexHost>>,
    ),
  );
  const run = () =>
    recheckCodexHost({
      documents: () => ({ unproven, prove }),
      probe,
      scratchRoot: () => "/fixture/scratch",
      buildId: "c".repeat(64),
    });
  return { prove, probe, run };
}

describe("the check of Codex nobody asked for", () => {
  it("checks only the file the engine names and gives it the result", async () => {
    const { prove, probe, run } = engine(chosen);
    await run();
    expect(probe.mock.calls).toEqual([
      [
        {
          executablePath: "/fixture/codex",
          scratchRoot: "/fixture/scratch",
          expectedDiscovery: {
            canonicalPath: "/fixture/codex",
            sha256: digest,
          },
        },
      ],
    ]);
    expect(prove.mock.calls.length).toBe(1);
    const [measured] = prove.mock.calls[0] as unknown as [string];
    expect(JSON.parse(measured)).toEqual({
      executablePath: "/fixture/codex",
      executableSha256: digest,
      version: "1.2.3",
      protocol: "codex-app-server/v2",
      schemaSha256: "b".repeat(64),
      taskSource: { handoff: null, followup: null },
      taskControls: { messageLacking: true },
      buildId: "c".repeat(64),
    });
  });

  it("runs nothing where nothing is wanted", async () => {
    const { prove, probe, run } = engine(undefined);
    await run();
    await recheckCodexHost({
      documents: () => undefined,
      probe,
      scratchRoot: () => "/fixture/scratch",
      buildId: "c".repeat(64),
    });
    expect(probe).not.toHaveBeenCalled();
    expect(prove).not.toHaveBeenCalled();
  });

  it("says and repeats nothing when the check fails", async () => {
    const { prove, probe, run } = engine(chosen);
    probe.mockRejectedValue(new Error("CODEX_HOST_DISCOVERY_CANDIDATE_STALE"));
    await expect(run()).resolves.toBeUndefined();
    expect(probe.mock.calls.length).toBe(1);
    expect(prove).not.toHaveBeenCalled();
  });
});
