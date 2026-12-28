import { expect, it, vi } from "vitest";
import type { Change } from "../kit/change";
import { createPreferences, shortcutsReply } from "./preferences";

it("a shortcut reply is unknown unless it is a closed reply", () => {
  const bad = { success: false } as Parameters<typeof shortcutsReply>[0];
  const refused = { success: true, data: { ok: false } } as Parameters<
    typeof shortcutsReply
  >[0];
  const ok = { success: true, data: { ok: true } } as Parameters<
    typeof shortcutsReply
  >[0];
  expect(shortcutsReply(bad).state).toBe("unknown");
  expect(shortcutsReply(refused).code).toBe("SHORTCUTS_REFUSED");
  expect(shortcutsReply(ok)).toEqual({
    id: "shortcuts",
    state: "applied",
    code: null,
  });
});

it("keeps the look of an open window, and refuses shortcuts that are none", async () => {
  const look = { theme: "light", accent: "iris", font: "geist" } as const;
  let closed = false;
  const patch = vi.fn<(change: Change) => void>();
  const keepAppearance = vi.fn();
  const send = vi.fn();
  const preferences = createPreferences({
    api: { setNavigationShortcuts: vi.fn() },
    patch,
    disposed: () => closed,
    send,
    keepAppearance,
    keepShortcuts: vi.fn(),
  });
  preferences.appearance(look);
  closed = true;
  preferences.appearance({ ...look, theme: "graphite" });
  expect(patch.mock.calls).toEqual([[{ appearance: look }]]);
  expect(keepAppearance.mock.calls).toEqual([[look]]);
  expect(await preferences.shortcuts({} as never)).toMatchObject({
    state: "refused",
    code: "SHORTCUTS_INVALID",
  });
  expect(send).not.toHaveBeenCalled();
});
