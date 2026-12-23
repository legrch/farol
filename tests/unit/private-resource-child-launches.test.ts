import {
  createInstalledUpdateHost,
  type InstalledUpdateHostPorts,
} from "../../apps/desktop/update/host";
import { admissionFixture } from "../support/desktop-admission";
import { windowHost } from "../support/window-host";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { stripTypeScriptTypes } from "node:module";
import { EventEmitter } from "node:events";
import { parse } from "@babel/parser";
import { expect, it, vi } from "vitest";

// Actual source composition with controlled IPC/process producers, not a native host.
const main = fs.readFileSync("src/apps/desktop/main.ts", "utf8");
const tasks = fs.readFileSync("apps/desktop/boot/tasks.ts", "utf8");
const hostStep = fs.readFileSync("apps/desktop/boot/host.ts", "utf8");
// The connector start lives in its own module; main only builds it.
const connectorStart = fs.readFileSync(
  "apps/desktop/connector/start.ts",
  "utf8",
);
const connector = fs.readFileSync("apps/desktop/connector/runtime.ts", "utf8");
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
    beforeConnectorEffect: vi.fn(),
    directory: "/Applications/Farol.app/Contents/Resources/app",
    process: { execPath: "/Applications/replaced/Electron", argv: [], env: {} },
    path,
  };
}

it("selects private MCP, safe-open and renderer resources from actual callers", async () => {
  const context = resources();
  const mcp = select(
    connectorStart,
    (node) =>
      node.type === "CallExpression" &&
      (
        node.callee as {
          object?: { expression?: { callee?: { name?: string } } };
          property?: { name?: string };
        }
      )?.object?.expression?.callee?.name === "secureMcpConnectorRuntime" &&
      (node.callee as { property?: { name?: string } })?.property?.name ===
        "configure",
  );
  const configured = vm.runInNewContext(
    `const resources = desktopExecutionResources(); ${stripTypeScriptTypes(mcp)}`,
    admissionFixture({
      ...context,
      connector: {
        tunnelClient: { executablePath: "/selected/tunnel-client" },
        tunnelId: "controlled",
      },
      credentialReference: "private-reference",
      launchFile: "/private/contract.json",
      secureMcpConnectorRuntime: () => ({
        configure: (value: object) => value,
      }),
    }),
  );
  expect(configured.mcp).toEqual({
    electronPath: privateExecutable,
    entryPath: path.join(privateDirectory, "computer-mcp.cjs"),
    launchContractPath: "/private/contract.json",
  });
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

it.each([false, true])(
  "uses private connector anchor or refuses before spawn: %s",
  async (fail) => {
    const code = select(
      connector,
      (node) =>
        node.type === "VariableDeclarator" &&
        (node.id as { name?: string })?.name === "startProcess",
    );
    const child = new EventEmitter();
    const spawn = vi.fn((..._args: unknown[]) => {
      queueMicrotask(() => child.emit("spawn"));
      return child;
    });
    const recheck = vi.fn(async () => {
      if (fail) throw Error("INTEGRITY_CHANGED");
    });
    class Refusal extends Error {}
    const start = vm.runInNewContext(
      `${stripTypeScriptTypes(select(connector, (node) => node.type === "FunctionDeclaration" && (node.id as { name?: string })?.name === "assertConnectorDispatch"))}; const ${stripTypeScriptTypes(code)}; startProcess`,
      admissionFixture({
        process: {
          platform: "darwin",
          execPath: "/Applications/replaced/Electron",
        },
        fs: { access: vi.fn(async () => undefined), constants: { X_OK: 1 } },
        spawn,
        CONNECTOR_GROUP_ANCHOR: "controlled-anchor",
        ConnectorProcessNotStarted: Refusal,
        observedConnectorChild: (value: object) => value,
      }),
    );
    const result = start(
      {
        executablePath: "/selected/tunnel-client",
        arguments: ["run"],
        cwd: "/private/cwd",
        environment: {},
      },
      privateExecutable,
      recheck,
    );
    if (fail) {
      await expect(result).rejects.toThrow(
        "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED",
      );
      expect(spawn).not.toHaveBeenCalled();
    } else {
      expect(await result).toBe(child);
      expect(spawn.mock.calls[0]![0]).toBe(privateExecutable);
      expect(spawn.mock.calls[0]![1]).toEqual([
        "-e",
        "controlled-anchor",
        "--",
        "/selected/tunnel-client",
        "run",
      ]);
    }
  },
);

function deferredVoid() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

it("refuses the actual connector anchor after withdrawal during its inner recheck", async () => {
  const code = select(
    connector,
    (node) =>
      node.type === "VariableDeclarator" &&
      (node.id as { name?: string })?.name === "startProcess",
  );
  const guard = select(
    connector,
    (node) =>
      node.type === "FunctionDeclaration" &&
      (node.id as { name?: string })?.name === "assertConnectorDispatch",
  );
  const reached = deferredVoid();
  const released = deferredVoid();
  let admitted = true;
  const spawn = vi.fn();
  class NotStarted extends Error {}
  const start = vm.runInNewContext(
    `${stripTypeScriptTypes(guard)}; const ${stripTypeScriptTypes(code)}; startProcess`,
    admissionFixture({
      process: { platform: "darwin" },
      fs: { access: vi.fn(async () => undefined), constants: { X_OK: 1 } },
      spawn,
      ConnectorProcessNotStarted: NotStarted,
    }),
  );
  const original = start(
    {
      executablePath: "/selected/tunnel-client",
      arguments: ["run"],
      cwd: "/private/cwd",
      environment: {},
    },
    privateExecutable,
    async () => {
      reached.resolve();
      await released.promise;
    },
    () => {
      if (!admitted) throw Error("WITHDRAWN");
    },
  );
  await reached.promise;
  admitted = false;
  released.resolve();
  await expect(original).rejects.toThrow("CONNECTOR_ADMISSION_WITHDRAWN");
  expect(spawn).not.toHaveBeenCalled();
});

it.each(["quit", "update", "recovery"])(
  "uses the caller's actual synchronous guard for %s withdrawal",
  (kind) => {
    const declaration = select(
      connectorStart,
      (node) =>
        node.type === "VariableDeclarator" &&
        (node.id as { name?: string })?.name === "beforeConnectorEffect",
    );
    let recovery = true;
    const context = {
      quitInProgress: false,
      installedUpdateAdmission: false,
      recoveryPermitted: () => recovery,
    };
    const guard = vm.runInNewContext(
      `const ${stripTypeScriptTypes(declaration)}; beforeConnectorEffect`,
      admissionFixture(context),
    );
    expect(() => guard()).not.toThrow();
    if (kind === "quit") context.quitInProgress = true;
    else if (kind === "update") context.installedUpdateAdmission = true;
    else recovery = false;
    expect(() => guard()).toThrow("CONNECTOR_ADMISSION_WITHDRAWN");
  },
);
