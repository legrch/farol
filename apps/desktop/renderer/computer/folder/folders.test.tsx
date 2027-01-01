import { published } from "../../../../../tests/fixtures/steps";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
} from "../../../ipc/configuration/contract";
import { Folders } from "./folders";
import { folderSetupByWindow } from "./flow";
import type { RendererFacade } from "../../contract/facade";
import type {
  ActionDispatch,
  Actions,
  PageProps,
} from "../../command/dispatch/actions";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

const selector = (host: HTMLElement) =>
  host.querySelector<HTMLSelectElement>('select[aria-label="Commands"]')!;
async function choose(host: HTMLElement, value: string) {
  const field = selector(host);
  await act(async () => {
    field.focus();
    field.value = value;
    field.dispatchEvent(new Event("change", { bubbles: true }));
  });
}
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
const rootIdentity = { device: "1", inode: "2" };
function workspace(
  id: string,
  root: string,
  over: Record<string, unknown> = {},
) {
  return {
    workspaceId: id,
    root,
    label: root,
    access: "read" as const,
    excludedPaths: [],
    rootIdentity,
    accessCheck: {
      buildId,
      computerGeneration: 1,
      verifiedAt: "2026-10-02T20:00:00.000Z",
      rootIdentity,
    },
    ...over,
  };
}
const projectId = "22222222-2222-4222-8222-222222222222";
const scratchId = "44444444-4444-4444-8444-444444444444";
function setup({
  workspaces = [
    workspace(projectId, "/approved/project"),
    workspace(scratchId, "/approved/scratch", {
      accessCheck: null,
    }),
  ],
  choices,
  identified = 1,
  exclusions = 0,
  allowed = true,
  pauseReason = null as string | null,
  commands,
  shellRefusal,
  refresh = async () => null,
}: {
  workspaces?: ReturnType<typeof workspace>[];
  choices?: ("none" | "workspace" | "full")[];
  identified?: number;
  exclusions?: number;
  allowed?: boolean;
  pauseReason?: string | null;
  commands?: Record<string, unknown>;
  shellRefusal?: "executable_integrity";
  refresh?: () => Promise<null>;
} = {}) {
  const value = settings();
  Object.assign(value.computer, { workspaces, ...commands });
  const reply = published(value, buildId);
  const snapshot = {
    environment: "preview",
    status: "current",
    runtime: "ready",
    buildId,
    destination: { area: "setup", setupStep: "folders" },
    evidence: null,
    intents: {},
    configuration: {
      ...reply,
      sequence: "1",
      engineGeneration: 1,
      assessment: {
        buildId,
        runtimeCurrent: false,
        confirmed: false,
        connectorUncertain: false,
        taskReady: false,
        holds: {
          ordinary: false,
          recovering: false,
          checking: false,
          chat: false,
        },
        folders: workspaces.map(({ workspaceId }) => ({
          workspaceId,
          checked: workspaceId === projectId,
          readCandidate: false,
        })),
      },
      folderSet: {
        ...reply.folderSet,
        ...(choices && { commandChoices: choices }),
        identified,
        exclusions,
        shellRefusal,
      },
    },
  };
  const facade = {
    getSnapshot: () => snapshot,
    subscribe: () => () => {},
  } as unknown as RendererFacade;
  const run = vi.fn(async (_command: ProductConfigurationCommand) => null);
  const runClassified = vi.fn(
    async (_command: ProductConfigurationCommand): Promise<ActionDispatch> => ({
      state: "not-sent" as const,
    }),
  );
  const actions = {
    allowed: () => allowed,
    run,
    runClassified,
    computerPauseReason: pauseReason,
    refresh,
    disabled: false,
  } as unknown as Actions;
  const render = (
    root: ReturnType<typeof createRoot>,
    current: typeof snapshot,
  ) => {
    act(() =>
      root.render(
        createElement(Folders, {
          snapshot: current,
          facade,
          settings: current.configuration.settings,
          actions,
        } as unknown as PageProps),
      ),
    );
  };
  const mount = () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    render(root, snapshot);
    hosts.push({ unmount: () => root.unmount(), host });
    return {
      host,
      rerender: (current: typeof snapshot) => render(root, current),
    };
  };
  return {
    ...mount(),
    mount: () => mount().host,
    facade,
    run,
    runClassified,
    snapshot,
  };
}
const button = (host: ParentNode, text: string) =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === text)!;
const row = (host: HTMLElement, name: string) =>
  host.querySelector<HTMLElement>(`article[aria-label="Workspace ${name}"]`)!;

