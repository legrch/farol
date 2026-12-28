import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { Home } from "../../src/ui/renderer/home";
import { computerSetup } from "../../apps/desktop/renderer/computer/connection/ready";
import { setupChecklist } from "../../apps/desktop/renderer/pages/setup/checklist";
import { WindowController } from "../../src/ui/renderer/controller";
import type {
  ActivityEntry,
  WindowSnapshot,
} from "../../src/ui/renderer/contract";
import { bootstrap, fixture, settings, task, deferred } from "./fixture";
import { readySettings } from "./setup-fixture";
import { connectionPresentation } from "../../apps/desktop/renderer/computer/connection/model";
import { unavailableConnectionStatus } from "../../apps/desktop/renderer/status";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
});
function working(): Partial<WindowSnapshot> {
  const buildId = bootstrap().build.buildId;
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return {
    configuration: { status: "ready", settings },
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 30_000,
      attention: false,
    },
    signInObservation: {
      observationId: "fixture",
      buildId,
      counter: 1,
      pending: false,
      state: "authenticated",
      binding: { documentGeneration: 0, sequence: 1 },
    },
    setupSignInCheck: {
      buildId,
      binding: { documentGeneration: 0, sequence: 1 },
    },
  };
}
it("keeps an existing current connection visible while a new verification is in flight", async () => {
  const f = fixture();
  const c = new WindowController(f.api);
  await c.start();
  const snapshot = { ...c.getSnapshot(), ...working() };
  const pending = {
    id: `settings:connector.verify-app:${"a".repeat(64)}`,
    state: "pending" as const,
    code: null,
    inFlight: true as const,
  };
  expect(connectionPresentation(snapshot, [pending]).text).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, connectionChecking: true }, [pending])
      .text,
  ).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, connectionChecking: true }).text,
  ).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, runtime: "starting" }, [pending])
      .text,
  ).not.toBe("Connected");
  const transport = unavailableConnectionStatus;
  expect(
    connectionPresentation(
      {
        ...snapshot,
        connectionStatus: {
          ...transport,
          state: "unavailable",
          validUntilMillis: Date.now() + 1000,
        },
      },
      [pending],
    ).text,
  ).not.toBe("Connected");
  c.dispose();
});
const event = (id: string, at: number): ActivityEntry => ({
  id,
  at,
  taskId: "task-1",
  turnId: "task-1",
  generation: 1,
  label: `Event ${id}`,
  kind: "task.phase",
  phase: "completed",
  operation: null,
  code: null,
});
async function mount(
  initial: Partial<WindowSnapshot> = {},
  selfTest = vi.fn(async () => undefined),
) {
  const f = fixture();
  const c = new WindowController({ ...f.api, selfTest });
  await c.start();
  let patch = initial;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  function View() {
    const value = useSyncExternalStore(c.subscribe, c.getSnapshot);
    return <Home snapshot={{ ...value, ...patch }} facade={c} />;
  }
  const render = () =>
    act(async () =>
      root.render(
        <StrictMode>
          <View />
        </StrictMode>,
      ),
    );
  await render();
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  return {
    f,
    c,
    host,
    selfTest,
    set: async (value: Partial<WindowSnapshot>) => {
      patch = value;
      await render();
    },
    click: async (label: string) => {
      const b = [...host.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === label,
      );
      expect(b, label).toBeTruthy();
      await act(async () => b!.click());
    },
  };
}
it("says why Farol no longer restarts the connection", async () => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  settings.connectors.secureMcp!.runtime = null;
  const h = await mount({
    ...working(),
    status: "current",
    runtime: "ready",
    connectionStatus: unavailableConnectionStatus,
    configuration: { status: "ready", settings, keepsStopping: true },
  });
  expect(h.host.textContent).toContain(
    "Your setup is saved. The connection keeps stopping. Farol tried three times in ten minutes; choose Connect to try again.",
  );
});
it("does not mount the deep test or read its history from Home", async () => {
  const h = await mount(working());
  expect(h.host.querySelector(".home-self-test")).toBeNull();
  expect(h.selfTest).not.toHaveBeenCalled();
});
it("shows only Finish setup and the four truthful steps when unfinished", async () => {
  const h = await mount();
  expect(h.host.querySelectorAll("section")).toHaveLength(1);
  expect(h.host.querySelectorAll(".home-setup-steps li")).toHaveLength(4);
  expect(h.host.querySelector('[aria-current="step"]')?.textContent).toContain(
    "Sign in to ChatGPT",
  );
  expect(h.host.textContent).not.toMatch(
    /Connection settings|Manage access|Check sign-in|Recent activity|Current work|Computer access|tunnel client|observation/,
  );
  expect(h.f.api.configure).not.toHaveBeenCalled();
  expect(h.f.api.task).not.toHaveBeenCalled();
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "signin",
  });
});
it("marks done/current/pending steps and continues at the first unfinished step", async () => {
  const value = working();
  const settings = readySettings(true);
  settings.connectors.secureMcp.runtime = null;
  settings.connectors.secureMcp.attachment = null;
  const h = await mount({
    ...value,
    configuration: { status: "ready", settings },
  });
  expect(h.host.querySelectorAll('[data-state="done"]')).toHaveLength(2);
  expect(h.host.querySelector('[aria-current="step"]')?.textContent).toContain(
    "Connect this Mac",
  );
  expect(h.host.querySelectorAll('[data-state="pending"]')).toHaveLength(1);
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination.setupStep).toBe("connection");
});
it("keeps Finish setup when all four checks pass without persisted completion", async () => {
  const value = working();
  const settings = readySettings(true);
  const h = await mount({
    ...value,
    configuration: { status: "ready", settings },
  });
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "overview",
  });
  expect(h.host.querySelectorAll('[data-state="done"]')).toHaveLength(4);
  expect(h.host.textContent).toContain("Finish setup");
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination.setupStep).toBe("attachment");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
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
it("keeps task attention and routes the same task without activating or retrying it", async () => {
  const failed = {
    ...task(),
    provider: "chatgpt" as const,
    lifecycle: "failed" as const,
  };
  const h = await mount({
    ...working(),
    tasks: { revision: 1, tasks: [failed] },
  });
  expect(h.host.querySelector(".home-attention")?.textContent).toContain(
    "Task 1",
  );
  // Latest controller state must still contain the same exact task.
  await act(async () => h.f.emit("tasks", { revision: 1, tasks: [failed] }));
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-attention button")!.click(),
  );
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "chatgpt",
    taskId: failed.taskId,
  });
  expect(h.f.api.task).not.toHaveBeenCalled();
});
it.each(["stale", "unavailable"] as const)(
  "does not claim working from %s records",
  async (status) => {
    const h = await mount({ ...working(), status });
    expect(h.host.textContent).toContain(
      "Setup complete · connection needs attention",
    );
    expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
      "Connected",
    );
  },
);
it("names a refused workspace check as a workspace problem, not a connection problem", async () => {
  const value = working();
  const id = `settings:computer.verify-workspace:${
    (value.configuration as { settings: ReturnType<typeof readySettings> })
      .settings.computer.workspaces[0]!.workspaceId
  }`;
  const h = await mount({
    ...value,
    status: "stale",
    intents: { [id]: { id, state: "refused", code: "WORKSPACE_PATH_REFUSED" } },
  });
  expect(h.host.textContent).toContain(
    "Setup complete · workspace needs attention",
  );
  expect(
    h.host.querySelector(".home-health-warning")?.getAttribute("aria-label"),
  ).toBe("Workspace needs attention");
  expect(h.host.textContent).not.toContain("connection needs attention");
});
it.each([
  ["connection-test:run", "Ping did not go through"],
  ["deep-test:run", "An action could not finish"],
])(
  "drops a refused %s attempt once a later one is applied",
  async (kind, row) => {
    const attempt = (n: number, state: "applied" | "refused") => {
      const id = `${kind}:${String(n).repeat(8)}-1111-4111-8111-111111111111`;
      return { [id]: { id, state, code: null } };
    };
    const answered = await mount({
      ...working(),
      intents: { ...attempt(1, "refused"), ...attempt(2, "applied") },
    });
    expect(answered.host.textContent).not.toContain(row);
    const open = await mount({
      ...working(),
      intents: { ...attempt(1, "applied"), ...attempt(2, "refused") },
    });
    expect(open.host.textContent).toContain(row);
  },
);
it.each([
  "settings:connector.discover-client:",
  "settings:connector.start:",
  "settings:connector.repair:",
  "settings:computer.check-folder:app",
])("drops a refused %s while its setup step passes", async (id) => {
  const intents = { [id]: { id, state: "refused" as const, code: null } };
  const h = await mount({ ...working(), intents });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("An action could not finish");
});
// The step still passes when a change the owner asked for did not happen.
it.each([
  "settings:connector.stop:",
  "settings:computer.remove-workspace:app",
  "settings:computer.update-access:app",
  "settings:computer.update-commands:app",
  "settings:computer.add-workspace:",
  "settings:connector.save-and-connect:",
  "settings:connector.select-chatgpt-app:",
])("keeps a refused %s although setup passes", async (id) => {
  const intents = { [id]: { id, state: "refused" as const, code: null } };
  const h = await mount({ ...working(), intents });
  expect(h.host.textContent).toContain("An action could not finish");
});
it("keeps a refused action whose setup step does not pass, or has none", async () => {
  const refused = (id: string) => ({
    [id]: { id, state: "refused" as const, code: null },
  });
  const value = working();
  const settings = (
    value.configuration as { settings: ReturnType<typeof readySettings> }
  ).settings;
  settings.connectors.secureMcp.attachment = null;
  for (const intents of [
    refused("settings:connector.verify-app:"),
    refused("settings:support.export:"),
  ]) {
    const h = await mount({ ...value, intents });
    expect(h.host.textContent).toContain("An action could not finish");
  }
});
it("says what stopped a refused Ping instead of sending to Setup", async () => {
  const id = "connection-test:run:11111111-1111-4111-8111-111111111111";
  const h = await mount({
    ...working(),
    intents: {
      [id]: { id, state: "refused", code: "CONNECTION_CHECK_BLOCKED" },
    },
  });
  expect(h.host.textContent).toContain("Ping did not go through");
  expect(h.host.textContent).toContain(
    "Farol's check record refused this ping.",
  );
  expect(h.host.textContent).not.toContain("Review setup");
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("Ping did not go through"),
  )!;
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe("activity");
});
it("keeps a completed setup connected without a fresh sign-in check", async () => {
  const value = working();
  const h = await mount({
    ...value,
    setupSignInCheck: null,
    signInObservation: null,
  });
  expect(h.host.textContent).not.toContain("workspace needs attention");
  expect(h.host.textContent).not.toContain("no current confirmed check");
  expect(h.host.textContent).not.toContain("Checking ChatGPT sign-in");
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(
    connectionPresentation({ ...h.c.getSnapshot(), ...value }).connected,
  ).toBe(true);
});
it("on-demand local diagnostics use the existing command once and stay fenced while pending", async () => {
  const h = await mount(working());
  const value = working();
  vi.mocked(h.f.api.bootstrap).mockResolvedValue({
    ...bootstrap(),
    configuration: value.configuration as ReturnType<
      typeof bootstrap
    >["configuration"],
  });
  await act(async () => h.c.refresh());
  const result = deferred<unknown>();
  vi.mocked(h.f.api.configure).mockReturnValue(result.promise);
  const details = h.host.querySelector<HTMLDetailsElement>(
    ".home-connection-details",
  )!;
  expect(details.open).toBe(false);
  expect(h.host.querySelector(".home-status-card > button")).toBeNull();
  await act(async () => {
    details.open = true;
  });
  await h.click("Check local connection");
  expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
    kind: "connector.check-health",
  });
  expect(h.host.querySelector(".home-status-card button")?.textContent).toBe(
    "Checking…",
  );
  await act(async () =>
    h.host
      .querySelector<HTMLButtonElement>(".home-status-card button")!
      .click(),
  );
  expect(h.f.api.configure).toHaveBeenCalledTimes(1);
  await act(async () =>
    result.resolve({ ok: true, snapshot: value.configuration }),
  );
  expect(h.host.textContent).toContain("Connection check finished at");
});
it("missing configuration cannot become a fabricated zero-workspace success", async () => {
  const h = await mount({
    ...working(),
    configuration: { status: "ready", settings: settings() },
  });
  expect(h.host.textContent).toContain("Finish setup");
  expect(h.host.textContent).not.toContain("0 workspaces · checked");
});

