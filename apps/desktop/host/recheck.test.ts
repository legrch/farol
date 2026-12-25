import { describe, expect, it, vi } from "vitest";
import type { SettingsDocuments } from "../bridge/settings";
import type { probeCodexHost } from "../provider/probe";
import {
  openAdmission,
  openFacts,
} from "../../../tests/support/desktop-admission";
import {
  askedCheckRunning,
  endCodexRecheck,
  recheckCodexHost,
  startCodexRecheck,
} from "./recheck";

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
  const probe = vi.fn((_input: Parameters<typeof probeCodexHost>[0]) =>
    Promise.resolve(
      probed as unknown as Awaited<ReturnType<typeof probeCodexHost>>,
    ),
  );
  const desktop = { closed: false, occupied: false, refused: false };
  const release = vi.fn();
  const reserveAdmitted = vi.fn(() => ({
    refusal: () =>
      Promise.resolve(desktop.refused ? ("DESKTOP_BUSY" as never) : null),
    release,
  }));
  const ports = {
    documents: () => ({ unproven, prove }),
    admission: {
      closed: () => desktop.closed,
      occupied: () => desktop.occupied,
      reserveAdmitted,
    },
    probe,
    scratchRoot: () => "/fixture/scratch",
    buildId: "c".repeat(64),
  };
  const run = () => recheckCodexHost(ports, new AbortController().signal);
  return { prove, probe, run, ports, desktop, reserveAdmitted, release };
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
          signal: expect.any(AbortSignal),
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
    const { prove, probe, run, ports, reserveAdmitted } = engine(undefined);
    await run();
    await recheckCodexHost(
      { ...ports, documents: () => undefined },
      new AbortController().signal,
    );
    expect(reserveAdmitted).not.toHaveBeenCalled();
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

  it("is a task of the Codex host from the check to the handover", async () => {
    const { prove, run, reserveAdmitted, release } = engine(chosen);
    prove.mockImplementation(() => {
      expect(release).not.toHaveBeenCalled();
      return Promise.resolve({ status: "done" as const });
    });
    await run();
    expect(reserveAdmitted.mock.calls).toEqual([
      ["codex-host-task", null, true],
    ]);
    expect(prove).toHaveBeenCalledOnce();
    expect(release).toHaveBeenCalledOnce();
  });

  it.each([
    ["once Farol is closing", { closed: true }, 0],
    ["beside another task of the host", { occupied: true }, 0],
    ["that the engine refuses", { refused: true }, 1],
  ])("begins none %s", async (_case, state, reserved) => {
    const { prove, probe, run, desktop, release } = engine(chosen);
    Object.assign(desktop, state);
    await run();
    expect(probe).not.toHaveBeenCalled();
    expect(prove).not.toHaveBeenCalled();
    expect(release).toHaveBeenCalledTimes(reserved);
  });

  it("hands nothing over when closing began during the check", async () => {
    const { prove, probe, run, desktop, release } = engine(chosen);
    probe.mockImplementation(() => {
      desktop.closed = true;
      return Promise.resolve(
        probed as unknown as Awaited<ReturnType<typeof probeCodexHost>>,
      );
    });
    await run();
    expect(prove).not.toHaveBeenCalled();
    expect(release).toHaveBeenCalledOnce();
  });

  it("holds no update back, where a check somebody asked for does", async () => {
    const { probe, ports } = engine(chosen);
    probe.mockImplementation(() => new Promise<never>(() => undefined));
    const running = new Set<Readonly<{ close: () => Promise<void> }>>();
    const leave = vi.fn(async () => undefined);
    const admission = openAdmission(
      {
        chatGptReadonlyTask: () => false,
        directChatStart: () => false,
        workspaceEdit: () => false,
        codexAgent: () => false,
        hostCheck: () => askedCheckRunning(running),
        connectorStart: () => false,
        engineRestart: () => false,
        engineDown: () => false,
      },
      { ...openFacts(), enter: async () => ({ entered: true, leave }) },
    );
    startCodexRecheck({ ...ports, admission }, running);
    await vi.waitFor(() => expect(probe).toHaveBeenCalledOnce());
    expect(running.size).toBe(1);
    expect(admission.occupied("codex-host-task")).toBe(true);
    expect(admission.updateBlocker(true)).toBeNull();
    // Go counts it no more once an update is about to ask.
    expect(leave).not.toHaveBeenCalled();
    await admission.settled();
    expect(leave).toHaveBeenCalledOnce();
    const asked = { close: async () => undefined };
    running.add(asked);
    expect(admission.updateBlocker(true)).toBe("UPDATE_WORK_PENDING");
    running.delete(asked);
    expect(admission.updateBlocker(true)).toBeNull();
  });

  it("is given up and waited for through the running host checks", async () => {
    const { prove, probe, ports, release } = engine(chosen);
    probe.mockImplementation(
      (input) =>
        new Promise((_resolve, reject) =>
          input.signal!.addEventListener("abort", () =>
            reject(new Error("CODEX_HOST_PROBE_FAILED")),
          ),
        ),
    );
    const running = new Set<Readonly<{ close: () => Promise<void> }>>();
    startCodexRecheck(ports, running);
    await vi.waitFor(() => expect(probe).toHaveBeenCalledOnce());
    const [check] = [...running];
    await check!.close();
    expect(release).toHaveBeenCalledOnce();
    expect(prove).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(running.size).toBe(0));
  });

  it("alone is given up with a lost engine", async () => {
    const { prove, probe, ports, release } = engine(chosen);
    probe.mockImplementation(
      (input) =>
        new Promise((_resolve, reject) =>
          input.signal!.addEventListener("abort", () =>
            reject(new Error("CODEX_HOST_PROBE_FAILED")),
          ),
        ),
    );
    const asked = { close: vi.fn(async () => undefined) };
    const running = new Set<Readonly<{ close: () => Promise<void> }>>([asked]);
    startCodexRecheck(ports, running);
    await vi.waitFor(() => expect(probe).toHaveBeenCalledOnce());
    endCodexRecheck(running);
    await vi.waitFor(() => expect([...running]).toEqual([asked]));
    expect(release).toHaveBeenCalledOnce();
    expect(prove).not.toHaveBeenCalled();
    expect(asked.close).not.toHaveBeenCalled();
  });
});
