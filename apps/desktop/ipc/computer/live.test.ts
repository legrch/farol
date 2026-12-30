// @vitest-environment jsdom
// The settings come from the window fixture, which needs a document.
import { describe, expect, it } from "vitest";
import { readySettings } from "../../../../tests/renderer/setup-fixture";
import { buildId } from "../../../../tests/fixtures/steps";
import { liveRuntime } from "./live";

const published = (connection: boolean) => ({
  signin: true,
  folders: true,
  connection,
  attachment: true,
});

describe("liveRuntime", () => {
  it("is the published connection step while this core runs it", () => {
    const settings = readySettings(true);
    const read = (steps?: ReturnType<typeof published>, running = true) =>
      liveRuntime({ settings, steps }, buildId, running);
    expect(read(published(true))).toBe(true);
    expect(read(published(true), false)).toBe(false);
    expect(read(published(false))).toBe(false);
    expect(read()).toBe(false);
  });

  it("reads the saved runtime only while an edit holds the steps", () => {
    const settings = readySettings(true);
    settings.computer.pendingEdit = {
      workspaceId: settings.computer.workspaces[0]!.workspaceId,
    } as never;
    expect(liveRuntime({ settings }, buildId, true)).toBe(true);
    expect(liveRuntime({ settings }, buildId, false)).toBe(false);
    expect(liveRuntime({ settings }, "another-build", true)).toBe(false);
  });
});
