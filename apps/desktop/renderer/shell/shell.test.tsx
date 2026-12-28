import { readySettings } from "../../../../tests/renderer/setup-fixture";
import { StrictMode, act, useLayoutEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { isCompactShell } from "../../../../src/pkg/shell-layout/geometry";
import { Shell } from "./shell";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { Services } from "../../../../src/ui/renderer/services";
import {
  automaticUpdateEnabled,
  confirmedRestartAllowed,
} from "../release/update/model";
import { WindowController } from "../../../../src/ui/renderer/controller";
import {
  bootstrap,
  fixture,
  task,
  settings,
  deferred,
} from "../../../../tests/renderer/fixture";
import { ProductSettingsSchema } from "../../../../src/pkg/product-settings/contract";
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
// DOM-only modal fixture. Real Chromium/native stacking remains a separate gate.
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
  document.body.replaceChildren();
  localStorage.clear();
});
// Most shell cases exercise a returning user's Home and rail.
function completedBootstrap() {
  const data = bootstrap();
  data.configuration.settings.setup.journey.dismissed = true;
  data.configuration.settings.general.openAtLaunch = "home";
  return data;
}
it.each([
  ["preview", "v0.1.8-owner.beta.1", "Farol 0.1.8-owner.beta.1"],
  ["dev", "v0.1.8-owner.beta.1 · Dev", "Farol 0.1.8-owner.beta.1 · Dev"],
  [
    "owner-preview",
    "v0.1.8-owner.beta.1",
    "Farol 0.1.8-owner.beta.1 · Owner Preview",
  ],
] as const)(
  "shows build identity beneath Settings in %s",
  async (environment, label, heading) => {
    const data = completedBootstrap();
    data.environment = environment;
    const { host } = await mount(data);
    const settings = button(host, "Settings");
    const version = settings.nextElementSibling;
    expect(
      version?.querySelector(".rail-version-label")?.textContent?.trim(),
    ).toBe(label);
    expect(version?.tagName).toBe("BUTTON");
    expect(settings.querySelector('[role="tooltip"]')).toBeNull();
    expect(version?.getAttribute("title")).toBeNull();
    const details = version?.querySelector('[role="tooltip"]');
    expect(details?.textContent).toContain(heading);
    expect(details?.textContent).toContain("Build 10");
    expect(details?.textContent).toContain("Built ");
    expect(details?.textContent).toContain("Source 111111111111");
    expect(details?.textContent).toContain(`Build ID ${"3".repeat(64)}`);
    await act(async () => {
      version?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    expect(version?.getAttribute("aria-expanded")).toBe("true");
    await act(async () => {
      version?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    expect(version?.getAttribute("aria-expanded")).toBe("false");
    expect(version?.getAttribute("data-dismissed")).toBe("true");
    await act(async () => {
      version?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
    });
    expect(version?.getAttribute("data-dismissed")).toBe("false");
    await act(async () => {
      version?.dispatchEvent(new FocusEvent("focusout", { bubbles: true }));
    });
    expect(version?.getAttribute("aria-expanded")).toBe("false");
    expect(version?.getAttribute("data-dismissed")).toBe("true");
  },
);
async function mount(
  data = completedBootstrap(),
  compactViewport = () => false,
) {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(data);
  const c = new WindowController(f.api, undefined, undefined, compactViewport);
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
  return { f, c, host, root };
}
function openUpdates(f: ReturnType<typeof fixture>) {
  f.emit("action", {
    action: "open-updates",
    source: "update-command",
    eventId: crypto.randomUUID(),
    authWindowGeneration: null,
  });
}
function button(host: Element, label: string) {
  const found = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (button) =>
      (button.getAttribute("aria-label") ?? button.textContent)?.trim() ===
      label,
  );
  if (!found) throw new Error(`BUTTON_MISSING:${label}`);
  return found;
}
// An unacknowledged result holds back updates and waits for the owner. The
// window has said what happened, so it settles the result itself.
it.each([
  ["applied", true],
  ["refused", true],
  ["unknown", true],
  // Refused before anything was retained: there is nothing to acknowledge.
  ["refused", false],
  ["unknown", false],
] as const)(
  "acknowledges every delivered Full check result: %s, retained %s",
  async (state, retained) => {
    const { c, host } = await mount();
    const configure = vi.spyOn(c, "configure").mockResolvedValue({
      id: "fixture",
      state,
      code: null,
      ...(retained ? { deepTestRetained: true as const } : {}),
    });
    await act(async () => c.overlay("connection-tests"));
    await act(async () => button(host, "Full check").click());
    const requests = configure.mock.calls.filter(
      ([command]) => command.kind === "chatgpt.run-deep-test",
    );
    const acknowledgements = configure.mock.calls.filter(
      ([command]) => command.kind === "chatgpt.ack-deep-test",
    );
    expect(requests).toHaveLength(1);
    expect(acknowledgements).toHaveLength(retained ? 1 : 0);
    if (retained)
      expect(acknowledgements[0]![0]).toEqual({
        kind: "chatgpt.ack-deep-test",
        operationId: (requests[0]![0] as { operationId: string }).operationId,
      });
  },
);
it("keeps an unconfirmed event in Activity without a notifications inbox", async () => {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(completedBootstrap());
  const at = Date.UTC(2026, 9, 27, 14, 30);
  const operations = vi.fn(async () => ({
    entries: [
      {
        id: "00000000-0000-4000-8000-000000000001",
        at,
        source: "ChatGPT" as const,
        kind: "computer_shell_read",
        target: {},
        outcome: "unknown" as const,
        code: "PROCESS_OUTCOME_UNKNOWN" as const,
        durationMs: 1,
      },
    ],
    corruptLines: 0,
    writeFailures: 0,
    droppedEntries: 0,
    unrecordedUncertainEntries: 0,
    unmappedCodes: 0,
  }));
  const c = new WindowController({ ...f.api, operations });
  await c.start();
  await vi.waitFor(() => expect(c.getSnapshot().activity).toHaveLength(1));
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <Services value={c}>
          <Shell />
        </Services>,
      ),
    );
    expect(host.querySelector('[aria-label="Notifications"]')).toBeNull();
    await act(async () => c.navigate({ area: "activity" }));
    const time = host.querySelector<HTMLTimeElement>(".operation-row time");
    expect(time?.dateTime).toBe(new Date(at).toISOString());
    expect(time?.textContent).toBe(new Date(at).toLocaleString());
    expect(c.getSnapshot().activity[0]?.outcome).toBe("unknown");
    expect(f.api.configure).not.toHaveBeenCalled();
  } finally {
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
  }
});
it("leaves ChatGPT sidebar controls to the embedded page", async () => {
  const { host, c, f } = await mount();
  expect(
    host.querySelector('[aria-label="Toggle ChatGPT sidebar"]'),
  ).toBeNull();
  await act(async () => c.navigate({ area: "chatgpt" }));
  expect(
    host.querySelector('[aria-label="Toggle ChatGPT sidebar"]'),
  ).toBeNull();
  await act(async () => f.emit("route", { state: "loaded" }));
  expect(c.getSnapshot()).toMatchObject({
    route: "loaded",
    status: "current",
    runtime: "ready",
  });
  expect(
    host.querySelector('[aria-label="Toggle ChatGPT sidebar"]'),
  ).toBeNull();
  vi.mocked(f.api.configure).mockClear();
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
function agentTask(id = "task-1") {
  return {
    ...task(id),
    label: "Review project",
    agent: {
      phase: "running",
      workspaceId: "approved",
      parentDelivery: "not_applicable",
      workspaceEnforcement: "verified",
      resultAvailable: false,
    },
  };
}
// jsdom scroll properties/events only; Chromium layout/clamping remains unqualified.
function scrollStage(host: Element, top: number, left: number) {
  const stage = host.querySelector<HTMLElement>("main.stage")!;
  stage.scrollTop = top;
  stage.scrollLeft = left;
  stage.dispatchEvent(new Event("scroll"));
  return stage;
}
function stageOffset(host: Element) {
  const stage = host.querySelector<HTMLElement>("main.stage")!;
  return [stage.scrollTop, stage.scrollLeft];
}
it("history stage scroll restores both offsets using the exact immutable entry", async () => {
  const { host, c, f } = await mount();
  const configuration = c.getSnapshot().configuration;
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  const first = c.getSnapshot().destination;
  expect(Object.isFrozen(first)).toBe(true);
  await act(async () => scrollStage(host, 180, 17));
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  expect(stageOffset(host)).toEqual([0, 0]);
  const second = c.getSnapshot().destination;
  const stage = scrollStage(host, 290, 29);
  await act(async () => {
    c.navigate({ area: "home", homeView: "overview" });
    // Simulate content clamping before the navigation commit. Cleanup must not
    // overwrite the earlier observed offset with this changed DOM value.
    stage.scrollTop = 0;
    stage.scrollLeft = 0;
  });
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination).toBe(second);
  expect(stageOffset(host)).toEqual([290, 29]);
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination).toBe(first);
  expect(stageOffset(host)).toEqual([180, 17]);
  await act(async () => button(host, "Forward").click());
  expect(c.getSnapshot().destination).toBe(second);
  expect(stageOffset(host)).toEqual([290, 29]);
  expect(c.getSnapshot().configuration).toBe(configuration);
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
it("history stage scroll separates identical-route visits and a truncated forward branch", async () => {
  const { host, c, f } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  const original = c.getSnapshot().destination;
  scrollStage(host, 180, 17);
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  scrollStage(host, 290, 29);
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  const discarded = c.getSnapshot().destination;
  expect(discarded).not.toBe(original);
  expect(stageOffset(host)).toEqual([0, 0]);
  scrollStage(host, 440, 44);
  await act(async () => button(host, "Back").click());
  expect(stageOffset(host)).toEqual([290, 29]);
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  expect(c.getSnapshot().destination).not.toBe(discarded);
  expect(c.getSnapshot().forward).toBe(false);
  expect(button(host, "Forward").disabled).toBe(true);
  expect(stageOffset(host)).toEqual([0, 0]);
  scrollStage(host, 660, 66);
  await act(async () => button(host, "Back").click());
  expect(stageOffset(host)).toEqual([290, 29]);
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination).toBe(original);
  expect(stageOffset(host)).toEqual([180, 17]);
  await act(async () => button(host, "Forward").click());
  await act(async () => button(host, "Forward").click());
  expect(stageOffset(host)).toEqual([660, 66]);
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
it("history stage scroll preserves the current offset during same-route updates", async () => {
  const { host, c, f } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  const entry = c.getSnapshot().destination;
  scrollStage(host, 150, 15);
  await act(async () => f.emit("route", { state: "loaded" }));
  expect(c.getSnapshot().destination).toBe(entry);
  expect(stageOffset(host)).toEqual([150, 15]);
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  expect(c.getSnapshot().destination).toBe(entry);
  expect(stageOffset(host)).toEqual([150, 15]);
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
it("history stage scroll distinguishes workspace entries with the same former page key", async () => {
  const value = settings();
  value.computer.workspaces = ["A", "B"].map((name, index) => ({
    workspaceId:
      index === 0
        ? "22222222-2222-4222-8222-222222222222"
        : "33333333-3333-4333-8333-333333333333",
    root: `/work/${name}`,
    label: name,
    access: "read" as const,
    excludedPaths: [],
    rootIdentity: { device: "1", inode: String(index + 2) },
  }));
  const { host, c, f } = await mount({
    ...bootstrap(),
    configuration: {
      status: "ready",
      settings: ProductSettingsSchema.parse(value),
    },
  });
  await act(async () =>
    c.navigate({
      area: "setup",
      setupStep: "folders",
      workspaceId: value.computer.workspaces[0]!.workspaceId,
    }),
  );
  scrollStage(host, 160, 16);
  await act(async () =>
    c.navigate({
      area: "setup",
      setupStep: "folders",
      workspaceId: value.computer.workspaces[1]!.workspaceId,
    }),
  );
  expect(
    host
      .querySelector('.setup-workspace-row[aria-label="Workspace B"]')
      ?.getAttribute("aria-label"),
  ).toBe("Workspace B");
  expect(stageOffset(host)).toEqual([0, 0]);
  scrollStage(host, 280, 28);
  await act(async () => button(host, "Back").click());
  expect(
    host
      .querySelector('.setup-workspace-row[aria-label="Workspace A"]')
      ?.getAttribute("aria-label"),
  ).toBe("Workspace A");
  expect(stageOffset(host)).toEqual([160, 16]);
  await act(async () => button(host, "Forward").click());
  expect(stageOffset(host)).toEqual([280, 28]);
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
it("history stage scroll restores Activity offsets while preserving inspector focus", async () => {
  const { host } = await activityFixture();
  const focus = vi.spyOn(
    host.querySelector<HTMLElement>(".toolbar-title h1")!,
    "focus",
  );
  cleanups.push(async () => {
    focus.mockRestore();
  });
  await act(async () =>
    host.querySelectorAll<HTMLButtonElement>(".activity-row")[1]!.click(),
  );
  expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
  scrollStage(host, 50, 5);
  await act(async () =>
    host.querySelectorAll<HTMLButtonElement>(".activity-row")[0]!.click(),
  );
  expect(stageOffset(host)).toEqual([0, 0]);
  scrollStage(host, 80, 8);
  await act(async () => button(host, "Back").click());
  expect(stageOffset(host)).toEqual([50, 5]);
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
  expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
  await act(async () => button(host, "Forward").click());
  expect(stageOffset(host)).toEqual([80, 8]);
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
  expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
});
it("history stage scroll ignores nested scroll notifications", async () => {
  const { host, c } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  const stage = scrollStage(host, 120, 12);
  // A nested notification must not save an unobserved/clamped stage value.
  stage.scrollTop = 1;
  stage.scrollLeft = 1;
  stage
    .querySelector("button")!
    .dispatchEvent(new Event("scroll", { bubbles: true }));
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  await act(async () => button(host, "Back").click());
  expect(stageOffset(host)).toEqual([120, 12]);
});
it("history stage scroll retains observed offsets through StrictMode layout replay", async () => {
  const { host, c, root } = await mount();
  function ScrolledShell() {
    const initialized = useRef(false);
    useLayoutEffect(() => {
      if (!initialized.current) {
        initialized.current = true;
        scrollStage(host, 120, 12);
      }
    }, [host]);
    return <Shell />;
  }
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <ScrolledShell />
        </Services>
      </StrictMode>,
    ),
  );
  expect(stageOffset(host)).toEqual([120, 12]);
});
it("history stage scroll starts fresh when the Shell is actually unmounted", async () => {
  const { host, c, root } = await mount();
  scrollStage(host, 120, 12);
  await act(async () => root.render(null));
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  expect(stageOffset(host)).toEqual([0, 0]);
});
it("returns an unresolved Setup workspace action to its actual Setup step", async () => {
  const value = settings();
  value.computer.workspaces = [
    {
      workspaceId: "22222222-2222-4222-8222-222222222222",
      root: "/approved/project",
      label: "Project",
      access: "read",
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "2" },
    },
  ];
  const { host, c, f } = await mount({
    ...bootstrap(),
    configuration: {
      status: "ready",
      settings: ProductSettingsSchema.parse(value),
    },
  });
  await act(async () => c.navigate({ area: "setup", setupStep: "folders" }));
  vi.mocked(f.api.configure).mockRejectedValueOnce(new Error("lost reply"));
  await act(async () => button(host, "Check access to project").click());
  expect(c.getSnapshot().intents).toHaveProperty(
    "settings:computer.verify-workspace:22222222-2222-4222-8222-222222222222",
  );
  await act(async () => c.overlay("unresolved-actions"));
  expect(c.getSnapshot().overlay).toBe("unresolved-actions");
  await act(async () => button(host, "Return to Setup").click());
  expect(c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "folders",
  });
  expect(c.getSnapshot().overlay).toBe("none");
  expect(f.api.configure).toHaveBeenCalledTimes(1);
});
it.each([
  ["Home", "click"],
  ["Home", "Enter"],
  ["Workspaces", "click"],
  ["Workspaces", "Enter"],
] as const)(
  "R34 current %s search selection by %s closes and restores focus",
  async (label, input) => {
    const { host, c, f } = await mount();
    if (label === "Workspaces")
      await act(async () =>
        c.navigate({ area: "setup", setupStep: "folders" }),
      );
    const before = c.getSnapshot();
    const trigger = button(host, "Find a page");
    trigger.focus();
    await act(async () => trigger.click());
    if (input === "click") {
      await act(async () =>
        button(host.querySelector("dialog")!, label).click(),
      );
    } else {
      const field = host.querySelector<HTMLInputElement>("dialog input")!;
      await act(async () => {
        Object.getOwnPropertyDescriptor(
          HTMLInputElement.prototype,
          "value",
        )!.set!.call(field, label);
        field.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await act(async () =>
        field.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "Enter",
            bubbles: true,
            cancelable: true,
          }),
        ),
      );
    }
    expect(host.querySelector("dialog")).toBeNull();
    expect(host.querySelector("main")?.hasAttribute("inert")).toBe(false);
    expect(document.activeElement).toBe(trigger);
    expect(c.getSnapshot().destination).toEqual(before.destination);
    expect(c.getSnapshot().back).toBe(before.back);
    expect(c.getSnapshot().forward).toBe(before.forward);
    expect(f.api.task).not.toHaveBeenCalled();
    expect(f.api.configure).not.toHaveBeenCalled();
  },
);

it("a new profile opens Setup Welcome without a legacy modal or effects", async () => {
  const { host, c, f } = await mount(bootstrap());
  expect(host.querySelector(".toolbar-title")?.textContent).toBe(
    "Setup /Overview",
  );
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.querySelector(".setup-welcome")?.textContent).toContain(
    "Start setup",
  );
  expect(host.querySelector("main h1")?.textContent).toBe("Welcome to Farol");
  await act(async () => c.navigate({ area: "home" }));
  expect(host.querySelector(".toolbar-title")?.textContent).toBe("Home");
  expect(host.textContent).toContain("Finish setup");
  await act(async () => c.navigate({ area: "setup", setupStep: "overview" }));
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
  await act(async () => button(host, "Start setup").click());
  expect(
    host.querySelector(".setup-page")?.getAttribute("data-setup-step"),
  ).toBe("signin");
});

it("R34 search dismisses, restores focus and uses real navigation", async () => {
  const { host, c } = await mount();
  const trigger = button(host, "Find a page");
  trigger.focus();
  await act(async () => trigger.click());
  expect(c.getSnapshot().overlay).toBe("search");
  expect(host.querySelector("main")?.hasAttribute("inert")).toBe(true);
  expect(document.activeElement).toBe(host.querySelector("dialog input"));
  await act(async () => button(host, "Appearance").click());
  expect(c.getSnapshot().destination.page).toBe("appearance");
  expect(host.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination.area).toBe("home");
});
it("R25 R26 R29 task input/caret/composition survive unchanged host layout", async () => {
  const { host, c, f } = await mount();
  await act(async () => {
    f.emit("tasks", { revision: 1, tasks: [task()] });
    c.navigate({ area: "chatgpt", taskId: "task-1" });
    c.overlay("task");
  });
  const input = host.querySelector<HTMLInputElement>("#task-label")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!;
    setter.call(input, "folder inventory");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  input.focus();
  input.setSelectionRange(6, 6);
  input.dispatchEvent(
    new CompositionEvent("compositionstart", { bubbles: true }),
  );
  await act(async () =>
    f.emit("layout", {
      section: "browser",
      taskId: "task-1",
      setupOpen: false,
      sidebar: "full",
      overlay: "none",
    }),
  );
  expect(host.querySelector("#task-label")).toBe(input);
  expect(input.value).toBe("folder inventory");
  expect(input.selectionStart).toBe(6);
  expect(c.getSnapshot().overlay).toBe("task");
  expect(f.api.task).not.toHaveBeenCalled();
});
it("R05 renders hostile labels as text and stable task identity survives reorder", async () => {
  const { host, c, f } = await mount();
  await act(async () => {
    f.emit("tasks", {
      revision: 1,
      tasks: [
        { ...agentTask(), label: "<script>owned()</script>" },
        agentTask("task-2"),
      ],
    });
    c.navigate({ area: "chatgpt" });
  });
  await act(async () => c.overlay("chat-conversations"));
  expect(host.querySelector("script")).toBeNull();
  const row = host.querySelector(".chat-work-list button");
  await act(async () =>
    f.emit("tasks", {
      revision: 2,
      tasks: [
        agentTask("task-2"),
        { ...agentTask(), label: "<script>owned()</script>" },
      ],
    }),
  );
  expect([...host.querySelectorAll(".chat-work-list button")]).toContain(row);
});

it("R05 R32 R34 activity inspection displays only metadata and returns to exact chat", async () => {
  const { host, c, f } = await mount();
  await act(async () => {
    f.emit("tasks", { revision: 1, tasks: [task()] });
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 100,
      kind: "turn.terminal",
      phase: "outcome_unknown",
      code: "UNKNOWN",
    });
    c.navigate({ area: "activity" });
  });
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "Not recorded",
  );
  expect(host.querySelector("dialog")).toBeNull();
  await act(async () => button(host, "View chat").click());
  expect(c.getSnapshot().destination.taskId).toBe("task-1");
  await act(async () => c.navigate({ area: "activity" }));
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  expect(c.getSnapshot().overlay).toBe("none");
  expect(host.querySelector(".activity-page")?.textContent).toContain("task-1");
});
it("R16 R23 R24 distinct update commands preserve exact operations", async () => {
  const { c, f } = await mount();
  await act(async () => openUpdates(f));
  expect(f.api.installedUpdate).toHaveBeenCalledWith({ kind: "check" });
  const ready = {
    phase: "ready",
    offer: "offer-a",
    version: "1.0",
    deferred: false,
    blockedBy: null,
  };
  await act(async () => f.emit("update", ready));
  await act(async () => c.update("restart-confirmed", "1.0"));
  expect(f.api.installedUpdate).toHaveBeenCalledWith({
    kind: "restart-confirmed",
    version: "1.0",
  });
  await act(async () => f.emit("update", ready));
  await act(async () => c.update("later", "offer-a"));
  expect(f.api.installedUpdate).toHaveBeenCalledWith({
    kind: "later",
    offer: "offer-a",
  });
});
it.each(["download", "skip", "later"] as const)(
  "rejects %s without the displayed offer",
  async (kind) => {
    const { c, f } = await mount();
    await act(async () =>
      f.emit("update", {
        phase: "available",
        offer: "offer-a",
        version: "1.0",
        deferred: false,
      }),
    );
    vi.mocked(f.api.installedUpdate).mockClear();
    expect((await c.update(kind)).state).toBe("refused");
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
  },
);
it("offers Download only for a current available release", async () => {
  const { c, f } = await mount();
  await act(async () =>
    f.emit("update", {
      phase: "available",
      offer: "offer-a",
      version: "0.2.0-owner.beta.5",
      deferred: false,
    }),
  );
  await act(async () => c.update("download", "offer-a"));
  expect(f.api.installedUpdate).toHaveBeenCalledWith({
    kind: "download",
    offer: "offer-a",
  });
  await act(async () => f.emit("update", { phase: "idle", checkedAt: 10 }));
  expect((await c.update("download", "offer-a")).state).toBe("refused");
  expect(
    vi
      .mocked(f.api.installedUpdate)
      .mock.calls.filter(([command]) => command.kind === "download"),
  ).toHaveLength(1);
});
it("keeps the update indicator in the rail only while an update needs attention", async () => {
  const { host, c, f } = await mount();
  expect(host.querySelector(".rail .update-action")).toBeNull();
  await act(async () =>
    f.emit("update", {
      phase: "available",
      offer: "offer-a",
      version: "0.2.0-owner.beta.5",
      deferred: false,
    }),
  );
  expect(host.querySelector(".toolbar .update-action")).toBeNull();
  const rail = button(host.querySelector(".rail")!, "Update available");
  await act(async () => rail.click());
  expect(f.api.openUpdates).toHaveBeenCalledOnce();
  expect(rail.parentElement).toBe(host.querySelector(".rail-footer"));
  expect(
    rail.parentElement
      ?.querySelector(".rail-bottom")
      ?.getAttribute("aria-label"),
  ).toBe("Settings");
  await act(async () => {
    c.overlay("none");
    f.emit("update", { phase: "idle", checkedAt: 42 });
  });
  expect(host.querySelector(".rail .update-action")).toBeNull();
});
// Design parity fixtures prove renderer composition/guards, not native updates.
it("describes an uncertain update as requiring recovery without claiming the installed version changed", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.installedUpdate).mockClear();
  await act(async () => {
    f.emit("update", {
      phase: "failed",
      code: "UPDATE_HANDOFF_UNKNOWN",
      recoveryRequired: true,
    });
    c.overlay("unresolved-actions");
  });
  expect(
    host.querySelector('dialog[aria-label="Unresolved actions"]')?.textContent,
  ).toContain("Update recovery");
  await act(async () => c.overlay("update-recovery"));
  const dialog = host.querySelector("dialog")!;
  expect(dialog.querySelector(".update-state")?.textContent).toContain(
    "The update result needs recovery",
  );
  expect(dialog.querySelector(".update-state")?.textContent).not.toContain(
    "UPDATE_HANDOFF_UNKNOWN",
  );
  expect(dialog.querySelector(".update-technical-code code")?.textContent).toBe(
    "UPDATE_HANDOFF_UNKNOWN",
  );
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it.each([
  "UPDATE_BROWSER_OPEN",
  "UPDATE_BROWSER_BUSY",
  "UPDATE_BROWSER_DRAFT",
  "UPDATE_BROWSER_STATE_UNKNOWN",
])(
  "confirms manual installation despite %s, binding the displayed version",
  async (blockedBy) => {
    const { c, f } = await mount();
    vi.mocked(f.api.installedUpdate).mockClear();
    const ready = {
      phase: "ready",
      offer: "offer-a",
      version: "0.2.1",
      deferred: false,
      blockedBy,
    };
    await act(async () => f.emit("update", ready));
    const pending = deferred<unknown>();
    vi.mocked(f.api.installedUpdate).mockReturnValueOnce(pending.promise);
    await act(async () => {
      void c.update("restart-confirmed", "0.2.1");
      void c.update("restart-confirmed", "0.2.1");
    });
    expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
      kind: "restart-confirmed",
      version: "0.2.1",
    });
    await act(async () => pending.reject(new Error("reply lost")));
    await act(async () => f.emit("update", { ...ready, blockedBy: null }));
    await act(async () => c.update("restart-confirmed", "0.2.1"));
    expect(c.getSnapshot().intents.update?.state).toBe("unknown");
    expect(f.api.installedUpdate).toHaveBeenCalledTimes(1);
  },
);

