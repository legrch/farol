import {
  createInstalledUpdateHost,
  type InstalledUpdateHostPorts,
} from "../../apps/desktop/update/host";
import { windowHost } from "../support/window-host";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { stripTypeScriptTypes } from "node:module";
import { parse } from "@babel/parser";
import { expect, it, vi } from "vitest";

// Actual source composition with controlled IPC/process producers, not a native host.
const main = fs.readFileSync("src/apps/desktop/main.ts", "utf8");
const tasks = fs.readFileSync("apps/desktop/boot/tasks.ts", "utf8");
const hostStep = fs.readFileSync("apps/desktop/boot/host.ts", "utf8");
function select(
  source: string,
  predicate: (node: Record<string, unknown>) => boolean,
) {
  const matches: Record<string, unknown>[] = [];
  function visit(value: unknown): void {
    if (!value || typeof value !== "object") return;
    const node = value as Record<string, unknown>;
    if (predicate(node)) matches.push(node);
    for (const child of Object.values(node)) {
      if (Array.isArray(child)) child.forEach(visit);
      else if (child && typeof child === "object") visit(child);
    }
  }
  visit(parse(source, { sourceType: "module", plugins: ["typescript"] }));
  if (matches.length !== 1) throw Error("CHILD_COMPOSITION_MISSING");
  const match = matches[0];
  if (!match) throw Error("CHILD_COMPOSITION_MISSING");
  return source.slice(match.start as number, match.end as number);
}
const privateDirectory = "/private/accepted/Farol.app/Contents/Resources/app";
const privateExecutable = "/private/accepted/Electron";
function resources(
  recheck: () => Promise<void> = vi.fn(async () => undefined),
) {
  const installedUpdates = createInstalledUpdateHost({
    directory: "/Applications/Farol.app/Contents/Resources/app",
  } as InstalledUpdateHostPorts);
  installedUpdates.resourcesOrigin = {
    execution: { directory: privateDirectory, executable: privateExecutable },
    recheck,
  } as NonNullable<typeof installedUpdates.resourcesOrigin>;
  return {
    installedUpdates,
    desktopExecutionResources: installedUpdates.resources,
    quitInProgress: false,
    installedUpdateAdmission: false,
    directory: "/Applications/Farol.app/Contents/Resources/app",
    process: { execPath: "/Applications/replaced/Electron", argv: [], env: {} },
    path,
  };
}

it("selects private safe-open and renderer resources from actual callers", async () => {
  const context = resources();
  // The helper path as composed: the entry's constructor, the task step's call
  // and the host's answer for the resource directory.
  const property = (source: string, name: string) =>
    select(
      source,
      (node) =>
        node.type === "ObjectProperty" &&
        (node.key as { name?: string })?.name === name,
    );
  const call = select(
    tasks,
    (node) =>
      node.type === "CallExpression" &&
      (node.callee as { property?: { name?: string } })?.property?.name ===
        "createNativeWorkspace",
  );
  const scope = {
    path,
    SAFE_OPEN_HELPER: {},
    NativeReadonlyWorkspace: class {
      constructor(readonly options: { helperPath: string }) {}
    },
    services: { installedUpdates: context.installedUpdates },
  };
  const workspace = vm.runInNewContext(
    stripTypeScriptTypes(
      `const parts = ({${property(main, "createNativeWorkspace")}});
       const later = ({${property(hostStep, "resourceDirectory")}});
       ${call}`,
    ),
    scope,
  );
  expect(workspace.options.helperPath).toBe(
    path.join(privateDirectory, "computer-safe-open.py"),
  );
  const preload = vi.fn();
  const stop = new Error("controlled constructor boundary");
  const host = windowHost({
    ...context,
    windowMode: "hidden",
    initialWindowSize: { width: 800, height: 600 },
    desktopExecutionResources: context.installedUpdates.resources,
    BrowserWindow: class {
      constructor(options: { webPreferences: { preload: string } }) {
        preload(options.webPreferences.preload);
        // Inspect the real factory's constructor input without a native window.
        throw stop;
      }
    },
  });
  await expect(host.createWindow()).rejects.toBe(stop);
  expect(preload).toHaveBeenCalledExactlyOnceWith(
    path.join(privateDirectory, "preload.cjs"),
  );
});
