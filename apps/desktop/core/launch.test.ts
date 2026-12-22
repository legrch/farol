import { describe, expect, it } from "vitest";
import { launchGoCore } from "./launch";

function fixture(
  overrides: { compiled?: unknown; status?: string; environment?: string } = {},
) {
  const calls: string[] = [];
  let status = overrides.status ?? "ready";
  let settings!: () => unknown;
  const ports = {
    compiled: "compiled" in overrides ? overrides.compiled : {},
    configuration: { snapshot: () => ({ status, settings: "saved" }) },
    start: async (read: () => unknown) => {
      settings = read;
      calls.push("start");
    },
    audit: async () => void calls.push("audit"),
    environment: overrides.environment ?? "preview",
    buildId: "build",
    shellAvailable: () => true,
    info: (line: string) => calls.push(line),
    connectSettings: async () => void calls.push("settings"),
  } as never;
  return {
    calls,
    ports,
    settings: () => settings(),
    fail: () => {
      status = "error";
    },
  };
}

describe("Go core at startup", () => {
  it.each([{ compiled: null }, { status: "error" }])(
    "starts nothing for %o",
    async (overrides) => {
      const { calls, ports } = fixture(overrides);
      await launchGoCore(ports);
      expect(calls).toEqual([]);
    },
  );

  it("starts, audits and links settings in order", async () => {
    const { calls, ports } = fixture();
    await launchGoCore(ports);
    expect(calls).toEqual(["start", "audit", "settings"]);
  });

  it("reports the shell in Dev only", async () => {
    const { calls, ports } = fixture({ environment: "dev" });
    await launchGoCore(ports);
    expect(calls[2]).toBe(
      'FAROL_DEV_SHELL:{"schema":1,"buildId":"build","available":true}',
    );
  });

  it("reads settings when asked and refuses once they are gone", async () => {
    const run = fixture();
    await launchGoCore(run.ports);
    expect(run.settings()).toBe("saved");
    run.fail();
    expect(run.settings).toThrow("SETTINGS_UNAVAILABLE");
  });
});
