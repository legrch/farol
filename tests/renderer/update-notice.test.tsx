import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { Shell } from "../../apps/desktop/renderer/shell/shell";
import { UpdateNotice } from "../../apps/desktop/renderer/release/update/notice";
import { Services } from "../../apps/desktop/renderer/shell/services";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import type { InstalledUpdateView } from "../../src/modules/release/contract/installed";
import {
  InstalledUpdateCommandSchema,
  InstalledUpdateViewSchema,
} from "../../src/modules/release/contract/installed";
import { bootstrap, fixture, deferred } from "./fixture";
import { confirmedRestartAllowed } from "../../apps/desktop/renderer/release/update/model";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
// DOM-only notice fixtures: no host dispatch, browser layout or live updater proof.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
});
const available: InstalledUpdateView = {
  phase: "available",
  offer: "offer-a",
  version: "0.2.0-owner.beta.4",
  deferred: false,
  notice: { key: "version:0.2.0-owner.beta.4", seen: false, blockedBy: null },
};
function withSeen(view: InstalledUpdateView): InstalledUpdateView {
  if (!("notice" in view) || !view.notice) throw new Error("NOTICE_MISSING");
  return { ...view, notice: { ...view.notice, seen: true } };
}
async function mount(
  update: InstalledUpdateView = available,
  environment: "preview" | "dev" = "preview",
) {
  const f = fixture();
  const data = bootstrap();
  data.configuration.settings.setup.journey.dismissed = true;
  data.configuration.settings.general.openAtLaunch = "home";
  vi.mocked(f.api.bootstrap).mockResolvedValue({ ...data, environment });
  vi.mocked(f.api.installedUpdate).mockResolvedValue(update);
  const c = new WindowController(f.api);
  await c.start();
  vi.mocked(f.api.installedUpdate).mockClear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  return { f, c, host };
}
function button(host: Element, label: string): HTMLButtonElement {
  const found = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (node) =>
      (node.getAttribute("aria-label") ?? node.textContent)?.trim() === label,
  );
  if (!found) throw new Error(`BUTTON_MISSING:${label}`);
  return found;
}

it("never grants automatic updating in a Dev window", async () => {
  const { c, f } = await mount(
    {
      phase: "available",
      offer: "offer-a",
      version: available.version,
      deferred: false,
      automaticUpdatePreference: { status: "confirmed", enabled: true },
    },
    "dev",
  );
  expect((await c.setAutomaticDownloads(true)).state).toBe("refused");
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});

