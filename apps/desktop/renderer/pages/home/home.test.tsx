import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Services } from "../../../../../src/ui/renderer/services";
import { Setup } from "../setup/setup";
import { Shell } from "../../shell/shell";
import { WindowController } from "../../window/controller";
import type { ActivityEntry } from "../../computer/activity/entry";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../../../../../src/pkg/product-settings/contract";
import { unavailableConnectionStatus } from "../../status";
import {
  bootstrap,
  fixture,
  signInReply,
  task,
} from "../../../../../tests/renderer/fixture";
import {
  buildId,
  readySettings,
  workspaceId,
} from "../../../../../tests/renderer/setup-fixture";

// What Home says to an owner in each state, what it puts first, where each of
// its lines leads and whether the rail light agrees. DOM and scripted evidence
// only: no account, tunnel or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

const binding = { documentGeneration: 0, sequence: 1 };
const observed = (state: "authenticated" | "signed_out") => ({
  observationId: "synthetic-observation",
  buildId,
  counter: 1,
  pending: false,
  state,
  binding,
});
type Transport = NonNullable<WindowSnapshot["connectionStatus"]>;
const transport = (
  state: Transport["state"],
  detail: string = unavailableConnectionStatus.detail,
): Transport => ({
  ...unavailableConnectionStatus,
  revision: 1,
  state,
  detail,
  attention: false,
  validUntilMillis: Date.now() + 60_000,
});
const intents = (
  id: string,
  state: Intent["state"],
  code: string | null = null,
) => ({ [id]: { id, state, code } });
const failedTask = () => ({
  revision: 1,
  tasks: [
    { ...task(), provider: "chatgpt" as const, lifecycle: "failed" as const },
  ],
});
const appCheck: ActivityEntry = {
  id: "app-check",
  at: 10,
  kind: "connector.verify-app",
  outcome: "pending",
  source: "Setup",
  phase: "pending",
  inFlight: true,
  label: "ChatGPT app check",
  code: null,
  taskId: "task-1",
  turnId: "task-1",
  generation: 1,
  operation: null,
};

type Row = Readonly<{
  name: string;
  unfinished?: true;
  settings?: (value: ProductSettings) => void;
  snapshot?: () => Partial<WindowSnapshot>;
  folderCheck?: "checking" | "waiting" | "failed" | "stop-unconfirmed";
  /** The first heading Home shows, or null when it claims nothing. */
  title: string | null;
  says?: RegExp;
  never?: RegExp;
  /** Every way on Home offers, first one first, and where each leads. */
  offers: readonly (readonly [string, string])[];
  rail: "calm" | "attention" | "checking";
}>;

const disconnect = (value: ProductSettings) => {
  value.connectors.secureMcp.runtime = null;
  value.connectors.secureMcp.attachment = null;
  value.connectors.secureMcp.challenge = null;
  value.setup.connect.verified = null;
};
const uncheck = (value: ProductSettings) => {
  delete value.computer.workspaces[0]!.accessCheck;
  value.setup.computer.verified = null;
};
const fileMark = (value: ProductSettings) => {
  value.setup.computer.outcomeUnknown = true;
};

