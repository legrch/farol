import { describe, expect, it } from "vitest";
import type { InstalledUpdateView } from "../../../../../src/modules/release/contract/installed";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { UpdatesState } from "../../../ipc/release/updates";
import { initial } from "../../snapshot";
import {
  panelButtons,
  panelClose,
  panelHold,
  panelSentence,
  panelTitle,
  recoveryDismiss,
  recoverySentence,
  checkResultSentence,
  preferenceNotice,
} from "./model";

const offered = { version: "1.0.0", deferred: false, offer: "owner.1" };
const views = {
  idle: { phase: "idle", checkedAt: null },
  checked: { phase: "idle", checkedAt: 1 },
  checking: { phase: "checking" },
  available: { phase: "available", ...offered },
  downloading: { phase: "downloading" },
  ready: { phase: "ready", ...offered, blockedBy: null },
  applying: { phase: "applying", version: "1.0.0" },
  failed: { phase: "failed", code: "X", recoveryRequired: false },
  recovery: { phase: "failed", code: "X", recoveryRequired: true },
  unavailable: { phase: "unavailable", code: "UPDATE_NOT_INSTALLED" },
} satisfies Record<string, InstalledUpdateView>;

function panel(update: InstalledUpdateView, pending = false): UpdatesState {
  return {
    status: "ready",
    pending,
    projection: {
      update,
      installedVersion: null,
      outcome: null,
      automaticEnabled: false,
      allowed: {
        check: true,
        download: true,
        skip: true,
        later: true,
        "restart-confirmed": true,
        automatic: true,
        recovery: true,
      },
    },
  };
}
const sheet = (update: InstalledUpdateView): WindowSnapshot => ({
  ...initial,
  status: "current",
  update,
});
const drawn = (buttons: object) => Object.keys(buttons);

// Per phase: the panel's title, sentence and buttons.
it.each([
  [
    "idle",
    "Farol Updates",
    "Update availability has not been checked.",
    ["check"],
  ],
  ["checked", "You’re up to date", null, ["check"]],
  ["checking", "Checking for updates", null, ["check"]],
  [
    "available",
    "A new version is available",
    "Farol 1.0.0 is available to download.",
    ["skip", "later", "download"],
  ],
  [
    "downloading",
    "Downloading update",
    "Downloading update in the background. Keep working.",
    [],
  ],
  [
    "ready",
    "Ready to install",
    "Farol 1.0.0 is ready to install.",
    ["later", "restart"],
  ],
  ["applying", "Restarting to update", null, []],
  [
    "failed",
    "The update did not finish",
    "The update did not finish. Check for updates to try again.",
    ["check"],
  ],
  [
    "recovery",
    "The update did not finish",
    "The update result needs recovery. Farol checks it again the next time it starts.",
    ["check", "recovery"],
  ],
  [
    "unavailable",
    "Updates unavailable",
    "Update checks are available in an installed Farol.",
    ["check"],
  ],
] as const)("shows %s in the panel", (name, title, sentence, buttons) => {
  const view = views[name];
  expect(panelTitle(panel(view))).toBe(title);
  expect(panelSentence(view)).toBe(sentence);
  expect(drawn(panelButtons(panel(view)))).toEqual(buttons);
});

describe("the model", () => {
  it("says so where the panel has no projection", () => {
    const none: UpdatesState = { status: "unavailable" };
    expect(panelTitle(none)).toBe("Updates unavailable");
    expect(panelSentence(undefined)).toContain("update owner is unavailable");
    expect(panelButtons(none)).toEqual({});
    expect(panelClose(undefined)).toBe("Close");
    expect(panelClose(views.checked)).toBe("Done");
  });

  it("disables the panel's buttons while a command is out or has no offer", () => {
    expect(panelButtons(panel(views.available, true)).download).toEqual({
      disabled: true,
    });
    const { offer: _, ...bare } = views.available;
    expect(panelButtons(panel(bare))).toEqual({
      skip: { disabled: true },
      later: { disabled: true },
      download: { disabled: true },
    });
  });

  it("shows a hold that installing does not clear", () => {
    const busy = { ...views.ready, blockedBy: "UPDATE_BROWSER_BUSY" };
    const draft = { ...views.ready, blockedBy: "UPDATE_BROWSER_DRAFT" };
    expect(panelHold(busy)).toContain("ChatGPT response");
    expect(panelHold(draft)).toBeNull();
  });

  it("says in the recovery sheet only what an unfinished install recorded", () => {
    expect(recoverySentence(sheet(views.recovery))).toContain("needs recovery");
    expect(recoveryDismiss(views.recovery)).toBe("Cancel");
    for (const view of [views.ready, views.failed]) {
      expect(recoverySentence(sheet(view))).toBe(
        "No interrupted update needs recovery.",
      );
      expect(recoveryDismiss(view)).toBe("Done");
    }
  });
});

describe("the words of the General page", () => {
  const snapshot = (status: string, intent?: string) =>
    ({
      update: { phase: "idle", automaticUpdatePreference: { status } },
      intents: intent
        ? { "update-automatic-downloads": { state: intent } }
        : {},
    }) as unknown as Parameters<typeof preferenceNotice>[0];
  it.each([
    ["confirmed", undefined, null],
    ["unknown", undefined, [true, "could not be confirmed"]],
    ["confirmed", "unknown", [true, "could not be confirmed"]],
    ["unavailable", undefined, [false, "is unavailable in this session"]],
    ["confirmed", "refused", [true, "could not be saved"]],
  ] as const)(
    "tells a %s preference with a %s write",
    (status, intent, expected) => {
      const notice = preferenceNotice(snapshot(status, intent));
      if (!expected) return expect(notice).toBeNull();
      expect(notice?.status).toBe(expected[0]);
      expect(notice?.text).toContain(expected[1]);
    },
  );
  it("says what became of a check", () => {
    const idle = { phase: "idle" } as Parameters<typeof checkResultSentence>[1];
    expect(checkResultSentence("applied", idle)).toBe(
      "Update check completed.",
    );
    expect(checkResultSentence("unknown", idle)).toContain("Do not repeat it.");
    expect(checkResultSentence("refused", idle)).toBe(
      "The update check could not be completed.",
    );
  });
});
