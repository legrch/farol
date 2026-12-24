import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { keepFocus } from "./focus";

// DOM only: Chromium's own focus fixup is stood in for by blur().
// The change is observed first, and the place is settled a task later.
const tick = () => new Promise<void>((done) => setTimeout(done, 0));
const settle = async () => {
  await tick();
  await tick();
};
let root: HTMLElement;
let stop: () => void;
const one = <T extends HTMLElement>(selector: string) =>
  root.querySelector<T>(selector)!;
beforeEach(() => {
  root = document.createElement("div");
  root.innerHTML = `
    <main>
      <section aria-label="Folder"><p><button>Check</button></p></section>
      <button id="other">Other</button>
    </main>`;
  document.body.append(root);
  stop = keepFocus(root);
});
afterEach(() => {
  stop();
  root.remove();
});

describe("the kept place", () => {
  it("is what held a removed control", async () => {
    one("section button").focus();
    one("section p").remove();
    await settle();
    expect(document.activeElement).toBe(one("section"));
    one("section").remove();
    await settle();
    expect(document.activeElement).toBe(one("main"));
  });

  it("is given back to a dimmed control once it is offered again", async () => {
    const button = one<HTMLButtonElement>("section button");
    button.focus();
    button.blur();
    button.disabled = true;
    await settle();
    expect(document.activeElement).toBe(one("section"));
    button.disabled = false;
    await settle();
    expect(document.activeElement).toBe(button);
  });

  it("leaves a focus the owner moved on from a dimmed control", async () => {
    const button = one<HTMLButtonElement>("section button");
    button.focus();
    button.blur();
    button.disabled = true;
    await settle();
    one("#other").focus();
    button.disabled = false;
    await settle();
    expect(document.activeElement).toBe(one("#other"));
  });

  it("keeps its place after a press on the focused control", async () => {
    const button = one("section button");
    button.focus();
    button.dispatchEvent(new Event("pointerdown", { bubbles: true }));
    one("section p").remove();
    await settle();
    expect(document.activeElement).toBe(one("section"));
  });

  it("keeps its place after a press on the focused field's label", async () => {
    one("section p").innerHTML = "<label><span>Name</span><input></label>";
    const input = one<HTMLInputElement>("input");
    input.focus();
    one("span").dispatchEvent(new Event("pointerdown", { bubbles: true }));
    one("section p").remove();
    await settle();
    expect(document.activeElement).toBe(one("section"));
  });

  async function dim() {
    const button = one<HTMLButtonElement>("section button");
    button.focus();
    button.blur();
    button.disabled = true;
    await settle();
    expect(document.activeElement).toBe(one("section"));
    return button;
  }

  it("gives nothing back after a key press on what held it", async () => {
    const button = await dim();
    one("section").dispatchEvent(
      new KeyboardEvent("keydown", { key: " ", bubbles: true }),
    );
    button.disabled = false;
    await settle();
    expect(document.activeElement).toBe(one("section"));
  });

  it("gives nothing back to a control that now says something else", async () => {
    const button = await dim();
    button.textContent = "Check sign-in";
    button.disabled = false;
    await settle();
    expect(document.activeElement).toBe(one("section"));
  });

  it("takes nothing back after the owner pressed elsewhere", async () => {
    const button = one("section button");
    button.focus();
    one("main").dispatchEvent(new Event("pointerdown", { bubbles: true }));
    button.blur();
    button.remove();
    await settle();
    expect(document.activeElement).toBe(document.body);
  });

  it("takes nothing from a control that only lost the focus", async () => {
    const button = one("section button");
    button.focus();
    button.blur();
    await settle();
    expect(document.activeElement).toBe(document.body);
  });
});
