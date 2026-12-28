import { act } from "react";
import { describe, expect, it } from "vitest";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import type { SetupCheckpoint } from "../../apps/desktop/renderer/checkpoint/model";
import { buildId, mount, readySettings, workspaceId } from "./setup-fixture";

// Every end of the four Setup steps has to offer a way on: something to press
// that is not only the thing that has just been done, and a true sentence.

type Owner = "new" | "finished";
type Scene = Readonly<{
  name: string;
  step: SetupCheckpoint;
  owner: Owner;
  settings?: (settings: ProductSettings) => void;
  page?: "authenticated" | "signed_out" | "unobserved";
  unchecked?: true;
  intent?: Readonly<{
    id: string;
    state: "pending" | "unknown" | "refused";
    code?: string;
  }>;
  /** What was just done: an end offering only this leads nowhere. */
  repeats?: string;
  /** The one next step. */
  offers: string;
  says?: RegExp;
  never?: RegExp;
}>;

const binding = { documentGeneration: 7, sequence: 19 };
const verify = "settings:chatgpt.verify:";
const folder = `settings:computer.verify-workspace:${workspaceId}`;
const connect = "settings:connector.save-and-connect:";
const health = "settings:connector.check-health:";
const test = "settings:connector.verify-app:";

const signInNotDone = (settings: ProductSettings) => {
  settings.setup.chatgpt.verified = null;
  settings.setup.chatgpt.reachable = "unknown";
};
const noFolder = (settings: ProductSettings) => {
  settings.computer.workspaces = [];
  settings.setup.computer.verified = null;
};
const staleFolder = (settings: ProductSettings) => {
  settings.computer.workspaces[0]!.accessCheck!.buildId = "4".repeat(64);
};
const uncheckedFolder = (settings: ProductSettings) => {
  settings.computer.workspaces[0]!.accessCheck = null;
};
const disconnected = (settings: ProductSettings) => {
  settings.connectors.secureMcp.runtime = null;
  settings.connectors.secureMcp.challenge = null;
};
const neverConnected = (settings: ProductSettings) => {
  disconnected(settings);
  settings.connectors.secureMcp.tunnelId = null;
  settings.connectors.secureMcp.credential = "missing";
  settings.connectors.secureMcp.chatgptApp = null;
  settings.connectors.secureMcp.attachment = null;
};
const unknownRuntime = (settings: ProductSettings) => {
  settings.connectors.secureMcp.runtime!.state = "outcome_unknown";
  settings.setup.connect.outcomeUnknown = true;
};
const untested = (settings: ProductSettings) => {
  settings.connectors.secureMcp.attachment = null;
  settings.setup.connect.verified = null;
  settings.setup.connect.reachable = "unknown";
  settings.connectors.secureMcp.challenge =
    readySettings().connectors.secureMcp.challenge;
};

