import { describe, expect, it } from "vitest";
import { launchGoCore, restartSettings, type CoreSettings } from "./launch";

function fixture(
  overrides: {
    compiled?: unknown;
    launch?: object;
    environment?: string;
    /** The call after which Quit has begun. */
    quitAfter?: string;
  } = {},
) {
  const calls: string[] = [];
  let shown: object = { status: "error" };
  let given!: CoreSettings;
  const configuration = {
    snapshot: () => shown,
    launch: () => overrides.launch ?? { kind: "absent" },
  } as never;
  const ports = {
    compiled: "compiled" in overrides ? overrides.compiled : {},
    configuration,
    start: async (settings: CoreSettings) => {
      given = settings;
      calls.push("start");
    },
    audit: async () => void calls.push("audit"),
    proceed: () => {
      if (overrides.quitAfter && calls.includes(overrides.quitAfter))
        throw new Error("stopped");
    },
    environment: overrides.environment ?? "preview",
    buildId: "build",
    shellAvailable: () => true,
    info: (line: string) => calls.push(line),
    connectSettings: async () => void calls.push("settings"),
    capture: async () => void calls.push("capture"),
  } as never;
  return {
    calls,
    ports,
    configuration,
    given: () => given,
    show: (snapshot: object) => {
      shown = snapshot;
    },
  };
}

describe("Go core at startup", () => {
  it.each([
    { compiled: null },
    { launch: { kind: "fault", code: "SETTINGS_CORRUPT" } },
  ])("starts nothing for %o", async (overrides) => {
    const { calls, ports } = fixture(overrides);
    await launchGoCore(ports);
    expect(calls).toEqual([]);
  });

  // The capture is awaited here, so it precedes the window, the drift check and
  // the connector resume that startup runs after its owners.
  it("starts, audits, links settings and captures in order", async () => {
    const { calls, ports } = fixture();
    await launchGoCore(ports);
    expect(calls).toEqual(["start", "audit", "settings", "capture"]);
  });

  it.each([
    ["start", ["start"]],
    ["audit", ["start", "audit"]],
    ["settings", ["start", "audit", "settings"]],
  ])(
    "opens nothing more once Quit began during %s",
    async (after, expected) => {
      const { calls, ports } = fixture({ quitAfter: after });
      await expect(launchGoCore(ports)).rejects.toThrow("stopped");
      expect(calls).toEqual(expected);
    },
  );

  it("reports the shell in Dev only", async () => {
    const { calls, ports } = fixture({ environment: "dev" });
    await launchGoCore(ports);
    expect(calls[2]).toBe(
      'FAROL_DEV_SHELL:{"schema":1,"buildId":"build","available":true}',
    );
  });

  const saved = (computerId: string) => ({ computer: { computerId } });

  it("names the computer of the saved file, and none where there is none", async () => {
    const first = fixture();
    await launchGoCore(first.ports);
    expect(first.given().computerId()).toBeUndefined();
    const later = fixture({ launch: { kind: "saved", settings: saved("a") } });
    await launchGoCore(later.ports);
    expect(later.given().computerId()).toBe("a");
  });

  it("reads settings when asked and refuses while none are shown", async () => {
    const run = fixture();
    await launchGoCore(run.ports);
    expect(run.given().settings).toThrow("SETTINGS_UNAVAILABLE");
    run.show({ status: "ready", settings: saved("b") });
    expect(run.given().settings()).toEqual(saved("b"));
    run.show({ status: "error" });
    expect(run.given().settings).toThrow("SETTINGS_UNAVAILABLE");
  });

  it("names the shown computer to a core in place of a lost one", () => {
    const { configuration, show } = fixture();
    const { computerId } = restartSettings(configuration);
    expect(computerId).toThrow("SETTINGS_UNAVAILABLE");
    show({ status: "ready", settings: saved("c") });
    expect(computerId()).toBe("c");
  });
});
