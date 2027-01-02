import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Services } from "../../apps/desktop/renderer/shell/Services";
import { Setup } from "../../apps/desktop/renderer/pages/setup/Setup";
import { Shell } from "../../apps/desktop/renderer/shell/Shell";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import type { ActivityEntry } from "../../apps/desktop/renderer/computer/activity/entry";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";
import {
  unavailableConnectionStatus,
  type ConnectionStatusView,
} from "../../apps/desktop/ipc/computer/status";
import type { ConnectionSeen } from "../../apps/desktop/engine/bridge/computer/connection";
import {
  connectionChecking,
  connectionRuntime,
} from "../../apps/desktop/computer/connector/status/projection";
import { connectorStatus } from "../../apps/desktop/computer/connector/status/view";
import type { ConnectorSupervisorPorts } from "../../apps/desktop/computer/connector/host";
import { menuBarReading, startMenuBar } from "../../apps/desktop/shell/menubar";
import { createMenuBar } from "../../apps/desktop/shell/tray";
import { fixture } from "./fixture";
import { buildId, published, readySettings } from "./setup-fixture";

// One state of the connection against every place that speaks of it: Home, the
// rail light, the menu bar icon, the tray, Connect and the setup overview. A row
// gives main's own facts, and both sides read them through the product's own
// functions. DOM and a scripted native menu only.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const native = vi.hoisted(() => ({
  made: 0,
  icon: "",
  tooltip: "",
  menu: [] as { label?: string }[],
  open: () => {},
}));
vi.mock("electron", () => ({
  nativeImage: {
    createFromBuffer: () => ({
      name: ["filled", "hollow", "attention"][native.made++ % 3]!,
      addRepresentation() {},
      isEmpty: () => false,
      setTemplateImage() {},
    }),
  },
  Menu: { buildFromTemplate: (items: { label?: string }[]) => items },
  Tray: class {
    constructor(image: { name: string }) {
      native.icon = image.name;
    }
    setImage(image: { name: string }) {
      native.icon = image.name;
    }
    setToolTip(text: string) {
      native.tooltip = text;
    }
    setIgnoreDoubleClickEvents() {}
    on(event: string, listener: () => void) {
      if (event === "click") native.open = listener;
    }
    popUpContextMenu(items: { label?: string }[]) {
      native.menu = items;
    }
    removeListener() {}
    destroy() {}
  },
}));

const cleanups: (() => Promise<void> | void)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
});

type Transport = ConnectionStatusView["state"];
type State = Readonly<{
  name: string;
  /** What Go last said of its client; nothing where it said nothing. */
  seen?: Partial<ConnectionSeen>;
  /** Main's own launch check is under way. */
  launching?: true;
  /** A command of the window holds the connection's admission. */
  admitted?: true;
  /** That command is the app check, which the window's activity shows. */
  verifying?: true;
  /** A session that began over an earlier one and gives nothing back. */
  limited?: true;
  transport: Transport;
  settings?: (value: ProductSettings) => void;
  /** What Go published of the connection step, over its own reading. */
  step?: false | "missing";
  /** Null where Home says nothing of the connection. */
  home: string | null;
  rail: "calm" | "checking" | "attention";
  /** What Connect's own control and its result box say. */
  connect: readonly [string, string | null];
  line: string;
  icon: "filled" | "hollow" | "attention";
  /** The Connect step of the setup overview, before setup is finished. */
  overview: readonly [string, string];
}>;

/** Nothing saved to give back: the owner disconnected, or never connected. */
const nothingSaved = (value: ProductSettings) => {
  value.connectors.secureMcp.runtime = null;
  value.connectors.secureMcp.confirmed = null;
};

const attention = {
  home: "Connection needs attention",
  rail: "attention",
  connect: ["Connection saved", "Connection needs attention"],
  line: "Connection needs attention",
  icon: "attention",
} as const;
const again = {
  home: "Connecting again…",
  rail: "checking",
  line: "Connecting again…",
  icon: "hollow",
} as const;
const connected = {
  home: "Connected",
  rail: "calm",
  connect: ["✓ Connected", "Ready to continue"],
  line: "Connected",
} as const;

const running = { running: true } as const;
const ready = ["Connected", "Ready"] as const;
const lost = ["Connection needs attention", "Review"] as const;
const unset = ["Connect this Mac with your tunnel", "Set up"] as const;
const waiting = ["Checking…", "Checking"] as const;
const idle = {
  home: "Setup complete · connection needs attention",
  rail: "attention",
  connect: ["Connect", "Your next step"],
  line: "Not connected",
  icon: "attention",
} as const;
const stopped = {
  home: "Not connected",
  rail: "attention",
  connect: ["Connect", "Your next step"],
  line: "Not connected",
  icon: "attention",
} as const;