const scenes: readonly Scene[] = [
  // Sign in.
  {
    name: "a new owner who is signed out",
    step: "signin",
    owner: "new",
    settings: signInNotDone,
    page: "signed_out",
    unchecked: true,
    offers: "Sign in",
    says: /ChatGPT is signed out/u,
  },
  {
    name: "a new owner who is signed in and unchecked",
    step: "signin",
    owner: "new",
    settings: signInNotDone,
    unchecked: true,
    offers: "Check sign-in",
  },
  {
    name: "a confirmed sign-in",
    step: "signin",
    owner: "new",
    offers: "Continue",
  },
  {
    name: "a check that found no ready page",
    step: "signin",
    owner: "new",
    settings: signInNotDone,
    unchecked: true,
    intent: {
      id: verify,
      state: "refused",
      code: "CHATGPT_ROUTE_UNAVAILABLE",
    },
    repeats: "Check sign-in",
    offers: "Open ChatGPT",
    says: /The ChatGPT page was not ready/u,
    never: /Review this step/u,
  },
  {
    name: "a sign-in check that was refused",
    step: "signin",
    owner: "new",
    settings: signInNotDone,
    unchecked: true,
    intent: { id: verify, state: "refused", code: "SETTINGS_UNAVAILABLE" },
    repeats: "Check sign-in",
    offers: "Read the setup guide",
    never: /Review this step/u,
  },
  {
    name: "a sign-in check with no answer",
    step: "signin",
    owner: "new",
    intent: { id: verify, state: "unknown" },
    repeats: "Check sign-in",
    offers: "Refresh status",
  },
  {
    name: "a sign-in check under way",
    step: "signin",
    owner: "new",
    intent: { id: verify, state: "pending" },
    offers: "Refresh status",
  },
  {
    name: "an account signed out after its check",
    step: "signin",
    owner: "new",
    page: "signed_out",
    offers: "Sign in",
    says: /ChatGPT is signed out/u,
    never: /Choose Check sign-in/u,
  },
  {
    name: "a finished setup with a signed-out page",
    step: "signin",
    owner: "finished",
    page: "signed_out",
    repeats: "Next",
    offers: "Sign in",
    says: /ChatGPT is signed out/u,
    never: /Signed in during setup/u,
  },
  {
    name: "a finished setup, signed in",
    step: "signin",
    owner: "finished",
    offers: "Next",
    says: /Signed in during setup/u,
  },
  {
    name: "a finished setup whose page was not read",
    step: "signin",
    owner: "finished",
    page: "unobserved",
    offers: "Next",
    says: /Signed in during setup/u,
  },
  // Workspaces.
  {
    name: "no workspace yet",
    step: "folders",
    owner: "new",
    settings: noFolder,
    offers: "+ Add workspace",
  },
  {
    name: "checked workspaces",
    step: "folders",
    owner: "new",
    offers: "Continue",
  },
  {
    name: "a check saved by an older Farol",
    step: "folders",
    owner: "finished",
    settings: staleFolder,
    offers: "Check access",
  },
  {
    name: "a deleted folder",
    step: "folders",
    owner: "finished",
    settings: uncheckedFolder,
    intent: { id: folder, state: "refused", code: "WORKSPACE_ROOT_UNSAFE" },
    repeats: "Check access",
    offers: "Remove project",
  },
  {
    name: "a folder check with no answer",
    step: "folders",
    owner: "new",
    settings: uncheckedFolder,
    intent: { id: folder, state: "unknown" },
    repeats: "Check access",
    offers: "Refresh status",
  },
  // Connect this Mac.
  {
    name: "no tunnel or key yet (also after a reset)",
    step: "connection",
    owner: "new",
    settings: neverConnected,
    offers: "Open OpenAI Tunnels",
    says: /Enter your tunnel ID and key/u,
  },
  {
    name: "a saved key and no connection",
    step: "connection",
    owner: "finished",
    settings: disconnected,
    offers: "Connect",
  },
  {
    name: "a connected Mac",
    step: "connection",
    owner: "new",
    offers: "Continue",
  },
  {
    name: "a replaced key",
    step: "connection",
    owner: "finished",
    settings: disconnected,
    intent: { id: connect, state: "refused", code: "CONNECTOR_KEY_REJECTED" },
    repeats: "Connect",
    offers: "Create a new key in OpenAI Tunnels",
    says: /did not accept this key/u,
  },
  {
    name: "a refused health check",
    step: "connection",
    owner: "finished",
    intent: { id: health, state: "refused", code: "SETTINGS_UNAVAILABLE" },
    offers: "Read the setup guide",
  },
  {
    name: "a connection with no answer",
    step: "connection",
    owner: "new",
    settings: disconnected,
    intent: { id: connect, state: "unknown" },
    repeats: "Connect",
    offers: "Refresh status",
  },
  {
    name: "a saved connection of unknown outcome",
    step: "connection",
    owner: "finished",
    settings: unknownRuntime,
    offers: "Disconnect",
    says: /Choose Disconnect to end it/u,
  },
  {
    name: "Sign in behind a connection of unknown outcome",
    step: "signin",
    owner: "new",
    settings: unknownRuntime,
    offers: "Refresh status",
    says: /Open Connect this Mac and choose Disconnect/u,
    never: /Sign-in result could not be confirmed/u,
  },
  {
    name: "Workspaces behind a connection of unknown outcome",
    step: "folders",
    owner: "new",
    settings: unknownRuntime,
    offers: "Refresh status",
    says: /Open Connect this Mac and choose Disconnect/u,
    never: /Workspace access result could not be confirmed/u,
  },
  // An action of another step that nobody confirmed.
  {
    name: "Sign in behind an unconfirmed connect",
    step: "signin",
    owner: "new",
    settings: disconnected,
    intent: { id: connect, state: "unknown" },
    offers: "Refresh status",
    says: /Open Connect this Mac/u,
    never: /Sign-in result could not be confirmed/u,
  },
  {
    name: "Workspaces behind an unconfirmed connect",
    step: "folders",
    owner: "new",
    settings: disconnected,
    intent: { id: connect, state: "unknown" },
    offers: "Refresh status",
    says: /Open Connect this Mac/u,
    never: /Workspace access result could not be confirmed/u,
  },
  {
    name: "Sign in behind an unconfirmed folder change",
    step: "signin",
    owner: "new",
    intent: { id: folder, state: "unknown" },
    offers: "Refresh status",
    says: /Open Workspaces/u,
    never: /Sign-in result could not be confirmed/u,
  },
  // Add to ChatGPT.
  {
    name: "a connected Mac and an untested app",
    step: "attachment",
    owner: "new",
    settings: untested,
    offers: "Test in ChatGPT",
  },
  {
    name: "a test blocked by sign-in",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      signInNotDone(settings);
    },
    unchecked: true,
    offers: "Open Sign in",
    says: /Finish Sign in first/u,
    never: /run the check once/u,
  },
  {
    name: "a test blocked by a missing connection",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      disconnected(settings);
    },
    offers: "Open Connect this Mac",
    says: /Finish Connect this Mac first/u,
    never: /run the check once/u,
  },
  {
    name: "a test behind a connection of unknown outcome",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      unknownRuntime(settings);
    },
    offers: "Open Connect this Mac",
    says: /Finish Connect this Mac first/u,
  },
  {
    name: "a test behind an unconfirmed connect",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      disconnected(settings);
    },
    intent: { id: connect, state: "unknown" },
    offers: "Open Connect this Mac",
    says: /Finish Connect this Mac first/u,
    never: /Finish Sign in/u,
  },
  {
    name: "a finished setup behind a connection of unknown outcome",
    step: "attachment",
    owner: "finished",
    settings: unknownRuntime,
    offers: "Open Connect this Mac",
    says: /choose Disconnect/u,
  },
  {
    name: "a finished setup behind an unconfirmed connect",
    step: "attachment",
    owner: "finished",
    settings: disconnected,
    intent: { id: connect, state: "unknown" },
    offers: "Open Connect this Mac",
    says: /Open Connect this Mac first/u,
  },
  {
    name: "a lost connection after a restart",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      disconnected(settings);
    },
    unchecked: true,
    offers: "Open Connect this Mac",
    says: /Finish Connect this Mac first/u,
    never: /Finish Sign in/u,
  },
  {
    name: "a test blocked by both sign-in and workspaces",
    step: "attachment",
    owner: "new",
    settings: (settings) => {
      untested(settings);
      signInNotDone(settings);
      noFolder(settings);
    },
    unchecked: true,
    offers: "Open Sign in",
    says: /Finish Sign in first/u,
  },
  {
    name: "a passed test behind an unchecked workspace",
    step: "attachment",
    owner: "new",
    settings: uncheckedFolder,
    repeats: "Test in ChatGPT",
    offers: "Open Workspaces",
    says: /Finish Workspaces/u,
  },
  {
    name: "everything passed",
    step: "attachment",
    owner: "new",
    offers: "Start using Farol",
  },
  {
    name: "a finished setup",
    step: "attachment",
    owner: "finished",
    offers: "Test in ChatGPT",
    says: /App added and tested/u,
  },
  {
    name: "an app removed in ChatGPT",
    step: "attachment",
    owner: "finished",
    intent: {
      id: test,
      state: "refused",
      code: "CHATGPT_APP_SELECTION_MISSING",
    },
    offers: "Read the setup guide",
    says: /could not select the app chosen in Setup/u,
    never: /App added and tested/u,
  },
  {
    name: "a test with no answer",
    step: "attachment",
    owner: "finished",
    intent: { id: test, state: "unknown" },
    repeats: "Test in ChatGPT",
    offers: "Refresh status",
    never: /App added and tested/u,
  },
];

