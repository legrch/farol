import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Services } from "../../src/ui/renderer/services";
import { Setup } from "../../src/ui/renderer/setup";
import { Shell } from "../../src/ui/renderer/shell";
import { WindowController } from "../../src/ui/renderer/controller";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../src/ui/renderer/contract";
import type { ProductSettings } from "../../src/pkg/product-settings/contract";
import {
  unavailableConnectionStatus,
  type ConnectionRuntime,
  type ConnectionStatusView,
} from "../../apps/desktop/renderer/status";
import {
  menuBarConnection,
  startMenuBar,
} from "../../apps/desktop/shell/menubar";
import { createMenuBar } from "../../apps/desktop/shell/tray";
import { fixture } from "./fixture";
import { buildId, readySettings } from "./setup-fixture";

// One state of the connection against every place that speaks of it: Home, the
// rail light, the menu bar icon, the tray and Connect. DOM and a scripted
// native menu only.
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
  runtime: ConnectionRuntime;
  transport: Transport;
  settings?: (value: ProductSettings) => void;
  /** Go's launch check, which the window hears of by itself. */
  launching?: true;
  home: string;
  rail: "calm" | "checking" | "attention";
  /** What Connect's own control and its result box say. */
  connect: readonly [string, string | null];
  line: string;
  icon: "filled" | "hollow" | "attention";
}>;

/** Nothing saved to give back: the owner disconnected, or never connected. */
const nothingSaved = (value: ProductSettings) => {
  value.connectors.secureMcp.runtime = null;
  value.connectors.secureMcp.attachment = null;
  value.connectors.secureMcp.challenge = null;
  value.setup.connect.verified = null;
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

const states: readonly State[] = [
  {
    name: "running, a recent server poll",
    runtime: "running",
    transport: "recent_transport",
    ...connected,
    icon: "filled",
  },
  {
    name: "running, no server poll seen yet",
    runtime: "running",
    transport: "unobserved",
    ...connected,
    icon: "hollow",
  },
  {
    name: "running, a health check under way",
    runtime: "running",
    transport: "checking",
    ...connected,
    icon: "hollow",
  },
  {
    name: "running, reconnecting",
    runtime: "running",
    transport: "reconnecting",
    ...attention,
  },
  {
    name: "running, the server not reached",
    runtime: "running",
    transport: "unavailable",
    ...attention,
  },
  {
    name: "running, the key refused",
    runtime: "running",
    transport: "action_required",
    ...attention,
  },
  {
    name: "disconnected by the owner",
    runtime: "stopped",
    transport: "stopped",
    settings: nothingSaved,
    home: "Setup complete · connection needs attention",
    rail: "attention",
    connect: ["Connect", "Your next step"],
    line: "Connection needs attention",
    icon: "attention",
  },
  {
    name: "saved, and nothing runs it",
    runtime: "stopped",
    transport: "unobserved",
    home: "Not connected",
    rail: "attention",
    connect: ["Connect", "Your next step"],
    line: "Not connected",
    icon: "attention",
  },
  {
    name: "saved, at launch before Go is asked",
    runtime: "restoring",
    transport: "unobserved",
    launching: true,
    ...again,
    connect: ["Connecting again…", "Checking…"],
  },
  {
    name: "Go giving the connection back",
    runtime: "resuming",
    transport: "unobserved",
    settings: nothingSaved,
    ...again,
    connect: ["Connecting again…", "Checking…"],
  },
  {
    name: "given back over a server that was not reached",
    runtime: "resuming",
    transport: "unavailable",
    ...again,
    connect: ["Connecting again…", "Checking…"],
  },
  {
    name: "a first start under way",
    runtime: "restoring",
    transport: "unobserved",
    settings: nothingSaved,
    home: "Setup complete · connection needs attention",
    rail: "attention",
    connect: ["Connect", "Your next step"],
    line: "Not connected",
    icon: "attention",
  },
  {
    name: "the launch check with nothing saved",
    runtime: "restoring",
    transport: "unobserved",
    settings: nothingSaved,
    launching: true,
    home: "Checking connection…",
    rail: "checking",
    connect: ["Connect", "Your next step"],
    line: "Checking connection…",
    icon: "hollow",
  },
  {
    name: "nothing saved, nothing running",
    runtime: "stopped",
    transport: "unobserved",
    settings: nothingSaved,
    home: "Setup complete · connection needs attention",
    rail: "attention",
    connect: ["Connect", "Your next step"],
    line: "Not connected",
    icon: "attention",
  },
  {
    name: "running a runtime of another build",
    runtime: "running",
    transport: "recent_transport",
    settings: (value) => {
      value.connectors.secureMcp.runtime!.buildId = "4".repeat(64);
    },
    home: "Setup complete · connection needs attention",
    rail: "attention",
    connect: ["Connect", "Your next step"],
    line: "Not connected",
    icon: "attention",
  },
];

async function places(state: State) {
  const settings = readySettings(true);
  settings.setup.journey = { currentStep: "connect", dismissed: true };
  state.settings?.(settings);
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
  const window = async (
    step: "home" | "connection",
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
      configuration: { status: "ready", settings },
      connectionRuntime: state.runtime,
      connectionStatus,
      connectionChecking: state.launching === true,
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
  const home = shell.querySelector(
    ".home-candidate section:not(.home-recent, .home-attention) h2",
  )!.textContent;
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

  const dispose = await startMenuBar({
    enabled: true,
    boundary: async (create) => create(),
    create: createMenuBar,
    reopen() {},
    runningTask: () => null,
    showTask() {},
    requestUpdates() {},
    quit() {},
    connection: () =>
      menuBarConnection(
        connectionStatus,
        state.runtime,
        settings,
        buildId,
        state.launching,
      ),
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
    said: page.textContent,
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
    });
    if (state.rail !== "calm")
      expect(said).not.toMatch(/✓ Connected|This Mac is connected/u);
  });
});
