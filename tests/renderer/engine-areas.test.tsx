import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { stopRowCause } from "../../apps/desktop/renderer/actions";
import { actionFeedback } from "../../apps/desktop/renderer/intents";
import { runHandoffCommand } from "../../apps/desktop/window/handoff";
import { fakeHandoff, handoffTask } from "../fixtures/handoff-port";
import { WindowController } from "../../src/ui/renderer/controller";
import { Services } from "../../src/ui/renderer/services";
import { Shell } from "../../src/ui/renderer/shell";
import type { EngineState } from "../../src/pkg/ipc/runtime";
import { bootstrap, fixture, task } from "./fixture";
import { readySettings, workspaceId } from "./setup-fixture";

// Every area of the window over a scripted bootstrap that says the engine is
// down: what it says, and what it still offers to press.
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
});

const places = [
  { area: "home" },
  { area: "chatgpt" },
  { area: "chatgpt", taskId: "task-1" },
  { area: "activity" },
  { area: "setup", setupStep: "overview" },
  { area: "setup", setupStep: "signin" },
  { area: "setup", setupStep: "folders" },
  { area: "setup", setupStep: "connection" },
  { area: "setup", setupStep: "attachment" },
  { area: "settings", page: "general" },
  { area: "settings", page: "appearance" },
  { area: "settings", page: "shortcuts" },
] as const;
// The sheets that can be left open when the engine goes, and where.
const sheets = [
  ["activity", "update"],
  ["activity", "update-recovery"],
  ["activity", "unresolved-actions"],
  ["activity", "search"],
  ["activity", "connection-tests"],
  ["activity", "deep-test"],
  ["chatgpt", "task"],
] as const;

// Words of a window that judges a connection or a check, or that asks for one.
const untrue =
  /[Rr]efresh|[Oo]bserve |press Disconnect|Not connected yet|Connection available|Checking|needs attention ·|connection needs|could not be opened|has not been confirmed|has not passed|could not read|Settings are unavailable|Finish setup|Continue setup|Start setup|Enter your tunnel|Sign in to your|steps ready|connection checks are shown/u;
// Actions that need the engine.
const needsEngine =
  /^(Refresh|Observe|Record result|Ping|Test in ChatGPT|Check |Re-check|Connect$|Save and connect|Disconnect|\+ Add workspace|Remove |Sign in |Open ChatGPT|Open OpenAI|Read the setup guide|Start setup|Continue setup|Review test results|View chat|Prepare|Save shortcuts|Restore|Chat options|More checks|Full check|Previous (?!step$)|Save app name|Stop$|Allow$|Turn coding tasks off)/u;

async function window_(dismissed: boolean) {
  const f = fixture();
  const value = readySettings(dismissed);
  value.setup.journey.dismissed = dismissed;
  value.general.openAtLaunch = "home";
  // From the loss on: a check and a folder edit that were never answered.
  const lost = structuredClone(value);
  lost.setup.connect.outcomeUnknown = true;
  lost.computer.pendingEdit = {
    operationId: "11111111-1111-4111-8111-111111111111",
    workspaceId: lost.computer.workspaces[0]!.workspaceId,
    relativePath: "file.txt",
    computerGeneration: 1,
    submittedAt: "2026-10-02T20:00:00.000Z",
  };
  const payload = (engine: EngineState) => ({
    ...bootstrap(),
    engine,
    engineRestarts: 0,
    configuration: {
      status: "ready" as const,
      settings: engine === "running" ? value : lost,
    },
    taskRevision: 1,
    tasks: [
      {
        ...task(),
        lifecycle: "failed",
        agent: {
          phase: "failed",
          workspaceId: "approved",
          parentDelivery: "not_applicable",
          workspaceEnforcement: "verified",
          resultAvailable: false,
        },
      },
    ],
  });
  vi.mocked(f.api.bootstrap).mockResolvedValue(payload("running"));
  // Coding tasks as they would show once served: allowed, and one at work.
  const { port } = fakeHandoff({
    allowed: {
      workspaceId,
      until: new Date(Date.now() + 3_600_000).toISOString(),
    },
    tasks: [handoffTask(1)],
  });
  const handoff = (command: unknown) =>
    runHandoffCommand(
      () => port,
      () => true,
      command,
    );
  const c = new WindowController({ ...f.api, handoff });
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
  const go = async (place: (typeof places)[number]) =>
    act(async () => c.navigate(place));
  const become = async (engine: EngineState) => {
    // A Disconnect whose answer is lost, asked before the engine went.
    await go({ area: "setup", setupStep: "connection" });
    vi.mocked(f.api.configure).mockRejectedValueOnce(new Error("lost"));
    await act(async () =>
      [...host.querySelectorAll("button")]
        .find((button) => button.textContent === "Disconnect")!
        .click(),
    );
    expect(f.api.configure).toHaveBeenCalledWith({ kind: "connector.stop" });
    vi.mocked(f.api.bootstrap).mockResolvedValue(payload(engine));
    await act(async () => {
      await c.refresh();
    });
    // What else can be left over: a result of an edit still to be recorded,
    // and an update preference nobody confirmed.
    await act(async () => {
      (c as unknown as { patch(value: object): void }).patch({
        workspaceEditDelivery: "22222222-2222-4222-8222-222222222222",
      });
      f.emit("update", {
        phase: "idle",
        checkedAt: null,
        automaticUpdatePreference: {
          status: "unknown",
          enabled: false,
          code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
        },
      });
    });
  };
  return { f, c, host, become, go };
}

