import { act } from "react";
import { afterEach, describe, expect, it } from "vitest";
import type { InstalledUpdateView } from "../../src/modules/release/contract/installed";
import { mount } from "./setup-fixture";
// DOM-only evidence: Chromium's focus fixup and VoiceOver are a separate gate.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
  this.querySelector<HTMLElement>("input,button")?.focus();
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  localStorage.clear();
});
const settle = () =>
  act(async () => new Promise<void>((done) => setTimeout(done, 0)));
const press = async (target: HTMLElement) => {
  target.focus();
  await act(async () => target.click());
  await settle();
};
const named = (host: Element, label: string) => {
  const found = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (node) =>
      (node.getAttribute("aria-label") ?? node.textContent)?.trim() === label,
  );
  if (!found) throw new Error(`BUTTON_MISSING:${label}`);
  return found;
};
async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("the keyboard keeps its place", () => {
  it("stays on what held a button the page took away", async () => {
    const h = await mount({ shell: true });
    await act(async () => h.c.navigate({ area: "home" }));
    await press(named(h.host, "Continue setup"));
    expect(document.activeElement).toBe(h.host.querySelector("main"));
  });

  it("stays in the sidebar when Settings replaces its buttons", async () => {
    const h = await mount({ shell: true });
    await press(named(h.host, "Settings"));
    const sidebar = h.host.querySelector("#main-sidebar");
    expect(document.activeElement).toBe(sidebar);
    await press(named(h.host, "Back to Farol"));
    expect(document.activeElement).toBe(sidebar);
  });

  it("goes to the safe answer when a finished download removes the focused one", async () => {
    const h = await mount({ shell: true });
    const view = (update: InstalledUpdateView) =>
      act(async () => h.f.emit("update", update));
    await view({ phase: "downloading", progress: { stage: "verifying" } });
    await act(async () => h.c.overlay("update"));
    named(h.host, "Continue working").focus();
    await view({
      phase: "ready",
      version: "1.0",
      deferred: false,
      blockedBy: null,
    });
    await settle();
    expect(document.activeElement).toBe(named(h.host, "Remind Me Later"));
  });
});
