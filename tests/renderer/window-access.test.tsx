import { StrictMode, act, useState } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Overlay } from "../../apps/desktop/renderer/overlay";
import { ConnectionTestButton } from "../../apps/desktop/renderer/computer/check/probe";
import type { InstalledUpdateView } from "../../src/modules/release/contract/installed";
import { mount, readySettings } from "./setup-fixture";
import { bootstrap, settings } from "./fixture";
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
const described = (node: Element) =>
  (node.getAttribute("aria-describedby") ?? "")
    .split(" ")
    .map((id) => (id ? document.getElementById(id)?.textContent : ""))
    .join(" ")
    .trim();
async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function render(node: React.ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(<StrictMode>{node}</StrictMode>));
  cleanups.push(async () => {
    await act(async () => root.unmount());
  });
  return host;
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

  it("stays on a dismissed version tooltip after Escape", async () => {
    const h = await mount({ shell: true });
    const version = h.host.querySelector<HTMLButtonElement>(".rail-version")!;
    version.focus();
    await act(async () => {
      version.dispatchEvent(
        new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
      );
    });
    expect(document.activeElement).toBe(version);
    expect(version.getAttribute("data-dismissed")).toBe("true");
  });

  it("leaves the focus on the sidebar button on the Activity page", async () => {
    const h = await mount({ shell: true });
    await act(async () => h.c.navigate({ area: "activity" }));
    const toggle = h.host.querySelector<HTMLButtonElement>(
      '[aria-controls="main-sidebar"]',
    )!;
    await press(toggle);
    expect(document.activeElement).toBe(toggle);
  });

  it("goes to the title of the Setup step it moved to", async () => {
    const h = await mount({ shell: true, value: readySettings(true) });
    await press(named(h.host, "Workspaces"));
    const title = () => h.host.querySelector(".setup-wizard-intro h1");
    expect(document.activeElement).toBe(title());
    await press(
      h.host.querySelector<HTMLElement>(".setup-wizard-footer .subtle")!,
    );
    expect(document.activeElement).toBe(title());
  });

  it("returns from a sheet opened by a sheet to what opened the first", async () => {
    function Sheets() {
      const [sheet, setSheet] = useState(0);
      return (
        <>
          <button onClick={() => setSheet(1)}>Open</button>
          {sheet === 1 && (
            <Overlay title="First" onClose={() => setSheet(0)}>
              <button onClick={() => setSheet(2)}>More</button>
            </Overlay>
          )}
          {sheet === 2 && (
            <Overlay title="Second" onClose={() => setSheet(0)}>
              <p>Second sheet</p>
            </Overlay>
          )}
        </>
      );
    }
    const host = await render(<Sheets />);
    const open = named(host, "Open");
    await press(open);
    await press(named(host, "More"));
    await press(named(host, "Close"));
    expect(document.activeElement).toBe(open);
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
      offer: "shown.ready",
      version: "1.0",
      deferred: false,
      blockedBy: null,
    });
    await settle();
    expect(document.activeElement).toBe(named(h.host, "Remind Me Later"));
  });
});

