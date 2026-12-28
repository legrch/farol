// The preferences this window keeps itself: how it looks and its page shortcuts.
import { z } from "zod";
import {
  parseNavigationShortcuts,
  type NavigationShortcuts,
} from "../../../../src/pkg/ipc/shortcuts";
import type { Appearance } from "../contract/snapshot";
import type { Intent } from "../contract/intent";
import type { PreloadApi } from "../contract/preload";
import type { Change } from "../kit/change";
import { refused } from "../kit/intent";

/** A shortcut reply that does not match the closed shape is unknown. */
export function shortcutsReply(
  reply: z.ZodSafeParseResult<{ ok: boolean }>,
): Intent {
  if (!reply.success)
    return {
      id: "shortcuts",
      state: "unknown",
      code: "SHORTCUTS_OUTCOME_UNKNOWN",
    };
  if (!reply.data.ok)
    return { id: "shortcuts", state: "refused", code: "SHORTCUTS_REFUSED" };
  return { id: "shortcuts", state: "applied", code: null };
}

export type PreferencePorts = Readonly<{
  api: Pick<PreloadApi, "setNavigationShortcuts">;
  patch: (change: Change) => void;
  disposed: () => boolean;
  send: (
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
  ) => Promise<Intent>;
  keepAppearance: (value: Appearance) => void;
  keepShortcuts: (value: NavigationShortcuts) => void;
}>;

export type Preferences = Readonly<{
  appearance: (value: Appearance) => void;
  shortcuts: (value: NavigationShortcuts) => Promise<Intent>;
}>;

export function createPreferences(ports: PreferencePorts): Preferences {
  return {
    appearance(value) {
      if (ports.disposed()) return;
      ports.patch({ appearance: value });
      ports.keepAppearance(value);
    },
    shortcuts(value) {
      const parsed = parseNavigationShortcuts(value);
      if (!parsed)
        return Promise.resolve(refused("shortcuts", "SHORTCUTS_INVALID"));
      return ports.send("shortcuts", parsed, async () => {
        const reply = z
          .strictObject({ ok: z.boolean() })
          .safeParse(await ports.api.setNavigationShortcuts(parsed));
        const result = shortcutsReply(reply);
        if (result.state !== "applied") return result;
        ports.patch({ shortcuts: parsed });
        if (!ports.disposed()) ports.keepShortcuts(parsed);
        return result;
      });
    },
  };
}