const rows: readonly Row[] = [
  {
    name: "everything works",
    title: "Connected",
    says: /ChatGPT can reach this Mac · 1 workspace/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "the app is not verified again after a restart",
    settings: (value) => {
      const connector = value.connectors.secureMcp;
      connector.lastVerifiedAttachment = connector.attachment;
      connector.attachment = null;
      value.setup.connect.verified = null;
    },
    title: "Connected",
    says: /Your ChatGPT setup is saved/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "disconnected by the owner",
    settings: disconnect,
    snapshot: () => ({ connectionStatus: transport("stopped") }),
    title: "Setup complete · connection needs attention",
    offers: [["Review connection", "setup:connection"]],
    rail: "attention",
  },
  {
    name: "the server cannot be reached",
    snapshot: () => ({
      connectionStatus: transport("unavailable", "A transport request failed."),
    }),
    title: "Connection needs attention",
    says: /A transport request failed/u,
    offers: [["Review connection", "setup:connection"]],
    rail: "attention",
  },
  {
    name: "the key is refused",
    snapshot: () => ({
      connectionStatus: transport(
        "action_required",
        "Check connection credentials and permissions.",
      ),
    }),
    title: "Connection needs attention",
    says: /Check connection credentials/u,
    offers: [["Review connection", "setup:connection"]],
    rail: "attention",
  },
  {
    name: "no server poll seen yet",
    snapshot: () => ({ connectionStatus: unavailableConnectionStatus }),
    title: "Connected",
    never: /needs attention/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "a connect with no answer while connected",
    snapshot: () => ({
      intents: intents("settings:connector.start:", "unknown"),
    }),
    title: "Connected",
    never: /workspace needs attention/u,
    offers: [["Connecting", "unresolved-actions"]],
    rail: "calm",
  },
  {
    name: "a connect with no answer and no runtime",
    settings: disconnect,
    snapshot: () => ({
      intents: intents("settings:connector.start:", "unknown"),
      connectionStatus: unavailableConnectionStatus,
    }),
    title: "Setup complete · connection needs attention",
    offers: [
      ["Review connection", "setup:connection"],
      ["Connecting", "unresolved-actions"],
    ],
    rail: "attention",
  },
  // One lost answer holds every step unread. Only the step that can end it is
  // named; an action no step owns stays on its own row.
  {
    name: "a sign-in page that may not have opened",
    snapshot: () => ({
      intents: intents("settings:chatgpt.open-sign-in:", "unknown"),
    }),
    title: "Connected · sign-in needs attention",
    never: /workspace needs attention/u,
    offers: [
      ["Review sign-in", "setup:signin"],
      ["Opening sign-in", "unresolved-actions"],
    ],
    rail: "calm",
  },
  {
    name: "an update setting with no answer",
    snapshot: () => ({
      intents: intents("settings:general.update:", "unknown"),
    }),
    title: "Connected",
    never: /workspace needs attention/u,
    offers: [["general update", "unresolved-actions"]],
    rail: "calm",
  },
  {
    name: "an app check with no answer",
    snapshot: () => ({
      intents: intents("settings:connector.verify-app:", "unknown"),
    }),
    title: "Connected",
    never: /workspace needs attention/u,
    offers: [["Checking the ChatGPT app", "unresolved-actions"]],
    rail: "calm",
  },
  {
    name: "a sign-in page that could not be opened",
    snapshot: () => ({
      intents: intents(
        "settings:chatgpt.open-sign-in:",
        "refused",
        "CHATGPT_ROUTE_UNAVAILABLE",
      ),
    }),
    title: "Connected",
    offers: [["An action could not finish", "setup:signin"]],
    rail: "calm",
  },
  // Go waits for as long as an Agent works, so nothing else waits with it.
  {
    name: "a folder check that waits, and a failed task",
    settings: fileMark,
    folderCheck: "waiting",
    snapshot: () => ({ tasks: failedTask() }),
    title: "Checking workspaces…",
    never: /Workspace access/u,
    offers: [["Task 1", "chatgpt"]],
    rail: "calm",
  },
  {
    name: "a folder check that waits, and a signed-out page",
    settings: fileMark,
    folderCheck: "waiting",
    snapshot: () => ({ signInObservation: observed("signed_out") }),
    title: "Checking workspaces…",
    offers: [["ChatGPT is signed out", "setup:signin"]],
    rail: "calm",
  },
  {
    name: "a folder check that waits, and a refused Full check",
    settings: fileMark,
    folderCheck: "waiting",
    snapshot: () => ({
      intents: intents(
        "deep-test:run:00000000-0000-4000-8000-000000000001",
        "refused",
      ),
    }),
    title: "Checking workspaces…",
    offers: [["An action could not finish", "activity"]],
    rail: "calm",
  },
  {
    name: "a folder check refused",
    settings: uncheck,
    snapshot: () => ({
      intents: intents(
        `settings:computer.verify-workspace:${workspaceId}`,
        "refused",
      ),
    }),
    title: "Connected · workspace needs attention",
    offers: [
      ["Review workspaces", "setup:folders"],
      ["An action could not finish", "setup:folders"],
    ],
    rail: "calm",
  },
  {
    name: "workspaces that have not passed their check",
    settings: uncheck,
    title: "Connected · workspace needs attention",
    offers: [["Review workspaces", "setup:folders"]],
    rail: "calm",
  },
  {
    name: "Farol checking folders by itself",
    settings: fileMark,
    folderCheck: "checking",
    title: "Checking workspaces…",
    never: /needs attention/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "Farol's folder check that could not pass",
    settings: fileMark,
    folderCheck: "failed",
    title: "Connected · workspace needs attention",
    offers: [
      ["Review workspaces", "setup:folders"],
      ["Workspace access", "unresolved-actions"],
    ],
    rail: "calm",
  },
  {
    name: "a page signed out after setup",
    snapshot: () => ({ signInObservation: observed("signed_out") }),
    title: "Connected",
    offers: [["ChatGPT is signed out", "setup:signin"]],
    rail: "calm",
  },
  {
    name: "a page not yet read after setup",
    snapshot: () => ({ signInObservation: null, setupSignInCheck: null }),
    title: "Connected",
    never: /signed out/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "signed out and the server unreachable",
    snapshot: () => ({
      signInObservation: observed("signed_out"),
      connectionStatus: transport("unavailable", "A transport request failed."),
    }),
    title: "Connection needs attention",
    offers: [
      ["Review connection", "setup:connection"],
      ["ChatGPT is signed out", "setup:signin"],
    ],
    rail: "attention",
  },
  {
    name: "signed out and a workspace unchecked",
    settings: uncheck,
    snapshot: () => ({ signInObservation: observed("signed_out") }),
    title: "Connected · workspace needs attention",
    offers: [
      ["Review workspaces", "setup:folders"],
      ["ChatGPT is signed out", "setup:signin"],
    ],
    rail: "calm",
  },
  {
    name: "signed out and a failed task",
    snapshot: () => ({
      signInObservation: observed("signed_out"),
      tasks: failedTask(),
    }),
    title: "Connected",
    offers: [
      ["ChatGPT is signed out", "setup:signin"],
      ["Task 1", "chatgpt"],
    ],
    rail: "calm",
  },
  {
    name: "a task that failed while the owner was away",
    snapshot: () => ({ tasks: failedTask() }),
    title: "Connected",
    offers: [["Task 1", "chatgpt"]],
    rail: "calm",
  },
  {
    name: "a failed task and a workspace unchecked",
    settings: uncheck,
    snapshot: () => ({ tasks: failedTask() }),
    title: "Connected · workspace needs attention",
    offers: [
      ["Review workspaces", "setup:folders"],
      ["Task 1", "chatgpt"],
    ],
    rail: "calm",
  },
  {
    name: "the engine starting again",
    snapshot: () => ({ engine: "restarting", status: "stale" }),
    title: null,
    never: /needs attention|Finish setup|signed out/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "an engine that keeps stopping",
    snapshot: () => ({ engine: "stopped", status: "stale" }),
    title: null,
    never: /needs attention|Finish setup/u,
    offers: [],
    rail: "attention",
  },
  {
    name: "an update available",
    snapshot: () => ({
      update: {
        phase: "available",
        version: "0.2.0",
        deferred: false,
        checkedAt: null,
      },
    }),
    title: "Connected",
    offers: [],
    rail: "calm",
  },
  {
    name: "an update being installed",
    snapshot: () => ({ update: { phase: "applying", version: "0.2.0" } }),
    title: "Restarting to update…",
    never: /needs attention/u,
    offers: [],
    rail: "calm",
  },
  {
    name: "an update with no confirmed result",
    snapshot: () => ({
      update: {
        phase: "failed",
        code: "UPDATE_UNCONFIRMED",
        recoveryRequired: true,
      },
    }),
    title: "Connected",
    offers: [["Update recovery", "unresolved-actions"]],
    rail: "calm",
  },
  {
    name: "an unconfirmed update and the server unreachable",
    snapshot: () => ({
      update: {
        phase: "failed",
        code: "UPDATE_UNCONFIRMED",
        recoveryRequired: true,
      },
      connectionStatus: transport("unavailable", "A transport request failed."),
    }),
    title: "Connection needs attention",
    offers: [
      ["Review connection", "setup:connection"],
      ["Update recovery", "unresolved-actions"],
    ],
    rail: "attention",
  },
  {
    name: "the app check running",
    snapshot: () => ({ activity: [appCheck], setupSignInCheck: null }),
    title: "Checking ChatGPT connection…",
    offers: [["View check", "chatgpt"]],
    rail: "calm",
  },
  {
    name: "the connection coming back after a start",
    settings: disconnect,
    snapshot: () => ({
      connectionChecking: true,
      connectionStatus: unavailableConnectionStatus,
    }),
    title: "Checking connection…",
    never: /needs attention/u,
    offers: [],
    rail: "checking",
  },
  {
    name: "a window whose state is out of date",
    snapshot: () => ({ status: "stale" }),
    title: "Setup complete · connection needs attention",
    never: /workspace/u,
    offers: [["Refresh state", "refresh"]],
    rail: "attention",
  },
  {
    name: "after an app update, with nothing connected yet",
    settings: disconnect,
    snapshot: () => ({
      buildId: "4".repeat(64),
      connectionStatus: unavailableConnectionStatus,
    }),
    title: "Setup complete · connection needs attention",
    offers: [["Review connection", "setup:connection"]],
    rail: "attention",
  },
  {
    name: "a new owner",
    unfinished: true,
    settings: (value) => {
      disconnect(value);
      uncheck(value);
    },
    snapshot: () => ({
      signInObservation: observed("signed_out"),
      setupSignInCheck: null,
      connectionStatus: unavailableConnectionStatus,
    }),
    title: "Finish setup",
    says: /Sign in to ChatGPTNext step/u,
    offers: [["Continue setup", "setup:signin"]],
    rail: "attention",
  },
  {
    name: "a new owner whose connect had no answer",
    unfinished: true,
    settings: disconnect,
    snapshot: () => ({
      intents: intents("settings:connector.start:", "unknown"),
      connectionStatus: unavailableConnectionStatus,
    }),
    title: "Finish setup",
    says: /Connect this MacResult unconfirmed/u,
    offers: [["Continue setup", "setup:connection"]],
    rail: "attention",
  },
];

