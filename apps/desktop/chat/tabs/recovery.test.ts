import { expect, it, vi } from "vitest";
import { fakeRegistry } from "../../../../tests/support/tasks";
import { createRecovery } from "./recovery";

it.each([true, false])(
  "records a late unknown only for the current core (replaced=%s)",
  async (replaced) => {
    const first = fakeRegistry();
    let current = first;
    const doubt = vi.fn();
    const recovery = createRecovery(() => current, doubt);
    let finish!: (status: "unknown") => void;
    const later = new Promise<"unknown">((resolve) => {
      finish = resolve;
    });
    await recovery.start(first, async () => ({
      status: "unknown",
      code: "TASK_STATE_UNCONFIRMED",
      seen: null,
      later,
    }));
    expect(recovery.underWay).toBe(true);
    if (replaced) current = fakeRegistry();
    expect(recovery.underWay).toBe(!replaced);
    finish("unknown");
    await recovery.ended;
    expect(recovery.underWay).toBe(false);
    expect(doubt).toHaveBeenCalledTimes(replaced ? 0 : 1);
  },
);