it.each(["UPDATE_BROWSER_RELEASE_UNCONFIRMED", "UPDATE_STATE_UNREADABLE"])(
  "refuses installation while %s holds the ready version",
  async (blockedBy) => {
    const { c, f } = await mount();
    vi.mocked(f.api.installedUpdate).mockClear();
    await act(async () =>
      f.emit("update", {
        phase: "ready",
        offer: "offer-a",
        version: "0.2.1",
        deferred: false,
        blockedBy,
      }),
    );
    expect((await c.update("restart-confirmed", "0.2.1")).state).toBe(
      "refused",
    );
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
    expect(c.getSnapshot().update).toMatchObject({ blockedBy });
  },
);

it("a temporarily blocked ready update can establish explicit postponement", async () => {
  const { c, f } = await mount();
  const held = {
    phase: "ready",
    offer: "offer-a",
    version: "1.0",
    deferred: true,
    blockedBy: "UPDATE_BROWSER_DRAFT",
  } as const;
  vi.mocked(f.api.installedUpdate).mockClear().mockResolvedValue(held);
  await act(async () => f.emit("update", held));
  await act(async () => c.update("later", "offer-a"));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "later",
    offer: "offer-a",
  });
});
it("offers version-scoped Skip only for an available release", async () => {
  const { c, f } = await mount();
  await act(async () =>
    f.emit("update", {
      phase: "available",
      offer: "offer-a",
      version: "0.2.0-owner.beta.5",
      deferred: false,
    }),
  );
  await act(async () => c.update("skip", "offer-a"));
  expect(f.api.installedUpdate).toHaveBeenCalledWith({
    kind: "skip",
    offer: "offer-a",
  });
  await act(async () => f.emit("update", { phase: "idle", checkedAt: 10 }));
  expect((await c.update("skip", "offer-a")).state).toBe("refused");
  expect(
    vi
      .mocked(f.api.installedUpdate)
      .mock.calls.filter(([command]) => command.kind === "skip"),
  ).toHaveLength(1);
});
it("R13 R14 R23 disconnected and incompatible displays retain inspection and classified feedback", async () => {
  const { host, c, f } = await mount();
  await act(async () => f.emit("tasks", {}));
  expect(host.textContent).toContain("State is stale");
  await act(async () => button(host, "Refresh state").click());
  expect(c.getSnapshot().status).toBe("current");
  await act(async () => {
    f.emit("tasks", { revision: 1, tasks: [task()] });
    c.navigate({ area: "setup", setupStep: "connection", taskId: "task-1" });
  });
  await act(async () =>
    c.configure(
      { kind: "chatgpt.open-sign-in" },
      "settings:chatgpt.open-sign-in:",
    ),
  );
  expect(f.api.configure).toHaveBeenCalledWith({
    kind: "chatgpt.open-sign-in",
  });
  await act(async () =>
    c.configure(
      { kind: "chatgpt.open-browser" },
      "settings:chatgpt.open-browser:",
    ),
  );
  expect(f.api.configure).toHaveBeenCalledWith({
    kind: "chatgpt.open-browser",
  });
});
it("R16 R27 the task panel's actions name its own chat", async () => {
  const { host, c, f } = await mount();
  await act(async () => {
    f.emit("tasks", {
      revision: 1,
      tasks: [{ ...task(), lifecycle: "running" }],
    });
    c.navigate({ area: "chatgpt", taskId: "task-1" });
    c.overlay("task");
  });
  await act(async () => {
    const input = host.querySelector<HTMLInputElement>("#task-label")!;
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, "Renamed");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  for (const label of ["Rename", "Pin", "Cancel work", "Close chat"])
    await act(async () => button(host, label).click());
  expect(f.api.task).toHaveBeenCalledWith({
    kind: "task.rename",
    taskId: "task-1",
    label: "Renamed",
  });
  expect(f.api.task).toHaveBeenCalledWith({
    kind: "task.cancel",
    taskId: "task-1",
  });
});
it("R29 R34 Enter navigation prevents browser activation of the restored search trigger", async () => {
  const { host, c } = await mount();
  await act(async () => button(host, "Find a page").click());
  const input = host.querySelector<HTMLInputElement>("dialog input")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, "Workspaces");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const enter = new KeyboardEvent("keydown", {
    key: "Enter",
    bubbles: true,
    cancelable: true,
  });
  await act(async () => input.dispatchEvent(enter));
  expect(enter.defaultPrevented).toBe(true);
  expect(c.getSnapshot().destination).toMatchObject({
    area: "setup",
    page: "general",
    setupStep: "folders",
  });
  expect(c.getSnapshot().overlay).toBe("none");
});

