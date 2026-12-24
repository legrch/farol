import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { commandAllowed } from "../../src/ui/renderer/command-eligibility";
import { WindowController } from "../../src/ui/renderer/controller";
import { restartedLineMs } from "../../src/ui/renderer/notice";
import { Services } from "../../src/ui/renderer/services";
import { Shell } from "../../src/ui/renderer/shell";
import type { EngineState } from "../../src/pkg/ipc/runtime";
import { bootstrap, deferred, fixture, task } from "./fixture";

// Scripted renderer evidence only: main's statement of the engine is a field of
// the scripted bootstrap; no engine stops or starts.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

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
const stopped = "Farol's engine keeps stopping.";
const actions = ["Try again", "Quit Farol", "Save support file…"];

function payload(engine: EngineState) {
  const data = bootstrap();
  data.configuration.settings.setup.journey.dismissed = true;
  data.configuration.settings.general.openAtLaunch = "home";
  return { ...data, engine, taskRevision: 1, tasks: [task()] };
}

// A window that loads while main says `engine`; `become` is main saying so
// afresh and telling the window to read again.
async function window_(engine: EngineState) {
  const f = fixture();
  const ask = vi.fn(async (_action: string): Promise<unknown> => ({
    ok: true,
  }));
  Object.assign(f.api, { engine: ask });
  vi.mocked(f.api.bootstrap).mockResolvedValue(payload(engine));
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
  const become = async (next: EngineState) => {
    vi.mocked(f.api.bootstrap).mockResolvedValue(payload(next));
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
  return { f, c, host, ask, become, said, buttons, press };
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
    // Reading the same state again does not bring the line back.
    await w.become("restarted");
    expect(w.said(restarted)).toHaveLength(0);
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
});
