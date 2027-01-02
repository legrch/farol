import { published } from "../../../../../tests/fixtures/steps";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
} from "../../../ipc/configuration/contract";
import type { RendererFacade } from "../../contract/facade";
import { AddToChatGPT } from "./AddToChatGPT";
import type { Actions, PageProps } from "../../command/dispatch/actions";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const hosts: { unmount(): void; host: HTMLElement }[] = [];
afterEach(() => {
  for (const m of hosts.splice(0)) {
    act(() => m.unmount());
    m.host.remove();
  }
});
const readiness = {
  visited: false,
  skipped: false,
  configured: false,
  reachable: "unknown",
  verified: null,
  needsAction: null,
  unavailable: null,
  outcomeUnknown: false,
};
const { verified: _, ...connected } = readiness;
const settings = () =>
  structuredClone(
    ProductSettingsSchema.parse({
      schema: 1,
      revision: 1,
      general: {
        openAtLaunch: "browser",
        sidebarDefault: "full",
        activityDetail: "summary",
      },
      computer: {
        computerId: "11111111-1111-4111-8111-111111111111",
        generation: 1,
        name: "This Mac",
        workspaces: [],
      },
      setup: {
        chatgpt: readiness,
        computer: readiness,
        connect: connected,
        hosts: readiness,
        verify: readiness,
      },
    }),
  );
const buildId = "3".repeat(64);
function setup({
  environment = "preview",
  tunnelId = "synthetic-tunnel" as string | null,
  appName = null as string | null,
  dismissed = false,
  allowed = true,
  testHost = false,
  testedTunnel = tunnelId,
  chosenTunnel = tunnelId,
  earlierClient = undefined as "closing" | undefined,
  earlier = "unknown" as "unknown" | "refused",
}: {
  environment?: "preview" | "dev" | "owner-preview";
  tunnelId?: string | null;
  appName?: string | null;
  dismissed?: boolean;
  allowed?: boolean;
  testHost?: boolean;
  testedTunnel?: string | null;
  chosenTunnel?: string | null;
  earlierClient?: "closing";
  earlier?: "unknown" | "refused";
} = {}) {
  const value = settings();
  value.connectors.secureMcp.tunnelId = tunnelId;
  if (appName && chosenTunnel)
    value.connectors.secureMcp.chatgptApp = {
      name: appName,
      tunnelId: chosenTunnel,
      connectorGeneration: 1,
    };
  // A finished Setup left the proof of one tunnel behind.
  if (dismissed && testedTunnel)
    Object.assign(value.connectors.secureMcp, {
      confirmed: {
        tunnelId: testedTunnel,
        connectorGeneration: 1,
        confirmedAt: "2026-10-02T20:00:00.000Z",
      },
    });
  value.setup.journey.dismissed = dismissed;
  const snapshot = {
    environment,
    status: "current",
    runtime: "ready",
    buildId,
    destination: { area: "setup", setupStep: "attachment" },
    evidence: null,
    activity: [],

    intents: earlierClient
      ? {
          "settings:connector.stop:": {
            id: "settings:connector.stop:",
            state: earlier,
            code: "CONNECTOR_EARLIER_CLIENT_ENDING",
          },
        }
      : {},
    configuration: {
      ...published(value),
      ...(earlierClient ? { earlierClient } : {}),
    },
  };
  const facade = {
    getSnapshot: () => snapshot,
    navigate: vi.fn(),
  } as unknown as RendererFacade;
  const run = vi.fn(async (_command: ProductConfigurationCommand) => null);
  const actions = {
    allowed: () => allowed,
    run,
    runClassified: vi.fn(),
    computerPauseReason: null,
    refresh: async () => undefined,
    disabled: false,
  } as unknown as Actions;
  const host = document.createElement("div");
  document.body.append(host);
  const testActionHost = document.createElement("div");
  document.body.append(testActionHost);
  const inputsChanged = vi.fn();
  const root = createRoot(host);
  act(() =>
    root.render(
      createElement(AddToChatGPT, {
        snapshot,
        facade,
        settings: value,
        actions,
        setupStep: "attachment",
        setupTestActionHost: testHost ? testActionHost : null,
        onSetupInputsChange: inputsChanged,
      } as unknown as PageProps),
    ),
  );
  hosts.push({
    unmount: () => root.unmount(),
    host: Object.assign(host, { remove: () => testActionHost.remove() }),
  });
  return { host, testActionHost, run, inputsChanged };
}
const button = (host: ParentNode, text: string) =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === text);
const field = (host: HTMLElement) =>
  host.querySelector<HTMLInputElement>('[aria-label="ChatGPT app name"]')!;