function scene(source: WindowSnapshot, row: Row): WindowSnapshot {
  const settings = readySettings(true);
  settings.setup.journey = {
    currentStep: "connect",
    dismissed: !row.unfinished,
  };
  row.settings?.(settings);
  return {
    ...source,
    status: "current",
    runtime: "ready",
    buildId,
    configuration: {
      status: "ready",
      settings,
      ...(row.folderCheck ? { folderCheck: row.folderCheck } : {}),
    },
    connectionStatus: transport("recent_transport"),
    connectionChecking: false,
    signInObservation: observed("authenticated"),
    setupSignInCheck: { buildId, binding },
    ...row.snapshot?.(),
  };
}

async function start(settings?: ProductSettings) {
  const f = fixture();
  if (settings)
    vi.mocked(f.api.bootstrap).mockImplementation(async () => ({
      ...bootstrap(),
      configuration: { status: "ready" as const, settings },
    }));
  const c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  return { f, c, host, root };
}

/** The window showing one fixed state; its clicks reach the real controller. */
function fixed(
  c: WindowController,
  snapshot: WindowSnapshot,
  refreshed: () => void = () => {},
) {
  return new Proxy(c, {
    get(target, property) {
      if (property === "getSnapshot") return () => snapshot;
      if (property === "refresh") return async () => refreshed();
      const value = Reflect.get(target, property, target) as unknown;
      return typeof value === "function" ? value.bind(target) : value;
    },
  }) as unknown as RendererFacade;
}