it("shows a configuration error without presenting it as unfinished setup", async () => {
  const h = await mount({
    configuration: { status: "error", error: "CONFIG_RENAME_REQUIRED" },
  });
  expect(h.host.textContent).toContain("Setup evidence is unavailable");
  expect(h.host.textContent).not.toContain("Finish setup");
  await h.click("Review setup");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "connection",
  });
});

it("routes unresolved update evidence to the existing sheet from working Home", async () => {
  const h = await mount({
    ...working(),
    update: {
      phase: "failed",
      code: "UPDATE_UNCONFIRMED",
      recoveryRequired: true,
    },
  });
  expect(h.host.querySelector(".home-attention")?.textContent).toContain(
    "Update recovery",
  );
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-attention button")!.click(),
  );
  expect(h.c.getSnapshot().overlay).toBe("unresolved-actions");
  expect(h.f.api.installedUpdate).not.toHaveBeenCalledWith(
    expect.objectContaining({ kind: "restart-confirmed" }),
  );
});

it("keeps Connected when the tunnel is live but ChatGPT attachment is unconfirmed", async () => {
  const value = working();
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  value.configuration.settings.connectors.secureMcp.attachment = null;
  const h = await mount(value);
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).toContain("The tunnel is live");
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
  expect(h.host.textContent).not.toContain("Review connection");
  expect(h.host.textContent).not.toContain("Review ChatGPT connection");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
it("remembers a matching earlier ChatGPT verification without claiming current readiness", async () => {
  const value = working();
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  const connector = value.configuration.settings.connectors.secureMcp;
  connector.lastVerifiedAttachment = connector.attachment;
  connector.attachment = null;
  const h = await mount(value);
  expect(h.host.textContent).toContain("Last ChatGPT verification:");
  expect(h.host.textContent).toContain("Your ChatGPT setup is saved");
  expect(h.host.textContent).not.toContain("Review ChatGPT connection");
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
it("labels an earlier verification for a different tunnel as previous settings", async () => {
  const value = working();
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  const connector = value.configuration.settings.connectors.secureMcp;
  connector.lastVerifiedAttachment = {
    ...connector.attachment!,
    tunnelId: "different",
  };
  connector.attachment = null;
  const h = await mount(value);
  expect(h.host.textContent).not.toContain("Last ChatGPT verification:");
  expect(h.host.textContent).toContain(
    "Earlier ChatGPT verification (previous settings):",
  );
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
});
it("keeps recorded unknown history out of Home without clearing it", async () => {
  const events = ["one", "two", "three"].map((id) => ({
    ...event(id, 1),
    kind: "hub.lifecycle",
    outcome: "unknown" as const,
    phase: "outcome_unknown" as const,
  }));
  const h = await mount({ ...working(), activity: events });
  expect(h.host.querySelector(".home-attention")).toBeNull();
  expect(h.host.textContent).not.toContain("Review history");
  expect(events.every((e) => e.outcome === "unknown")).toBe(true);
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it("shows a saved fresh session with limited tools without claiming all tools work", async () => {
  const h = await mount({ ...working(), independentSession: true });
  expect(h.host.textContent).toContain("New session · tools limited");
  expect(h.host.textContent).toContain("File changes and commands are paused");
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.host.querySelector(".home-setup-card")).toBeNull();
});

it("shows calm startup progress instead of a premature connection warning", async () => {
  const h = await mount({ ...working(), runtime: "starting" });
  expect(
    h.host.querySelector('[role="status"][aria-busy="true"]')?.textContent,
  ).toContain("Starting Farol");
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  await h.set({ ...working(), runtime: "ready", status: "stale" });
  expect(h.host.querySelector(".home-health-warning")).not.toBeNull();
});

it("keeps host startup work calm through unavailable journal reads and transient sign-in samples", async () => {
  const saved = working();
  const unknown: ActivityEntry = {
    ...event("historical-command", 1),
    kind: "computer_shell_start",
    outcome: "unknown",
    phase: "outcome_unknown",
  };
  const checking: Partial<WindowSnapshot> = {
    ...saved,
    connectionChecking: true,
    activity: [unknown],
    activityDiagnostics: { corruptLines: 0, writeFailures: 1 },
    signInObservation: {
      ...saved.signInObservation!,
      pending: false,
      state: "unknown",
    },
  };
  const h = await mount(checking);
  expect(
    h.host.querySelector('[role="status"][aria-busy="true"]'),
  ).toBeTruthy();
  expect(h.host.textContent).not.toContain("needs attention");
  expect(h.host.textContent).not.toContain("could not read");
  await h.set({
    ...checking,
    activityDiagnostics: { corruptLines: 0, writeFailures: 0 },
  });
  expect(h.host.querySelector('[aria-busy="true"]')).toBeTruthy();
  await h.set({ ...saved, connectionChecking: false, activity: [unknown] });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.querySelector('[aria-busy="true"]')).toBeNull();
  expect(unknown.outcome).toBe("unknown");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it("does not turn an unread sign-in into attention after the connection check settles", async () => {
  const saved = working();
  const value: Partial<WindowSnapshot> = {
    ...saved,
    connectionChecking: true,
    signInObservation: {
      ...saved.signInObservation!,
      state: "unknown",
      pending: false,
    },
  };
  const h = await mount(value);
  expect(h.host.textContent).not.toContain("needs attention");
  await h.set({ ...value, connectionChecking: false });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("needs attention");
  expect(h.host.textContent).not.toContain("no current confirmed check");
  expect(h.host.querySelector('[aria-busy="true"]')).toBeNull();
});

it("keeps a long startup check honest without cancelling or repeating it", async () => {
  vi.useFakeTimers();
  const value = { ...working(), connectionChecking: true };
  const h = await mount(value);
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Checking connection");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000);
  });
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Taking longer than expected");
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("still in progress");
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.set({ ...value, connectionChecking: false });
  expect(h.host.querySelector(".home-connection-progress")).toBeNull();
  expect(h.f.api.configure).not.toHaveBeenCalled();
  vi.useRealTimers();
});

it("shows automatic ChatGPT check progress and reveals the same browser without another test", async () => {
  const value = working();
  const pending: ActivityEntry = {
    ...event("automatic-check", 10),
    kind: "connector.verify-app",
    outcome: "pending",
    source: "Setup",
    phase: "pending",
    inFlight: true,
    lifecycle: { id: crypto.randomUUID(), phase: "started" },
  };
  const h = await mount({
    ...value,
    setupSignInCheck: null,
    activity: [pending],
  });
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Checking ChatGPT connection");
  await h.click("View check");
  expect(h.c.getSnapshot().destination.area).toBe("chatgpt");
  expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
    kind: "chatgpt.present-browser",
  });
  await h.set({
    ...value,
    activity: [
      {
        ...event("settled-check", 11),
        kind: "connector.verify-app",
        outcome: "refused",
        code: "CONNECTOR_APP_VERIFICATION_NOT_READY",
      },
    ],
    setupSignInCheck: null,
  });
  expect(h.host.querySelector(".home-connection-progress")).toBeNull();
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.textContent).not.toContain("no current confirmed check");
});