async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("AddToChatGPT", () => {
  it("names the app and its tunnel", () => {
    const { host } = setup();
    expect(field(host).value).toBe("Farol");
    expect(host.querySelector("dl.setup-app-values")?.textContent).toContain(
      "Tunnel · synthetic-tunnel",
    );
    expect(host.querySelector("h3")?.textContent).toBe(
      "1. Add your app in ChatGPT",
    );
  });
  it.each([
    ["dev", "Farol Dev"],
    ["owner-preview", "Farol Preview"],
  ] as const)("defaults the %s environment to %s", (environment, name) => {
    expect(field(setup({ environment }).host).value).toBe(name);
  });
  it("keeps the selected app name", () => {
    expect(field(setup({ appName: "Farol Dev" }).host).value).toBe("Farol Dev");
  });
  it("reports an edited name and sends the selection from Save app name", async () => {
    const { host, run, inputsChanged } = setup({ appName: "Farol" });
    expect(button(host, "Save app name")).toBeUndefined();
    await type(field(host), "Farol Dev");
    expect(inputsChanged).toHaveBeenLastCalledWith(true);
    await act(async () => button(host, "Save app name")!.click());
    expect(run).toHaveBeenCalledTimes(1);
    expect(run.mock.calls[0]![0]).toEqual({
      kind: "connector.select-chatgpt-app",
      name: "Farol Dev",
      tunnelId: "synthetic-tunnel",
      connectorGeneration: 1,
    });
  });
  it("refuses to save an invalid name", async () => {
    const { host, run } = setup();
    await type(field(host), "-bad");
    expect(host.textContent).toContain(
      "Enter 1–64 letters, numbers, spaces, periods, underscores or hyphens.",
    );
    expect(button(host, "Save app name")!.disabled).toBe(true);
    await act(async () => button(host, "Save app name")!.click());
    expect(run).not.toHaveBeenCalled();
  });
  it("opens the ChatGPT Apps help page", async () => {
    const { host, run } = setup();
    await act(async () => button(host, "Open ChatGPT Apps")!.click());
    expect(run).toHaveBeenCalledTimes(1);
    expect(run.mock.calls[0]![0]).toEqual({
      kind: "onboarding.open-help",
      destination: "chatgpt",
    });
  });
  it("places the Test action in the setup footer host", () => {
    const { host, testActionHost } = setup({ testHost: true });
    expect(button(testActionHost, "Test in ChatGPT")?.className).toBe(
      "primary",
    );
    expect(button(host, "Test in ChatGPT")).toBeUndefined();
  });
  it("blocks the Test action and the name field while commands are not allowed", () => {
    const { host, testActionHost } = setup({ allowed: false, testHost: true });
    expect(field(host).disabled).toBe(true);
    expect(button(testActionHost, "Test in ChatGPT")!.disabled).toBe(true);
  });
  it.each([
    ["only the tunnel it replaced was tested", { testedTunnel: "earlier" }],
    ["the app was chosen for another tunnel", { chosenTunnel: "earlier" }],
  ])("does not call the app tested when %s", (_case, made) => {
    const { host } = setup({ dismissed: true, appName: "Farol", ...made });
    expect(host.textContent).not.toContain("App added and tested");
    expect(host.textContent).not.toContain("was added and tested");
  });

  // The record goes when another app is chosen: no mismatch is left to see.
  it("says an app ChatGPT never called is added, with the test as the step", () => {
    const { host } = setup({
      dismissed: true,
      appName: "Farol Next",
      testedTunnel: null,
    });
    expect(host.textContent).not.toContain("tested during setup");
    expect(host.textContent).not.toContain("App added and tested");
    expect(host.textContent).toContain("App added");
    expect(host.textContent).toContain(
      "Choose Test in ChatGPT to confirm that ChatGPT reaches this Mac.",
    );
  });

  // F6. A prefilled name is not a saved choice.
  it("offers to save the app name while no app is chosen", () => {
    const { host } = setup({ appName: null });
    expect(
      [...host.querySelectorAll("button")].map((b) => b.textContent),
    ).toContain("Save app name");
  });
  it("says why it waits while an earlier connection closes", () => {
    const { host } = setup({ appName: "Farol", earlierClient: "closing" });
    const status = host.querySelector(".setup-gate-status")!;
    expect(status.querySelector("strong")!.textContent).toBe(
      "Previous connection",
    );
    expect(status.querySelector("p")!.textContent).toBe(
      "The previous connection is still closing. Farol checks again by itself.",
    );
    expect(host.querySelector("#setup-test-blocked")!.textContent).toBe(
      "A connection test can run once this Mac is connected again.",
    );
  });

  // A saved and tested app is not shown as passing over that wait.
  it("marks the wait as the gate's own result, not the saved one", () => {
    const { host } = setup({
      dismissed: true,
      appName: "Farol",
      earlierClient: "closing",
      earlier: "refused",
    });
    const status = host.querySelector(".setup-gate-status")!;
    expect(status.querySelector("strong")!.textContent).toBe(
      "Previous connection",
    );
    expect(status.getAttribute("data-result-state")).not.toBe("success");
  });

  it("shows the saved-setup headings once Setup is completed", () => {
    const { host } = setup({ dismissed: true, appName: "Farol" });
    expect([...host.querySelectorAll("h3")].map((h) => h.textContent)).toEqual([
      "Your ChatGPT app",
      "Connection test",
    ]);
  });
});