function ways(home: Element) {
  return [...home.querySelectorAll<HTMLButtonElement>("button")].filter(
    (button) =>
      !button.disabled &&
      !button.closest(".home-recent, .home-connection-details"),
  );
}
const label = (button: HTMLButtonElement) =>
  (
    button.querySelector(".home-row-label")?.firstChild?.textContent ??
    button.textContent!
  ).trim();

describe("Home says what is so and leads on", () => {
  it.each(rows)("$name", async (row) => {
    const h = await start();
    h.c.navigate({ area: "home" });
    let refreshes = 0;
    const snapshot = scene(h.c.getSnapshot(), row);
    const facade = fixed(h.c, snapshot, () => refreshes++);
    await act(async () =>
      h.root.render(
        <StrictMode>
          <Services value={facade}>
            <Shell />
          </Services>
        </StrictMode>,
      ),
    );
    const home = h.host.querySelector(".home-candidate")!;
    const said = [...home.children]
      .filter((child) => !child.matches(".home-recent, h1"))
      .map((child) => child.textContent!.trim())
      .join(" | ");
    const title =
      home.querySelector("section:not(.home-recent, .home-attention) h2")
        ?.textContent ?? null;
    const light = h.host.querySelector(".rail-connection")!;
    const rail =
      light.getAttribute("data-checking") === "true"
        ? "checking"
        : light.getAttribute("data-attention") === "true"
          ? "attention"
          : "calm";
    const offers: [string, string][] = [];
    for (let index = 0; index < ways(home).length; index++) {
      h.c.navigate({ area: "home" });
      h.c.dismissOverlay();
      const before = refreshes;
      const button = ways(home)[index]!;
      const name = label(button);
      await act(async () => button.click());
      const { destination, overlay } = h.c.getSnapshot();
      offers.push([
        name,
        refreshes > before
          ? "refresh"
          : overlay !== "none"
            ? overlay
            : destination.area === "setup"
              ? `setup:${destination.setupStep ?? "overview"}`
              : destination.area,
      ]);
    }
    expect({ title, offers, rail }, said).toEqual({
      title: row.title,
      offers: row.offers,
      rail: row.rail,
    });
    if (row.says) expect(said).toMatch(row.says);
    if (row.never) expect(said).not.toMatch(row.never);
  });
});

