import fs from "node:fs";
import path from "node:path";
import { act } from "react";
import { beforeAll, expect, it, vi } from "vitest";
import { builtinEnvironments } from "vitest/runtime";
import { folderSetup } from "../../apps/desktop/renderer/computer/folder/flow";
import { mount } from "../renderer/setup-fixture";
import { build, buildDeskEngine, launch, machine } from "../support/desk";

vi.mock(
  "electron",
  async () => (await import("../support/desk-electron")).electron,
);
vi.mock("original-fs", async () => ({
  promises: (await import("node:fs")).promises,
}));
vi.mock("node:child_process", async (original) => {
  const real = await original<typeof import("node:child_process")>();
  const { running } = await import("../support/desk-electron");
  return {
    ...real,
    spawn: (...given: Parameters<typeof real.spawn>) => {
      const child = real.spawn(...given);
      if (given[1]?.[0] === "serve")
        running.getStore()!.link.attach(child as never);
      return child;
    },
  };
});
// The engine makes every connector's root in the machine's own directory for it.
vi.mock("../../apps/desktop/mcp/engine/parent", async (original) =>
  process.platform === "linux" ? { connectorParent: "/tmp" } : await original(),
);
vi.mock("../../apps/desktop/host/startup/lease", async (original) => ({
  ...(await original<object>()),
  isPromotionLeaseHeldSync: () => false,
  acquirePromotionLease: async () => ({}),
  verifyPromotionLease: async () => true,
  releasePromotionLease: async () => undefined,
}));

vi.mock("../renderer/fixture", async (original) => {
  const actual = await original<typeof import("../renderer/fixture")>();
  return { ...actual, bootstrap: () => ({ ...actual.bootstrap(), build }) };
});

// Run the desktop imports in Node (Electron's original-fs is a builtin), then
// give the real Setup page a DOM. The picker, sign-in and window transport are fixtures.
beforeAll(async () => {
  const dom = await builtinEnvironments.jsdom.setup(globalThis, {});
  return () => dom.teardown(globalThis);
});

it("checks the first workspace with read access when Go's settings notice beats the Add reply", async () => {
  const parent = path.resolve("_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  const root = fs.realpathSync(fs.mkdtempSync(path.join(parent, "first-")));
  try {
    const mac = machine(buildDeskEngine(root), root);
    const desk = await launch(mac);
    try {
      const h = await mount({
        step: "folders",
        value: desk.settings(),
        signIn: "authenticated",
        connectionRuntime: "stopped",
      });
      const flow = folderSetup(h.c);
      const sent: string[] = [];
      h.reply(async (command) => {
        sent.push(command.kind);
        const result = await desk.ask(command);
        // Deliver the document notification before the command reply, even on a
        // machine where the RPC reply beats the engine's document watcher.
        if (command.kind === "computer.add-workspace")
          await h.publish(desk.settings());
        return result;
      });
      expect(desk.settings().computer.workspaces).toEqual([]);
      await h.click("+ Add workspace");
      await act(async () => {
        await vi.waitFor(() => expect(flow.busy).toBe(false), {
          timeout: 15000,
        });
      });
      expect(sent).toEqual([
        "computer.choose-workspace",
        "computer.add-workspace",
        "computer.guide-folder",
      ]);
      expect(desk.settings().computer.workspaces).toMatchObject([
        { access: "read", accessCheck: { buildId: build.buildId } },
      ]);
      expect(h.button("Continue")?.disabled).toBe(false);
      await h.dispose();
    } finally {
      await desk.quit();
      await desk.cells.quit.trace.get()?.flushed();
    }
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
}, 300000);
