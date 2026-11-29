import { describe, expect, it, vi } from "vitest";

import { createBeforeQuit } from "./before";

function setup(flags: { terminal?: boolean; exiting?: boolean }) {
  const onBeforeQuit = vi.fn();
  const handler = createBeforeQuit({
    drain: { onBeforeQuit },
    terminalStarted: () => flags.terminal ?? false,
    exiting: () => flags.exiting ?? false,
  });
  const preventDefault = vi.fn();
  return { handler, onBeforeQuit, preventDefault };
}

describe("before-quit listener", () => {
  it("passes an ordinary Quit to the drain", () => {
    const { handler, onBeforeQuit, preventDefault } = setup({});
    handler({ preventDefault });
    expect(onBeforeQuit).toHaveBeenCalledTimes(1);
    expect(preventDefault).not.toHaveBeenCalled();
  });

  it("prevents a second Quit once the terminal owner started", () => {
    const { handler, onBeforeQuit, preventDefault } = setup({ terminal: true });
    handler({ preventDefault });
    expect(preventDefault).toHaveBeenCalledTimes(1);
    expect(onBeforeQuit).not.toHaveBeenCalled();
  });

  it("prevents a second Quit while the drained exit is in progress", () => {
    const { handler, onBeforeQuit, preventDefault } = setup({ exiting: true });
    handler({ preventDefault });
    expect(preventDefault).toHaveBeenCalledTimes(1);
    expect(onBeforeQuit).not.toHaveBeenCalled();
  });

  it("closes the real gap: the drain alone lets a quit through once it is done", async () => {
    const { createQuitDrain } =
      await import("../../../src/apps/desktop/quit-drain");
    let quit = 0;
    let exiting = false;
    const drain = createQuitDrain({
      deadlineMs: 1_000,
      collect: () => [],
      record: async () => undefined,
      quit: () => {
        exiting = true;
        quit++;
      },
    });
    const handler = createBeforeQuit({
      drain,
      terminalStarted: () => false,
      exiting: () => exiting,
    });
    handler({ preventDefault: () => undefined });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(quit).toBe(1);
    // Done, and the final exit is pending: a second Quit must not pass.
    const prevented = vi.fn();
    handler({ preventDefault: prevented });
    expect(prevented).toHaveBeenCalledTimes(1);
    // Without the guard the drain itself would have let it through.
    const bare = vi.fn();
    drain.onBeforeQuit({ preventDefault: bare });
    expect(bare).not.toHaveBeenCalled();
  });
});
