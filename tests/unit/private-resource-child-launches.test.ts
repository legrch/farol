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
import { parse } from "@babel/parser";
import { expect, it, vi } from "vitest";
import {
  SecureMcpConnectorRuntime,
  type TunnelLink,
} from "../../apps/desktop/connector/remote";

// Actual source composition with controlled IPC/process producers, not a native host.
const main = fs.readFileSync("src/apps/desktop/main.ts", "utf8");
const tasks = fs.readFileSync("apps/desktop/boot/tasks.ts", "utf8");
const hostStep = fs.readFileSync("apps/desktop/boot/host.ts", "utf8");
// The connector start lives in its own module; main only builds it.
const connectorStart = fs.readFileSync(
  "apps/desktop/connector/start.ts",
  "utf8",
);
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

// The connector's process is Go's: what the desktop still owns is the recheck
// of its accepted resources before it asks for a start.
function connectorRuntime(recheckExecution: () => Promise<void>) {
  const start = vi.fn(async () => ({ status: "refused", code: "UNUSED" }));
  const runtime = new SecureMcpConnectorRuntime(
    {
      root: "/private/connector",
      homePath: "/private/home",
      tempPath: "/private/tmp",
      recheckExecution,
    },
    {
      core: () =>
        ({
          tunnel: { start },
          backendAvailable: true,
        }) as unknown as TunnelLink,
    },
  );
  const input = {
    executablePath: "/selected/tunnel-client",
    executableSha256: "a".repeat(64),
    connectorGeneration: 1,
    computerGeneration: 1,
    buildId: "b".repeat(64),
    launchContractSha256: "c".repeat(64),
  };
  return { runtime, start, input };
}

it("asks for no connector start when its resources are unconfirmed", async () => {
  const { runtime, start, input } = connectorRuntime(async () => {
    throw Error("INTEGRITY_CHANGED");
  });
  expect(await runtime.start(input)).toMatchObject({
    state: "unreachable",
    code: "CONNECTOR_START_FAILED",
  });
  expect(start).not.toHaveBeenCalled();
});

function deferredVoid() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

it("asks for no connector start after withdrawal during its own recheck", async () => {
  const reached = deferredVoid();
  const released = deferredVoid();
  const { runtime, start, input } = connectorRuntime(async () => {
    reached.resolve();
    await released.promise;
  });
  let admitted = true;
  const original = runtime.start({
    ...input,
    beforeEffect: () => {
      if (!admitted) throw Error("WITHDRAWN");
    },
  });
  await reached.promise;
  admitted = false;
  released.resolve();
  await expect(original).rejects.toThrow("CONNECTOR_ADMISSION_WITHDRAWN");
  expect(start).not.toHaveBeenCalled();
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
