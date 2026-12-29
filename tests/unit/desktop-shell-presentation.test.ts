import { admissionFixture } from "../support/desktop-admission";
import { describe, expect, it } from "vitest";
import {
  shellCommands,
  type ShellPublisher,
} from "../../apps/desktop/shell/navigation";
import { createShellRequests } from "../../apps/desktop/shell/request";
import { navigationHost } from "../support/navigation-host";

const names = [
  "requestQuickSwitcher",
  "requestSidebarToggle",
  "requestSettings",
  "closeShellOverlay",
] as const;

// Execute the actual small native publisher callbacks with injected window/IO
// ports: the navigation commands by import, the two
// shell requests from their factory. These fixtures prove no Electron window or native focus.
async function publishers({ quitting = false, quitWhileOpening = false } = {}) {
  const effects: string[] = [];
  const publications: unknown[][] = [];
  let opening: Promise<void> | undefined;
  const context: Record<string, unknown> = {
    quitInProgress: quitting,
    setupOpen: false,
    shellOverlay: "task-menu",
    sidebarMode: "overlay",
    window: {
      isDestroyed: () => false,
      webContents: { focus: () => effects.push("focus") },
    },
    applyLayout: () => effects.push("layout"),
    focusForLayout: () => effects.push("focus"),
    publishShellAction: (...args: unknown[]) => publications.push(args),
    ensureWindow: async () => {
      effects.push("open");
      if (quitWhileOpening) context.quitInProgress = true;
    },
    containWindowOpenFailure: (run: () => Promise<void>) => {
      opening = run();
      return opening;
    },
    recoverWindowOpenFailure: () => {
      throw Error("UNEXPECTED_RECOVERY");
    },
  };
  const publishShellAction = ((...args: unknown[]) =>
    (context.publishShellAction as (...values: unknown[]) => void)(
      ...args,
    )) as ShellPublisher["publishShellAction"];
  const commands = shellCommands(navigationHost(context), {
    publishShellAction,
    applyLayout: () => (context.applyLayout as () => void)(),
    focusForLayout: () => (context.focusForLayout as () => void)(),
    focusForLayoutAfterRendererCommit: () => {
      throw Error("UNEXPECTED_DEFERRED_FOCUS");
    },
  });
  const fixture = admissionFixture(context);
  const requests = createShellRequests({
    closed: () => fixture.desktopAdmission.closed(),
    contain: (work) =>
      (
        context.containWindowOpenFailure as (
          run: () => Promise<void>,
        ) => Promise<unknown>
      )(work),
    ensureWindow: () => (context.ensureWindow as () => Promise<void>)(),
    window: () => context.window as never,
    publishShellAction: (...args: unknown[]) =>
      (context.publishShellAction as (...values: unknown[]) => void)(...args),
  });
  const exports: Record<(typeof names)[number], () => void> = {
    requestSettings: requests.requestSettings,
    requestQuickSwitcher: commands.requestQuickSwitcher,
    requestSidebarToggle: commands.requestSidebarToggle,
    closeShellOverlay: commands.closeShellOverlay,
  };
  return {
    effects,
    publications,
    context,
    async invoke(name: (typeof names)[number]) {
      exports[name]();
      await opening;
    },
  };
}

describe("native Quit presentation ownership", () => {
  it.each(names)(
    "refuses %s during Quit before native presentation or publication",
    async (name) => {
      const host = await publishers({ quitting: true });
      await host.invoke(name);
      expect(host.effects).toEqual([]);
      expect(host.publications).toEqual([]);
      expect(host.context.shellOverlay).toBe("task-menu");
      expect(host.context.sidebarMode).toBe("overlay");
    },
  );
  it.each(names)("keeps %s usable before Quit", async (name) => {
    const host = await publishers();
    await host.invoke(name);
    expect(host.publications).toHaveLength(1);
  });
  it("does not publish or focus Settings when Quit starts during window opening", async () => {
    const host = await publishers({ quitWhileOpening: true });
    await host.invoke("requestSettings");
    expect(host.effects).toEqual(["open"]);
    expect(host.publications).toEqual([]);
    expect(host.context.quitInProgress).toBe(true);
    expect(host.context.shellOverlay).toBe("task-menu");
    expect(host.context.sidebarMode).toBe("overlay");
  });
});