it("R15 ChatGPT navigation observes the original Connection intention without replay", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.configure).mockRejectedValue(new Error("reply lost"));
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  await act(async () =>
    c.configure(
      { kind: "chatgpt.open-browser" },
      "settings:chatgpt.open-browser:",
    ),
  );
  expect(c.getSnapshot().intents["settings:chatgpt.open-browser:"]?.state).toBe(
    "unknown",
  );
  expect(c.getSnapshot().intents["settings:chatgpt.open-browser:"]?.state).toBe(
    "unknown",
  );
  await act(async () => c.navigate({ area: "chatgpt" }));
  expect(host.querySelector("main [role=alert]")?.textContent).toContain(
    "Opening ChatGPT is unconfirmed",
  );
  expect(host.querySelector("main")?.textContent).not.toContain("Open ChatGPT");
  await act(async () => c.navigate({ area: "settings", page: "general" }));
  expect(c.getSnapshot().destination.page).toBe("general");
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  await act(async () =>
    c.configure(
      { kind: "chatgpt.open-browser" },
      "settings:chatgpt.open-browser:",
    ),
  );
  expect(f.api.configure).toHaveBeenCalledTimes(1);
});

// Renderer-only fixtures: route events do not prove native view/AX placement.
it("Goal17 retained ChatGPT navigation has no shell launcher and preserves drafts", async () => {
  const { host, c, f } = await mount();
  await act(async () => {
    f.emit("tasks", { revision: 1, tasks: [task()] });
    c.navigate({ area: "chatgpt", taskId: "task-1" });
    f.emit("route", { state: "loaded" });
  });
  c.conversationDraft.capture("retained-conversation", "Unsent text", 2, 5);
  const conversation = c.conversationDraft.read("retained-conversation");
  const configuration = c.getSnapshot().configuration;
  for (const area of ["setup", "home", "settings"] as const) {
    await act(async () => c.navigate({ area }));
    await act(async () => {
      const target = host.querySelector<HTMLButtonElement>(
        '.rail [aria-label="ChatGPT"]',
      );
      if (target) target.click();
      else c.navigate({ area: "chatgpt" });
    });
    expect(host.querySelector(".native-browser-placeholder")).toBeNull();
    expect(host.querySelector("main")?.textContent).not.toContain(
      "Open ChatGPT",
    );
    expect(host.querySelector("main")?.textContent).not.toContain("Sign in");
    expect(c.getSnapshot().destination.taskId).toBe("task-1");
    expect(c.conversationDraft.read("retained-conversation")).toBe(
      conversation,
    );
    expect(c.getSnapshot().configuration).toBe(configuration);
    expect(vi.mocked(f.api.layout).mock.calls.at(-1)?.slice(0, 3)).toEqual([
      "browser",
      "task-1",
      false,
    ]);
  }
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});

it.each(["loading", "failed"] as const)(
  "Goal18 %s projection asks the host once without an extra launcher click",
  async (route) => {
    const { host, c, f } = await mount();
    await act(async () => f.emit("route", { state: route }));
    for (let entry = 0; entry < 2; entry++) {
      await act(async () => {
        const target = host.querySelector<HTMLButtonElement>(
          '.rail [aria-label="ChatGPT"]',
        );
        if (target) target.click();
        else c.navigate({ area: "chatgpt" });
      });
      expect(
        host.querySelector(".native-browser-placeholder")?.textContent,
      ).toContain(
        route === "failed"
          ? "ChatGPT could not be opened"
          : "ChatGPT page status has not been confirmed",
      );
      expect(host.querySelector("main")?.textContent).not.toContain(
        "Open ChatGPT",
      );
      expect(host.querySelector("main")?.textContent).not.toContain("Sign in");
      await act(async () => button(host, "Connection").click());
      expect(c.getSnapshot().destination).toMatchObject({
        area: "setup",
        page: "general",
        setupStep: "connection",
      });
    }
    expect(f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "chatgpt.present-browser",
    });
    expect(f.api.task).not.toHaveBeenCalled();
  },
);

