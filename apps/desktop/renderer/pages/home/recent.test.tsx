import { afterEach, expect, it } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import {
  event,
  mount,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";
import { Home } from "./home";
import { WindowController } from "../../../../../src/ui/renderer/controller";
import { fixture } from "../../../../../tests/renderer/fixture";
import type { ActivityEntry } from "../../../../../src/ui/renderer/contract";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("working Home has one status card, newest three events, and no empty attention section", async () => {
  const h = await mount({
    ...working(),
    activity: [
      event("old", 1),
      event("middle", 4),
      event("new", 7),
      event("last", 10),
    ],
  });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).toContain(
    "ChatGPT can reach this Mac · 1 workspace",
  );
  expect(h.host.querySelector(".home-attention")).toBeNull();
  expect(h.host.querySelector(".home-setup-card")).toBeNull();
  expect(
    [...h.host.querySelectorAll(".home-row-label")].map((e) => e.textContent),
  ).toEqual(["Event last", "Event new", "Event middle"]);
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.click("Show all");
  expect(h.c.getSnapshot().destination.area).toBe("activity");
});
it("opens the exact recent event in Activity without a command", async () => {
  const h = await mount({ ...working(), activity: [event("event-1", 1)] });
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-row")!.click(),
  );
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "activity",
    activityId: "event-1",
  });
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

const entries: ActivityEntry[] = [
  {
    id: "one",
    at: 1,
    source: "You",
    kind: "workspace.add",
    label: "workspace add",
    outcome: "done",
    target: { workspace: "Docs" },
    operation: "Docs",
    phase: "done",
    code: null,
    durationMs: 12,
    taskId: "",
    turnId: "",
    generation: 0,
  },
  {
    id: "two",
    at: 2,
    source: "ChatGPT",
    kind: "workspace.read",
    label: "workspace read",
    outcome: "unknown",
    target: { relativePath: "README.md" },
    operation: "README.md",
    phase: "outcome_unknown",
    code: "READ_UNCONFIRMED",
    durationMs: 2,
    taskId: "",
    turnId: "",
    generation: 0,
  },
  {
    id: "three",
    at: 3,
    source: "Codex",
    kind: "model.turn",
    label: "model turn",
    outcome: "pending",
    target: {},
    operation: null,
    phase: "pending",
    code: null,
    durationMs: 3,
    taskId: "",
    turnId: "",
    generation: 0,
  },
];

it("Home shows the same recorded operations while Setup is unfinished", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const state = c.getSnapshot();
  const configuration = state.configuration;
  if (configuration?.status !== "ready") throw Error("fixture settings");
  const snapshot = {
    ...state,
    configuration: {
      ...configuration,
      settings: {
        ...configuration.settings,
        setup: {
          ...configuration.settings.setup,
          chatgpt: { ...configuration.settings.setup.chatgpt, verified: null },
        },
      },
    },
    activity: entries,
  };
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () => root.render(<Home snapshot={snapshot} facade={c} />));
    expect(host.textContent).toContain("Finish setup");
    expect(host.textContent).toContain("Recent activity");
    expect(host.querySelectorAll(".home-recent .home-row")).toHaveLength(3);
    expect(host.querySelector(".home-recent .home-row")?.textContent).toContain(
      "model turn",
    );
  } finally {
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
  }
});

it("Home hides passive health and presents a nonzero process exit", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const snapshot = {
    ...c.getSnapshot(),
    activity: [
      {
        ...entries[0]!,
        id: "process",
        kind: "computer.process.terminal",
        label: "Process",
        exit: { kind: "code" as const, value: 126 },
      },
      {
        ...entries[0]!,
        id: "health",
        source: "Setup" as const,
        kind: "connection.health",
        label: "Passive health",
        at: 99,
      },
    ],
  };
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () => root.render(<Home snapshot={snapshot} facade={c} />));
    const recent = host.querySelector(".home-recent")!;
    expect(recent.textContent).toContain("Exit 126");
    expect(recent.textContent).not.toContain("Passive health");
    expect(recent.textContent).not.toContain("Done");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
