// The standing check over every page and sheet of the window, in jsdom with the
// real components: each control has a name, no id is used twice, nothing jumps
// the order of focus and every description names something on the page.
import { act } from "react";
import { describe, expect, it } from "vitest";
import {
  settingsPages,
  setupPages,
  sheets,
} from "../../apps/desktop/renderer/navigation-destinations";
import type { Destination } from "../../src/ui/renderer/contract";
import { mount, readySettings } from "./setup-fixture";
import { settings, task } from "./fixture";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

const pages: Partial<Destination>[] = [
  { area: "home" },
  ...setupPages.map((setupStep) => ({ area: "setup" as const, setupStep })),
  ...settingsPages.map((page) => ({ area: "settings" as const, page })),
  { area: "activity" },
  { area: "chatgpt" },
];

const controls =
  'button, input, select, textarea, a[href], summary, [tabindex]:not([tabindex="-1"])';
const text = (node: Node): string =>
  node instanceof Element && node.getAttribute("aria-hidden") === "true"
    ? ""
    : node.nodeType === Node.TEXT_NODE
      ? (node.textContent ?? "")
      : [...node.childNodes].map(text).join(" ");
const referenced = (node: Element, attribute: string) =>
  (node.getAttribute(attribute) ?? "").split(" ").filter(Boolean);
function name(control: Element): string {
  const labelled = referenced(control, "aria-labelledby")
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ");
  const labels = [...((control as HTMLInputElement).labels ?? [])]
    .map(text)
    .join(" ");
  const own = /^(INPUT|SELECT|TEXTAREA)$/u.test(control.tagName)
    ? ""
    : text(control);
  return (
    labelled.trim() ||
    control.getAttribute("aria-label")?.trim() ||
    labels.trim() ||
    own.replace(/\s+/gu, " ").trim() ||
    control.getAttribute("title")?.trim() ||
    ""
  );
}
const what = (node: Element) => node.outerHTML.slice(0, 120);

function faults(where: string): string[] {
  const found: string[] = [];
  const all = [...document.body.querySelectorAll("*")];
  const ids = all.map((node) => node.id).filter(Boolean);
  for (const id of new Set(ids.filter((id, at) => ids.indexOf(id) !== at)))
    found.push(`${where}: id used twice: ${id}`);
  for (const node of all) {
    if (node.closest("[hidden]")) continue;
    if (Number(node.getAttribute("tabindex")) > 0)
      found.push(`${where}: positive tabindex: ${what(node)}`);
    if (node.matches(controls) && !name(node))
      found.push(`${where}: unnamed: ${what(node)}`);
    if (node.matches("dialog, [role=dialog]") && !name(node))
      found.push(`${where}: unnamed dialog: ${what(node)}`);
    for (const attribute of ["aria-describedby", "aria-labelledby"])
      for (const id of referenced(node, attribute))
        if (!document.getElementById(id))
          found.push(`${where}: ${attribute} names nothing: ${id}`);
  }
  // Two buttons of one page that say the same do different things unheard.
  const said = [...document.body.querySelectorAll("main button")]
    .filter((node) => !node.closest("[hidden], dialog"))
    .map((node) => name(node));
  for (const twice of new Set(said.filter((s, at) => said.indexOf(s) !== at)))
    found.push(`${where}: two buttons named: ${twice}`);
  return found;
}

describe("every page and sheet", () => {
  it.each([
    ["before setup", settings()],
    ["set up", readySettings(true)],
  ])("names its controls, %s", async (_state, value) => {
    const h = await mount({ shell: true, value });
    const found: string[] = [];
    for (const page of pages) {
      await act(async () => h.c.navigate(page as Destination));
      found.push(...faults(Object.values(page).join("/")));
      for (const sheet of sheets) {
        await act(async () => h.c.overlay(sheet));
        found.push(...faults(sheet));
        await act(async () => h.c.overlay("none"));
      }
    }
    expect([...new Set(found)]).toEqual([]);
  });
});

describe("a chat's own sheet", () => {
  it("names its controls", async () => {
    const h = await mount({ shell: true, value: readySettings(true) });
    const chat = task();
    await act(async () =>
      h.f.emit("tasks", {
        status: "ready",
        computerId: chat.computerId,
        tasks: [chat],
      }),
    );
    await act(async () =>
      h.c.navigate({ area: "chatgpt", taskId: chat.taskId }),
    );
    await act(async () => h.c.overlay("task"));
    expect(document.getElementById("task-label")).not.toBeNull();
    expect(faults("task")).toEqual([]);
  });
});

describe("finding a page without sight", () => {
  it("says when nothing matches", async () => {
    const h = await mount({ shell: true });
    await act(async () => h.c.overlay("search"));
    const input = h.host.querySelector<HTMLInputElement>(
      'input[aria-label="Find a page"]',
    )!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!.call(input, "no such page");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(h.host.querySelector("dialog [role=status]")?.textContent).toBe(
      "No page matches.",
    );
  });
});
