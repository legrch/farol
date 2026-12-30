import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, vi } from "vitest";
import { Setup } from "../../apps/desktop/renderer/pages/setup/setup";
import { Settings } from "../../apps/desktop/renderer/pages/settings/settings";
import { Shell } from "../../apps/desktop/renderer/shell/shell";
import { Services } from "../../apps/desktop/renderer/shell/services";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import {
  ProductSettingsSchema,
  type ProductSettings,
  type ProductConfigurationSnapshot,
  type ProductConfigurationCommand,
} from "../../apps/desktop/ipc/configuration/contract";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import type {
  SetupStep,
  SettingsPage,
} from "../../apps/desktop/renderer/navigation/destinations";
import { bootstrap, fixture, settings, signInReply } from "./fixture";

// Scripted renderer/IPC evidence only: no native filesystem, account or tunnel.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanup: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const dispose of cleanup.splice(0)) await dispose();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});
export const workspaceId = "22222222-2222-4222-8222-222222222222";
export const selectionId = "33333333-3333-4333-8333-333333333333";
export const buildId = "3".repeat(64);
export function readySettings(confirmed = false) {
  const value = settings();
  const runtimeGeneration = "a".repeat(64);
  const verifiedAt = "2026-10-02T20:00:00.000Z";
  const rootIdentity = { device: "1", inode: "2" };
  value.computer.workspaces = [
    {
      workspaceId,
      root: "/approved/project",
      label: "Project",
      access: "read",
      excludedPaths: [],
      rootIdentity,
      accessCheck: { buildId, computerGeneration: 1, verifiedAt, rootIdentity },
    },
  ];
  const witness = {
    profile: "farol",
    configRevision: 1,
    workspaceId,
    runtimeGeneration,
    buildId,
    protocol: "secure-mcp",
    verifiedAt,
  };
  value.setup.computer.verified = witness;
  value.setup.computer.reachable = "reachable";
  value.setup.chatgpt.verified = witness;
  value.setup.chatgpt.reachable = "reachable";
  value.setup.chatgpt.configured = true;
  Object.assign(value.connectors.secureMcp, {
    tunnelId: "synthetic-tunnel",
    credential: "stored",
    tunnelClient: {
      executablePath: "/approved/tunnel",
      executableSha256: "b".repeat(64),
      version: "1.0.0",
      protocol: "openai-tunnel-client/v1",
      verifiedAt,
    },
    runtime: {
      state: "ready",
      connectorGeneration: 1,
      computerGeneration: 1,
      runtimeGeneration,
      buildId,
      observedAt: verifiedAt,
    },
  });
  if (confirmed) {
    value.connectors.secureMcp.chatgptApp = {
      name: "Farol",
      tunnelId: "synthetic-tunnel",
      connectorGeneration: 1,
    };
    value.setup.connect.reachable = "reachable";
    value.connectors.secureMcp.confirmed = {
      tunnelId: "synthetic-tunnel",
      connectorGeneration: 1,
      confirmedAt: verifiedAt,
    };
  }
  return ProductSettingsSchema.parse(value);
}
// Scripted replies for the records in readySettings.
export function published(
  settings: ProductSettings,
): Extract<ProductConfigurationSnapshot, { status: "ready" }> {
  const workspace = settings.computer.workspaces[0];
  const connector = settings.connectors.secureMcp;
  return {
    status: "ready" as const,
    settings,
    steps: {
      signin: settings.setup.chatgpt.verified?.buildId === buildId,
      folders: Boolean(
        settings.setup.computer.verified &&
        workspace?.accessCheck &&
        workspace.rootIdentity?.inode ===
          workspace.accessCheck.rootIdentity.inode,
      ),
      connection: Boolean(connector.runtime),
      attachment: Boolean(connector.confirmed),
    },
  };
}

const binding = { documentGeneration: 1, sequence: 1 };
/** A window whose four steps are done, with what a test changes. */
export const stepWindow = (change = {}, value = readySettings(true)) =>
  ({
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],

    intents: {},
    connectionRuntime: "running",
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: published(value),
    ...change,
  }) as unknown as WindowSnapshot;

