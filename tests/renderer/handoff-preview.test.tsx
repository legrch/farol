import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { afterEach, expect, it } from "vitest";
import { fakeHandoff, handoffTask } from "../fixtures/handoff-port";
import {
  activity,
  cleanup,
  connection,
  folders,
  handoffWindow,
  workspaceId,
} from "./handoff-window";

// Writes one static page for each state of the coding-task window, in both
// themes and both widths, to _output/handoff-preview for the owner to look at.
afterEach(cleanup);

const out = resolve("_output/handoff-preview");
const css =
  ["shell", "home", "setup"]
    .map((name) => readFileSync(`src/ui/renderer/${name}.css`, "utf8"))
    .join("\n") +
  // A sheet opened without a browser's top layer is put over the window here.
  "\ndialog[open]{position:fixed;inset:0;margin:auto;z-index:10;box-shadow:0 0 0 100vmax rgb(0 0 0/35%)}";
const themes = ["paper", "graphite"];
const widths = [1180, 700];
const escape = (text: string) =>
  text.replaceAll("&", "&amp;").replaceAll('"', "&quot;");

function page(name: string, host: HTMLElement): void {
  // What the owner sees as ticked is a property, which markup does not carry.
  for (const input of host.querySelectorAll("input"))
    input.toggleAttribute("checked", input.checked);
  for (const option of host.querySelectorAll("option"))
    option.toggleAttribute("selected", option.selected);
  const desktop = host.querySelector(".desktop")!;
  const frames = themes.flatMap((theme) =>
    widths.map((width) => {
      desktop.setAttribute("data-theme", theme);
      const frame = `<!doctype html><meta charset="utf-8"><style>${css}</style><div id="root">${host.innerHTML}</div>`;
      return `<h2>${theme}, ${width}px</h2><iframe width="${width}" height="760" srcdoc="${escape(frame)}"></iframe>`;
    }),
  );
  writeFileSync(
    resolve(out, `${name}.html`),
    `<!doctype html><meta charset="utf-8"><title>${name}</title><style>body{font:13px system-ui;background:#888}iframe{display:block;border:0;margin-bottom:24px}</style>${frames.join("")}`,
  );
}

const until = () => new Date(Date.now() + 12 * 3_600_000).toISOString();

it("writes a page for every state", async () => {
  mkdirSync(out, { recursive: true });
  const states = [
    ["1-folder-off", folders, {}],
    ["3-folder-on", folders, { allowed: { workspaceId, until: until() } }],
    [
      "4-tasks",
      activity,
      {
        tasks: [
          handoffTask(1),
          handoffTask(2, { pending: "cancel" }),
          handoffTask(3, { lifecycle: "outcome_unknown", pending: "create" }),
          handoffTask(4, { lifecycle: "needs_input", canStop: false }),
          handoffTask(5, {
            lifecycle: "interrupted",
            cancelRequested: true,
          }),
          handoffTask(6, { lifecycle: "completed" }),
          handoffTask(7, { lifecycle: "failed" }),
          // Codex reported the end while nobody looked, as after the owner's
          // own stop.
          handoffTask(8, {
            reportedLifecycle: "interrupted",
            canStop: false,
          }),
        ],
      },
    ],
    ["5-disconnect", connection, { tasks: [handoffTask(1)] }],
  ] as const;
  for (const [name, place, view] of states) {
    const { port } = fakeHandoff(structuredClone(view) as never);
    const w = await handoffWindow({ port });
    await w.go(place);
    page(name, w.host);
    await cleanup();
  }
  const { port } = fakeHandoff();
  const w = await handoffWindow({ port });
  await w.go(folders);
  await act(async () => w.switch_()!.click());
  page("2-ask", w.host);
  expect(readFileSync(resolve(out, "2-ask.html"), "utf8")).toContain(
    "For 12 hours, ChatGPT can start Codex tasks",
  );
});
