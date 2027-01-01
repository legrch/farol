import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { General } from "./general";
import type { Actions, PageProps } from "../../command/dispatch/actions";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const hosts: { unmount(): void; host: HTMLElement }[] = [];
afterEach(() => {
  for (const m of hosts.splice(0)) {
    act(() => m.unmount());
    m.host.remove();
  }
});
type Settings = PageProps["settings"];
const codex = (handoff: object | null, unavailable: string | null = null) =>
  ({
    nativeHosts: {
      codex:
        handoff === null
          ? null
          : { version: "0.177.4", taskSource: { evidence: { handoff } } },
    },
    setup: { hosts: { unavailable } },
  }) as unknown as Settings;
const base = () => ({
  updateState: null,
  intents: {} as Record<string, unknown>,
  installedVersion: { version: "1.2.3", buildVersion: "45" },
});
function setup(
  over: Record<string, unknown> = {},
  settings: Settings = codex(null),
) {
  const snapshot = { ...base(), ...over };
  const facade = {
    navigate: vi.fn(),
    update: vi.fn(),
  };
  const run = vi.fn(async () => null);
  const actions = { allowed: () => true, run } as unknown as Actions;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() =>
    root.render(
      createElement(General, {
        snapshot,
        facade,
        actions,
        settings,
      } as unknown as PageProps),
    ),
  );
  hosts.push({ unmount: () => root.unmount(), host });
  return { host, facade, run };
}
const button = (host: HTMLElement, text: string) =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === text)!;

describe("General", () => {
  it("shows setup status, version and support copy", () => {
    const { host } = setup();
    expect(host.querySelector("h2")?.textContent).toBe("General");
    expect(host.querySelector(".settings-setup-status h3")?.textContent).toBe(
      "Finish setting up Farol",
    );
    expect(host.querySelector(".settings-version span")?.textContent).toBe(
      "Version",
    );
    expect(host.textContent).toContain("1.2.3 · 45");
    expect(host.textContent).not.toMatch(/updates?/iu);
    expect(host.textContent).toContain("Save a support file");
    expect(
      host.querySelector('section[aria-label="Something wrong?"]'),
    ).not.toBeNull();
  });
  it.each([
    ["idle", "Farol checks for updates every day.", "Check for Updates", false],
    ["checking", "Checking for updates…", "Check for Updates", true],
    ["current", "Farol is up to date.", "Check for Updates", false],
    [
      "failed",
      "Farol couldn't check for updates. It will try again later.",
      "Check for Updates",
      false,
    ],
    [
      "ready",
      "Farol 2.0.0 is ready. It will install when you quit.",
      "Restart and Update",
      false,
    ],
    [
      "blocked",
      "Farol can't update from this folder. Move it to Applications and open it there.",
      null,
      false,
    ],
  ] as const)(
    "shows the %s launcher status",
    (state, message, label, disabled) => {
      const { host, facade } = setup({
        updateState: { state, version: state === "ready" ? "2.0.0" : "" },
      });
      expect(host.textContent).toContain("1.2.3 · 45");
      const row = host.querySelector(".settings-update")!;
      expect(row.querySelector('[role="status"]')?.textContent).toBe(message);
      const buttons = row.querySelectorAll("button");
      expect(buttons).toHaveLength(label ? 1 : 0);
      if (!label) return;
      const action = buttons[0]!;
      expect(action.textContent).toBe(label);
      expect(action.disabled).toBe(disabled);
      if (!disabled) {
        action.focus();
        expect(document.activeElement).toBe(action);
        expect(action.tabIndex).toBe(0);
      }
      act(() => action.click());
      if (disabled) expect(facade.update).not.toHaveBeenCalled();
      else
        expect(facade.update).toHaveBeenCalledExactlyOnceWith(
          state === "ready" ? "restart" : "check",
        );
    },
  );

  it("keeps the staged update disabled during Quit", () => {
    const { host } = setup({
      updateState: { state: "ready", version: "2.0.0" },
      restarting: true,
    });
    expect(button(host, "Restart and Update").disabled).toBe(true);
  });

  const notice = (settings: Settings) =>
    setup({}, settings).host.querySelector(
      'section[aria-label="Codex"] [role="status"]',
    )?.textContent ?? null;

  it.each([
    "CODEX_HOST_HANDOFF_UNAVAILABLE",
    "CODEX_HOST_SCHEMA_UNSAFE",
    "CODEX_HOST_SCHEMA_INVALID",
  ])("names a Codex version whose schema is refused with %s", (code) => {
    expect(notice(codex({ status: "unavailable", code }))).toBe(
      "This Codex version (0.177.4) is not supported yet.",
    );
  });

  it("says what the host step says when there is no schema refusal", () => {
    const sentence = "This Codex version is not supported yet.";
    expect(notice(codex(null, sentence))).toBe(sentence);
    expect(notice(codex({ status: "supported" }, sentence))).toBe(sentence);
  });

  it("says nothing of a supported Codex, nor of a check that did not finish", () => {
    for (const settings of [
      codex(null),
      codex({ status: "supported" }),
      codex({
        status: "unavailable",
        code: "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
      }),
    ])
      expect(notice(settings)).toBeNull();
  });

  it("falls back to Unavailable without an installed version", () => {
    const { host } = setup({ installedVersion: null });
    expect(host.textContent).toContain("Unavailable");
  });
  it("opens Setup through the facade", () => {
    const { host, facade } = setup();
    act(() => button(host, "Open Setup").click());
    expect(facade.navigate).toHaveBeenCalledWith({
      area: "setup",
      setupStep: "overview",
    });
  });
});