it.each(["unobserved", "expired", "fresh"] as const)(
  "does not present retained ChatGPT verification as live without %s transport",
  async (mode) => {
    const h = await mount(working());
    const snapshot = {
      ...h.c.getSnapshot(),
      ...working(),
      connectionStatus: {
        ...unavailableConnectionStatus,
        revision: 1,
        state:
          mode === "unobserved"
            ? ("unobserved" as const)
            : ("recent_transport" as const),
        validUntilMillis:
          mode === "unobserved"
            ? null
            : Date.now() + (mode === "fresh" ? 30_000 : -1),
      },
    };
    expect(computerSetup(snapshot).externalAccessVerified).toBe(true);
    expect(connectionPresentation(snapshot).connected).toBe(true);
    expect(connectionPresentation(snapshot).text).toBe("Connected");
  },
);

// Model the ordinary restart/update boundary: saved onboarding remains, while
// the old runtime's attachment is deliberately not current authority.
function restoredSetup() {
  const value: Partial<WindowSnapshot> = {
    ...working(),
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 30_000,
      attention: false,
    },
  };
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  const settings = value.configuration.settings;
  const connector = settings.connectors.secureMcp;
  connector.lastVerifiedAttachment = connector.attachment;
  connector.attachment = null;
  connector.challenge = null;
  connector.generation += 1;
  connector.runtime!.connectorGeneration = connector.generation;
  connector.runtime!.runtimeGeneration = "e".repeat(64);
  connector.chatgptApp!.connectorGeneration = connector.generation;
  settings.setup.connect.verified = null;
  settings.setup.connect.needsAction = "Verify the current attachment.";
  return { value, settings, connector };
}