describe("what is said without sight", () => {
  it("names the state of each step on the Setup overview", async () => {
    const h = await mount({ value: readySettings() });
    const step = named(h.host, "Workspaces");
    const state = step.querySelector(".setup-overview-state")!.textContent!;
    expect(state).not.toBe("");
    expect(described(step)).toContain(state);
  });

  it("says why Continue is dimmed", async () => {
    const h = await mount({ step: "signin" });
    const next = named(h.host, "Continue");
    expect(next.disabled).toBe(true);
    const cause = h.host.querySelector(".setup-gate-status p")!.textContent!;
    expect(described(next)).toBe(cause);
  });

  it("ties a wrong tunnel ID to its field and to Connect", async () => {
    const h = await mount({ step: "connection", value: settings() });
    const [tunnel, key] = [
      ...h.host.querySelectorAll<HTMLInputElement>(
        ".connection-credentials input",
      ),
    ];
    await type(tunnel!, "bad id");
    const message =
      "Copy the complete tunnel ID from OpenAI Tunnels, without spaces.";
    expect(tunnel!.getAttribute("aria-invalid")).toBe("true");
    expect(described(tunnel!)).toBe(message);
    expect(key!.getAttribute("aria-invalid")).toBeNull();
    expect(described(named(h.host, "Connect"))).toBe(message);
  });

  it("ties a wrong app name to its field", async () => {
    const h = await mount({ step: "attachment", value: readySettings() });
    const name = h.host.querySelector<HTMLInputElement>(
      '[aria-label="ChatGPT app name"]',
    )!;
    await type(name, "!!");
    expect(name.getAttribute("aria-invalid")).toBe("true");
    expect(described(name)).toContain("Enter 1–64 letters");
  });

  it("says why no workspace can be added", async () => {
    const h = await mount({ step: "folders", value: settings() });
    await h.renderSetup({ ...h.c.getSnapshot(), status: "stale" }, h.c);
    const add = named(h.host, "+ Add workspace");
    expect(add.disabled).toBe(true);
    expect(described(add)).toBe(
      "Farol could not read the current status. Refresh it before continuing.",
    );
  });

  it("announces the downloaded notice after the available one", async () => {
    const h = await mount({ shell: true });
    await act(async () => h.c.navigate({ area: "home" }));
    const view = (update: InstalledUpdateView) =>
      act(async () => h.f.emit("update", update));
    const found = { key: "version:1.0", seen: false, blockedBy: null };
    const notice = () => h.host.querySelector(".update-notice");
    await view({
      phase: "available",
      offer: "shown.available",
      version: "1.0",
      deferred: false,
      notice: found,
    });
    expect(notice()?.getAttribute("role")).toBe("status");
    await view({ phase: "downloading" });
    expect(notice()).toBeNull();
    await view({
      phase: "ready",
      version: "1.0",
      deferred: false,
      blockedBy: null,
      notice: found,
    });
    expect(notice()?.textContent).toContain("is downloaded");
    expect(notice()?.getAttribute("role")).toBe("status");
  });

  it("marks no field while a correct key is being saved", async () => {
    const h = await mount({ step: "connection", value: settings() });
    const [tunnel, key] = [
      ...h.host.querySelectorAll<HTMLInputElement>(
        ".connection-credentials input",
      ),
    ];
    await type(tunnel!, "synthetic-tunnel");
    await type(key!, "synthetic-runtime-key-value");
    h.reply(() => new Promise(() => {}));
    await press(named(h.host, "Connect"));
    expect(named(h.host, "Connecting…").disabled).toBe(true);
    expect(key!.getAttribute("aria-invalid")).toBeNull();
    expect(tunnel!.getAttribute("aria-invalid")).toBeNull();
    expect(h.host.textContent).not.toContain("Paste the key shown");
    expect(described(named(h.host, "Connecting…"))).toBe("");
  });

  const stale =
    "Farol could not read the current status. Refresh it before continuing.";
  const disconnected = () => {
    const value = readySettings();
    value.connectors.secureMcp.runtime = null;
    return value;
  };
  const stopEngine = async (h: Awaited<ReturnType<typeof mount>>) => {
    vi.mocked(h.f.api.bootstrap).mockResolvedValue({
      ...bootstrap(),
      configuration: h.configuration(),
      engine: "restarting",
      engineRestarts: 0,
    });
    await act(async () => {
      await h.c.refresh();
    });
  };
  // Every id a description names is on the page.
  const rendered = (node: Element) =>
    (node.getAttribute("aria-describedby") ?? "")
      .split(" ")
      .filter(Boolean)
      .every((id) => document.getElementById(id) !== null);

  it("describes a dimmed Connect by what holds it", async () => {
    const h = await mount({ step: "connection", value: disconnected() });
    await h.renderSetup({ ...h.c.getSnapshot(), status: "stale" }, h.c);
    const connect = named(h.host, "Connect");
    expect(connect.disabled).toBe(true);
    expect(described(connect)).toBe(stale);
    expect(h.host.textContent).toContain(stale);
  });

  it("describes a dimmed Connect and Continue by the stopped engine", async () => {
    const h = await mount({
      step: "connection",
      value: disconnected(),
      shell: true,
    });
    await stopEngine(h);
    for (const label of ["Connect", "Continue"]) {
      const button = named(h.host, label);
      expect(button.disabled).toBe(true);
      expect(rendered(button)).toBe(true);
      expect(described(button)).toBe(
        "Farol's engine stopped. Starting it again.",
      );
    }
  });

  it("describes a dimmed Continue when no settings were read", async () => {
    const h = await mount({ step: "signin" });
    await h.remount({ ...h.c.getSnapshot(), configuration: null }, h.c);
    const next = named(h.host, "Continue");
    expect(next.disabled).toBe(true);
    expect(described(next)).toContain("Settings are unavailable.");
  });

  it("says in the sidebar what its dots show", async () => {
    const h = await mount({ shell: true });
    const connection = h.host.querySelector(".rail-connection")!;
    expect(connection.getAttribute("aria-label")).not.toBe("");
    expect(connection.getAttribute("title")).toBe(
      connection.getAttribute("aria-label"),
    );
    const update = (seen: boolean) =>
      act(async () =>
        h.f.emit("update", {
          phase: "available",
          version: "1.0",
          deferred: false,
          notice: { key: "version:1.0", seen, blockedBy: null },
        }),
      );
    await update(false);
    const button = h.host.querySelector(".rail .update-action")!;
    expect(button.getAttribute("aria-label")).toBe(
      "Update available, not seen yet",
    );
    expect(button.getAttribute("title")).toMatch(/, not seen yet$/u);
    await update(true);
    expect(button.getAttribute("aria-label")).toBe("Update available");
    expect(button.getAttribute("title")).not.toContain("seen");
  });

  it("says why Ping is dimmed when the window can tell", async () => {
    const h = await mount({ value: readySettings(true) });
    const ready = h.c.getSnapshot();
    const own = {
      id: "settings:connector.test-connection:",
      state: "pending" as const,
      code: null,
    };
    const ping = async (snapshot: typeof ready) => {
      const facade = { getSnapshot: () => snapshot } as unknown as typeof h.c;
      const host = await render(<ConnectionTestButton facade={facade} />);
      return host.querySelector("button")!;
    };
    const usual = "Check that ChatGPT can reach this Mac, in a temporary chat";
    const starting = await ping({ ...ready, runtime: "starting" });
    expect(starting.disabled).toBe(true);
    expect(starting.title).toBe("Farol is still starting.");
    const untold = await ping({
      ...ready,
      intents: { ...ready.intents, [own.id]: own },
    });
    expect(untold.disabled).toBe(true);
    expect(untold.title).toBe(usual);
  });

  it("alerts to a failed Setup step only while the owner is on it", async () => {
    const h = await mount({ step: "connection", value: readySettings() });
    const gate = () => h.host.querySelector(".setup-gate-status")!;
    expect(gate().getAttribute("role")).toBe("status");
    h.reply(async () => ({
      ok: false,
      error: "CONNECTOR_RUNTIME_UNREACHABLE",
      snapshot: h.configuration(),
    }));
    await act(async () => {
      await h.c.configure(
        { kind: "connector.check-health" },
        "settings:connector.check-health:",
      );
    });
    expect(gate().getAttribute("data-result-state")).toBe("refused");
    expect(gate().getAttribute("role")).toBe("alert");
    await h.navigate("folders");
    await h.navigate("connection");
    expect(gate().getAttribute("data-result-state")).toBe("refused");
    expect(gate().getAttribute("role")).toBe("status");
    // Nothing that does not hold this step announces the old refusal again.
    const unrelated = [
      "connection-test:run:44444444-4444-4444-8444-444444444444",
      "settings:support.export:",
      "settings:model.rollback:",
    ];
    await act(async () =>
      (h.c as unknown as { patch(value: object): void }).patch({
        intents: {
          ...h.c.getSnapshot().intents,
          ...Object.fromEntries(
            unrelated.map((id) => [id, { id, state: "unknown", code: null }]),
          ),
          "settings:connector.start:": {
            id: "settings:connector.start:",
            state: "unknown",
            code: null,
            savedValueRead: true,
          },
        },
      }),
    );
    expect(gate().getAttribute("data-result-state")).toBe("refused");
    expect(gate().getAttribute("role")).toBe("status");
  });

  it("announces an update notice once", async () => {
    const h = await mount({ shell: true });
    await act(async () => h.c.navigate({ area: "home" }));
    await act(async () =>
      h.f.emit("update", {
        phase: "available",
        version: "1.0",
        deferred: false,
        notice: { key: "version:1.0", seen: false, blockedBy: null },
      }),
    );
    const notice = () => h.host.querySelector(".update-notice");
    expect(notice()?.getAttribute("role")).toBe("status");
    await act(async () => h.c.overlay("search"));
    expect(notice()).toBeNull();
    await act(async () => h.c.overlay("none"));
    expect(notice()).not.toBeNull();
    expect(notice()?.getAttribute("role")).toBeNull();
    vi.restoreAllMocks();
  });
});