function scene(source: WindowSnapshot, entry: Scene): WindowSnapshot {
  const settings = readySettings(true);
  settings.setup.journey = {
    currentStep: "connect",
    dismissed: entry.owner === "finished",
  };
  entry.settings?.(settings);
  const page = entry.page ?? "authenticated";
  return {
    ...source,
    status: "current",
    runtime: "ready",
    buildId,
    configuration: { status: "ready", settings },
    intents: entry.intent
      ? {
          [entry.intent.id]: {
            id: entry.intent.id,
            state: entry.intent.state,
            code: entry.intent.code ?? null,
          },
        }
      : {},
    signInObservation:
      page === "unobserved"
        ? null
        : {
            observationId: "synthetic-observation",
            buildId,
            counter: 1,
            pending: false,
            state: page,
            binding,
          },
    setupSignInCheck: entry.unchecked ? null : { buildId, binding },
  };
}

async function show(entry: Scene) {
  const h = await mount({ step: entry.step });
  const snapshot = scene(h.c.getSnapshot(), entry);
  const facade = new Proxy(h.c, {
    get(target, property) {
      if (property === "getSnapshot") return () => snapshot;
      const value = Reflect.get(target, property, target) as unknown;
      return typeof value === "function" ? value.bind(target) : value;
    },
  }) as unknown as RendererFacade;
  await h.renderSetup(snapshot, facade);
  const offered = [
    ...h.host.querySelectorAll<HTMLButtonElement>(
      ".setup-panel button, .setup-wizard-footer button",
    ),
  ]
    // Paging through the instructions is not a way on.
    .filter(
      (button) =>
        h.visible(button) &&
        !button.disabled &&
        !button.closest(".walkthrough-cards, .walkthrough-pagination"),
    )
    .map((button) => button.textContent!.trim())
    .filter((label) => !label.startsWith("Back"));
  const said = [
    ...h.host.querySelectorAll<HTMLElement>(
      ".setup-panel p, .setup-panel strong",
    ),
  ]
    .filter(h.visible)
    .map((element) => element.textContent!.trim())
    .join(" | ");
  return { h, offered, said };
}

describe("every end of Setup leads on", () => {
  it.each(scenes)("$step: $name", async (entry) => {
    const { offered, said } = await show(entry);
    expect(offered.filter((label) => label !== entry.repeats)).not.toEqual([]);
    expect(offered).toContain(entry.offers);
    if (entry.says) expect(said).toMatch(entry.says);
    if (entry.never) expect(said).not.toMatch(entry.never);
  });

  it.each([
    ["a test blocked by sign-in", "signin"],
    ["a test blocked by a missing connection", "connection"],
    ["a passed test behind an unchecked workspace", "folders"],
  ] as const)("%s opens that step", async (name, step) => {
    const entry = scenes.find((item) => item.name === name)!;
    const { h } = await show(entry);
    const open = h.button(entry.offers);
    expect(open, entry.offers).toBeTruthy();
    await act(async () => open!.click());
    expect(h.c.getSnapshot().destination).toMatchObject({
      area: "setup",
      setupStep: step,
    });
  });
});