it.each(["fresh", "expired"])(
  "keeps tunnel Connected despite an unretained unknown action with %s transport",
  async (transport) => {
    const restored = restoredSetup();
    const value = {
      ...restored.value,
      connectionStatus: {
        ...restored.value.connectionStatus!,
        validUntilMillis: Date.now() + (transport === "fresh" ? 30_000 : -1),
      },
    };
    const h = await mount(value);
    const snapshot = { ...h.c.getSnapshot(), ...value };
    const local = [
      { id: "setup:unretained", state: "unknown" as const, code: null },
    ];
    expect(connectionPresentation(snapshot, local)).toMatchObject({
      connected: true,
      savedSetupReady: false,
      attention: false,
    });
  },
);

it.each(["runtime restart", "new build"])(
  "keeps saved ChatGPT setup calm after %s without granting current attachment",
  async (scenario) => {
    const { value, connector } = restoredSetup();
    if (scenario === "new build")
      connector.lastVerifiedAttachment!.buildId = "f".repeat(64);
    const h = await mount(value);
    const snapshot = { ...h.c.getSnapshot(), ...value };
    expect(h.host.textContent).toContain("Your ChatGPT setup is saved");
    expect(h.host.textContent).not.toContain(
      "ChatGPT connection needs a check",
    );
    expect(h.host.textContent).not.toContain("Review ChatGPT connection");
    expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
    expect(h.host.querySelector(".home-status-card > button")).toBeNull();
    const details = h.host.querySelector<HTMLDetailsElement>(
      ".home-connection-details",
    )!;
    expect(details.open).toBe(false);
    expect(details.textContent).toContain("Earlier ChatGPT verification");
    expect(
      h.host.querySelector(".home-status-card > div > p")?.textContent,
    ).not.toContain("verification");
    expect(
      h.host.querySelector(".home-status-card > div > p")?.textContent,
    ).not.toContain("checked");
    expect(
      h.host
        .querySelector(".home-working-mark")
        ?.hasAttribute("data-attention"),
    ).toBe(false);
    expect(connectionPresentation(snapshot)).toMatchObject({
      connected: true,
      text: "Connected",
      label: "Connected — ChatGPT setup is saved",
    });
    expect(computerSetup(snapshot).externalAccessVerified).toBe(false);
    expect(setupChecklist(snapshot).ready).toBe(false);
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it.each([
  "different tunnel",
  "different app",
  "no app choice",
  "unknown check",
])(
  "does not reuse saved setup for %s while tunnel stays Connected",
  async (scenario) => {
    const { value, settings, connector } = restoredSetup();
    if (scenario === "different tunnel")
      connector.lastVerifiedAttachment!.tunnelId = "other";
    if (scenario === "different app") connector.lastVerifiedAttachment = null;
    if (scenario === "no app choice") connector.chatgptApp = null;
    if (scenario === "unknown check") {
      connector.appVerificationPending = true;
      settings.setup.connect.outcomeUnknown = true;
    }
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    // Live tunnel is Connected regardless of mismatched saved ChatGPT facts.
    expect(presentation.connected).toBe(true);
    expect(presentation.savedSetupReady).toBe(false);
    expect(h.host.textContent).not.toContain("Your ChatGPT setup is saved");
    expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it("keeps a current transport failure visible instead of claiming the app works", async () => {
  const h = await mount({
    ...working(),
    connectionStatus: {
      ...unavailableConnectionStatus,
      state: "unavailable",
      validUntilMillis: Date.now() + 1000,
      detail: "The current connection is unavailable.",
    },
  });
  expect(h.host.textContent).toContain("Connection needs attention");
  expect(h.host.textContent).toContain(
    "The current connection is unavailable.",
  );
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
  await h.click("Review connection");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "connection",
  });
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it.each(["unobserved", "expired"])(
  "keeps a live tunnel Connected when the server poll is %s",
  async (scenario) => {
    const { value: restored } = restoredSetup();
    const value = {
      ...restored,
      connectionStatus:
        scenario === "unobserved"
          ? unavailableConnectionStatus
          : { ...restored.connectionStatus!, validUntilMillis: Date.now() - 1 },
    };
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    expect(presentation).toMatchObject({
      connected: true,
      attention: false,
      text: "Connected",
      unconfirmedSavedSetup: false,
    });
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      "Connected",
    );
    expect(h.host.textContent).toContain("Your ChatGPT setup is saved");
    expect(h.host.textContent).not.toContain("Connection not confirmed");
    expect(h.host.textContent).not.toContain("Review connection");
    expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it.each(["expired", "withdrawn"])(
  "shows retained attachment verification as historical after transport is %s",
  async (state) => {
    const current = working();
    if (current.configuration?.status !== "ready")
      throw Error("fixture settings missing");
    const connector = current.configuration.settings.connectors.secureMcp;
    connector.lastVerifiedAttachment = connector.attachment;
    const h = await mount(current);
    expect(
      computerSetup({ ...h.c.getSnapshot(), ...current })
        .externalAccessVerified,
    ).toBe(true);
    expect(h.host.textContent).toContain("ChatGPT can reach this Mac");
    await h.set({
      ...current,
      connectionStatus:
        state === "expired"
          ? { ...current.connectionStatus!, validUntilMillis: Date.now() - 1 }
          : unavailableConnectionStatus,
    });
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      "Connected",
    );
    expect(h.host.textContent).toContain("ChatGPT can reach this Mac");
    expect(h.host.textContent).not.toContain("Connection not confirmed");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

// Scripted renderer state only; no app, provider or production profile is used.
it.each(["unobserved", "unavailable", "stopped", "expired"] as const)(
  "keeps a live tunnel green unless transport is %s",
  async (mode) => {
    const restored = restoredSetup();
    const failed = mode === "unavailable" || mode === "stopped";
    const value = {
      ...restored.value,
      connectionStatus: {
        ...unavailableConnectionStatus,
        revision: 1,
        state: mode === "expired" ? ("recent_transport" as const) : mode,
        validUntilMillis: mode === "expired" ? Date.now() - 1 : null,
      },
    };
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    expect(presentation.connected).toBe(!failed);
    expect(presentation.attention).toBe(failed);
    expect(presentation.text).toBe(
      failed ? "Connection needs attention" : "Connected",
    );
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      failed ? "Connection needs attention" : "Connected",
    );
    expect(
      h.host
        .querySelector(".home-working-mark")
        ?.getAttribute("data-attention"),
    ).toBe(failed ? "true" : null);
    expect(h.host.querySelector(".home-working-mark")?.textContent).toBe(
      failed ? "!" : "✓",
    );
    expect(h.f.api.configure).not.toHaveBeenCalled();
    if (failed) {
      await h.click("Review connection");
      expect(h.c.getSnapshot().destination).toMatchObject({
        area: "setup",
        setupStep: "connection",
      });
      expect(h.f.api.configure).not.toHaveBeenCalled();
    }
  },
);

it("keeps saved Setup checking neutral until current transport is confirmed", async () => {
  const restored = restoredSetup();
  const value = {
    ...restored.value,
    connectionStatus: {
      ...unavailableConnectionStatus,
      state: "unobserved" as const,
      validUntilMillis: null,
    },
  };
  const h = await mount(value);
  const presentation = connectionPresentation({
    ...h.c.getSnapshot(),
    ...value,
    connectionChecking: true,
  });
  expect(presentation).toMatchObject({
    checking: false,
    connected: true,
    attention: false,
    text: "Connected",
  });
});
// Nothing was sent and the work ends by itself; the Ping button says it where
// it was pressed.
it.each(["CHATGPT_TASK_IN_PROGRESS", "CONNECTION_CHECK_PENDING"])(
  "keeps no row for a Ping refused as busy: %s",
  async (code) => {
    const id = "connection-test:run:11111111-1111-4111-8111-111111111111";
    const h = await mount({
      ...working(),
      intents: { [id]: { id, state: "refused", code } },
    });
    expect(h.host.textContent).not.toContain("Ping did not go through");
  },
);
it("sends a refusal it cannot name to Setup, as its words say", async () => {
  const id = "settings:general.update:";
  const h = await mount({
    ...working(),
    intents: { [id]: { id, state: "refused", code: null } },
  });
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("Review setup before trying again"),
  )!;
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe("setup");
});
it.each([
  ["settings:connector.stop:", "Disconnecting", "setup"],
  ["settings:computer.remove-workspace:app", "Removing a workspace", "setup"],
  ["settings:support.export:", "Exporting the support file", "activity"],
  [
    "deep-test:run:11111111-1111-4111-8111-111111111111",
    "The Full check",
    "activity",
  ],
  [
    "deep-test:status:11111111-1111-4111-8111-111111111111",
    "Reading the Full check results",
    "activity",
  ],
  [
    "deep-test:ack:11111111-1111-4111-8111-111111111111",
    "Confirming the Full check result",
    "activity",
  ],
])("names the refused action of %s", async (id, name, area) => {
  const h = await mount({
    ...working(),
    intents: { [id]: { id, state: "refused", code: null } },
  });
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes(`${name} did not go through.`),
  )!;
  expect(row.textContent).toContain("An action could not finish");
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe(area);
});
it.each([
  null,
  // Any fault reading the key at the start: the key itself is saved.
  "CONNECTOR_CREDENTIAL_STORE_FAILED",
])("says the key is saved when connecting then failed (%s)", async (code) => {
  const id = "settings:connector.save-and-connect:";
  const h = await mount({
    ...working(),
    intents: {
      [id]: {
        id,
        state: "refused",
        code,
        connectorSetup: {
          kind: "connector.save-and-connect",
          operationId: "11111111-1111-4111-8111-111111111111",
          buildId: "a".repeat(64),
          state: "refused",
          stoppedAt: "connect",
          credentials: "saved",
          connection: "refused",
          code,
          externalVerification: "not-proven",
        } as never,
      },
    },
  });
  expect(h.host.textContent).toContain(
    "The key is saved, but Farol did not connect.",
  );
  expect(h.host.textContent).not.toContain("did not go through");
  expect(h.host.textContent).not.toContain("key storage");
});
