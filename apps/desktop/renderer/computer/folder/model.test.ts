import { describe, expect, it } from "vitest";
import { guidedSettingsFixture } from "../../../../../tests/fixtures/guided-onboarding";
import { commandsReady } from "./model";

describe("commandsReady", () => {
  it("needs the commands, the policy and every folder's Git history", () => {
    const { computer } = guidedSettingsFixture();
    const folder = { ...computer.workspaces[0]!, gitHistoryApproved: true };
    const ready = {
      ...computer,
      commands: "workspace" as const,
      filePolicy: "approved-roots-v1" as const,
      workspaces: [folder],
    };
    expect(commandsReady(ready)).toBe(true);
    expect(commandsReady({ ...ready, commands: "verification" })).toBe(false);
    const { filePolicy: _, ...earlier } = ready;
    expect(commandsReady(earlier as typeof ready)).toBe(false);
    expect(
      commandsReady({
        ...ready,
        workspaces: [folder, { ...folder, gitHistoryApproved: false }],
      }),
    ).toBe(false);
  });
});
