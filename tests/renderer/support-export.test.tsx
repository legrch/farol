import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Settings } from "../../apps/desktop/renderer/pages/settings/settings";
import { UnresolvedSheet } from "../../apps/desktop/renderer/command/controls/sheet";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { unresolvedActions } from "../../apps/desktop/renderer/command/controls/unresolved";
import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import { dependencyFences } from "../../apps/desktop/renderer/command/admission/fences";
import type { Intent } from "../../apps/desktop/renderer/contract/intent";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { bootstrap, deferred, fixture } from "./fixture";

// Scripted renderer/IPC evidence only: no core, save panel or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const cleanup: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const dispose of cleanup.splice(0)) await dispose();
  document.body.replaceChildren();
});

const save = "Save support file…";
const id = "settings:support.export:";
const unreadable = {
  status: "error",
  error: "SETTINGS_READ_FAILED",
} as const;
const reduced =
  "Saved report.json · 12 bytes. Farol's core was not running, so the report holds no log and no settings.";
const unknown =
  "Farol could not confirm that the support file was saved. It may already be there: look in the folder you chose before saving again.";

function saved(snapshot: unknown, withoutCore?: true) {
  return {
    ok: true,
    snapshot,
    evidence: {
      kind: "support.exported",
      fileName: "report.json",
      bytes: 12,
      sha256: "a".repeat(64),
      ...(withoutCore ? { withoutCore } : {}),
    },
  };
}

// The General page and, over the same window, the Unresolved actions sheet.
async function window_(first: object = bootstrap()) {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(first as never);
  vi.mocked(f.api.configure).mockResolvedValue(
    saved(bootstrap().configuration) as never,
  );
  const c = new WindowController(f.api);
  await c.start();
  c.navigate({ area: "settings", page: "general" });
  const hosts = [Settings, UnresolvedSheet].map((Surface) => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    cleanup.push(async () => act(async () => root.unmount()));
    function View() {
      const snapshot = useSyncExternalStore(c.subscribe, c.getSnapshot);
      return <Surface snapshot={snapshot} facade={c} />;
    }
    return { host, root, View };
  });
  for (const { root, View } of hosts)
    await act(async () =>
      root.render(
        <StrictMode>
          <View />
        </StrictMode>,
      ),
    );
  cleanup.push(async () => c.dispose());
  const [general, sheet] = hosts.map(({ host }) => ({
    text: () => host.textContent ?? "",
    button: (label = save) =>
      [...host.querySelectorAll<HTMLButtonElement>("button")].find(
        (element) => element.textContent?.trim() === label,
      )!,
  }));
  const press = async (side: NonNullable<typeof general>) =>
    act(async () => side.button().click());
  const reread = async (next: object) => {
    vi.mocked(f.api.bootstrap).mockResolvedValue(next as never);
    await act(async () => void (await c.refresh()));
  };
  return { f, c, general: general!, sheet: sheet!, press, reread };
}

type Window = Awaited<ReturnType<typeof window_>>;

async function savesFromBoth(w: Window, line: string) {
  for (const side of [w.general, w.sheet]) {
    expect(side.button().disabled).toBe(false);
    vi.mocked(w.f.api.configure).mockClear();
    await w.press(side);
    expect(w.f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "support.export",
    });
    expect(side.text()).toContain(line);
  }
}