const states: readonly State[] = [
  {
    name: "running, a recent server poll",
    seen: running,
    transport: "recent_transport",
    ...connected,
    icon: "filled",
    overview: ready,
  },
  {
    name: "running, no server poll seen yet",
    seen: running,
    transport: "unobserved",
    ...connected,
    icon: "hollow",
    overview: ready,
  },
  {
    name: "running, a health check under way",
    seen: running,
    transport: "checking",
    ...connected,
    icon: "hollow",
    overview: ready,
  },
  ...(["missing", false] as const).map((step): State => ({
    name: `running, the connection step ${step || "false"}`,
    seen: running,
    transport: "recent_transport",
    step,
    ...connected,
    home:
      step === "missing"
        ? "Connected · workspace needs attention"
        : connected.home,
    connect: idle.connect,
    icon: "filled",
    overview: unset,
  })),
  {
    name: "running, a folder change that holds the steps",
    seen: running,
    transport: "recent_transport",
    settings: (value) => {
      value.computer.pendingEdit = {
        workspaceId: value.computer.workspaces[0]!.workspaceId,
      } as never;
    },
    // The connection stays; only the folder under change is in doubt.
    ...connected,
    home: "Connected · workspace needs attention",
    connect: ["Connect", "Check the last result"],
    icon: "filled",
    overview: ["Waiting for confirmation", "Review"],
  },
  {
    name: "running, reconnecting",
    seen: running,
    transport: "reconnecting",
    ...attention,
    overview: lost,
  },
  {
    name: "running, the server not reached",
    seen: running,
    transport: "unavailable",
    ...attention,
    overview: lost,
  },
  {
    name: "running, the key refused",
    seen: running,
    transport: "action_required",
    ...attention,
    // The step itself is refused then, and says why.
    connect: ["Connect", "This step needs attention"],
    overview: lost,
  },
  {
    name: "disconnected by the owner",
    transport: "stopped",
    settings: nothingSaved,
    ...idle,
    line: "Connection needs attention",
    overview: lost,
  },
  {
    name: "saved, and nothing runs it",
    transport: "unobserved",
    ...stopped,
    overview: unset,
  },
  {
    name: "saved, at launch before Go is asked",
    launching: true,
    transport: "unobserved",
    ...again,
    connect: ["Connecting again…", "Checking…"],
    overview: waiting,
  },
  {
    name: "Go giving the connection back",
    seen: { restoring: true },
    transport: "unobserved",
    settings: nothingSaved,
    ...again,
    connect: ["Connecting again…", "Checking…"],
    overview: waiting,
  },
  {
    name: "given back over a server that was not reached",
    seen: { restoring: true },
    transport: "unavailable",
    ...again,
    connect: ["Connecting again…", "Checking…"],
    overview: waiting,
  },
  {
    name: "a first start under way",
    seen: { running: true, starting: true },
    admitted: true,
    transport: "unobserved",
    settings: nothingSaved,
    home: "Checking connection…",
    rail: "checking",
    connect: ["Connect", "Your next step"],
    line: "Checking connection…",
    icon: "hollow",
    overview: waiting,
  },
  {
    name: "a saved connection being repaired",
    seen: { running: true, starting: true },
    admitted: true,
    transport: "unobserved",
    ...again,
    connect: ["Connecting again…", "Checking…"],
    overview: waiting,
  },
  {
    name: "the app check over a saved connection nothing runs",
    admitted: true,
    verifying: true,
    transport: "unobserved",
    ...stopped,
    overview: unset,
  },
  {
    name: "the launch check with nothing saved",
    launching: true,
    transport: "unobserved",
    settings: nothingSaved,
    home: "Checking connection…",
    rail: "checking",
    connect: ["Connect", "Your next step"],
    line: "Checking connection…",
    icon: "hollow",
    overview: waiting,
  },
  {
    name: "a limited session, the saved connection's server not reached",
    limited: true,
    transport: "unavailable",
    ...attention,
    home: null,
    // Nothing runs it, so the step offers Connect.
    connect: ["Connect", "Your next step"],
    overview: lost,
  },
  {
    name: "a limited session at launch over a saved connection",
    limited: true,
    launching: true,
    transport: "unobserved",
    ...stopped,
    home: null,
    overview: unset,
  },
  {
    name: "nothing saved, nothing running",
    transport: "unobserved",
    settings: nothingSaved,
    ...idle,
    overview: unset,
  },
  {
    name: "running a runtime of another build",
    seen: running,
    transport: "recent_transport",
    settings: (value) => {
      value.connectors.secureMcp.runtime!.buildId = "4".repeat(64);
    },
    ...idle,
    overview: unset,
  },
];

