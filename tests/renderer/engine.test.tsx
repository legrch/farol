import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { restartedLineMs } from "../../apps/desktop/renderer/shell/engine";
import { Services } from "../../apps/desktop/renderer/shell/services";
import { Shell } from "../../apps/desktop/renderer/shell/shell";
import type { EngineState } from "../../apps/desktop/ipc/shell/runtime";
import { bootstrap, deferred, fixture, task } from "./fixture";

// Scripted renderer evidence only: main's statement of the engine is a field of
// the scripted bootstrap; no engine stops or starts.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

// jsdom has no modal dialogs.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
  localStorage.clear();
  vi.useRealTimers();
});

const restarting = "Farol's engine stopped. Starting it again.";
const restarted =
  "The engine runs again. Work under way then has an unknown result.";
const stopped = "Farol's engine keeps stopping. Try again, or quit Farol.";
const actions = ["Try again", "Quit Farol", "Save support file…"];

function payload(engine: EngineState, engineRestarts: number) {
  const data = bootstrap();
  data.configuration.settings.setup.journey.dismissed = true;
  data.configuration.settings.general.openAtLaunch = "home";
  return { ...data, engine, engineRestarts, taskRevision: 1, tasks: [task()] };
}

// A window that loads while main says `engine`; `become` is main saying so
// afresh and telling the window to read again.
async function window_(engine: EngineState, restarts = 0) {
  const f = fixture();
  const ask = vi.fn(async (_action: string): Promise<unknown> => ({
    ok: true,
  }));
  Object.assign(f.api, { engine: ask });
  vi.mocked(f.api.bootstrap).mockResolvedValue(payload(engine, restarts));
  const c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  let count = restarts;
  // A restart that has finished is counted.
  const become = async (next: EngineState, nextCount?: number) => {
    count = nextCount ?? count + (next === "restarted" ? 1 : 0);
    vi.mocked(f.api.bootstrap).mockResolvedValue(payload(next, count));
    await act(async () => {
      await c.refresh();
    });
  };
  const said = (text: string) =>
    [...host.querySelectorAll('[role="status"],[role="alert"]')].filter(
      (node) => node.textContent?.startsWith(text),
    );
  const buttons = (label: string) =>
    [...host.querySelectorAll("button")].filter(
      (node) => node.textContent === label,
    );
  const press = async (label: string) =>
    act(async () => buttons(label)[0]!.click());
  // All that the message of a stopped engine holds.
  const message = () => said(stopped)[0]!.parentElement!.textContent;
  return { f, c, host, ask, become, said, buttons, press, message };
}

const changes = (c: WindowController) =>
  commandAllowed(c.getSnapshot(), "general.update");

