import { expect, it, vi } from "vitest";

const made = vi.hoisted(() => ({
  options: [] as object[],
  calls: [] as string[],
}));
vi.mock("electron", () => ({
  BrowserWindow: class {
    webContents = {};
    constructor(options: object) {
      made.options.push(options);
    }
    isMinimized = () => true;
    restore = () => made.calls.push("restore");
    show = () => made.calls.push("show");
    focus = () => made.calls.push("focus");
  },
}));

import type { ChatGptWindowPresentation } from "../../../../apps/desktop/chat/policy";
import { createWindowSurface } from "./surface";

it("makes a hidden window and asks how to show it each time", () => {
  let presentation: ChatGptWindowPresentation | undefined = { mode: "hidden" };
  const webPreferences = { sandbox: true };
  const surface = createWindowSurface(
    { title: "ChatGPT", webPreferences },
    () => presentation,
  );
  expect(made.options).toEqual([
    expect.objectContaining({ title: "ChatGPT", show: false, webPreferences }),
  ]);
  surface.reveal();
  surface.focus();
  expect(made.calls).toEqual([]);
  presentation = undefined;
  surface.reveal();
  surface.focus();
  expect(made.calls).toEqual(["restore", "show", "focus"]);
});