it.each(["applied", "refused", "unknown"] as const)(
  "Goal18 shows and retains the %s presentation intent across actual remount and late reply",
  async (outcome) => {
    const { host, c, f, root } = await mount();
    expect(f.api.configure).not.toHaveBeenCalled();
    const waiting = deferred<unknown>();
    vi.mocked(f.api.configure).mockReturnValueOnce(waiting.promise);
    c.conversationDraft.capture("retained", "Unsent text", 1, 3);
    const draft = c.conversationDraft.read("retained");
    await act(async () => {
      button(host, "ChatGPT").click();
      button(host, "ChatGPT").click();
    });
    expect(host.querySelector("main [role=status]")?.textContent).toBe(
      "Opening ChatGPT…",
    );
    expect(host.querySelector("main")?.textContent).not.toContain(
      "Open ChatGPT",
    );
    expect(f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "chatgpt.present-browser",
    });
    await act(async () => root.render(null));
    await act(async () =>
      root.render(
        <StrictMode>
          <Services value={c}>
            <Shell />
          </Services>
        </StrictMode>,
      ),
    );
    expect(host.querySelector("main [role=status]")?.textContent).toBe(
      "Opening ChatGPT…",
    );
    await act(async () => c.navigate({ area: "setup", setupStep: "folders" }));
    const destination = c.getSnapshot().destination;
    await act(async () => {
      if (outcome === "unknown") waiting.reject(new Error("reply lost"));
      else
        waiting.resolve({
          ok: outcome === "applied",
          ...(outcome === "refused"
            ? { error: "CHATGPT_PAGE_UNREACHABLE" }
            : {}),
          snapshot: bootstrap().configuration,
        });
    });
    expect(c.getSnapshot().destination).toBe(destination);
    expect(
      c.getSnapshot().intents["settings:chatgpt.present-browser:"]?.state,
    ).toBe(outcome);
    await act(async () => c.refresh());
    await act(async () => {
      c.travel(-1);
      f.emit("route", { state: "loaded" });
    });
    if (outcome === "applied")
      expect(host.querySelector(".native-browser-placeholder")).toBeNull();
    else
      expect(host.querySelector("main [role=alert]")?.textContent).toContain(
        outcome === "unknown"
          ? "Opening ChatGPT is unconfirmed"
          : "ChatGPT could not be opened",
      );
    await act(async () => c.travel(1));
    expect(c.getSnapshot().destination).toBe(destination);
    await act(async () => {
      const target = host.querySelector<HTMLButtonElement>(
        '.rail [aria-label="ChatGPT"]',
      );
      if (target) target.click();
      else c.navigate({ area: "chatgpt" });
    });
    expect(c.conversationDraft.read("retained")).toBe(draft);
    expect(f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "chatgpt.present-browser",
    });
    expect(f.api.task).not.toHaveBeenCalled();
  },
);

it("Goal18 an actual loaded home route is revealed without Open, reload, or automatic mount work", async () => {
  const { host, c, f, root } = await mount();
  await act(async () => f.emit("route", { state: "loaded" }));
  c.conversationDraft.capture("retained", "Unsent text", 2, 5);
  const draft = c.conversationDraft.read("retained");
  for (let entry = 0; entry < 2; entry++) {
    await act(async () => {
      const target = host.querySelector<HTMLButtonElement>(
        '.rail [aria-label="ChatGPT"]',
      );
      if (target) target.click();
      else c.navigate({ area: "chatgpt" });
    });
    expect(host.querySelector(".native-browser-placeholder")).toBeNull();
    expect(vi.mocked(f.api.layout).mock.calls.at(-1)?.slice(0, 3)).toEqual([
      "browser",
      "",
      false,
    ]);
    await act(async () => c.navigate({ area: "setup", setupStep: "folders" }));
    await act(async () => c.travel(-1));
    await act(async () => c.travel(1));
  }
  await act(async () => root.render(null));
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  expect(c.conversationDraft.read("retained")).toBe(draft);
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});

it.each(["applied", "refused", "unknown"] as const)(
  "Goal17 a late %s open result cannot steal Setup navigation or trigger another open",
  async (outcome) => {
    const { host, c, f } = await mount();
    const waiting = deferred<unknown>();
    vi.mocked(f.api.configure).mockReturnValueOnce(waiting.promise);
    await act(async () =>
      c.navigate({ area: "setup", setupStep: "connection" }),
    );
    await act(async () => {
      void c.configure(
        { kind: "chatgpt.open-browser" },
        "settings:chatgpt.open-browser:",
      );
    });
    await act(async () => {
      const target = host.querySelector<HTMLButtonElement>(
        '.rail [aria-label="ChatGPT"]',
      );
      if (target) target.click();
      else c.navigate({ area: "chatgpt" });
    });
    expect(host.querySelector("main [role=status]")?.textContent).toBe(
      "Opening ChatGPT…",
    );
    await act(async () => c.navigate({ area: "setup", setupStep: "folders" }));
    const destination = c.getSnapshot().destination;
    await act(async () => {
      if (outcome === "unknown") waiting.reject(new Error("reply lost"));
      else
        waiting.resolve({
          ok: outcome === "applied",
          ...(outcome === "refused"
            ? { error: "CHATGPT_PAGE_UNREACHABLE" }
            : {}),
          snapshot: bootstrap().configuration,
        });
    });
    expect(c.getSnapshot().destination).toBe(destination);
    expect(
      c.getSnapshot().intents["settings:chatgpt.open-browser:"]?.state,
    ).toBe(outcome);
    for (let entry = 0; entry < 2; entry++) {
      await act(async () => {
        f.emit("route", { state: "loaded" });
        c.navigate({ area: "chatgpt" });
      });
      expect(host.querySelector("main")?.textContent).not.toContain(
        "Open ChatGPT",
      );
      if (outcome === "applied")
        expect(host.querySelector(".native-browser-placeholder")).toBeNull();
      else
        expect(host.querySelector("main [role=alert]")?.textContent).toContain(
          outcome === "unknown"
            ? "Opening ChatGPT is unconfirmed"
            : "ChatGPT could not be opened",
        );
      await act(async () =>
        c.navigate({ area: "setup", setupStep: "folders" }),
      );
    }
    expect(f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "chatgpt.open-browser",
    });
    expect(f.api.task).not.toHaveBeenCalled();
  },
);

it("R24 checking follows recovery eligibility without offering a downgrade", async () => {
  const { host, c, f } = await mount();
  for (const update of [
    { phase: "unavailable", code: "NOT_INSTALLED" },
    {
      phase: "ready",
      offer: "offer-a",
      version: "1.0",
      deferred: false,
      blockedBy: null,
    },
    {
      phase: "failed",
      code: "RECOVERY",
      recoveryRequired: true,
    },
  ]) {
    await act(async () => {
      f.emit("update", update);
      c.overlay("update-recovery");
    });
    expect(host.querySelector(".update-check")).toBeNull();
  }
});

it.each([
  "MODEL_CONFIG_ROLLBACK_FAILED",
  "CHATGPT_SIGN_IN_IN_PROGRESS",
  "TASK_OPERATION_IN_PROGRESS",
  "SUPPORT_EXPORT_CANCELLED",
])("does not broadcast %s across unrelated pages", async (code) => {
  const { host, c, f } = await mount();
  await act(async () => f.emit("route", { state: "loaded" }));
  if (code === "TASK_OPERATION_IN_PROGRESS") {
    vi.mocked(f.api.task).mockResolvedValueOnce({
      ok: false,
      error: code,
      state: { revision: 0, tasks: [] },
    });
    await act(async () => c.task({ kind: "task.create-chatgpt" }, "task:new"));
    expect(c.getSnapshot().intents["task:new"]?.code).toBe(code);
  } else {
    vi.mocked(f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: code,
      snapshot: bootstrap().configuration,
    });
    await act(async () =>
      c.configure({ kind: "support.export" }, "settings:support.export:"),
    );
    expect(c.getSnapshot().intents["settings:support.export:"]?.code).toBe(
      code,
    );
  }
  for (const area of ["home", "chatgpt", "activity"] as const) {
    await act(async () => c.navigate({ area }));
    expect(host.querySelector("main")?.textContent).not.toContain(code);
    expect(host.querySelector('main > [role="alert"]')).toBeNull();
  }
  await act(async () => c.overlay("unresolved-actions"));
  expect(
    Object.values(c.getSnapshot().intents).some(
      (intent) => intent.code === code,
    ),
  ).toBe(true);
  expect(button(host, "Save support file…")).toBeTruthy();
  if (code === "TASK_OPERATION_IN_PROGRESS")
    expect(f.api.task).toHaveBeenCalledTimes(1);
  else expect(f.api.configure).toHaveBeenCalledTimes(1);
});

// The global task-create control is retired. Keep its retained-outcome safety
// coverage through the actual facade and Diagnostics, without restoring that UI.
it.each(["full", "rail", "overlay"] as const)(
  "retained unknown creation stays observable with %s sidebar and no global resubmit",
  async (width) => {
    const { host, c, f } = await mount();
    if (width !== "full")
      await act(async () => c.toggleSidebar(width === "overlay"));
    vi.mocked(f.api.task).mockRejectedValueOnce(new Error("Create reply lost"));
    await act(async () => c.task({ kind: "task.create-chatgpt" }, "task:new"));
    const original = c.getSnapshot().intents["task:new"];
    expect(original?.state).toBe("unknown");
    expect(host.querySelector('[aria-label="New chat"]')).toBeNull();
    await act(async () => c.navigate({ area: "activity" }));
    await act(async () => button(host, "Review unresolved actions").click());
    expect(c.getSnapshot().intents["task:new"]?.state).toBe("unknown");
    await act(async () => c.navigate({ area: "home" }));
    await act(async () => c.refresh());
    expect(c.getSnapshot().intents["task:new"]).toEqual(original);
    await act(async () => c.task({ kind: "task.create-chatgpt" }, "task:new"));
    expect(f.api.task).toHaveBeenCalledTimes(1);
  },
);
it("a late creation failure preserves the current Setup step and remains observable", async () => {
  const { host, c, f } = await mount();
  const waiting = deferred<unknown>();
  vi.mocked(f.api.task).mockReturnValueOnce(waiting.promise);
  let result: ReturnType<typeof c.task>;
  await act(async () => {
    result = c.task({ kind: "task.create-chatgpt" }, "task:new");
  });
  await act(async () => c.navigate({ area: "setup", setupStep: "folders" }));
  await act(async () => {
    waiting.reject(new Error("Late reply lost"));
    await result;
  });
  expect(c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "folders",
  });
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.querySelector('[role="alert"]')?.textContent).toContain(
    "could not be confirmed",
  );
  expect(c.getSnapshot().intents["task:new"]?.state).toBe("unknown");
  expect(f.api.task).toHaveBeenCalledTimes(1);
});
it("keeps unknown task work discoverable after its options are dismissed and Home is collapsed", async () => {
  const { host, c, f } = await mount();
  const running = { ...task(), lifecycle: "running" };
  await act(async () => f.emit("tasks", { revision: 1, tasks: [running] }));
  await act(async () => c.navigate({ area: "chatgpt", taskId: "task-1" }));
  await act(async () => button(host, "Chat options").click());
  vi.mocked(f.api.task).mockResolvedValueOnce({
    ok: false,
    error: "TASK_CANCEL_FAILED",
    state: { revision: 1, tasks: [running] },
  });
  await act(async () => button(host, "Cancel work").click());
  expect(
    host.querySelector('[aria-label="Chat action results"]')?.textContent,
  ).toContain("Cancel work: Outcome unknown");
  await act(async () => button(host.querySelector("dialog")!, "Close").click());
  await act(async () => c.navigate({ area: "home" }));
  await act(async () => c.toggleSidebar(false));
  expect(
    host.querySelector('.toolbar [aria-label="Notifications"]'),
  ).toBeNull();
  await act(async () => c.navigate({ area: "activity" }));
  await act(async () => button(host, "Review unresolved actions").click());
  expect(
    Object.values(c.getSnapshot().intents).some(
      (intent) => intent.code === "TASK_CANCEL_FAILED",
    ),
  ).toBe(true);
  expect(f.api.task).toHaveBeenCalledTimes(1);
});