describe("Folders", () => {
  it("renders each approved folder with its saved check", () => {
    const { host } = setup();
    expect(
      host.querySelector(".setup-workspaces")?.getAttribute("aria-label"),
    ).toBe("Approved workspaces");
    const project = row(host, "project");
    expect(project.querySelector("strong")?.textContent).toBe("project");
    expect(project.querySelector("p")?.textContent).toBe("/approved/project");
    expect(project.querySelector(".setup-success")?.textContent).toBe(
      "✓ Works",
    );
    expect(button(project, "Re-check")).toBeTruthy();
    const scratch = row(host, "scratch");
    expect(scratch.querySelector(".setup-success")).toBeNull();
    expect(scratch.textContent).toContain(
      "Workspace access has not passed its check.",
    );
    expect(button(scratch, "Check access")).toBeTruthy();
    expect(button(host, "+ Add workspace").className).toBe("subtle");
  });
  it("shows the empty state with a primary add button", () => {
    const { host } = setup({ workspaces: [] });
    expect(host.querySelectorAll("article")).toHaveLength(0);
    expect(button(host, "+ Add workspace").className).toBe("primary");
    expect(host.textContent).toContain("Add a workspace to continue.");
  });
  it("says why nothing is shared where the list is too long", () => {
    const many = (length: number, over: Record<string, unknown> = {}) =>
      Array.from({ length }, (_, index) =>
        workspace(`w${index}`, `/work/w${index}`, over),
      );
    const excluded = (length: number) =>
      Array.from({ length }, (_, index) => `/work/x/${index}`);
    const text = (
      workspaces: ReturnType<typeof many>,
      identified: number,
      exclusions = 0,
    ) => setup({ workspaces, identified, exclusions }).host.textContent;

    expect(text(many(32), 32)).not.toContain("Farol can hold");
    expect(text(many(33), 33)).toContain("Remove one first.");
    expect(text(many(34), 34)).toContain(
      "Farol can hold 32 folders and shares none while there are more. Remove 2 first.",
    );
    // A folder without its identity is not part of what is shared.
    expect(
      text(
        [
          ...many(32),
          workspace("legacy", "/work/legacy", { rootIdentity: undefined }),
        ],
        32,
      ),
    ).not.toContain("Farol can hold");
    expect(text(many(2, { excludedPaths: excluded(16) }), 2, 32)).not.toContain(
      "Farol can hold",
    );
    expect(text(many(2, { excludedPaths: excluded(17) }), 2, 34)).toContain(
      "Farol can hold 32 excluded paths in all and shares no folder while there are more.",
    );
  });

  it("shows the writable-by-others note only on a checked folder", () => {
    const flagged = workspace(projectId, "/approved/project");
    Object.assign(flagged.accessCheck!, { writableByOthers: true });
    const stale = workspace(scratchId, "/approved/scratch", {
      accessCheck: { ...flagged.accessCheck!, buildId: "9".repeat(64) },
    });
    const { host } = setup({ workspaces: [flagged, stale] });
    expect(
      row(host, "project").querySelector('p[role="note"]')?.textContent,
    ).toBe("Other users of this Mac can change files in this folder.");
    expect(row(host, "scratch").querySelector('[role="note"]')).toBeNull();
  });
  it("replaces the checks with the pause reason", () => {
    const { host } = setup({
      pauseReason: "Wait for the current check to finish.",
    });
    expect(host.textContent).not.toContain("✓ Works");
    expect(host.textContent).toContain("Wait for the current check to finish.");
    expect(button(row(host, "project"), "Check access")).toBeTruthy();
  });
  it("disables every control while the actions are not allowed", () => {
    const { host } = setup({ allowed: false });
    for (const control of host.querySelectorAll<
      HTMLButtonElement | HTMLSelectElement | HTMLInputElement
    >("button, select, input"))
      expect(control.disabled).toBe(true);
  });
  it("keeps Workspace only selected and explains a withheld shell once", () => {
    const { host } = setup({
      commands: { commands: "workspace", filePolicy: "approved-roots-v1" },
      workspaces: [
        workspace(projectId, "/approved/project", { gitHistoryApproved: true }),
        workspace(scratchId, "/approved/scratch", { gitHistoryApproved: true }),
      ],
      shellRefusal: "executable_integrity",
    });
    expect(selector(host).value).toBe("workspace");
    expect(
      host.textContent?.match(/Commands are on but unavailable right now/gu),
    ).toHaveLength(1);
    expect(host.textContent).toContain(
      "Farol could not verify the system or the files it needs to run commands.",
    );
  });
  it.each([true, false])(
    "withdraws full consent directly with folders=%s",
    async (withFolders) => {
      const { host, run, runClassified } = setup({
        commands: { commands: "full" },
        ...(withFolders ? {} : { workspaces: [] }),
        shellRefusal: "executable_integrity",
      });
      expect(host.textContent).toContain(
        "Full access is on. Off blocks new commands and asks running commands to stop.",
      );
      expect(host.textContent).toContain(
        "Detached processes may continue. Inspect any unconfirmed stop.",
      );
      expect(host.textContent).not.toContain(
        "Farol could not verify the system",
      );
      expect(selector(host).value).toBe("full");
      expect(host.querySelector("dialog")).toBeNull();
      await choose(host, "none");
      expect(run).toHaveBeenCalledExactlyOnceWith({
        kind: "computer.update-commands",
        commands: "none",
      });
      expect(runClassified).not.toHaveBeenCalled();
    },
  );

  it("offers only the choices in the engine reply", async () => {
    const { host, runClassified } = setup({ choices: ["none", "workspace"] });
    expect([...selector(host).options].map((option) => option.value)).toEqual([
      "none",
      "workspace",
    ]);
    await choose(host, "full");
    expect(host.querySelector("dialog")).toBeNull();
    expect(runClassified).not.toHaveBeenCalled();
  });

  it("opens one confirmation and restores focus on Cancel and Escape", async () => {
    const { host, runClassified, run } = setup();
    expect(host.querySelectorAll('select[aria-label="Commands"]')).toHaveLength(
      1,
    );
    expect(selector(host).value).toBe("none");
    for (const escape of [false, true]) {
      await choose(host, "full");
      const dialog = host.querySelector("dialog[open]")!;
      expect(dialog.querySelectorAll("button")).toHaveLength(2);
      expect(document.activeElement).toBe(button(dialog, "Cancel"));
      expect(dialog.textContent).toContain("without a sandbox");
      expect(dialog.textContent).toContain("read and change anything you can");
      expect(dialog.textContent).toContain(
        "Off blocks new commands and asks running commands to stop.",
      );
      expect(dialog.textContent).toContain(
        "Detached processes may continue. Inspect any unconfirmed stop.",
      );
      await act(async () => {
        if (escape)
          dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
        else button(dialog, "Cancel").click();
      });
      expect(host.querySelector("dialog")).toBeNull();
      expect(document.activeElement).toBe(selector(host));
      expect(selector(host).value).toBe("none");
    }
    expect(run).not.toHaveBeenCalled();
    expect(runClassified).not.toHaveBeenCalled();
  });

  it("confirms once against the original scope and never repeats a lost grant", async () => {
    const { host, run, runClassified, snapshot, facade, rerender, mount } =
      setup();
    runClassified.mockResolvedValue({ state: "attempted", result: null });
    await choose(host, "full");
    expect(runClassified).not.toHaveBeenCalled();
    const live = structuredClone(snapshot);
    live.configuration.settings.computer.generation++;
    live.configuration.settings.computer.commandGeneration = 1;
    Object.assign(facade, { getSnapshot: () => live });
    rerender(live);
    await act(async () => button(host, "Allow full access").click());
    expect(runClassified).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        kind: "computer.guide-folder",
        commands: "full",
        previousCommands: "none",
        commandGeneration: 0,
        generation: 1,
        workspaceId: projectId,
        folderIds: [projectId, scratchId],
        connectorGeneration: 1,
        buildId,
      }),
    );
    expect(host.querySelector("dialog")).toBeNull();
    const again = mount();
    expect(again.textContent).toContain("Command access is unconfirmed.");
    expect(selector(again).value).toBe("");
    expect(selector(again).disabled).toBe(false);
    await choose(again, "none");
    expect(run).toHaveBeenCalledExactlyOnceWith({
      kind: "computer.update-commands",
      commands: "none",
    });
    const request = runClassified.mock.calls[0]![0];
    if (request.kind !== "computer.guide-folder") throw Error("Missing grant");
    expect(
      folderSetupByWindow.get(facade)?.awaiting?.has(request.operationId),
    ).toBe(true);
    await choose(host, "full");
    expect(host.querySelector("dialog")).toBeNull();
    expect(runClassified).toHaveBeenCalledOnce();
  });

  it("can return to Workspace only without another confirmation", async () => {
    const { host, runClassified } = setup({ commands: { commands: "full" } });
    await choose(host, "workspace");
    expect(runClassified).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        commands: "workspace",
        previousCommands: "full",
        filePolicy: "approved-roots-v1",
      }),
    );
    expect(host.querySelector("dialog")).toBeNull();
  });

  it("shows saved full consent while withdrawal is disabled", () => {
    const { host } = setup({ commands: { commands: "full" }, allowed: false });
    expect(selector(host).disabled).toBe(true);
    expect(host.textContent).toContain("Full access is on");
  });

  it("explains the command state of the profile", () => {
    const { host } = setup({
      commands: { commands: "verification" },
    });
    expect(host.textContent).toContain(
      "This profile currently allows Git checks only.",
    );
  });
  it("sends the folder picker, remove and verify commands", async () => {
    const { host, run, runClassified } = setup();
    await act(async () => button(host, "+ Add workspace").click());
    expect(run).toHaveBeenLastCalledWith({ kind: "computer.choose-workspace" });
    run.mockClear();
    await act(async () => button(host, "Remove scratch").click());
    expect(run).toHaveBeenCalledWith({
      kind: "computer.remove-workspace",
      workspaceId: scratchId,
    });
    await act(async () => button(row(host, "project"), "Re-check").click());
    expect(runClassified.mock.calls[0]![0]).toMatchObject({
      kind: "computer.guide-folder",
      workspaceId: projectId,
    });
  });
  it("sends the folders and generation shown when Commands was rendered", async () => {
    const { host, snapshot, facade, runClassified } = setup();
    const live = structuredClone(snapshot);
    live.configuration.settings.computer.generation++;
    live.configuration.settings.computer.workspaces.pop();
    Object.assign(facade, { getSnapshot: () => live });
    await choose(host, "workspace");
    expect(runClassified.mock.calls[0]![0]).toMatchObject({
      generation: 1,
      folderIds: [projectId, scratchId],
      commands: "workspace",
    });
  });

  // Nothing else redraws a page: the window's snapshot need not change when
  // the flow ends.
  it("frees a page mounted again while a folder flow ran", async () => {
    const { mount, host, run } = setup();
    let end = (_value: null) => {};
    run.mockImplementation(
      () => new Promise<null>((resolve) => (end = resolve)),
    );
    await act(async () => button(host, "Remove scratch").click());
    const first = hosts.pop()!;
    act(() => first.unmount());
    first.host.remove();
    const again = mount();
    expect(button(again, "Remove scratch").disabled).toBe(false);
    expect(button(again, "Re-check").disabled).toBe(true);
    await act(async () => end(null));
    expect(button(again, "Remove scratch").disabled).toBe(false);
    expect(button(again, "+ Add workspace").disabled).toBe(false);
  });
  it("keeps one guided flow per window", () => {
    const { facade } = setup();
    const flow = folderSetupByWindow.get(facade);
    expect(flow?.busy).toBe(false);
    expect(flow?.unconfirmed).toBeFalsy();
  });
});