describe("what the window shows of the engine", () => {
  it("shows nothing while it runs", async () => {
    const w = await window_("running");
    expect(w.said(restarting)).toHaveLength(0);
    expect(w.said(restarted)).toHaveLength(0);
    expect(w.said(stopped)).toHaveLength(0);
    for (const label of actions) expect(w.buttons(label)).toHaveLength(0);
    expect(changes(w.c)).toBe(true);
  });

  it("shows one line while it starts again, with changes off", async () => {
    const w = await window_("running");
    await w.become("restarting");
    expect(w.said(restarting)).toHaveLength(1);
    expect(w.host.textContent).not.toContain("State is stale");
    for (const label of [...actions, "Refresh state"])
      expect(w.buttons(label)).toHaveLength(0);
    // Settings and tasks stay what they were; only changing them is off.
    expect(w.c.getSnapshot().configuration?.status).toBe("ready");
    expect(w.c.getSnapshot().tasks.tasks).toHaveLength(1);
    expect(changes(w.c)).toBe(false);
  });

  it("says that it runs again, and stops saying it by itself", async () => {
    const w = await window_("restarting");
    vi.useFakeTimers();
    await w.become("restarted");
    expect(w.said(restarted)).toHaveLength(1);
    expect(w.said(restarting)).toHaveLength(0);
    expect(changes(w.c)).toBe(true);
    await act(async () => vi.advanceTimersByTime(restartedLineMs - 1));
    expect(w.said(restarted)).toHaveLength(1);
    await act(async () => vi.advanceTimersByTime(1));
    expect(w.said(restarted)).toHaveLength(0);
    // Reading the same restart again does not bring the line back.
    await w.become("restarted", 1);
    expect(w.said(restarted)).toHaveLength(0);
  });

  it("says nothing of a restart that was over when the window opened", async () => {
    const w = await window_("restarted", 1);
    expect(w.said(restarted)).toHaveLength(0);
    await w.become("restarting");
    await w.become("restarted");
    expect(w.said(restarted)).toHaveLength(1);
  });

  it("says a second restart whose start it never read", async () => {
    const w = await window_("running");
    vi.useFakeTimers();
    await w.become("restarted");
    await act(async () => vi.advanceTimersByTime(restartedLineMs));
    await w.become("restarted");
    expect(w.said(restarted)).toHaveLength(1);
  });

  it("says a restart first read when the engine already runs again", async () => {
    const w = await window_("running");
    vi.useFakeTimers();
    await w.become("restarting");
    await w.become("running", 1);
    expect(w.said(restarted)).toHaveLength(1);
    await act(async () => vi.advanceTimersByTime(restartedLineMs));
    await w.become("running", 1);
    expect(w.said(restarted)).toHaveLength(0);
  });

  it("closes an open sheet as the engine stops, also while an update is applied", async () => {
    const w = await window_("running");
    const behind = () => w.host.querySelector("main")!.hasAttribute("inert");
    await act(async () => w.c.overlay("update-recovery"));
    await act(async () =>
      w.f.emit("update", { phase: "applying", version: "0.1.9" }),
    );
    expect(behind()).toBe(true);
    await w.become("stopped");
    expect(w.c.getSnapshot().overlay).toBe("none");
    expect(w.host.querySelector("dialog")).toBeNull();
    expect(behind()).toBe(false);
  });

  it.each<[string, (c: WindowController) => void]>([
    ["dismissed", (c) => c.dismissOverlay()],
    ["set aside", (c) => c.overlay("none")],
  ])(
    "lets a sheet over a stopped engine be %s while an update is applied",
    async (_label, close) => {
      const w = await window_("running");
      await w.become("stopped");
      await act(async () => w.c.overlay("update-recovery"));
      await act(async () =>
        w.f.emit("update", { phase: "applying", version: "0.1.9" }),
      );
      expect(
        w.host.querySelector('dialog button[aria-label="Close"]'),
      ).not.toBeNull();
      await act(async () => close(w.c));
      expect(w.c.getSnapshot().overlay).toBe("none");
    },
  );

  it.each([
    ["fails", () => Promise.reject(new Error("gone"))],
    ["cannot be understood", () => Promise.resolve({})],
  ])(
    "offers Refresh state when the read after a restart began %s",
    async (_label, read) => {
      const w = await window_("running");
      await w.become("restarting");
      vi.mocked(w.f.api.bootstrap).mockImplementationOnce(read);
      await act(async () => {
        await w.c.refresh();
      });
      expect(w.buttons("Refresh state")).toHaveLength(1);
      // A read that is good again takes the notice away.
      await w.become("restarting");
      expect(w.buttons("Refresh state")).toHaveLength(0);
    },
  );

  it("shows the result of a support file asked from its message, and of no other", async () => {
    const w = await window_("running");
    vi.mocked(w.f.api.configure).mockResolvedValue({
      ok: false,
      error: "SUPPORT_EXPORT_CANCELLED",
      snapshot: bootstrap().configuration,
    });
    await act(async () => {
      await w.c.configure(
        { kind: "support.export" },
        "settings:support.export:",
      );
    });
    await w.become("stopped");
    expect(w.message()).not.toContain("Cancelled.");
    await w.press("Save support file…");
    expect(w.message()).toContain("Cancelled.");
    await w.become("restarting");
    await w.become("stopped");
    expect(w.message()).not.toContain("Cancelled.");
  });

  it("offers each action of one that keeps stopping once", async () => {
    const w = await window_("stopped");
    expect(w.said(stopped)).toHaveLength(1);
    expect(w.said(stopped)[0]!.getAttribute("role")).toBe("alert");
    for (const label of [...actions]) {
      expect(w.buttons(label)).toHaveLength(1);
      // A native button is reached and pressed from the keyboard.
      expect(w.buttons(label)[0]!.disabled).toBe(false);
    }
    expect(w.buttons("Refresh state")).toHaveLength(0);
    expect(changes(w.c)).toBe(false);
  });

  it.each([
    ["Try again", "retry"],
    ["Quit Farol", "quit"],
  ])("asks once for %s however often it is pressed", async (label, action) => {
    const w = await window_("stopped");
    const answer = deferred<unknown>();
    w.ask.mockReturnValueOnce(answer.promise);
    await w.press(label);
    await w.press(label);
    expect(w.ask.mock.calls).toEqual([[action]]);
    await act(async () => answer.resolve({ ok: true }));
  });

  it("saves one support file while the save is under way", async () => {
    const w = await window_("stopped");
    const answer = deferred<unknown>();
    vi.mocked(w.f.api.configure).mockReturnValueOnce(answer.promise);
    await w.press("Save support file…");
    await w.press("Save support file…");
    expect(vi.mocked(w.f.api.configure).mock.calls).toEqual([
      [{ kind: "support.export" }],
    ]);
    await act(async () =>
      answer.resolve({ ok: false, error: "SUPPORT_EXPORT_CANCELLED" }),
    );
    expect(w.ask).not.toHaveBeenCalled();
  });

  it("hides the ChatGPT page behind the message, not behind the line", async () => {
    const w = await window_("running");
    await act(async () => w.c.navigate({ area: "chatgpt" }));
    const hidden = () => vi.mocked(w.f.api.layout).mock.lastCall![2];
    await w.become("restarting");
    expect(hidden()).toBe(false);
    expect(w.said(restarting)).toHaveLength(1);
    await w.become("stopped");
    expect(hidden()).toBe(true);
    await w.become("restarting");
    expect(hidden()).toBe(false);
  });

  it("takes the page from over the message while an update is applied", async () => {
    const w = await window_("running");
    await act(async () => w.c.navigate({ area: "chatgpt" }));
    await act(async () =>
      w.f.emit("update", { phase: "applying", version: "0.1.9" }),
    );
    await w.become("stopped");
    expect(vi.mocked(w.f.api.layout).mock.lastCall![2]).toBe(true);
  });

  it("is reached from the keyboard in order and takes no focus", async () => {
    const w = await window_("running");
    await act(async () =>
      w.c.navigate({ area: "settings", page: "shortcuts" }),
    );
    const typing = w.host.querySelector("select")!;
    typing.focus();
    await w.become("stopped");
    expect(document.activeElement).toBe(typing);
    // First in the page, in the order they are offered, none of them out of
    // the tab order or focused by itself.
    const inPage = [...w.host.querySelectorAll("main button")].slice(0, 3);
    expect(inPage.map((button) => button.textContent)).toEqual(actions);
    for (const button of inPage) {
      expect(button.getAttribute("tabindex")).toBeNull();
      expect(button.hasAttribute("autofocus")).toBe(false);
    }
  });

  it("announces the message once, whatever is read or asked afterwards", async () => {
    const w = await window_("stopped");
    const alert = w.said(stopped)[0]!;
    const announced = alert.textContent;
    vi.mocked(w.f.api.configure).mockResolvedValue({
      ok: false,
      error: "SUPPORT_EXPORT_CANCELLED",
      snapshot: bootstrap().configuration,
    });
    await w.press("Save support file…");
    await w.become("stopped");
    await act(async () => w.c.navigate({ area: "activity" }));
    expect(w.said(stopped)).toEqual([alert]);
    expect(alert.getAttribute("role")).toBe("alert");
    expect(alert.textContent).toBe(announced);
    expect(announced).toBe(stopped);
  });
});