const appCheck: ActivityEntry = {
  id: "app-check",
  at: 10,
  kind: "connector.test-connection",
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

/** Main's owners of a row's facts, as the product's own functions take them. */
function mainOf(state: State) {
  const core = {
    backendAvailable: true,
    limitedSession: state.limited === true,
    connection: { seen: state.seen as ConnectionSeen | undefined },
  };
  const status = connectorStatus(
    {
      desktopGoCore: () => core,
      connectorTaskAdmission: () => state.admitted === true,
      connectorTaskAdmissionPurpose: () => null,
    } as unknown as ConnectorSupervisorPorts,
    {} as never,
  );
  return {
    core: () => core,
    startupChecking: () => state.launching === true,
    admission: status.connectionAdmissionInProgress,
  };
}

async function places(state: State) {
  const settings = readySettings(true);
  settings.setup.journey = { currentStep: "connect", dismissed: true };
  state.settings?.(settings);
  const main = mainOf(state);
  const f = fixture();
  const c = new WindowController(f.api);
  await c.start();
  cleanups.push(() => c.dispose());
  const connectionStatus: NonNullable<WindowSnapshot["connectionStatus"]> = {
    ...unavailableConnectionStatus,
    revision: 1,
    state: state.transport,
    attention: false,
    validUntilMillis: Date.now() + 60_000,
  };
  const configured = (value: ProductSettings) => {
    const configuration = published(value);
    const { steps, ...rest } = configuration;
    if (state.step === "missing") return rest;
    return state.step === false
      ? { ...rest, steps: { ...steps!, connection: false } }
      : configuration;
  };
  const window = async (
    step: "home" | "connection" | "overview",
    render: (
      snapshot: WindowSnapshot,
      facade: RendererFacade,
    ) => React.ReactNode,
  ) => {
    c.navigate(
      step === "home" ? { area: "home" } : { area: "setup", setupStep: step },
    );
    const snapshot: WindowSnapshot = {
      ...c.getSnapshot(),
      status: "current",
      runtime: "ready",
      buildId,
      configuration: configured(
        // The overview sums up live checks only until setup is finished.
        step === "overview"
          ? {
              ...settings,
              setup: {
                ...settings.setup,
                journey: { currentStep: "connect", dismissed: false },
              },
            }
          : settings,
      ),
      connectionRuntime: connectionRuntime(main.core(), main.startupChecking()),
      connectionStatus,
      connectionChecking: connectionChecking(
        main.startupChecking,
        main.admission,
      ),
      independentSession: main.core().limitedSession,
      activity: state.verifying ? [appCheck] : [],
      signInObservation: {
        observationId: "synthetic-observation",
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
    const facade = new Proxy(c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        const value = Reflect.get(target, property, target) as unknown;
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) as unknown as RendererFacade;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    cleanups.unshift(() => act(async () => root.unmount()));
    await act(async () => root.render(render(snapshot, facade)));
    return host;
  };

  const shell = await window("home", (_, facade) => (
    <StrictMode>
      <Services value={facade}>
        <Shell />
      </Services>
    </StrictMode>
  ));
  // A limited session's own notice stands above the reading of the connection.
  const home =
    shell.querySelector(
      '.home-candidate section:not(.home-recent, .home-attention, [aria-label="New session with limited tools"]) h2',
    )?.textContent ?? null;
  const light = shell.querySelector(".rail-connection")!;
  const rail =
    light.getAttribute("data-checking") === "true"
      ? "checking"
      : light.getAttribute("data-attention") === "true"
        ? "attention"
        : "calm";

  const page = await window("connection", (snapshot, facade) => (
    <Setup snapshot={snapshot} facade={facade} />
  ));
  const actions = page.querySelector(".connection-actions")!;
  const control =
    actions.querySelector('[role="status"]') ??
    actions.querySelector("button.primary") ??
    actions.querySelector("button");
  const connect = [
    control!.textContent,
    page.querySelector(".setup-gate-status strong")?.textContent ?? null,
  ];

  const overviewPage = await window("overview", (snapshot, facade) => (
    <Setup snapshot={snapshot} facade={facade} />
  ));
  const overview = ["status", "state"].map(
    (part) =>
      overviewPage.querySelector(`#setup-overview-connection-${part}`)!
        .textContent,
  );

  const dispose = await startMenuBar({
    enabled: true,
    boundary: async (create) => create(),
    create: createMenuBar,
    reopen() {},
    runningTask: () => null,
    showTask() {},
    quit() {},
    connection: menuBarReading({
      ...main,
      status: () => connectionStatus,
      configuration: () => configured(settings),
    }),
    // Attachment is main's own check; here it holds whenever a poll is recent.
    attached: (value) => value === "recent_transport",
  });
  cleanups.push(dispose!);
  native.open();
  return {
    home,
    rail,
    connect,
    line: native.menu[0]!.label,
    tooltip: native.tooltip,
    icon: native.icon,
    overview,
    said: `${page.textContent}${overviewPage.textContent}`,
  };
}

describe("every place says the same of one connection", () => {
  it.each(states)("$name", async (state) => {
    const { said, ...seen } = await places(state);
    expect(seen).toEqual({
      home: state.home,
      rail: state.rail,
      connect: state.connect,
      line: `Farol · ${state.line}`,
      tooltip: `Farol · ${state.line}`,
      icon: state.icon,
      overview: state.overview,
    });
    if (state.rail !== "calm")
      expect(said).not.toMatch(
        /✓ Connected|This Mac is connected|Everything is ready/u,
      );
  });
});