it("calls a slow update an update", async () => {
  const h = await start();
  h.c.navigate({ area: "home" });
  const snapshot = scene(h.c.getSnapshot(), {
    name: "slow update",
    snapshot: () => ({ update: { phase: "applying", version: "0.2.0" } }),
    title: null,
    offers: [],
    rail: "calm",
  });
  vi.useFakeTimers();
  cleanups.unshift(async () => {
    vi.useRealTimers();
  });
  await act(async () =>
    h.root.render(
      <Services value={fixed(h.c, snapshot)}>
        <Shell />
      </Services>,
    ),
  );
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000);
  });
  const card = h.host.querySelector(".home-connection-progress")!.textContent;
  expect(card).toContain("Taking longer than expected");
  expect(card).toContain("The update is still being installed.");
  expect(card).not.toContain("check");
});

describe("a check and the sign-in page", () => {
  const operationId = "00000000-0000-4000-8000-000000000001";
  // The proof an applied Ping or Full check answers with.
  function passing(command: ProductConfigurationCommand) {
    if (command.kind === "chatgpt.run-deep-test")
      return {
        kind: "chatgpt.deep-test-result" as const,
        operationId: command.operationId,
        state: "completed" as const,
        code: null,
      };
    if (command.kind !== "connector.test-connection") return undefined;
    return {
      kind: "connector.connection-check" as const,
      operationId: command.operationId,
      receiptSha256: "a".repeat(64),
      retained: false,
    };
  }
  // A finished setup whose page was read: an action refused for sign-in first.
  async function read() {
    const settings = readySettings(true);
    settings.setup.journey = { currentStep: "connect", dismissed: true };
    const configuration = { status: "ready" as const, settings };
    const h = await start(settings);
    const page = { state: "authenticated" as "signed_out" | "authenticated" };
    const check = { passes: false };
    vi.mocked(h.f.api.configure).mockImplementation(async (command) =>
      command.kind === "chatgpt.observe-sign-in"
        ? signInReply(command, page.state, configuration)
        : check.passes
          ? {
              ok: true,
              snapshot: configuration,
              evidence: passing(command),
            }
          : {
              ok: false,
              error: "CHATGPT_SIGN_IN_REQUIRED",
              snapshot: configuration,
            },
    );
    await act(async () => h.f.emit("route", { state: "loaded" }));
    h.c.navigate({ area: "home" });
    const seen = () => h.c.getSnapshot().signInObservation?.state;
    return { ...h, page, check, seen };
  }
  const commands = [
    [
      "Ping",
      { kind: "connector.test-connection", operationId, taskId: "" },
      `connection-test:run:${operationId}`,
    ],
    [
      "Full check",
      { kind: "chatgpt.run-deep-test", operationId, taskId: "" },
      `deep-test:run:${operationId}`,
    ],
  ] as const;

  it.each(commands)(
    "makes the window look again when %s is refused for sign-in",
    async (_, command, key) => {
      const h = await read();
      await act(async () => {
        await h.c.configure(
          { kind: "connector.verify-app" },
          "settings:connector.verify-app:",
        );
      });
      await vi.waitFor(() => expect(h.seen()).toBe("authenticated"));
      h.page.state = "signed_out";
      await act(async () => {
        await h.c.configure(command, key);
      });
      await vi.waitFor(() => expect(h.seen()).toBe("signed_out"));
    },
  );

  it.each(commands)(
    "drops what was read of a signed-out page once %s goes through",
    async (_, command, key) => {
      const h = await read();
      h.page.state = "signed_out";
      await act(async () => {
        await h.c.configure(command, key);
      });
      await vi.waitFor(() => expect(h.seen()).toBe("signed_out"));
      h.check.passes = true;
      h.page.state = "authenticated";
      const next = operationId.replace(/1$/u, "2");
      await act(async () => {
        const result = await h.c.configure(
          { ...command, operationId: next },
          key.replace(operationId, next),
        );
        expect(result).toMatchObject({ state: "applied", code: null });
      });
      expect(h.seen()).not.toBe("signed_out");
    },
  );
});