describe("the Save support file button", () => {
  it("saves from a current window and names the file", async () => {
    const w = await window_();
    await savesFromBoth(w, "Saved report.json · 12 bytes.");
    expect(w.general.text()).not.toContain("was not running");
  });

  it("saves while the settings were never read", async () => {
    const w = await window_({ ...bootstrap(), configuration: unreadable });
    expect(w.c.getSnapshot().status).toBe("stale");
    expect(w.general.text()).toContain("Settings are unavailable.");
    vi.mocked(w.f.api.configure).mockResolvedValue(
      saved(unreadable, true) as never,
    );
    await savesFromBoth(w, reduced);
  });

  it("saves on a first run that has no engine to make the settings", async () => {
    const never = { status: "error", error: "SETTINGS_NOT_FOUND" } as const;
    const w = await window_({ ...bootstrap(), configuration: never });
    expect(w.general.text()).toContain(
      "No saved settings were found. Setup needs the Farol engine.",
    );
    vi.mocked(w.f.api.configure).mockResolvedValue(saved(never, true) as never);
    await savesFromBoth(w, reduced);
  });

  it("saves while the settings cannot be read any more", async () => {
    const w = await window_();
    await w.reread({ ...bootstrap(), configuration: unreadable });
    expect(w.c.getSnapshot().status).toBe("stale");
    vi.mocked(w.f.api.configure).mockResolvedValue(
      saved(unreadable, true) as never,
    );
    await savesFromBoth(w, reduced);
  });

  it("saves while the runtime is not ready", async () => {
    const w = await window_({ ...bootstrap(), runtimeState: "starting" });
    expect(w.c.getSnapshot().runtime).toBe("starting");
    await savesFromBoth(w, "Saved report.json · 12 bytes.");
  });

  it("saves after the core was lost", async () => {
    const w = await window_();
    vi.mocked(w.f.api.bootstrap).mockRejectedValue(new Error("core lost"));
    await act(async () => void (await w.c.refresh()));
    expect(w.c.getSnapshot().status).toBe("stale");
    vi.mocked(w.f.api.configure).mockResolvedValue(
      saved(bootstrap().configuration, true) as never,
    );
    await savesFromBoth(w, reduced);
  });

  it("waits while an export is pending", async () => {
    const w = await window_();
    const answer = deferred<never>();
    vi.mocked(w.f.api.configure).mockReturnValue(answer.promise);
    await w.press(w.general);
    expect(w.general.button().disabled).toBe(true);
    expect(w.sheet.button().disabled).toBe(true);
    // Nothing else waits for it.
    expect(w.general.button("Check for updates").disabled).toBe(false);
    expect(commandAllowed(w.c.getSnapshot(), "general.update")).toBe(true);
    expect(w.sheet.text()).toContain("No unresolved actions.");
    await act(async () =>
      answer.resolve(saved(bootstrap().configuration) as never),
    );
    expect(w.general.button().disabled).toBe(false);
  });

  it("says a closed save dialog was cancelled, and saves again", async () => {
    const w = await window_();
    vi.mocked(w.f.api.configure).mockResolvedValue({
      ok: false,
      error: "SUPPORT_EXPORT_CANCELLED",
      snapshot: bootstrap().configuration,
    } as never);
    await w.press(w.general);
    expect(w.general.text()).toContain("Cancelled.");
    expect(w.general.text()).not.toContain("could not be completed");
    expect(w.general.button().disabled).toBe(false);
    expect(w.sheet.text()).toContain("No unresolved actions.");
  });

  it.each([
    ["main could not confirm it", "SUPPORT_EXPORT_OUTCOME_UNKNOWN"],
    ["the reply was lost", null],
  ])("saves again after %s", async (_label, error) => {
    const w = await window_();
    for (const side of [w.general, w.sheet]) {
      if (error)
        vi.mocked(w.f.api.configure).mockResolvedValue({
          ok: false,
          error,
          snapshot: bootstrap().configuration,
        } as never);
      else
        vi.mocked(w.f.api.configure).mockRejectedValue(new Error("reply lost"));
      vi.mocked(w.f.api.configure).mockClear();
      await w.press(side);
      expect(w.c.getSnapshot().intents[id]?.state).toBe("unknown");
      expect(side.text()).toContain(unknown);
      expect(side.button().disabled).toBe(false);
      await w.press(side);
      expect(w.f.api.configure).toHaveBeenCalledTimes(2);
    }
    expect(w.sheet.text()).toContain("No unresolved actions.");
    expect(commandAllowed(w.c.getSnapshot(), "general.update")).toBe(true);
    expect(w.general.button("Check for updates").disabled).toBe(false);
  });

  it("says a closed save dialog was cancelled, not that it failed", async () => {
    const w = await window_();
    vi.mocked(w.f.api.configure).mockResolvedValue({
      ok: false,
      error: "SUPPORT_EXPORT_CANCELLED",
      snapshot: bootstrap().configuration,
    } as never);
    await w.press(w.general);
    expect(w.general.text()).toContain("Cancelled.");
    expect(w.general.text()).not.toContain("could not be completed");
    expect(w.general.button().disabled).toBe(false);
  });

  it("is off until the window knows its build", async () => {
    const f = fixture();
    vi.mocked(f.api.bootstrap).mockRejectedValue(new Error("no main"));
    const c = new WindowController(f.api);
    await c.start();
    expect(c.getSnapshot().buildId).toBeNull();
    expect(commandAllowed(c.getSnapshot(), "support.export")).toBe(false);
    await expect(c.configure({ kind: "support.export" }, id)).resolves.toEqual(
      expect.objectContaining({ code: "CURRENT_STATE_REQUIRED" }),
    );
    expect(f.api.configure).not.toHaveBeenCalled();
    c.dispose();
  });

  it("is off for a window main no longer matches", async () => {
    const w = await window_();
    await w.reread({ schema: 0 });
    expect(w.c.getSnapshot().status).toBe("incompatible");
    expect(w.general.button().disabled).toBe(true);
    expect(w.sheet.button().disabled).toBe(true);
  });
});

describe("an export fences nothing", () => {
  const intent = (state: Intent["state"]): Intent => ({
    id,
    state,
    code: state === "unknown" ? "SUPPORT_EXPORT_OUTCOME_UNKNOWN" : null,
  });

  it.each(["pending", "unknown"] as const)(
    "no fence and no unresolved action comes of a %s one",
    async (state) => {
      const w = await window_();
      const snapshot: WindowSnapshot = {
        ...w.c.getSnapshot(),
        intents: { [id]: intent(state) },
        activity: [
          {
            id: "row",
            at: 1,
            source: "You",
            kind: "support.export",
            target: {},
            outcome: state,
            code: null,
          } as never,
        ],
      };
      for (const target of [
        "computer",
        "chat",
        "model",
        "attachment",
        "shared",
      ] as const)
        expect(dependencyFences(snapshot, target, [intent(state)])).toEqual({
          pending: false,
          unknown: false,
        });
      expect(unresolvedActions(snapshot, [intent(state)])).toEqual([]);
    },
  );
});