it("does not check again after a check whose reply was lost", async () => {
  const { c, f } = await mount();
  await act(async () => f.emit("update", { phase: "idle", checkedAt: 1000 }));
  vi.mocked(f.api.installedUpdate)
    .mockClear()
    .mockRejectedValueOnce(new Error("lost response"));
  await act(async () => openUpdates(f));
  expect(c.getSnapshot().intents.update?.state).toBe("unknown");
  await act(async () => openUpdates(f));
  expect(f.api.installedUpdate).toHaveBeenCalledTimes(1);
});
it.each(["available", "ready"] as const)(
  "Diagnostics recovery does not acknowledge an unrelated %s update notice",
  async (phase) => {
    const { host, c, f } = await mount();
    vi.mocked(f.api.installedUpdate).mockClear();
    const notice = { key: "update-notice", seen: false, blockedBy: null };
    await act(async () => {
      f.emit("update", {
        phase,
        version: "1.0",
        deferred: false,
        ...(phase === "ready" ? { blockedBy: null } : {}),
        offer: "offer-a",
        notice,
      });
      c.overlay("update-recovery");
    });
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
    expect(c.getSnapshot().intents["update-notice"]).toBeUndefined();
    expect(c.getSnapshot().update).toMatchObject({ phase, notice });
    await act(async () =>
      button(host.querySelector("dialog")!, "Close").click(),
    );
    expect(host.querySelector('[aria-label="Update notice"]')).not.toBeNull();
    expect(c.getSnapshot().update).toMatchObject({ phase, notice });
    expect(f.api.installedUpdate).not.toHaveBeenCalledWith({
      kind: "notice-seen",
      noticeKey: notice.key,
    });
  },
);
it("Recovery overlay stays isolated from Updates and closes without dispatch", async () => {
  const { host, c, f } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "general" }));
  vi.mocked(f.api.installedUpdate).mockClear();
  await act(async () => {
    f.emit("update", { phase: "idle", checkedAt: null });
    c.overlay("unresolved-actions");
  });
  expect(c.getSnapshot().overlay).toBe("unresolved-actions");
  const trigger = button(host, "Save support file…");
  trigger.focus();
  await act(async () => c.overlay("update-recovery"));
  expect(c.getSnapshot().overlay).toBe("update-recovery");
  const dialog = host.querySelector("dialog")!;
  expect(dialog.getAttribute("aria-label")).toBe("Update recovery");
  expect(dialog.textContent).toContain("No interrupted update needs recovery.");
  expect(dialog.textContent).not.toContain("No updates available");
  expect(dialog.querySelector(".update-check")).toBeNull();
  expect(host.querySelector("main")?.hasAttribute("inert")).toBe(true);
  await act(async () => button(dialog, "Done").click());
  expect(c.getSnapshot().overlay).toBe("none");
  expect(c.getSnapshot().destination).toMatchObject({
    area: "settings",
    page: "general",
  });
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.querySelector("main")?.hasAttribute("inert")).toBe(false);
  expect(document.activeElement).toBe(trigger);
  await act(async () => c.openUpdates());
  expect(f.api.openUpdates).toHaveBeenCalledOnce();
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it.each([
  { phase: "idle", checkedAt: null },
  { phase: "failed", code: "UPDATE_FAILED", recoveryRequired: false },
  {
    phase: "available",
    offer: "offer-a",
    version: "1.0",
    deferred: false,
    notes: "New features",
  },
  {
    phase: "ready",
    offer: "offer-a",
    version: "1.0",
    deferred: false,
    blockedBy: "WORK_PENDING",
  },
] satisfies WindowSnapshot["update"][])(
  "recovery overlay reports no interrupted update for %j without update controls",
  async (update) => {
    const { host, c, f } = await mount();
    vi.mocked(f.api.installedUpdate).mockClear();
    await act(async () => {
      f.emit("update", update);
      c.overlay("update-recovery");
    });
    const dialog = host.querySelector("dialog")!;
    expect(dialog.getAttribute("aria-label")).toBe("Update recovery");
    expect(dialog.textContent).toContain(
      "No interrupted update needs recovery.",
    );
    expect(dialog.textContent).not.toMatch(
      /Check for Updates|Download Update|Install and Relaunch|Skip This Version|Remind Me Later|Update settings|What’s new|WORK_PENDING/,
    );
    expect(dialog.querySelector(".update-check")).toBeNull();
    await act(async () => button(dialog, "Done").click());
    expect(c.getSnapshot().overlay).toBe("none");
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
  },
);

