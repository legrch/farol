import { afterEach, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { published } from "../../../../../tests/fixtures/steps";
import { working } from "../../../../../tests/renderer/home-fixture";
import { deferred, fixture } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import { unavailableConnectionStatus } from "../../../ipc/computer/status";
import { CHANGE_NOT_SAVED, KEEP_SETTINGS } from "../../computer/settings/held";
import type { RendererFacade } from "../../contract/facade";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { WindowController } from "../../window/controller";
import { Home } from "./Home";

// The three commands Home sends, pressed on the page over a scripted window.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
});

type Answer = Pick<Intent, "state" | "code">;

async function mount(patch: Partial<WindowSnapshot>) {
  const c = new WindowController(fixture().api);
  await c.start();
  const shown: WindowSnapshot = { ...c.getSnapshot(), ...patch };
  let latest = shown;
  const configure = vi.fn<RendererFacade["configure"]>(
    async (_command, id) => ({
      id,
      state: "applied",
      code: null,
    }),
  );
  const navigate = vi.fn();
  const facade = {
    getSnapshot: () => latest,
    subscribe: () => () => {},
    configure,
    navigate,
  } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(<Home snapshot={shown} facade={facade} />));
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  const button = (label: string) => {
    const found = [...host.querySelectorAll("button")].find(
      (item) => item.textContent?.trim() === label,
    );
    expect(found, label).toBeTruthy();
    return found!;
  };
  return {
    host,
    configure,
    navigate,
    button,
    /** What the window holds by the time of the click. */
    becomes: (next: Partial<WindowSnapshot>) => {
      latest = { ...shown, ...next };
    },
    answers: ({ state, code }: Answer) =>
      configure.mockImplementation(async (_command, id) => ({
        id,
        state,
        code,
      })),
    click: (label: string) => act(async () => button(label).click()),
  };
}

const held = (): Partial<WindowSnapshot> => ({
  ...working(),
  status: "current",
  runtime: "ready",
  configuration: {
    ...published(readySettings(true)),
    accessHeld: CHANGE_NOT_SAVED,
  },
});
const idle = (): Partial<WindowSnapshot> => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return {
    ...working(),
    status: "current",
    runtime: "ready",
    connectionStatus: unavailableConnectionStatus,
    connectionRuntime: "stopped",
    configuration: published(settings),
  };
};
const said = (host: HTMLElement) =>
  host.querySelector(".home-check-result")?.textContent;

it.each([
  [
    "unknown",
    null,
    "The check has no confirmed result. Review Unresolved actions.",
  ],
  ["refused", "CLAUDE_FOLDER_REQUIRED", "Choose a folder to allow access."],
  ["refused", "SETTINGS_SAVED_NOT_RESTORED", ""],
  ["refused", "SOMETHING_ELSE", "The check could not finish. Review Setup."],
  ["pending", null, "The check could not finish. Review Setup."],
] as const)(
  "says what a check that ended %s with %s came to",
  async (state, code, sentence) => {
    const h = await mount(working());
    h.answers({ state, code });
    await h.click("Check local connection");
    expect(h.configure).toHaveBeenCalledExactlyOnceWith(
      { kind: "connector.check-health" },
      "settings:connector.check-health:",
    );
    if (sentence) expect(said(h.host)).toBe(sentence);
    else
      expect(said(h.host)).not.toBe(
        "The check could not finish. Review Setup.",
      );
  },
);

it("says when a check that was applied finished", async () => {
  const h = await mount(working());
  const at = vi
    .spyOn(Date.prototype, "toLocaleTimeString")
    .mockReturnValue("12:00:00");
  await h.click("Check local connection");
  expect(said(h.host)).toBe("Connection check finished at 12:00:00.");
  at.mockRestore();
});

it("sends no check the window no longer allows", async () => {
  const h = await mount(working());
  h.becomes({ status: "stale" });
  await h.click("Check local connection");
  expect(h.configure).not.toHaveBeenCalled();
});

it.each([
  ["unknown", null, "Farol could not confirm that."],
  [
    "refused",
    "SETTINGS_NOT_SAVED",
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  ],
  [
    "refused",
    "SOMETHING_ELSE",
    "Farol did not take that. Open Setup and look at the folders.",
  ],
  [
    "refused",
    "SETTINGS_CHANGE_NOT_SAVED",
    "This change was not saved. Make it again.",
  ],
  ["applied", null, null],
] as const)(
  "says what keeping the settings came to: %s %s",
  async (state, code, sentence) => {
    const h = await mount(held());
    h.answers({ state, code });
    await h.click(KEEP_SETTINGS);
    expect(h.configure).toHaveBeenCalledExactlyOnceWith(
      { kind: "computer.keep-settings" },
      "settings:computer.keep-settings:",
    );
    const lines = [
      ...h.host.querySelectorAll('[aria-label="Access change not recorded"] p'),
    ].map((line) => line.textContent);
    if (sentence === null) expect(lines).toHaveLength(1);
    else expect(lines[1]).toBe(sentence);
  },
);

it.each([
  ["no longer held", { configuration: published(readySettings(true)) }],
  ["not allowed", { status: "stale" }],
] as const)("keeps nothing where the change is %s", async (_name, next) => {
  const h = await mount(held());
  h.becomes(next);
  await h.click(KEEP_SETTINGS);
  expect(h.configure).not.toHaveBeenCalled();
});

const review = { area: "setup", setupStep: "connection" };

it.each([
  ["applied", 0],
  ["refused", 1],
  ["unknown", 1],
] as const)(
  "after a connection that ended %s opens Setup %i times",
  async (state, opened) => {
    const h = await mount(idle());
    h.answers({ state, code: null });
    await h.click("Connect");
    expect(h.configure).toHaveBeenCalledExactlyOnceWith(
      { kind: "connector.repair" },
      "settings:connector.repair:",
    );
    expect(h.navigate).toHaveBeenCalledTimes(opened);
    if (opened) expect(h.navigate).toHaveBeenCalledWith(review);
    expect(h.button("Connect").disabled).toBe(false);
  },
);

it("holds Connect while the connection is being made", async () => {
  const h = await mount(idle());
  const waiting = deferred<Intent>();
  h.configure.mockReturnValueOnce(waiting.promise);
  await h.click("Connect");
  expect(h.button("Connect").disabled).toBe(true);
  await act(async () =>
    waiting.resolve({ id: "x", state: "applied", code: null }),
  );
  expect(h.button("Connect").disabled).toBe(false);
});

it("opens Setup instead of a connection the window no longer allows", async () => {
  const h = await mount(idle());
  h.becomes({ status: "stale" });
  await h.click("Connect");
  expect(h.configure).not.toHaveBeenCalled();
  expect(h.navigate).toHaveBeenCalledExactlyOnceWith(review);
});
