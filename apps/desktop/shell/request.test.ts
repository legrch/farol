import { describe, expect, it } from "vitest";
import { createShellRequests, type ShellRequestPorts } from "./request";

// The owner requests over recording ports: what each does, in what order, and
// that nothing acts once admission has closed.

function ports(log: string[], overrides: Partial<ShellRequestPorts> = {}) {
  const owners: ShellRequestPorts = {
    closed: () => false,
    contain: async (work) => {
      await work();
      return "opened";
    },
    ensureWindow: () => Promise.resolve(void log.push("ensure")),
    window: () => ({
      isDestroyed: () => false,
      webContents: { focus: () => void log.push("focus") },
    }),
    publishShellAction: (action, source) =>
      void log.push(`publish:${action}:${source}`),
    ...overrides,
  };
  return owners;
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

describe("createShellRequests", () => {
  it("stops after the open when admission closed or the window is gone", async () => {
    const closing: string[] = [];
    let calls = 0;
    createShellRequests(
      ports(closing, { closed: () => ++calls > 1 }),
    ).requestSettings();
    await settle();
    expect(closing).toEqual(["ensure"]);

    const destroyed: string[] = [];
    createShellRequests(
      ports(destroyed, {
        window: () => ({
          isDestroyed: () => true,
          webContents: { focus: () => void destroyed.push("focus") },
        }),
      }),
    ).requestSettings();
    await settle();
    expect(destroyed).toEqual(["ensure"]);
  });

  it("opens the window for settings", async () => {
    const log: string[] = [];
    createShellRequests(ports(log)).requestSettings();
    await settle();
    expect(log).toEqual([
      "ensure",
      "publish:open-settings:settings-command",
      "focus",
    ]);

    const none: string[] = [];
    createShellRequests(ports(none, { closed: () => true })).requestSettings();
    await settle();
    expect(none).toEqual([]);
  });
});
