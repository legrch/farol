// The questions the desktop still asks Go about a settings document.
import { describe, expect, it, vi } from "vitest";

import { defaultSettings } from "../../../src/apps/desktop/settings/rules";
import {
  coreSettingsRules,
  settingsCommand,
  settingsFacts,
  type SettingsRules,
} from "./policy";

const answered = { status: "answered", patch: "{}" } as const;
const core = (ruleSettings: SettingsRules) => ({ ruleSettings });

describe("Go's rules", () => {
  it("answers from the core it asked", async () => {
    const ruleSettings = vi.fn<SettingsRules>(async () => answered);
    const serving = core(ruleSettings);
    await expect(
      coreSettingsRules(() => serving)(3, "facts", "command"),
    ).resolves.toBe(answered);
    expect(ruleSettings).toHaveBeenCalledWith(3, "facts", "command");
  });

  it("has no answer without a core", async () => {
    await expect(
      coreSettingsRules(() => null)(1, "", ""),
    ).rejects.toMatchObject({ code: "host_settings_policy_unavailable" });
  });

  it("drops the answer of a core that is no longer the current one", async () => {
    let serving = core(async () => {
      serving = core(async () => answered);
      return answered;
    });
    await expect(
      coreSettingsRules(() => serving)(1, "", ""),
    ).rejects.toMatchObject({ code: "host_settings_policy_changed" });
  });
});

describe("what is sent", () => {
  it("leaves a folder's continuity out of the facts", () => {
    const settings = defaultSettings(
      () => "12345678-1234-4234-8234-123456789abc",
    );
    const facts = JSON.parse(
      settingsFacts({
        ...settings,
        computer: {
          ...settings.computer,
          workspaces: [{ workspaceId: "w1", continuity: {} } as never],
        },
      }),
    );
    expect(facts.computer.workspaces).toEqual([{ workspaceId: "w1" }]);
    expect(facts.revision).toBe(settings.revision);
    expect(facts.computer).not.toHaveProperty("pendingEdit");
  });

  it("sends an empty clock where a question has none", () => {
    expect(JSON.parse(settingsCommand({ kind: "resume", input: {} }))).toEqual({
      kind: "resume",
      now: "",
      input: {},
    });
  });
});
