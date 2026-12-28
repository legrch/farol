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
  sheetButtons,
  sheetIssue,
  sheetSentence,
  sheetTitle,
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
const drawn = (buttons: object) =>
  Object.keys(buttons).filter((key) => key !== "localDismiss");

// Per phase: the panel's title, sentence and buttons, then the sheet's.
it.each([
  [
    "idle",
    "Farol Updates",
    "Update availability has not been checked.",
    ["check"],
    "Update status",
    "Update availability has not been checked.",
    ["dismiss"],
  ],
  [
    "checked",
    "You’re up to date",
    null,
    ["check"],
    "You’re up to date",
    null,
    ["dismiss"],
  ],
  [
    "checking",
    "Checking for updates",
    null,
    ["check"],
    "Checking for updates",
    "Checking for updates…",
    ["dismiss"],
  ],
  [
    "available",
    "A new version is available",
    "Farol 1.0.0 is available to download.",
    ["skip", "later", "download"],
    "Update available",
    "Version 1.0.0 is available to download.",
    ["skip", "later", "download"],
  ],
  [
    "downloading",
    "Downloading update",
    "Downloading update in the background. Keep working.",
    [],
    "Downloading update",
    "Downloading update in the background. Keep working.",
    ["dismiss"],
  ],
  [
    "ready",
    "Ready to install",
    "Farol 1.0.0 is ready to install.",
    ["later", "restart"],
    "Ready to install",
    "Version 1.0.0 is ready to install.",
    ["later", "restart"],
  ],
  [
    "applying",
    "Restarting to update",
    null,
    [],
    "Restarting to update",
    "Applying version 1.0.0…",
    [],
  ],
  [
    "failed",
    "The update did not finish",
    "The update did not finish. Check for updates to try again.",
    ["check"],
    "The update did not finish",
    "The update did not finish. Check for updates to try again.",
    ["dismiss"],
  ],
  [
    "recovery",
    "The update did not finish",
    "The update result needs recovery. Farol checks it again the next time it starts.",
    ["check", "recovery"],
    "The update did not finish",
    "The update result needs recovery. Farol checks it again the next time it starts.",
    ["dismiss"],
  ],
  [
    "unavailable",
    "Updates unavailable",
    "Update checks are available in an installed Farol.",
    ["check"],
    "Updates unavailable",
    "Farol cannot confirm update availability in this session.",
    ["dismiss"],
  ],
] as const)(
  "shows %s in both views",
  (name, title, sentence, buttons, heading, copy, actions) => {
    const view = views[name];
    expect(panelTitle(panel(view))).toBe(title);
    expect(panelSentence(view)).toBe(sentence);
    expect(drawn(panelButtons(panel(view)))).toEqual(buttons);
    expect(sheetTitle(sheet(view), false)).toBe(heading);
    expect(sheetSentence(sheet(view), false)).toBe(copy);
    expect(
      Object.entries(sheetButtons(sheet(view), false))
        .filter(([key, value]) => key !== "localDismiss" && value)
        .map(([key]) => key),
    ).toEqual(actions);
  },
);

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
    const odd = { ...views.ready, blockedBy: "UPDATE_ODD" };
    expect(panelHold(busy)).toContain("ChatGPT response");
    expect(panelHold(draft)).toBeNull();
    expect(sheetIssue(sheet(draft), false)).toBeNull();
    expect(sheetIssue(sheet(busy), false)).toMatchObject({
      alert: false,
      title: "Restart postponed",
    });
    expect(sheetIssue(sheet(odd), false)).toMatchObject({
      alert: true,
      title: "Update needs attention",
    });
    expect(sheetIssue(sheet(busy), true)).toBeNull();
  });

  it("only shows in recovery mode", () => {
    expect(sheetTitle(sheet(views.recovery), true)).toBe("Update recovery");
    expect(sheetSentence(sheet(views.ready), true)).toBe(
      "No interrupted update needs recovery.",
    );
    expect(sheetButtons(sheet(views.recovery), true)).toEqual({
      dismiss: { label: "Cancel" },
      localDismiss: true,
    });
  });
});