// B04 DOM fixtures: presentation and dispatch fences, not native recovery proof.
it("B04 keeps unfinished update diagnostics read-only", async () => {
  const { host, c, f } = await mount();
  vi.mocked(f.api.installedUpdate).mockClear();
  await act(async () => {
    f.emit("update", {
      phase: "failed",
      code: "RECOVERY_REQUIRED",
      recoveryRequired: true,
    });
    c.overlay("update-recovery");
  });
  const copy = host.querySelector("dialog")!.textContent!.replace(/\s+/gu, " ");
  expect(copy).toContain(
    "Viewing it does not resume the helper or repeat the update.",
  );
  expect(copy).toContain("Farol installs newer releases only.");
  expect(copy).not.toContain("Farol will quit");
  expect(copy).not.toContain("Recover");
  expect(copy).not.toContain("restart into the new version");
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
it("native menu preserves the current destination and downloaded update without another check", async () => {
  const { c, f } = await mount();
  await act(async () => {
    c.navigate({ area: "setup", setupStep: "connection" });
    f.emit("update", {
      phase: "ready",
      offer: "offer-a",
      version: "0.2.2",
      deferred: false,
      blockedBy: null,
    });
  });
  const destination = c.getSnapshot().destination;
  vi.mocked(f.api.installedUpdate).mockClear();
  await act(async () => openUpdates(f));
  expect(c.getSnapshot().destination).toEqual(destination);
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});
const boundedReady = {
  phase: "ready",
  offer: "offer-a",
  version: "1.0",
  deferred: false,
  blockedBy: null,
} as const;
it("B04 blocked current work fences the confirmed restart", async () => {
  const { c, f } = await mount();
  await act(async () =>
    f.emit("update", { ...boundedReady, blockedBy: "WORK_PENDING" }),
  );
  expect((await c.update("restart-confirmed", "1.0")).state).toBe("refused");
  expect(f.api.installedUpdate).not.toHaveBeenCalledWith({
    kind: "restart-confirmed",
    version: "1.0",
  });
});
it("B04 pending then unknown fences the confirmed restart", async () => {
  const { c, f } = await mount();
  const operation = deferred<unknown>();
  vi.mocked(f.api.installedUpdate).mockReturnValueOnce(operation.promise);
  await act(async () => f.emit("update", boundedReady));
  await act(async () => void c.update("restart-confirmed", "1.0"));
  expect(c.getSnapshot().intents.update?.state).toBe("pending");
  await act(async () => void c.update("restart-confirmed", "1.0"));
  await act(async () => operation.reject(new Error("reply lost")));
  expect(c.getSnapshot().intents.update?.state).toBe("unknown");
  await act(async () => c.update("restart-confirmed", "1.0"));
  expect(
    vi
      .mocked(f.api.installedUpdate)
      .mock.calls.filter(([command]) => command.kind === "restart-confirmed"),
  ).toHaveLength(1);
});

// Activity fixtures prove renderer projection only, not provider/native evidence.
async function activityFixture() {
  const mounted = await mount();
  await act(async () => {
    mounted.f.emit("tasks", { revision: 1, tasks: [task()] });
    for (const phase of ["completed", "outcome_unknown"] as const) {
      mounted.f.emit("event", {
        ownerId: "owner",
        sessionId: "task-1",
        taskId: "task-1",
        turnId: "task-1",
        generation: 1,
        at: phase === "completed" ? 100 : 200,
        kind: "turn.terminal",
        phase,
        code: phase === "completed" ? "COMPLETED" : "OUTCOME_UNKNOWN",
      });
    }
    mounted.c.navigate({ area: "activity", activityId: null });
  });
  return mounted;
}
async function filterActivity(host: Element, value: "all" | "attention") {
  const select = host.querySelector<HTMLSelectElement>(
    ".activity-filter select",
  )!;
  await act(async () => {
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
}
it("Activity uses one focused toolbar leaf with the recorded event label across history", async () => {
  const { host, c, f } = await activityFixture();
  const leaf = () =>
    host.querySelector<HTMLHeadingElement>(".toolbar-title h1");
  expect(leaf()?.textContent).toBe("Task 1");
  expect(leaf()?.tabIndex).toBe(-1);
  expect(document.activeElement).toBe(leaf());
  expect(host.querySelector(".activity-page h1")).toBeNull();
  await act(async () => {
    f.emit("tasks", {
      revision: 2,
      tasks: [{ ...task(), label: "New recorded work" }],
    });
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 300,
      kind: "turn.terminal",
      phase: "completed",
      code: "COMPLETED",
    });
  });
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  const newer = c.getSnapshot().destination.activityId;
  expect(leaf()?.textContent).toBe("New recorded work");
  await act(async () =>
    host.querySelectorAll<HTMLButtonElement>(".activity-row")[1]!.click(),
  );
  const older = c.getSnapshot().destination.activityId;
  expect(older).not.toBe(newer);
  expect(leaf()?.textContent).toBe("Task 1");
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination.activityId).toBe(newer);
  expect(leaf()?.textContent).toBe("New recorded work");
  await act(async () => button(host, "Forward").click());
  expect(c.getSnapshot().destination.activityId).toBe(older);
  expect(leaf()?.textContent).toBe("Task 1");
  expect(f.api.task).not.toHaveBeenCalled();
  expect(f.api.configure).not.toHaveBeenCalled();
});
it("Activity toolbar leaf follows the visible filter rather than an excluded selected event", async () => {
  const { host, f } = await activityFixture();
  await act(async () =>
    host.querySelectorAll<HTMLButtonElement>(".activity-row")[1]!.click(),
  );
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Task 1");
  await filterActivity(host, "attention");
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Activity");
  expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
    "Selected event is outside this filter",
  );
  await act(async () => button(host, "Show all activity").click());
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Task 1");
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
  expect(f.api.task).not.toHaveBeenCalled();
});
it("Activity toolbar leaf does not invent a label for a missing event", async () => {
  const { host, c } = await activityFixture();
  await act(async () =>
    c.navigate({ area: "activity", activityId: "missing" }),
  );
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Activity");
  expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
    "Event no longer available",
  );
  expect(host.querySelector(".activity-page h1")).toBeNull();
});
it("Activity toolbar leaf names an empty view without a duplicated content heading", async () => {
  const { host, c } = await mount();
  await act(async () => c.navigate({ area: "activity", activityId: null }));
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Activity");
  expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
    "No activity yet",
  );
  expect(host.querySelector(".activity-page h1")).toBeNull();
  await filterActivity(host, "attention");
  expect(host.querySelector(".toolbar-title h1")?.textContent).toBe("Activity");
  expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
    "No events need attention",
  );
});
it("Activity in-page list filters actual unknown metadata and keeps selection stable", async () => {
  const { host, c, f } = await activityFixture();
  expect(host.querySelector(".activity-event strong")?.textContent).toBe(
    "Outcome not confirmed",
  );
  expect(host.querySelectorAll(".activity-page .activity-row")).toHaveLength(2);
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "There is no confirmed successful or failed result.",
  );
  await act(async () =>
    host.querySelectorAll<HTMLButtonElement>(".activity-row")[1]!.click(),
  );
  const selectedId = c.getSnapshot().destination.activityId;
  await filterActivity(host, "attention");
  expect(host.querySelectorAll(".activity-row")).toHaveLength(1);
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "Selected event is outside this filter",
  );
  expect(c.getSnapshot().destination.activityId).toBe(selectedId);
  await act(async () => button(host, "Show all activity").click());
  expect(host.querySelector(".activity-event strong")?.textContent).toBe(
    "Completed event",
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "A completed result was recorded.",
  );
  expect(
    host.querySelector(".activity-identifiers")?.hasAttribute("open"),
  ).toBe(false);
  expect(f.api.task).not.toHaveBeenCalled();
  expect(f.api.configure).not.toHaveBeenCalled();
});
it("Activity back and forward retain exact event identity after new events arrive", async () => {
  const { host, c, f } = await activityFixture();
  const rows = [...host.querySelectorAll<HTMLButtonElement>(".activity-row")];
  await act(async () => rows[1]!.click());
  const first = c.getSnapshot().destination.activityId;
  await act(async () => rows[0]!.click());
  const second = c.getSnapshot().destination.activityId;
  await act(async () =>
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 300,
      kind: "turn.terminal",
      phase: "completed",
      code: "COMPLETED",
    }),
  );
  expect(c.getSnapshot().destination.activityId).toBe(second);
  await act(async () => button(host, "Back").click());
  expect(c.getSnapshot().destination.activityId).toBe(first);
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "A completed result was recorded.",
  );
  await act(async () => button(host, "Forward").click());
  expect(c.getSnapshot().destination.activityId).toBe(second);
  expect(
    host.querySelector('.activity-row[aria-current="page"] small')?.textContent,
  ).toContain("outcome unknown");
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
});
it("Activity distinguishes first-use, attention-empty and missing selection without substitution", async () => {
  const { host, c, f } = await mount();
  await act(async () => c.navigate({ area: "activity" }));
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "No activity yet",
  );
  await filterActivity(host, "attention");
  expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
    "No events need attention",
  );
  expect(host.querySelector(".activity-empty p")?.textContent).toContain(
    "Choose All activity",
  );
  await filterActivity(host, "all");
  await act(async () => {
    f.emit("tasks", { revision: 1, tasks: [task()] });
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 100,
      kind: "turn.terminal",
      phase: "completed",
      code: "COMPLETED",
    });
  });
  await filterActivity(host, "attention");
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "No events need attention",
  );
  await filterActivity(host, "all");
  await act(async () =>
    c.navigate({ area: "activity", activityId: "expired-event" }),
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "Its absence does not establish an outcome.",
  );
  expect(host.querySelector(".activity-header")).toBeNull();
  expect(host.querySelector('.activity-row[aria-current="page"]')).toBeNull();
});
it.each(["page", "dialog"] as const)(
  "Activity Show all preserves %s focus when its button disappears",
  async (surface) => {
    const { host, c, f } = await mount();
    await act(async () => c.navigate({ area: "activity" }));
    await filterActivity(host, "attention");
    if (surface === "dialog") await act(async () => c.overlay("activity"));
    const container =
      surface === "dialog"
        ? host.querySelector("dialog")!
        : host.querySelector(".activity-page")!;
    const target =
      surface === "dialog"
        ? container.querySelector('button[aria-label="Close"]')
        : host.querySelector(".toolbar-title h1");
    const trigger = button(container, "Show all activity");
    trigger.focus();
    expect(document.activeElement).toBe(trigger);
    await act(async () => trigger.click());
    expect(host.contains(trigger)).toBe(false);
    expect(document.activeElement).toBe(target);
    expect(host.querySelector(".activity-empty h2")?.textContent).toBe(
      "No activity yet",
    );
    expect(f.api.task).not.toHaveBeenCalled();
    expect(f.api.configure).not.toHaveBeenCalled();
  },
);
it.each([
  "turn-reused",
  "task-replaced",
  "task-removed",
  "event-removed",
  "event-rebound",
  "stale",
  "offline",
  "observation-unavailable",
] as const)(
  "Activity rechecks View chat identity before rerender after %s",
  async (change) => {
    const { host, c, f } = await activityFixture();
    const captured = button(host, "View chat");
    const before = c.getSnapshot();
    const selected = before.activity.at(-1)!;
    let latest: WindowSnapshot = before;
    if (change === "stale") latest = { ...before, status: "stale" };
    else if (change === "offline") latest = { ...before, runtime: "starting" };
    else if (change === "event-removed") latest = { ...before, activity: [] };
    else if (change === "event-rebound")
      latest = {
        ...before,
        activity: before.activity.map((event) =>
          event.id === selected.id
            ? { ...event, turnId: "another-turn" }
            : event,
        ),
      };
    else
      latest = {
        ...before,
        tasks: {
          revision: before.tasks.revision + 1,
          tasks:
            change === "task-removed"
              ? []
              : [
                  {
                    ...before.tasks.tasks[0]!,
                    ...(change === "task-replaced"
                      ? { taskId: "replacement-task" }
                      : change === "turn-reused"
                        ? { turnId: "replacement-turn" }
                        : {
                            agent: {
                              phase: "running",
                              workspaceId: "approved",
                              parentDelivery: "not_applicable",
                              workspaceEnforcement: "verified",
                              resultAvailable: false,
                              observation: "unavailable",
                            },
                          }),
                  },
                ],
        },
      };
    const navigate = vi.spyOn(c, "navigate");
    const read = vi.spyOn(c, "getSnapshot").mockReturnValue(latest);
    await act(async () => captured.click());
    read.mockRestore();
    expect(navigate).not.toHaveBeenCalled();
    expect(c.getSnapshot().destination.area).toBe("activity");
    expect(f.api.task).not.toHaveBeenCalled();
    expect(f.api.configure).not.toHaveBeenCalled();
  },
);
it("Activity View chat opens the same currently observed task without dispatching work", async () => {
  const { host, c, f } = await activityFixture();
  await act(async () => button(host, "View chat").click());
  expect(c.getSnapshot().destination).toMatchObject({
    area: "chatgpt",
    taskId: "task-1",
  });
  expect(f.api.task).not.toHaveBeenCalled();
  expect(f.api.configure).not.toHaveBeenCalled();
});
it.each(["turn reuse", "task removal", "task replacement"] as const)(
  "Activity retains historical inspection without opening another chat after %s",
  async (change) => {
    const { host, c, f } = await activityFixture();
    await act(async () =>
      host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
    );
    const selectedId = c.getSnapshot().destination.activityId;
    const recorded = c
      .getSnapshot()
      .activity.find((event) => event.id === selectedId)!;
    await act(async () =>
      f.emit("tasks", {
        revision: 2,
        tasks:
          change === "task removal"
            ? []
            : [
                {
                  ...task(
                    change === "task replacement"
                      ? "replacement-task"
                      : "task-1",
                  ),
                  turnId: "replacement-turn",
                  label: "Different work",
                },
              ],
      }),
    );
    expect(
      c.getSnapshot().activity.find((event) => event.id === selectedId),
    ).toBe(recorded);
    expect(host.querySelector(".toolbar-title h1")?.textContent).toBe(
      recorded.label,
    );
    expect(host.querySelector(".activity-page")?.textContent).toContain(
      "Outcome not confirmed",
    );
    expect(host.querySelector(".activity-page")?.textContent).toContain(
      "There is no confirmed successful or failed result.",
    );
    expect(host.querySelector(".activity-page")?.textContent).toContain(
      "Chat no longer available here",
    );
    expect(c.getSnapshot().destination.activityId).toBe(selectedId);
    expect(
      [...host.querySelectorAll("button")].some(
        (item) => item.textContent === "View chat",
      ),
    ).toBe(false);
    expect(f.api.task).not.toHaveBeenCalled();
    expect(f.api.configure).not.toHaveBeenCalled();
  },
);
it("Activity retains legacy Home event inspector routing", async () => {
  const { host, c } = await activityFixture();
  await act(async () => c.overlay("activity"));
  expect(host.querySelector("dialog")?.textContent).toContain(
    "What was recorded",
  );
  await act(async () => button(host, "Close").click());
  expect(c.getSnapshot().overlay).toBe("none");
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
});
it("Activity rail collapse keeps inline filters and keyboard details usable", async () => {
  const { host, c } = await activityFixture();
  await act(async () => c.toggleSidebar(true));
  expect(host.querySelector("main")?.hasAttribute("inert")).toBe(false);
  await act(async () =>
    host
      .querySelector<HTMLButtonElement>(".activity-page .activity-row")!
      .click(),
  );
  expect(c.getSnapshot().sidebar).toBe("rail");
  expect(host.querySelector("main")?.hasAttribute("inert")).toBe(false);
  expect(host.querySelectorAll(".activity-page .activity-row")).toHaveLength(2);
  expect(document.activeElement).toBe(host.querySelector(".toolbar-title h1"));
  await filterActivity(host, "attention");
  expect(host.querySelectorAll(".activity-page .activity-row")).toHaveLength(1);
});

it.each([
  ["cancelled", "Work cancelled"],
  ["failed", "Recorded event"],
] as const)(
  "Activity summarizes a recorded %s without inventing success or recovery",
  async (phase, summary) => {
    const { host, f } = await activityFixture();
    await act(async () =>
      f.emit("event", {
        ownerId: "owner",
        sessionId: "task-1",
        taskId: "task-1",
        turnId: "task-1",
        generation: 1,
        at: 400,
        kind: "turn.terminal",
        phase,
        code: phase.toUpperCase(),
      }),
    );
    expect(host.querySelector(".activity-event strong")?.textContent).toBe(
      summary,
    );
    expect(host.querySelector(".activity-facts")?.textContent).toContain(
      phase.toUpperCase(),
    );
    expect(host.querySelector(".activity-event p")?.textContent).toBe(
      "This event does not establish successful task completion.",
    );
  },
);

it("Activity shows only recorded operation data and never promotes a computer event to task success", async () => {
  const { host, c, f } = await activityFixture();
  await act(async () => {
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 400,
      kind: "computer.requested",
      callId: "call-1",
      operation: "workspace.read",
    });
  });
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  expect(host.querySelector(".activity-event strong")?.textContent).toBe(
    "Computer operation requested",
  );
  expect(
    host.querySelector(".activity-event time")?.getAttribute("datetime"),
  ).toBe(new Date(400).toISOString());
  expect(host.querySelector(".activity-facts")?.textContent).toContain(
    "computer.requested",
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "workspace.read",
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "This event does not establish successful task completion.",
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "Not recorded",
  );
  const before = c.getSnapshot().activity.length;
  await act(async () =>
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 401,
      kind: "text.delta",
      sequence: 1,
      text: "fixture transcript excluded from activity",
    }),
  );
  expect(c.getSnapshot().activity).toHaveLength(before);
  expect(host.textContent).not.toContain(
    "fixture transcript excluded from activity",
  );
  await act(async () =>
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: 402,
      kind: "computer.completed",
      callId: "call-1",
    }),
  );
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  expect(host.querySelector(".activity-event strong")?.textContent).toBe(
    "Recorded event",
  );
  expect(host.querySelector(".activity-event p")?.textContent).toBe(
    "This event does not establish successful task completion.",
  );
});
it("Activity remains usable for a recorded timestamp outside the Date range", async () => {
  const { host, f } = await activityFixture();
  await act(async () =>
    f.emit("event", {
      ownerId: "owner",
      sessionId: "task-1",
      taskId: "task-1",
      turnId: "task-1",
      generation: 1,
      at: Number.MAX_VALUE,
      kind: "turn.terminal",
      phase: "failed",
      code: "FAILED",
    }),
  );
  await act(async () =>
    host.querySelector<HTMLButtonElement>(".activity-row")!.click(),
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "Time unavailable",
  );
  expect(host.querySelector(".activity-page")?.textContent).toContain(
    "This event does not establish successful task completion.",
  );
});