describe("a page signed out after setup", () => {
  it.each(["signed_out", "authenticated"] as const)(
    "is what the Setup overview says when the page is %s",
    async (state) => {
      const h = await start();
      h.c.navigate({ area: "setup", setupStep: "overview" });
      const snapshot = scene(h.c.getSnapshot(), {
        name: state,
        snapshot: () => ({ signInObservation: observed(state) }),
        title: null,
        offers: [],
        rail: "calm",
      });
      await act(async () =>
        h.root.render(
          <Setup snapshot={snapshot} facade={fixed(h.c, snapshot)} />,
        ),
      );
      const step = h.host.querySelector(".setup-overview-step")!.parentElement!;
      expect(h.host.textContent).toContain("Setup complete");
      if (state === "signed_out") {
        expect(step.textContent).toContain("ChatGPT is signed out");
        expect(step.textContent).not.toContain("Sign-in completed");
        expect(step.textContent).not.toContain("Completed");
      } else
        expect(step.textContent).toContain("Sign-in completed during setup");
    },
  );

  // A finished setup does not read the page on its own. An action refused
  // because the page is signed out makes the window look, until it is not.
  it("is read after a refused app check and leaves Home once signed in", async () => {
    const settings = readySettings(true);
    settings.setup.journey = { currentStep: "connect", dismissed: true };
    const configuration = { status: "ready" as const, settings };
    const h = await start(settings);
    let page: "signed_out" | "authenticated" = "signed_out";
    vi.mocked(h.f.api.configure).mockImplementation(async (command) =>
      command.kind === "chatgpt.observe-sign-in"
        ? signInReply(command, page, configuration)
        : {
            ok: false,
            error: "CHATGPT_SIGN_IN_REQUIRED",
            snapshot: configuration,
          },
    );
    const sent = () =>
      vi.mocked(h.f.api.configure).mock.calls.map(([command]) => command.kind);
    await act(async () => h.f.emit("route", { state: "loaded" }));
    h.c.navigate({ area: "home" });
    await act(async () =>
      h.root.render(
        <Services value={h.c}>
          <Shell />
        </Services>,
      ),
    );
    const attention = () =>
      h.host.querySelector(".home-attention")?.textContent ?? "";
    expect(sent()).toEqual([]);
    await act(async () => {
      await h.c.configure(
        { kind: "connector.verify-app" },
        "settings:connector.verify-app:",
      );
    });
    // The check shows the ChatGPT page; the owner comes back to Home.
    await act(async () => h.c.navigate({ area: "home" }));
    await vi.waitFor(() =>
      expect(attention()).toContain("ChatGPT is signed out"),
    );
    expect(attention()).toContain("ChatGPT was signed out.");
    page = "authenticated";
    await act(async () => h.f.emit("route", { state: "loaded" }));
    await vi.waitFor(() =>
      expect(attention()).not.toContain("ChatGPT is signed out"),
    );
    expect(sent()).not.toContain("chatgpt.verify");
  });
});
