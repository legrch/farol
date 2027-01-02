import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import {
  readySettings,
  mount,
  workspaceId,
  change,
} from "../../../../../tests/renderer/setup-fixture";

describe("Settings", () => {
  it("shows General, Claude, Appearance and Keyboard shortcuts in the shell", async () => {
    const h = await mount({ page: "general", shell: true });
    const nav = h.host.querySelector('[aria-label="Settings navigation"]')!;
    expect(
      [...nav.querySelectorAll(":scope > button")].map((x) =>
        x.textContent?.trim(),
      ),
    ).toEqual([
      "Back to Farol",
      "General",
      "Claude",
      "Appearance",
      "Keyboard shortcuts",
    ]);
    expect(h.host.textContent).not.toContain("Start page");
    expect(h.host.querySelector("details")).toBeNull();
    expect(h.button("Open Setup")).toBeTruthy();
    expect(h.button("Save support file…")).toBeTruthy();
    expect(h.host.querySelector(".settings-version")?.textContent).toContain(
      "Version",
    );
    expect(h.host.textContent).not.toMatch(/updates?/iu);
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
  it("still offers the export across remount after an unknown result", async () => {
    const h = await mount({ page: "general" });
    h.reply(async () => {
      throw new Error("scripted transport loss");
    });
    await h.click("Save support file…");
    await h.remount();
    expect(h.button("Save support file…")?.disabled).toBe(false);
    expect(h.host.textContent).toContain("look in the folder you chose");
    expect(h.host.textContent).not.toContain("Diagnostics");
  });
});

it("turns Claude on, lowers a folder and turns it off with the revision shown", async () => {
  const value = readySettings();
  value.computer.workspaces[0]!.access = "write";
  const choice = {
    enabled: false,
    folders: [{ workspaceId, access: "write" as const }],
    commands: "none" as const,
  };
  value.connectors.claude = { generation: 1, ...choice };
  const h = await mount({ page: "claude", value });
  let saved = value;
  h.reply((command) => {
    if (command.kind !== "claude") throw new Error("Wrong change");
    saved = {
      ...saved,
      revision: saved.revision + 1,
      connectors: {
        ...saved.connectors,
        claude: { ...command.choice, generation: saved.revision + 1 },
      },
    };
    return { ok: true, snapshot: { ...h.configuration(), settings: saved } };
  });
  const toggle = h.host.querySelector<HTMLInputElement>('[role="switch"]')!;
  const before = value.revision;
  await act(async () => toggle.click());
  expect(toggle.checked).toBe(true);
  await change(h.host.querySelector<HTMLSelectElement>("select")!, "read");
  await act(async () => toggle.click());
  const lowered = { ...choice, folders: [{ workspaceId, access: "read" }] };
  expect(h.f.api.configure).toHaveBeenNthCalledWith(1, {
    kind: "claude",
    revision: before,
    choice: { ...choice, enabled: true },
  });
  expect(h.f.api.configure).toHaveBeenNthCalledWith(2, {
    kind: "claude",
    revision: before + 1,
    choice: { ...lowered, enabled: true },
  });
  expect(h.f.api.configure).toHaveBeenNthCalledWith(3, {
    kind: "claude",
    revision: before + 2,
    choice: lowered,
  });
  expect(toggle.checked).toBe(false);
});

it.each([
  ["CLAUDE_FOLDER_NOT_APPROVED", "Add this folder to Farol first."],
  ["CLAUDE_FOLDER_REQUIRED", "Choose a folder to allow access."],
])("shows the refusal %s and the saved switch", async (error, text) => {
  const value = readySettings();
  value.connectors.claude = {
    generation: 1,
    enabled: false,
    folders: [{ workspaceId, access: "read" }],
    commands: "none",
  };
  const h = await mount({ page: "claude", value });
  h.reply(() => ({ ok: false, error, snapshot: h.configuration() }));
  const toggle = h.host.querySelector<HTMLInputElement>('[role="switch"]')!;
  await act(async () => toggle.click());
  expect(
    h.host.querySelector(".settings-page > [role=status]")?.textContent,
  ).toBe(text);
  expect(toggle.checked).toBe(false);
});

it("offers workspace commands only with the selected folder's check and leaves a new folder unselected", async () => {
  const value = readySettings();
  value.connectors.claude = {
    generation: 1,
    enabled: false,
    folders: [{ workspaceId, access: "read" }],
    commands: "none",
  };
  const h = await mount({ page: "claude", value });
  const commands = () => h.host.querySelector('select[aria-label="Commands"]');
  expect(commands()).toBeTruthy();
  const later = structuredClone(value);
  later.revision++;
  const first = later.computer.workspaces[0]!;
  delete first.accessCheck;
  delete first.rootIdentity;
  later.computer.workspaces.push({
    ...first,
    workspaceId: "33333333-3333-4333-8333-333333333333",
    root: "/approved/second",
  });
  await h.publish(later);
  expect(commands()).toBeNull();
  const choices = h.host.querySelectorAll<HTMLInputElement>("details input");
  expect([...choices].map((item) => item.checked)).toEqual([true, false]);
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.click("Add folder…");
  expect(h.f.api.configure).toHaveBeenCalledWith({
    kind: "computer.choose-workspace",
  });
});

it("shows a refused copy without changing the saved document", async () => {
  const h = await mount({ page: "claude" });
  const copy = vi.fn(async () => false);
  Object.assign(h.c, { copyClaudeSetup: copy });
  await h.click("Copy setup command");
  expect(copy).toHaveBeenCalledExactlyOnceWith();
  expect(h.host.textContent).toContain("Couldn’t copy the setup command.");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it("keeps a lost Claude write at one send across a remount", async () => {
  const value = readySettings();
  value.connectors.claude = {
    generation: 1,
    enabled: false,
    folders: [{ workspaceId, access: "read" }],
    commands: "none",
  };
  const h = await mount({ page: "claude", value });
  const ask = vi.mocked(h.f.api.configure);
  ask.mockRejectedValueOnce(new Error("lost"));
  await act(async () =>
    h.host.querySelector<HTMLInputElement>('[role="switch"]')!.click(),
  );
  await h.remount();
  expect(ask).toHaveBeenCalledOnce();
  expect(
    h.host.querySelector<HTMLInputElement>('[role="switch"]')!.checked,
  ).toBe(false);
  expect(
    h.host.querySelector<HTMLInputElement>('[role="switch"]')!.disabled,
  ).toBe(true);
});
