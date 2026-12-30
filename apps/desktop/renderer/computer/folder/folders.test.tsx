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
  identified = 1,
  exclusions = 0,
  allowed = true,
  pauseReason = null as string | null,
  commands,
  shellRefusal,
  refresh = async () => null,
}: {
  workspaces?: ReturnType<typeof workspace>[];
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
      folderSet: { ...reply.folderSet, identified, exclusions, shellRefusal },
    },
  };
  const facade = {
    getSnapshot: () => snapshot,
    subscribe: () => () => {},
  } as unknown as RendererFacade;
  const run = vi.fn(async (_command: ProductConfigurationCommand) => null);
  const runClassified = vi.fn(
    async (_command: ProductConfigurationCommand) => ({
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
  const mount = () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() =>
      root.render(
        createElement(Folders, {
          snapshot,
          facade,
          settings: value,
          actions,
        } as unknown as PageProps),
      ),
    );
    hosts.push({ unmount: () => root.unmount(), host });
    return host;
  };
  return { host: mount(), mount, facade, run, runClassified, snapshot };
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
  it("keeps Commands checked and explains a withheld shell once", () => {
    const { host } = setup({
      commands: { commands: "workspace", filePolicy: "approved-roots-v1" },
      workspaces: [
        workspace(projectId, "/approved/project", { gitHistoryApproved: true }),
        workspace(scratchId, "/approved/scratch", { gitHistoryApproved: true }),
      ],
      shellRefusal: "executable_integrity",
    });
    expect(
      host.querySelectorAll('input[type="checkbox"]:checked'),
    ).toHaveLength(2);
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
        "Full command access is on: ChatGPT can run any command on this Mac, with network access.",
      );
      expect(host.textContent).not.toContain(
        "Farol could not verify the system",
      );
      expect(
        host.querySelector('input[type="checkbox"], option[value="full"]'),
      ).toBeNull();
      await act(async () => button(host, "Withdraw command access").click());
      expect(run).toHaveBeenCalledExactlyOnceWith({
        kind: "computer.update-commands",
        commands: "none",
      });
      expect(runClassified).not.toHaveBeenCalled();
    },
  );

  it("shows saved full consent while withdrawal is disabled", () => {
    const { host } = setup({ commands: { commands: "full" }, allowed: false });
    expect(button(host, "Withdraw command access").disabled).toBe(true);
    expect(host.textContent).toContain("Full command access is on");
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
    await act(async () =>
      host.querySelector<HTMLInputElement>("input[type=checkbox]")!.click(),
    );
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
