import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import { mount } from "../../../../../tests/renderer/setup-fixture";

describe("Settings", () => {
  it("shows only General, Appearance and Keyboard shortcuts in the shell", async () => {
    const h = await mount({ page: "general", shell: true });
    const nav = h.host.querySelector('[aria-label="Settings navigation"]')!;
    expect(
      [...nav.querySelectorAll(":scope > button")].map((x) =>
        x.textContent?.trim(),
      ),
    ).toEqual(["Back to Farol", "General", "Appearance", "Keyboard shortcuts"]);
    expect(h.host.textContent).not.toContain("Start page");
    expect(h.host.querySelector("details")).toBeNull();
    expect(h.button("Open Setup")).toBeTruthy();
    expect(h.button("Save support file…")).toBeTruthy();
    expect(h.button("Check for updates")).toBeTruthy();
    expect(h.f.api.configure).not.toHaveBeenCalled();
  });
  it("opens Setup and exports support only after an explicit click", async () => {
    const h = await mount({ page: "general" });
    await h.click("Save support file…");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "support.export",
    });
    await h.click("Open Setup");
    expect(h.c.getSnapshot().destination).toMatchObject({
      area: "setup",
      setupStep: "overview",
    });
  });
  it("rejects retired Settings destinations without rewriting them", async () => {
    const h = await mount({ page: "general" });
    const before = h.c.getSnapshot().destination;
    for (const page of [
      "folders",
      "computer",
      "connection",
      "diagnostics",
      "model",
    ])
      h.c.navigate({ area: "settings", page } as never);
    expect(h.c.getSnapshot().destination).toBe(before);
    expect(h.host.querySelectorAll("details")).toHaveLength(0);
  });
  it("keeps appearance and shortcut controls usable", async () => {
    const h = await mount({ page: "appearance" });
    expect(h.host.querySelector('select[aria-label="Typeface"]')).toBeTruthy();
    await act(async () =>
      h.c.navigate({ area: "settings", page: "shortcuts" }),
    );
    for (const [label, digit] of [
      ["Home", "1"],
      ["ChatGPT", "2"],
      ["Activity", "3"],
      ["Setup", "4"],
    ]) {
      expect(
        h.host.querySelector<HTMLSelectElement>(
          `select[aria-label="${label} shortcut"]`,
        )?.value,
      ).toBe(digit);
    }
    expect(h.host.textContent).toContain("Settings always opens with ⌘,");
    await h.click("Save shortcuts");
    expect(h.f.api.setNavigationShortcuts).toHaveBeenCalledTimes(1);
    expect(h.f.api.configure).not.toHaveBeenCalled();
  });
  it("uses the existing update preference and manual check routes", async () => {
    const h = await mount({ page: "general" });
    await h.click("Check for updates");
    expect(h.f.api.installedUpdate).toHaveBeenLastCalledWith({
      kind: "check",
    });
    expect(h.host.textContent).toContain("Update check completed");
  });
  it("offers no update check while a preference outcome is unknown", async () => {
    const h = await mount({ page: "general" });
    await act(async () =>
      h.f.emit("update", {
        phase: "idle",
        checkedAt: null,
        automaticUpdatePreference: {
          status: "confirmed",
          enabled: false,
          scope: "download-and-install",
        },
      }),
    );
    expect(h.button("Check for updates")?.disabled).toBe(false);
    vi.mocked(h.f.api.installedUpdate).mockRejectedValueOnce(Error("lost"));
    await act(async () => void h.c.setAutomaticDownloads(true));
    expect(h.c.getSnapshot().intents["update-automatic-downloads"]?.state).toBe(
      "unknown",
    );
    expect(h.button("Check for updates")?.disabled).toBe(true);
  });
  it("opens existing update recovery from General without an update command", async () => {
    // DOM-only modal methods; native update recovery is outside this fixture.
    HTMLDialogElement.prototype.showModal = function () {
      this.open = true;
    };
    HTMLDialogElement.prototype.close = function () {
      this.open = false;
    };
    const h = await mount({ page: "general", shell: true });
    vi.mocked(h.f.api.installedUpdate).mockClear();
    await h.click("Update recovery…");
    expect(h.c.getSnapshot().overlay).toBe("update-recovery");
    expect(
      h.host.querySelector('dialog[aria-label="Update recovery"]'),
    ).toBeTruthy();
    expect(h.f.api.installedUpdate).not.toHaveBeenCalled();
    expect(h.f.api.configure).not.toHaveBeenCalled();
  });
  it("still offers the export across remount after an unknown result", async () => {
    const h = await mount({ page: "general" });
    h.reply(async () => {
      throw new Error("scripted transport loss");
    });
    await h.click("Save support file…");
    await h.remount();
    expect(h.button("Save support file…")?.disabled).toBe(false);
    expect(h.button("Check for updates")?.disabled).toBe(false);
    expect(h.host.textContent).toContain("look in the folder you chose");
    expect(h.host.textContent).not.toContain("Diagnostics");
  });
});