/** The words shown below `scope`, one line for each text. */
function words(scope: Element): string {
  const found: string[] = [];
  const walk = (node: Node) => {
    if (node instanceof HTMLElement && node.hidden) return;
    if (node.nodeType === 3 && node.textContent?.trim())
      found.push(node.textContent.trim());
    node.childNodes.forEach(walk);
  };
  walk(scope);
  return found.join("\n");
}
/** The names of the buttons below `scope` that can be pressed. */
const offered = (scope: Element) =>
  [...scope.querySelectorAll("button")]
    .filter((button) => !button.disabled && !button.closest("[hidden]"))
    .map(
      (button) =>
        button.getAttribute("aria-label") ?? button.textContent?.trim() ?? "",
    );

describe.each(["restarting", "stopped"] as const)(
  "every area while the engine is %s",
  (engine) => {
    it.each([true, false])(
      "says nothing it cannot know and offers nothing that cannot work, setup finished: %s",
      async (dismissed) => {
        const w = await window_(dismissed);
        await w.become(engine);
        const wrong: string[] = [];
        const look = (name: string, scope: Element) => {
          const said = untrue.exec(words(scope));
          if (said) wrong.push(`${name} says ${said[0]}`);
          for (const action of offered(scope))
            if (needsEngine.test(action))
              wrong.push(`${name} offers ${action}`);
        };
        for (const place of places) {
          await w.go(place);
          const name = Object.values(place).join(" ");
          look(name, w.host.querySelector("main")!);
          look(`${name}, toolbar`, w.host.querySelector("header")!);
        }
        look("rail", w.host.querySelector("nav")!);
        for (const [area, sheet] of sheets) {
          await w.go(
            area === "chatgpt" ? { area, taskId: "task-1" } : { area },
          );
          await act(async () => w.c.overlay(sheet));
          look(sheet, w.host.querySelector("dialog")!);
          await act(async () => w.c.overlay("none"));
        }
        expect(wrong).toEqual([]);
      },
    );

    it("says that nothing is connected and keeps what was last read", async () => {
      const w = await window_(true);
      const indicator = () => w.host.querySelector(".rail-connection")!;
      expect(indicator().textContent).toBe("Connected");
      await w.become(engine);
      expect(indicator().textContent).toBe("Not connected");
      expect(indicator().getAttribute("data-checking")).toBe("false");
      await w.go({ area: "home" });
      expect(words(w.host.querySelector("main")!)).toContain("Task 1");
      await w.go({ area: "setup", setupStep: "folders" });
      expect(words(w.host.querySelector("main")!)).toContain(
        "/approved/project",
      );
    });
  },
);

describe("a support file that was refused", () => {
  it("says only that it was not saved", () => {
    expect(
      actionFeedback({
        id: "settings:support.export:",
        state: "refused",
        code: "SUPPORT_EXPORT_FAILED",
      }),
    ).toBe(
      "The support file was not saved. Try again, or choose another folder.",
    );
  });
});

describe("a support report too large to save", () => {
  it("is not offered another try or folder", () => {
    expect(
      actionFeedback({
        id: "settings:support.export:",
        state: "refused",
        code: "SUPPORT_EXPORT_TOO_LARGE",
      }),
    ).toBe("Farol cannot save a support file: the report is too large.");
  });
});

describe("the recorded row of a Stop nobody confirmed", () => {
  it("points at no button while the engine is down", () => {
    const unread = {
      activity: [],
      configuration: null,
    } as unknown as Parameters<typeof stopRowCause>[0];
    expect(stopRowCause(unread, { at: 1 }, true)).toBe(
      "This Stop was not confirmed.",
    );
    expect(stopRowCause(unread, { at: 1 })).toContain("press Disconnect again");
  });
});