it("Activity preserves search-trigger focus when an unrelated dialog is dismissed", async () => {
  const { host } = await activityFixture();
  const trigger = button(host, "Find a page");
  trigger.focus();
  await act(async () => trigger.click());
  await act(async () => button(host, "Close").click());
  expect(document.activeElement).toBe(trigger);
});

it("retired Updates is absent from Settings navigation and page search", async () => {
  const { host, c } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "general" }));
  expect(
    host.querySelector('nav[aria-label="Settings navigation"]'),
  ).not.toBeNull();
  expect(
    [
      ...host.querySelectorAll('nav[aria-label="Settings navigation"] button'),
    ].some((node) => node.textContent?.trim() === "Updates"),
  ).toBe(false);
  expect(host.querySelector(".settings-page")?.textContent).not.toContain(
    "Update status",
  );
  await act(async () => c.overlay("search"));
  const input = host.querySelector<HTMLInputElement>(
    'dialog input[aria-label="Find a page"]',
  )!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, "Updates");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(
    host.querySelector("dialog .search-results")?.textContent,
  ).not.toContain("Updates");
});
it.each<WindowSnapshot["update"]>([
  { phase: "checking" },
  { phase: "downloading" },
  { phase: "failed", code: "UPDATE_HANDOFF_UNKNOWN", recoveryRequired: false },
])(
  "native menu opens $phase without replacing it with another check",
  async (update) => {
    const { c, f } = await mount();
    await act(async () => f.emit("update", update));
    vi.mocked(f.api.installedUpdate).mockClear();
    await act(async () => openUpdates(f));
    expect(f.api.openUpdates).toHaveBeenCalledOnce();
    expect(c.getSnapshot().update).toEqual(update);
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
  },
);
it("menu checks once immediately and suppresses concurrent checks", async () => {
  const { c, f } = await mount();
  const pending = deferred<unknown>();
  vi.mocked(f.api.installedUpdate)
    .mockClear()
    .mockReturnValueOnce(pending.promise);
  await act(async () => {
    openUpdates(f);
    openUpdates(f);
  });
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "check",
  });
  await act(async () => pending.resolve({ phase: "idle", checkedAt: 1000 }));
  expect(c.getSnapshot().update).toMatchObject({ checkedAt: 1000 });
  await act(async () => openUpdates(f));
  expect(f.api.installedUpdate).toHaveBeenCalledTimes(2);
});

it("saves automatic download-and-install consent in both directions without restarting", async () => {
  const { c, f } = await mount();
  const off: WindowSnapshot["update"] = {
    phase: "idle",
    checkedAt: 1000,
    automaticUpdatePreference: {
      status: "confirmed",
      scope: "download-and-install",
      enabled: false,
    },
  };
  const on: WindowSnapshot["update"] = {
    ...off,
    automaticUpdatePreference: {
      status: "confirmed",
      scope: "download-and-install",
      enabled: true,
    },
  };
  await act(async () => f.emit("update", off));
  vi.mocked(f.api.installedUpdate).mockClear().mockResolvedValueOnce(on);
  await act(async () => c.setAutomaticDownloads(true));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "set-automatic-update-preference",
    scope: "download-and-install",
    enabled: true,
  });
  vi.mocked(f.api.installedUpdate).mockResolvedValueOnce(off);
  await act(async () => c.setAutomaticDownloads(false));
  expect(f.api.installedUpdate).toHaveBeenLastCalledWith({
    kind: "set-automatic-update-preference",
    scope: "download-and-install",
    enabled: false,
  });
  expect(f.api.installedUpdate).toHaveBeenCalledTimes(2);
});
it("retains an unknown automatic preference without permitting another save", async () => {
  const { c, f } = await mount();
  const off: WindowSnapshot["update"] = {
    phase: "idle",
    checkedAt: 1000,
    automaticUpdatePreference: {
      status: "confirmed",
      scope: "download-and-install",
      enabled: false,
    },
  };
  await act(async () => f.emit("update", off));
  vi.mocked(f.api.installedUpdate)
    .mockClear()
    .mockResolvedValueOnce({
      ...off,
      automaticUpdatePreference: {
        status: "unknown",
        enabled: false,
        code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      },
    });
  await act(async () => c.setAutomaticDownloads(true));
  expect(c.getSnapshot().intents["update-automatic-downloads"]?.state).toBe(
    "unknown",
  );
  await act(async () => c.setAutomaticDownloads(true));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "set-automatic-update-preference",
    scope: "download-and-install",
    enabled: true,
  });
});

it("normal update recovery stays separate from Unresolved actions", async () => {
  const { host, c, f } = await mount();
  await act(async () =>
    f.emit("update", {
      phase: "failed",
      code: "UPDATE_HANDOFF_UNKNOWN",
      recoveryRequired: true,
    }),
  );
  vi.mocked(f.api.installedUpdate).mockClear();
  const destination = c.getSnapshot().destination;
  await act(async () => c.overlay("unresolved-actions"));
  expect(c.getSnapshot().destination).toBe(destination);
  await act(async () => c.overlay("update-recovery"));
  expect(c.getSnapshot().overlay).toBe("update-recovery");
  expect(host.querySelector("dialog")?.textContent).not.toContain("Recover");
  expect(host.querySelector("dialog")?.textContent).not.toContain(
    "stays closed until recovery completion",
  );
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
});

it("native menu rechecks an available release while its rail opens the saved offer directly", async () => {
  const { host, f, c } = await mount();
  await act(async () =>
    f.emit("update", {
      phase: "available",
      offer: "offer-a",
      version: "0.2.2",
      deferred: false,
    }),
  );
  vi.mocked(f.api.installedUpdate).mockClear();
  await act(async () => button(host, "Update available").click());
  expect(f.api.openUpdates).toHaveBeenCalledOnce();
  expect(f.api.installedUpdate).not.toHaveBeenCalled();
  vi.mocked(f.api.installedUpdate).mockResolvedValueOnce({
    phase: "idle",
    checkedAt: 1000,
  });
  await act(async () => openUpdates(f));
  expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
    kind: "check",
  });
  expect(c.getSnapshot().update).toMatchObject({ checkedAt: 1000 });
});

it.each([
  "UPDATE_WORK_PENDING",
  "UPDATE_CONNECTOR_ACTIVE",
  "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
  "UPDATE_RESTORE_NOT_READY",
])(
  "menu safely rechecks %s with automatic installation off and restores manual installation",
  async (blockedBy) => {
    const { f, c } = await mount();
    const ready: WindowSnapshot["update"] = {
      phase: "ready",
      offer: "offer-a",
      version: "0.2.3",
      deferred: false,
      blockedBy,
      automaticUpdatePreference: {
        status: "confirmed",
        scope: "download-and-install",
        enabled: false,
      },
    };
    await act(async () => f.emit("update", ready));
    expect(confirmedRestartAllowed(c.getSnapshot().update)).toBe(true);
    const pending = deferred<unknown>();
    vi.mocked(f.api.installedUpdate)
      .mockClear()
      .mockReturnValueOnce(pending.promise);
    await act(async () => {
      openUpdates(f);
      openUpdates(f);
    });
    expect(f.api.installedUpdate).toHaveBeenCalledExactlyOnceWith({
      kind: "check",
    });
    await act(async () => pending.resolve({ ...ready, blockedBy: null }));
    expect(c.getSnapshot().update).toMatchObject({
      phase: "ready",
      offer: "offer-a",
      version: "0.2.3",
      blockedBy: null,
    });
    expect(confirmedRestartAllowed(c.getSnapshot().update)).toBe(true);
    expect(automaticUpdateEnabled(c.getSnapshot().update)).toBe(false);
    expect(f.api.installedUpdate).toHaveBeenCalledTimes(1);
  },
);
it.each([
  null,
  "TASK_OUTCOME_UNKNOWN",
  "UPDATE_BROWSER_STATE_UNKNOWN",
  "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
  "UPDATE_UNCLASSIFIED",
])(
  "menu keeps ready %s without clearing a retained or unqualified state",
  async (blockedBy) => {
    const { f, c } = await mount();
    const ready: WindowSnapshot["update"] = {
      phase: "ready",
      offer: "offer-a",
      version: "0.2.3",
      deferred: false,
      blockedBy,
    };
    await act(async () => f.emit("update", ready));
    vi.mocked(f.api.installedUpdate).mockClear();
    await act(async () => openUpdates(f));
    expect(f.api.installedUpdate).not.toHaveBeenCalled();
    expect(c.getSnapshot().update).toEqual(ready);
  },
);