export async function mount({
  step = "overview",
  page,
  value = settings(),
  shell = false,
  signIn = "signed_out",
  connectionStatus,
  connectionRuntime = "running",
  credentialRecovery,
  folderCheck,
  accessHeld,
  accessStays,
}: {
  step?: SetupStep;
  page?: SettingsPage;
  value?: ProductSettings;
  shell?: boolean;
  signIn?: "authenticated" | "signed_out" | "unknown";
  connectionStatus?: WindowSnapshot["connectionStatus"];
  /** What this core observes of the connector. */
  connectionRuntime?: WindowSnapshot["connectionRuntime"];
  credentialRecovery?: WindowSnapshot["credentialRecovery"];
  folderCheck?: "checking" | "waiting" | "failed" | "stop-unconfirmed";
  accessHeld?:
    | "SETTINGS_SAVED_ACCESS_HELD"
    | "SETTINGS_SAVED_ACCESS_UNPROVEN"
    | "SETTINGS_CHANGE_NOT_SAVED";
  accessStays?: { allowed: "folder" | "writing"; folder: string };
} = {}) {
  const f = fixture();
  let saved = value;
  // What main last published about its retained credential recovery.
  let recovery = credentialRecovery;
  const configuration = () => ({
    ...published(saved),
    ...(folderCheck ? { folderCheck } : {}),
    ...(accessHeld ? { accessHeld } : {}),
    ...(accessHeld && accessStays ? { accessStays } : {}),
  });
  const configure = async (command: ProductConfigurationCommand) => {
    if (command.kind === "setup.progress") {
      saved = ProductSettingsSchema.parse({
        ...saved,
        revision: saved.revision + 1,
        setup: {
          ...saved.setup,
          journey: {
            currentStep: command.currentStep,
            dismissed: command.dismissed,
          },
        },
      });
      return { ok: true, snapshot: configuration() };
    }
    return command.kind === "chatgpt.observe-sign-in"
      ? signInReply(command, signIn, configuration())
      : command.kind === "chatgpt.verify" && signIn === "authenticated"
        ? {
            ok: true,
            snapshot: configuration(),
            evidence: {
              kind: "chatgpt.readiness" as const,
              state: "authenticated" as const,
              code: null,
            },
          }
        : { ok: true, snapshot: configuration() };
  };
  vi.mocked(f.api.bootstrap).mockImplementation(async (settle) => ({
    ...bootstrap(),
    connectionRuntime,
    // Main says that it read behind every change, where it was asked to.
    ...(settle ? { settled: true } : {}),
    ...(connectionStatus ? { connectionStatus } : {}),
    ...(recovery !== undefined ? { credentialRecovery: recovery } : {}),
    configuration: configuration(),
  }));
  vi.mocked(f.api.configure).mockImplementation(configure);
  const c = new WindowController(f.api);
  await c.start();
  c.navigate(
    page ? { area: "settings", page } : { area: "setup", setupStep: step },
  );
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  function View() {
    const snapshot = useSyncExternalStore(c.subscribe, c.getSnapshot);
    return shell ? (
      <Services value={c}>
        <Shell />
      </Services>
    ) : snapshot.destination.area === "setup" ? (
      <Setup snapshot={snapshot} facade={c} />
    ) : (
      <Settings snapshot={snapshot} facade={c} />
    );
  }
  async function render() {
    await act(async () =>
      root.render(
        <StrictMode>
          <View />
        </StrictMode>,
      ),
    );
  }
  await render();
  let disposed = false;
  const dispose = async () => {
    if (disposed) return;
    disposed = true;
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
  };
  cleanup.push(dispose);
  const visible = (element: Element) => !element.closest("[hidden]");
  const button = (label: string) =>
    [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (e) =>
        visible(e) &&
        (e.textContent?.trim() === label ||
          e.getAttribute("aria-label") === label),
    );
  async function click(label: string) {
    const target = button(label);
    expect(target, `button ${label}`).toBeTruthy();
    await act(async () => target!.click());
  }
  async function navigate(step: SetupStep) {
    await act(async () => c.navigate({ area: "setup", setupStep: step }));
  }
  async function publish(
    value: ProductSettings,
    next?: WindowSnapshot["credentialRecovery"],
  ) {
    saved = ProductSettingsSchema.parse(value);
    if (next !== undefined) recovery = next;
    await act(async () => f.emit("configuration", configuration()));
  }
  function reply(
    handler: (
      command: ProductConfigurationCommand,
    ) => unknown | Promise<unknown>,
  ) {
    vi.mocked(f.api.configure).mockImplementation(async (command) =>
      command.kind === "chatgpt.observe-sign-in"
        ? signInReply(command, signIn, configuration())
        : handler(command),
    );
  }
  async function remount(snapshot?: WindowSnapshot, facade?: RendererFacade) {
    await act(async () => root.render(null));
    if (snapshot) await renderSetup(snapshot, facade);
    else await render();
  }
  async function renderSetup(
    snapshot = c.getSnapshot(),
    facade: RendererFacade = c,
  ) {
    await act(async () =>
      root.render(
        <StrictMode>
          <Setup snapshot={snapshot} facade={facade} />
        </StrictMode>,
      ),
    );
  }
  async function confirmSignIn() {
    const destination = c.getSnapshot().destination;
    if (destination.area !== "setup" || destination.setupStep !== "signin")
      await navigate("signin");
    const settleObservation = async () => {
      const pending = vi.mocked(f.api.configure).mock.results.at(-1)?.value as
        Promise<unknown> | undefined;
      if (pending) await act(async () => pending);
    };
    await settleObservation();
    await act(async () => {
      await c.configure(
        { kind: "chatgpt.verify" },
        "settings:chatgpt.verify:setup-fixture",
      );
    });
    await settleObservation();
    if (destination.area === "setup" && destination.setupStep !== "signin")
      await navigate(destination.setupStep ?? "overview");
  }
  return {
    f,
    c,
    host,
    button,
    click,
    navigate,
    publish,
    reply,
    remount,
    renderSetup,
    confirmSignIn,
    visible,
    configuration,
    dispose,
  };
}
export async function change(
  field: HTMLInputElement | HTMLSelectElement,
  value: string,
) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      field instanceof HTMLSelectElement
        ? HTMLSelectElement.prototype
        : HTMLInputElement.prototype,
      "value",
    )!.set!.call(field, value);
    field.dispatchEvent(
      new Event(field instanceof HTMLSelectElement ? "change" : "input", {
        bubbles: true,
      }),
    );
  });
}