it.each([
  available,
  {
    phase: "ready",
    offer: "offer-a",
    version: available.version,
    deferred: false,
    blockedBy: null,
    notice: available.notice,
  },
  {
    phase: "failed",
    code: "UPDATE_CHECKSUM_MISMATCH",
    recoveryRequired: true,
    notice: { key: "failure:first", seen: false, blockedBy: null },
  },
] satisfies InstalledUpdateView[])(
  "dismisses only the quiet %j notice and retains the rail and release truth",
  async (view) => {
    const { host, c, f } = await mount(view);
    expect(host.querySelector('[aria-label="Update notice"]')).not.toBeNull();
    expect(host.querySelector(".rail .update-dot")).not.toBeNull();
    const pending = deferred<unknown>();
    vi.mocked(f.api.installedUpdate).mockReturnValueOnce(pending.promise);
    await act(async () => button(host, "Dismiss update notice").click());
    expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
    expect(c.getSnapshot().intents["update-notice"]?.state).toBe("pending");
    await act(async () => pending.resolve(withSeen(view)));
    expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
    expect(host.querySelector(".rail .update-action")).not.toBeNull();
    expect(host.querySelector(".rail .update-dot")).toBeNull();
    expect(c.getSnapshot().update).toEqual(withSeen(view));
    expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
      kind: "notice-seen",
      noticeKey: view.notice!.key,
    });
  },
);
it("describes a network request failure without implying which update step failed", async () => {
  const { host } = await mount({
    phase: "failed",
    code: "UPDATE_NETWORK_FAILURE",
    recoveryRequired: false,
    notice: { key: "failure:network", seen: false, blockedBy: null },
  });
  const notice = host.querySelector('[aria-label="Update notice"]');
  expect(notice?.textContent).toContain("Update network request failed");
  expect(notice?.textContent).toContain("couldn't get update data from GitHub");
});
it("reopened windows hide a seen version while a newer version and failure each surface again", async () => {
  const { host, f } = await mount(withSeen(available));
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  await act(async () =>
    f.emit("update", {
      ...available,
      version: "0.2.1",
      notice: { key: "version:0.2.1", seen: false, blockedBy: null },
    }),
  );
  expect(
    host.querySelector('[aria-label="Update notice"]')?.textContent,
  ).toContain("0.2.1");
  await act(async () =>
    f.emit("update", {
      phase: "failed",
      code: "UPDATE_DOWNLOAD_FAILED",
      recoveryRequired: false,
      notice: { key: "failure:new", seen: false, blockedBy: null },
    }),
  );
  expect(
    host.querySelector('[aria-label="Update notice"]')?.textContent,
  ).toContain("The update did not finish");
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it("missing host dispatch hides only the popup while retaining the refused acknowledgement", async () => {
  const { host, c, f } = await mount();
  await act(async () => button(host, "Dismiss update notice").click());
  expect(c.getSnapshot().intents["update-notice"]).toMatchObject({
    state: "refused",
    code: "UPDATE_NOTICE_NOT_ACKNOWLEDGED",
  });
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  expect(c.getSnapshot().update).toEqual(available);
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "notice-seen",
    noticeKey: available.notice!.key,
  });
});
it("lost notice replies stay unknown and cannot be retried or used to release an operation", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.installedUpdate).mockRejectedValue(new Error("reply lost"));
  await act(async () => button(host, "Dismiss update notice").click());
  expect(c.getSnapshot().intents["update-notice"]?.state).toBe("unknown");
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  await act(async () => c.update("notice-seen", available.notice!.key));
  vi.mocked(f.api.installedUpdate).mockResolvedValue({ phase: "downloading" });
  await act(async () =>
    expect((await c.update("download", "offer-a")).state).toBe("applied"),
  );
  expect(c.getSnapshot().intents["update-notice"]?.state).toBe("unknown");
  expect(f.api.installedUpdate).toHaveBeenCalledTimes(2);
  expect(f.api.installedUpdate).toHaveBeenLastCalledWith({
    kind: "download",
    offer: "offer-a",
  });
});
it("a known notice preference refusal remains retained without holding the download", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.installedUpdate).mockResolvedValue({
    ...available,
    notice: {
      ...available.notice!,
      blockedBy: "UPDATE_PREFERENCES_UNREADABLE",
    },
  });
  await act(async () => button(host, "Dismiss update notice").click());
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  expect(c.getSnapshot().intents["update-notice"]?.state).toBe("refused");
  expect(f.api.installedUpdate).toHaveBeenCalledTimes(1);
  vi.mocked(f.api.installedUpdate).mockResolvedValue({ phase: "downloading" });
  await act(async () =>
    expect((await c.update("download", "offer-a")).state).toBe("applied"),
  );
});
it("acknowledging a notice never clears an unknown update intention even after a fresh status event", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.installedUpdate).mockRejectedValue(
    new Error("update reply lost"),
  );
  await act(async () => c.update("download", "offer-a"));
  expect(c.getSnapshot().intents.update?.state).toBe("unknown");
  await act(async () => f.emit("update", available));
  expect(button(host, "Dismiss update notice").disabled).toBe(false);
  await act(async () => button(host, "Dismiss update notice").click());
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  expect((await c.update("notice-seen", available.notice!.key)).state).toBe(
    "refused",
  );
  expect(c.getSnapshot().intents.update?.state).toBe("unknown");
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "download",
    offer: "offer-a",
  });
});
it("a late acknowledgement reply cannot overwrite a newer update event", async () => {
  const { host, c, f } = await mount();
  const pending = deferred<unknown>();
  vi.mocked(f.api.installedUpdate).mockReturnValueOnce(pending.promise);
  await act(async () => button(host, "Dismiss update notice").click());
  const newer = {
    ...available,
    version: "0.2.1",
    notice: { key: "version:0.2.1", seen: false, blockedBy: null },
  };
  await act(async () => f.emit("update", newer));
  await act(async () => pending.resolve(withSeen(available)));
  expect(c.getSnapshot().update).toEqual(newer);
  expect(
    host.querySelector('[aria-label="Update notice"]')?.textContent,
  ).toContain("0.2.1");
});
it("unknown release state stays and cannot be acknowledged", async () => {
  const failed: InstalledUpdateView = {
    phase: "failed",
    code: "UPDATE_HANDOFF_UNKNOWN",
    recoveryRequired: true,
    notice: { key: "failure:unknown", seen: false, blockedBy: null },
  };
  const { host, c, f } = await mount(failed);
  expect(button(host, "Dismiss update notice").disabled).toBe(false);
  await act(async () => button(host, "Dismiss update notice").click());
  expect(host.querySelector('[aria-label="Update notice"]')).toBeNull();
  expect(c.getSnapshot().update).toMatchObject({
    code: "UPDATE_HANDOFF_UNKNOWN",
  });
  expect((await c.update("notice-seen", failed.notice!.key)).state).toBe(
    "refused",
  );
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it.each([
  "UPDATE_STAGING_OUTCOME_UNKNOWN",
  "UPDATE_READY_COMMIT_UNKNOWN",
  "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
  "UPDATE_DOWNLOAD_STAGE_CHANGED",
  "UPDATE_DOWNLOAD_STAGE_DISPLACED",
])(
  "cannot acknowledge the notice of the unresolved failure %s",
  async (code) => {
    const failed: InstalledUpdateView = {
      phase: "failed",
      code,
      recoveryRequired: true,
      notice: { key: "failure:unresolved", seen: false, blockedBy: null },
    };
    const { host, c, f } = await mount(failed);
    // Dismissing hides the popup without acknowledging it.
    await act(async () => button(host, "Dismiss update notice").click());
    expect((await c.update("notice-seen", failed.notice!.key)).state).toBe(
      "refused",
    );
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
  },
);
it("keeps a dismissed unresolved notice hidden after a component remount", async () => {
  const failed: InstalledUpdateView = {
    phase: "failed",
    code: "UPDATE_HANDOFF_UNKNOWN",
    recoveryRequired: true,
    notice: { key: "failure:remount", seen: false, blockedBy: null },
  };
  const { host, c } = await mount(failed);
  await act(async () => button(host, "Dismiss update notice").click());
  const remount = document.createElement("div");
  document.body.append(remount);
  const root = createRoot(remount);
  await act(async () =>
    root.render(<UpdateNotice snapshot={c.getSnapshot()} facade={c} />),
  );
  expect(remount.querySelector('[aria-label="Update notice"]')).toBeNull();
  expect(c.getSnapshot().update).toEqual(failed);
  await act(async () => root.unmount());
});
it.each([
  [
    "UPDATE_BROWSER_STATE_UNKNOWN",
    "Farol could not confirm that ChatGPT is idle. Installing now may interrupt it.",
  ],
  [
    "UPDATE_BROWSER_BUSY",
    "ChatGPT was busy when Farol last checked. Installing now may interrupt it.",
  ],
])("says what installing does while %s holds it", async (blockedBy, text) => {
  const blocked: InstalledUpdateView = {
    phase: "ready",
    offer: "offer-a",
    version: available.version,
    deferred: false,
    blockedBy,
    notice: available.notice,
  };
  const { host, f } = await mount(blocked);
  const notice = host.querySelector('[aria-label="Update notice"]')!;
  expect(notice.textContent).toContain("is downloaded");
  expect(notice.textContent).toContain(text);
  expect(notice.textContent).not.toContain("Ready to install");
  expect(notice.textContent).not.toContain("Do not retry this update action");
  expect(button(notice, "Dismiss update notice").disabled).toBe(false);
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it("notice contracts reject unbound or malformed commands and metadata", () => {
  expect(
    InstalledUpdateCommandSchema.safeParse({ kind: "notice-seen" }).success,
  ).toBe(false);
  expect(
    InstalledUpdateCommandSchema.safeParse({
      kind: "notice-seen",
      noticeKey: "",
    }).success,
  ).toBe(false);
  expect(
    InstalledUpdateCommandSchema.safeParse({
      kind: "notice-seen",
      noticeKey: "version:1",
      skip: true,
    }).success,
  ).toBe(false);
  expect(
    InstalledUpdateViewSchema.safeParse({
      ...available,
      notice: { key: "version:1", seen: "yes", blockedBy: null },
    }).success,
  ).toBe(false);
});

it("keeps the quiet notice visible through sidebar collapse without acknowledging it", async () => {
  const { host, c, f } = await mount();
  await act(async () => c.toggleSidebar(true));
  expect(host.querySelector('[aria-label="Update notice"]')).not.toBeNull();
  await act(async () => c.toggleSidebar(false));
  expect(host.querySelector('[aria-label="Update notice"]')).not.toBeNull();
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});

it("offers one manual admission check for a ready update despite a separate saved-notice failure", async () => {
  const ready: InstalledUpdateView = {
    phase: "ready",
    offer: "offer-a",
    version: available.version,
    deferred: false,
    blockedBy: "UPDATE_WORK_PENDING",
    notice: {
      ...available.notice!,
      blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    },
  };
  const { c, f } = await mount(ready);
  vi.mocked(f.api.installedUpdate).mockResolvedValue({
    phase: "applying",
    version: ready.version,
  });
  await act(async () => c.update("restart-confirmed", ready.version));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "restart-confirmed",
    version: ready.version,
  });
  expect(c.getSnapshot().update.phase).toBe("applying");
});

it("retains separate admission and notice reasons without rewriting the destination", async () => {
  const ready: InstalledUpdateView = {
    phase: "ready",
    offer: "offer-a",
    version: available.version,
    deferred: false,
    blockedBy: "UPDATE_WORK_DRAIN_UNCONFIRMED",
    notice: {
      ...available.notice!,
      blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    },
  };
  const { host, c, f } = await mount(ready);
  const destination = c.getSnapshot().destination;
  await act(async () => c.overlay("unresolved-actions"));
  expect(c.getSnapshot().overlay).toBe("unresolved-actions");
  expect(c.getSnapshot().destination).toBe(destination);
  expect(host.textContent).toContain("Save support file");
  expect(host.querySelectorAll("details")).toHaveLength(0);
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
  expect(c.getSnapshot().update).toEqual(ready);
});

it("keeps confirmation available when its fresh admission remains busy", async () => {
  const ready: InstalledUpdateView = {
    phase: "ready",
    offer: "offer-a",
    version: available.version,
    deferred: false,
    blockedBy: null,
    notice: { ...available.notice!, seen: true },
  };
  const { c, f } = await mount(ready);
  vi.mocked(f.api.installedUpdate).mockResolvedValue({
    ...ready,
    deferred: true,
    blockedBy: "UPDATE_WORK_PENDING",
  });
  await act(async () => c.update("restart-confirmed", ready.version));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "restart-confirmed",
    version: ready.version,
  });
  expect(c.getSnapshot().update).toMatchObject({
    phase: "ready",
    blockedBy: "UPDATE_WORK_PENDING",
  });
  expect(confirmedRestartAllowed(c.getSnapshot().update)).toBe(true);
});

it.each([true, false])(
  "says the update installs by itself only when the updater does: %s",
  async (installsByItself) => {
    const { host } = await mount({
      phase: "ready",
      offer: "offer-a",
      version: available.version,
      deferred: false,
      blockedBy: null,
      notice: { ...available.notice!, seen: false },
      ...(installsByItself ? { installsByItself } : {}),
    });
    const notice = host.querySelector('[aria-label="Update notice"]')!;
    expect(notice.textContent?.includes("installs it by itself")).toBe(
      installsByItself,
    );
  },
);