it("one sidebar expands to labels and collapses to a permanent rail on every area", async () => {
  const { host, c, f } = await mount();
  expect(host.querySelectorAll('nav[aria-label="Sections"]')).toHaveLength(1);
  expect(
    host.querySelector('.contextual-sidebar,.sidebar-scrim,[role="separator"]'),
  ).toBeNull();
  expect(
    host
      .querySelector<HTMLElement>(".desktop")
      ?.style.getPropertyValue("--rail-width"),
  ).toBe("214px");
  const toggle = button(host, "Collapse sidebar");
  toggle.focus();
  await act(async () => toggle.click());
  expect(
    host
      .querySelector<HTMLElement>(".desktop")
      ?.style.getPropertyValue("--rail-width"),
  ).toBe("62px");
  expect(document.activeElement).toBe(toggle);
  expect(localStorage.getItem("farol.sidebar.v2")).toBe("rail");
  for (const area of ["home", "activity", "setup", "settings"] as const) {
    await act(async () => c.navigate({ area }));
    expect(host.querySelector(".rail")).toBeTruthy();
    expect(
      host.querySelector('.rail-version[aria-label$="build details"]'),
    ).toBeTruthy();
    expect(host.querySelector(".rail-version-compact")?.textContent).toMatch(
      /^\d+\.\d+\.\d+/u,
    );
    expect(
      host
        .querySelector('.rail [aria-current="page"]')
        ?.getAttribute("aria-label"),
    ).toBe(
      {
        home: "Home",
        activity: "Activity",
        setup: "Setup",
        settings: "General",
      }[area],
    );
  }
  expect(f.api.configure).not.toHaveBeenCalled();
  expect(f.api.task).not.toHaveBeenCalled();
});
it("restores the label preference while ignoring retired width and malformed preferences", async () => {
  localStorage.setItem("farol.sidebar.v2", "rail");
  localStorage.setItem("farol.sidebar.width", "999999");
  const { host } = await mount();
  expect(button(host, "Expand sidebar").getAttribute("aria-expanded")).toBe(
    "false",
  );
  expect(
    host
      .querySelector<HTMLElement>(".desktop")
      ?.style.getPropertyValue("--rail-width"),
  ).toBe("62px");
});
it("compact collapse keeps the expanded preference and never opens a page-list overlay", async () => {
  const old = window.innerWidth;
  const { host, c } = await mount(bootstrap(), () =>
    isCompactShell(window.innerWidth),
  );
  try {
    await act(async () => {
      window.innerWidth = 620;
      window.dispatchEvent(new Event("resize"));
    });
    expect(
      host
        .querySelector<HTMLElement>(".desktop")
        ?.style.getPropertyValue("--rail-width"),
    ).toBe("58px");
    expect(c.getSnapshot().sidebar).toBe("full");
    expect(localStorage.getItem("farol.sidebar.v2")).toBe("full");
    expect(host.querySelector(".sidebar-overlay,.sidebar-scrim")).toBeNull();
    expect(host.querySelector("main")?.hasAttribute("inert")).toBe(false);
    await act(async () => {
      window.innerWidth = 1100;
      window.dispatchEvent(new Event("resize"));
    });
    expect(button(host, "Collapse sidebar").getAttribute("aria-expanded")).toBe(
      "true",
    );
  } finally {
    await act(async () => {
      window.innerWidth = old;
      window.dispatchEvent(new Event("resize"));
    });
  }
});
it("Setup keeps navigation stable and shows incomplete current checks", async () => {
  const { host, c } = await mount(bootstrap());
  await act(async () => c.toggleSidebar(false));
  await act(async () => c.navigate({ area: "setup", setupStep: "connection" }));
  expect(
    host
      .querySelector('.rail [aria-current="page"]')
      ?.getAttribute("aria-label"),
  ).toBe("Setup");
  expect(host.querySelector(".setup-progress")).toBeTruthy();
  expect(button(host, "Continue").disabled).toBe(true);
  expect(button(host, "Back")).toBeTruthy();
  expect(
    host.querySelector('.rail [aria-label="Setup"]')?.getAttribute("title"),
  ).toBe("Setup · Current page");
  expect(
    host.querySelector('.rail [aria-label="Setup"] .setup-count')?.textContent,
  ).toBe("0 of 4");
  await act(async () => c.navigate({ area: "setup", setupStep: "overview" }));
  expect(
    host.querySelector('.rail [aria-label="Setup"] .setup-count')?.textContent,
  ).toBe("0 of 4");
  expect(
    host
      .querySelector('.rail [aria-label="Setup"]')
      ?.getAttribute("aria-describedby"),
  ).toBe("setup-check-count");
});
it("does not reopen completed Setup when the saved connection is offline", async () => {
  const data = completedBootstrap();
  data.configuration.settings = readySettings();
  data.configuration.settings.setup.journey.dismissed = true;
  data.configuration.settings.connectors.secureMcp.runtime = null;
  const { host } = await mount(data);
  const setup = host.querySelector('.rail [aria-label="Setup"]')!;
  expect(setup.querySelector(".setup-count")).toBeNull();
  expect(setup.getAttribute("title")).toBe("Setup · Open page");
});
it("keeps the tunnel Connected while a challenge-scoped connection test is in flight", async () => {
  const data = completedBootstrap();
  data.configuration.settings = readySettings();
  const { host, c, f } = await mount(data);
  const wait = deferred<unknown>();
  vi.mocked(f.api.configure).mockImplementation((command) =>
    command.kind === "connector.verify-app"
      ? wait.promise
      : Promise.resolve({ ok: true, snapshot: data.configuration }),
  );
  let pending!: ReturnType<typeof c.configure>;
  await act(async () => {
    pending = c.configure(
      { kind: "connector.verify-app" },
      `settings:connector.verify-app:${"a".repeat(64)}`,
    );
  });
  const setup = host.querySelector('.rail [aria-label="Setup"]')!;
  expect(setup.querySelector(".setup-count")).toBeNull();
  expect(setup.getAttribute("title")).toBe("Setup · Open page");
  expect(
    host.querySelector('.rail-connection[data-connected="true"]'),
  ).toBeTruthy();
  expect(
    host.querySelector('.rail-connection[data-checking="true"]'),
  ).toBeNull();
  expect(host.querySelector(".rail-connection")?.textContent).toBe("Connected");
  await act(async () => {
    wait.resolve({ ok: true, snapshot: data.configuration });
    await pending;
  });
});
it("View-menu sidebar command shares the toggle owner and keeps focused controls usable", async () => {
  const { host, c, f } = await mount();
  const trigger = button(host, "Collapse sidebar");
  trigger.focus();
  await act(async () =>
    f.emit("action", {
      action: "toggle-sidebar",
      source: "sidebar-command",
      eventId: crypto.randomUUID(),
      authWindowGeneration: null,
    }),
  );
  expect(c.getSnapshot().sidebar).toBe("rail");
  expect(button(host, "Expand sidebar")).toBe(trigger);
  expect(document.activeElement).toBe(trigger);
  expect(trigger.title).toContain("⌃⌘S");
  expect(host.querySelector(".sidebar-overlay")).toBeNull();
});
it("Settings replaces the main rail and normal ChatGPT has no extra conversations button", async () => {
  const { host, c } = await mount();
  await act(async () => c.navigate({ area: "settings", page: "appearance" }));
  expect(host.querySelector('.rail [aria-current="page"]')?.textContent).toBe(
    "Appearance",
  );
  expect(host.querySelector('nav[aria-label="Settings navigation"]')).toBe(
    host.querySelector(".rail"),
  );
  expect(host.querySelector("main .settings-sections")).toBeNull();
  expect(host.querySelector('.rail [aria-label="Home"]')).toBeNull();
  await act(async () => button(host, "Back to Farol").click());
  expect(c.getSnapshot().destination.area).toBe("home");
  await act(async () => c.navigate({ area: "chatgpt" }));
  expect(host.querySelector(".toolbar .chat-conversations-trigger")).toBeNull();
});

// DOM/transport fixtures only. Root owns real native bounds and stacking checks.
it.each([false, true])(
  "sign-in keeps one shell and its own explicit return (compact: %s)",
  async (compact) => {
    const { host, c, f } = await mount(completedBootstrap(), () => compact);
    await act(async () => c.navigate({ area: "setup", setupStep: "signin" }));
    await act(async () =>
      c.configure(
        { kind: "chatgpt.open-sign-in" },
        "settings:chatgpt.open-sign-in:",
      ),
    );
    expect(c.getSnapshot().destination.area).toBe("chatgpt");
    expect(host.querySelectorAll('nav[aria-label="Sections"]')).toHaveLength(1);
    expect(
      host
        .querySelector('.rail [aria-label="ChatGPT"]')
        ?.getAttribute("aria-current"),
    ).toBe("page");
    expect(host.querySelector(".setup-page")).toBeNull();
    expect(host.querySelector(".sign-in-context")?.textContent).toContain(
      "Setup · Sign in",
    );
    expect(host.querySelectorAll(".connection-check-return")).toHaveLength(1);
    await act(async () => {
      f.emit("route", { state: "failed" });
      f.emit("action", {
        action: "sign-in-returned",
        source: "auth-window-closed",
        authWindowGeneration: 1,
        eventId: crypto.randomUUID(),
      });
      await c.refresh();
    });
    expect(c.getSnapshot().destination.area).toBe("chatgpt");
    expect(host.querySelector('main [role="alert"]')?.textContent).toContain(
      "page failed to load",
    );
    await act(async () => button(host, "Back to setup").click());
    expect(c.getSnapshot().destination).toMatchObject({
      area: "setup",
      setupStep: "signin",
    });
    expect(host.querySelector(".sign-in-context")).toBeNull();
    // A separately requested attachment check keeps its own return destination.
    await act(async () =>
      c.navigate({ area: "chatgpt", connectionCheckReturn: true }),
    );
    await act(async () => button(host, "Back to setup").click());
    expect(c.getSnapshot().destination).toMatchObject({
      area: "setup",
      setupStep: "attachment",
    });
    expect(f.api.task).not.toHaveBeenCalled();
  },
);

it("retains the permanent ChatGPT rail and browser layout while Computer is unready", async () => {
  const { host, c, f, root } = await mount();
  vi.mocked(f.api.bootstrap).mockResolvedValueOnce({
    ...bootstrap(),
    runtimeState: "starting",
  });
  await act(async () => c.refresh());
  await act(async () => {
    button(host, "ChatGPT").click();
  });
  expect(
    host.querySelector('.rail [aria-label="ChatGPT"][aria-current="page"]'),
  ).not.toBeNull();
  expect(vi.mocked(f.api.layout).mock.calls.at(-1)?.slice(0, 3)).toEqual([
    "browser",
    "",
    false,
  ]);
  await act(async () => {
    f.emit("route", { state: "failed" });
    root.render(null);
  });
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  expect(host.querySelector("header")?.textContent).toContain(
    "ChatGPT page load failed",
  );
  expect(host.textContent).not.toContain("Sign-in checked");
  expect(host.textContent).not.toContain(
    "Connected — ChatGPT can reach this Mac",
  );
  expect(f.api.configure).toHaveBeenCalledExactlyOnceWith({
    kind: "chatgpt.present-browser",
  });
  expect(f.api.task).not.toHaveBeenCalled();
  await act(async () => c.overlay("update-recovery"));
  expect(vi.mocked(f.api.layout).mock.calls.at(-1)?.[5]).toBe("task-menu");
  await act(async () => c.dismissOverlay());
  expect(vi.mocked(f.api.layout).mock.calls.at(-1)?.[5]).toBe("none");
  await act(async () => c.navigate({ area: "home" }));
  await act(async () => c.travel(-1));
  expect(c.getSnapshot().destination.area).toBe("chatgpt");
  expect(f.api.configure).toHaveBeenCalledTimes(1);
});

it("shows a connected local tunnel separately from an uncertain app check", async () => {
  const data = completedBootstrap();
  const settings = readySettings();
  settings.setup.connect.outcomeUnknown = true;
  settings.connectors.secureMcp.appVerificationPending = true;
  settings.setup.journey.dismissed = true;
  data.configuration.settings = settings;
  const h = await mount(data);
  expect(h.host.querySelector(".rail-connection")?.textContent).toBe(
    "Connected",
  );
  expect(
    h.host.querySelector('.rail-connection[data-connected="true"]'),
  ).toBeTruthy();
  expect(h.host.textContent).not.toContain(
    "Connected — ChatGPT can reach this Mac",
  );
  expect(h.host.querySelector(".notification-count")).toBeNull();
  expect(
    vi
      .mocked(h.f.api.configure)
      .mock.calls.some(([command]) => command.kind === "connector.verify-app"),
  ).toBe(false);
});

it("keeps a live workspace chooser out of attention until its result is unknown", async () => {
  const { f, c, host } = await mount();
  let reply!: (value: unknown) => void;
  vi.mocked(f.api.configure).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        reply = resolve;
      }),
  );
  let pending!: ReturnType<WindowController["configure"]>;
  await act(async () => {
    pending = c.configure(
      { kind: "computer.choose-workspace" },
      "settings:computer.choose-workspace:",
    );
  });
  expect(
    c.getSnapshot().intents["settings:computer.choose-workspace:"]?.inFlight,
  ).toBe(true);
  expect(host.querySelector(".notification-count")).toBeNull();
  await act(async () => {
    reply({ ok: false, error: { code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" } });
    await pending;
  });
  expect(
    c.getSnapshot().intents["settings:computer.choose-workspace:"]?.inFlight,
  ).toBeUndefined();
  expect(host.querySelector(".notification-count")).toBeNull();
});

it("clears an unread earlier result from the toolbar that refused over it", async () => {
  const data = completedBootstrap();
  const { f, c, host } = await mount(data);
  const operationId = "66666666-6666-4666-8666-666666666666";
  vi.mocked(f.api.configure).mockImplementation(async (command) => {
    const snapshot = data.configuration;
    if (command.kind === "chatgpt.run-deep-test")
      return { ok: false, error: "CHATGPT_TASK_RESULT_UNREAD", snapshot };
    return command.kind === "chatgpt.recover-task-result"
      ? {
          ok: true,
          snapshot,
          evidence: {
            kind: "chatgpt.task-recovery",
            operationId,
            taskKind: "readonly",
            state: "outcome_unknown",
            code: null,
            deltaCount: 0,
            observedCharacters: 0,
            attachmentCount: 0,
            totalBytes: 0,
            stagingCleanup: null,
            conversationContinuity: "not_observed",
            redelivered: true,
            deliveryAckRequired: true,
          },
        }
      : { ok: true, snapshot };
  });
  await act(async () => c.navigate({ area: "chatgpt" }));
  await act(async () => c.overlay("connection-tests"));
  await act(async () => button(host, "Full check").click());
  expect(host.textContent).toContain("was never read");
  await act(async () => button(host, "Clear earlier result").click());
  expect(
    vi
      .mocked(f.api.configure)
      .mock.calls.slice(-2)
      .map(([command]) => command),
  ).toEqual([
    { kind: "chatgpt.recover-task-result" },
    { kind: "chatgpt.ack-task-result", operationId },
  ]);
  expect(host.textContent).toContain(
    "The earlier result is cleared. Choose Full check again.",
  );
});
