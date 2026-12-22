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
import { observeLocalRuntime } from "../../src/apps/desktop/local-runtime-lifetime";
import {
  createPreviewRuntime,
  type PreviewRuntimePorts,
  type PreviewRuntimeReady,
  type PreviewRuntimeTask,
} from "../../apps/desktop/runtime/host";

// The runtime launch imports `spawn` itself so the runtime launch inventory
// sees it; this replaces only that export with the context's scripted spawn.
const runtimeSpawn = vi.hoisted(() => vi.fn());
vi.mock("node:child_process", async (original) => ({
  ...(await original<typeof import("node:child_process")>()),
  spawn: runtimeSpawn,
}));

// Actual source composition with controlled IPC/process producers, not a native host.
const main = fs.readFileSync("src/apps/desktop/main.ts", "utf8");
const tasks = fs.readFileSync("apps/desktop/boot/tasks.ts", "utf8");
const hostStep = fs.readFileSync("apps/desktop/boot/host.ts", "utf8");
// The local runtime start lives in apps/desktop/runtime/host.ts; main only
// builds it. Its launch is exercised through the real factory below.
// The connector start lives in its own module; main only builds it.
const connectorStart = fs.readFileSync(
  "apps/desktop/connector/start.ts",
  "utf8",
);
const connector = fs.readFileSync(
  "src/apps/desktop/secure-mcp-connector-runtime.ts",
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
    ownedLocalRuntimes: new Map(),
    observeLocalRuntime,
    beforeConnectorEffect: vi.fn(),
    directory: "/Applications/Farol.app/Contents/Resources/app",
    process: { execPath: "/Applications/replaced/Electron", argv: [], env: {} },
    path,
  };
}

type RuntimeContext = ReturnType<typeof resources> & {
  spawn: (...args: unknown[]) => unknown;
  runtimeStopping?: boolean;
  runtimeState?: string;
  runtimeError?: string | null;
  runtime?: PreviewRuntimeReady | null;
  taskCountsBeforeRuntimeExit?: object | null;
  activeDesktopIdentity?: { runtimeIdentity: string };
  demoMode?: boolean;
  expectedTasks?: readonly PreviewRuntimeTask[];
  readySchema?: PreviewRuntimePorts<PreviewRuntimeReady>["readySchema"];
};

// The real factory over the same private-resource context. The runtime child
// and its generation are owned by the factory, so a test observes them through
// what a second start does and what the spawn mock saw.
function previewRuntime(context: RuntimeContext) {
  const fixture = admissionFixture(context);
  runtimeSpawn.mockReset();
  runtimeSpawn.mockImplementation((...args: unknown[]) =>
    fixture.spawn(...args),
  );
  return createPreviewRuntime<PreviewRuntimeReady>({
    desktopAdmission: fixture.desktopAdmission,
    ownedLocalRuntimes: fixture.ownedLocalRuntimes,
    runtimeStopping: () => fixture.runtimeStopping ?? false,
    setRuntimeStopping: (value) => {
      fixture.runtimeStopping = value;
    },
    setRuntime: (value) => {
      fixture.runtime = value;
    },
    setRuntimeState: (value) => {
      fixture.runtimeState = value;
    },
    setRuntimeError: (value) => {
      fixture.runtimeError = value;
    },
    setTaskCountsBeforeRuntimeExit: (value) => {
      fixture.taskCountsBeforeRuntimeExit = value;
    },
    installedUpdates: fixture.installedUpdates,
    activeDesktopIdentity: fixture.activeDesktopIdentity ?? {
      runtimeIdentity: "controlled-runtime",
    },
    demoMode: fixture.demoMode ?? false,
    expectedTasks: fixture.expectedTasks ?? [],
    readySchema: fixture.readySchema ?? {
      safeParse: () => ({ success: false }),
    },
    streamControllers: new Map(),
    pendingComputer: new Map(),
    taskSurfaceFailures: new Map(),
    stopStreams: vi.fn(),
    disposeTaskViews: vi.fn(),
    publishRuntimeStatus: vi.fn(),
    observeLocalRuntime: fixture.observeLocalRuntime,
    setTimeout,
    clearTimeout,
    env: fixture.process.env,
    argv: fixture.process.argv,
  });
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

it("starts the actual local runtime through private executable and Node IPC after recheck", async () => {
  const order: string[] = [];
  const recheck = vi.fn(async () => {
    order.push("recheck");
  });
  const child = new EventEmitter();
  const ready = { identity: "controlled-runtime", tasks: [] };
  const spawn = vi.fn((..._args: unknown[]) => {
    order.push("spawn");
    queueMicrotask(() => child.emit("message", ready));
    return child;
  });
  const context = {
    ...resources(recheck),
    spawn,
    setTimeout,
    clearTimeout,
    runtimeStopping: false,
    runtime: null,
    runtimeState: "starting",
    runtimeError: null,
    taskCountsBeforeRuntimeExit: null,
    activeDesktopIdentity: { runtimeIdentity: ready.identity },
    demoMode: false,
    expectedTasks: [],
    readySchema: {
      safeParse: (message: unknown) => ({
        success: true as const,
        data: message as PreviewRuntimeReady,
      }),
    },
  };
  await previewRuntime(context).start();
  expect(order).toEqual(["recheck", "spawn"]);
  expect(spawn.mock.calls[0]![0]).toBe(privateExecutable);
  expect(spawn.mock.calls[0]![1]).toEqual([
    path.join(privateDirectory, "runtime.cjs"),
  ]);
  expect(spawn.mock.calls[0]![2]).toMatchObject({
    env: { ELECTRON_RUN_AS_NODE: "1" },
    stdio: ["ignore", "ignore", "ignore", "ipc"],
    serialization: "advanced",
  });
  expect(context.runtimeState).toBe("ready");
});

it("reports a native runtime spawn refusal without an unhandled process error", async () => {
  const child = new EventEmitter();
  const context = {
    ...resources(),
    spawn: vi.fn((..._args: unknown[]) => {
      queueMicrotask(() => child.emit("error", Error("ENOENT")));
      return Object.assign(child, { kill: vi.fn() });
    }),
    setTimeout,
    clearTimeout,
    runtimeStopping: false,
    runtime: null,
    runtimeState: "starting",
    runtimeError: null,
    taskCountsBeforeRuntimeExit: null,
    activeDesktopIdentity: { runtimeIdentity: "controlled-runtime" },
    demoMode: false,
  };
  const host = previewRuntime(context);
  await host.start();
  expect(context.runtimeState).toBe("failed");
  expect(context.runtimeError).toBe("RUNTIME_PROCESS_NOT_STARTED");
  // The failed start released its child slot: once the owned lifetime is gone
  // a second start is not refused as already owned and reaches spawn again.
  expect(context.spawn).toHaveBeenCalledTimes(1);
  context.ownedLocalRuntimes.clear();
  await host.start();
  expect(context.spawn).toHaveBeenCalledTimes(2);
});

it("refuses local-runtime dispatch on failed authenticated resource recheck", async () => {
  const spawn = vi.fn();
  const context = {
    ...resources(
      vi.fn(async () => {
        throw Error("INTEGRITY_CHANGED");
      }),
    ),
    spawn,
    runtimeStopping: false,
  };
  await expect(previewRuntime(context).start()).rejects.toThrow(
    "INTEGRITY_CHANGED",
  );
  expect(spawn).not.toHaveBeenCalled();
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

it.each(["runtimeStopping", "quitInProgress", "installedUpdateAdmission"])(
  "does not spawn after %s during original resource recheck",
  async (flag) => {
    const reached = deferredVoid();
    const release = deferredVoid();
    const spawn = vi.fn();
    const context = {
      ...resources(
        vi.fn(async () => {
          reached.resolve();
          await release.promise;
        }),
      ),
      spawn,
      runtimeStopping: false,
    };
    const original = previewRuntime(context).start();
    await reached.promise;
    Object.assign(context, { [flag]: true });
    release.resolve();
    await original;
    expect(spawn).not.toHaveBeenCalled();
    expect(context.ownedLocalRuntimes.size).toBe(0);
  },
);

it.each(["quitInProgress", "installedUpdateAdmission"])(
  "does not reset stop or recheck resources when %s already owns admission",
  async (flag) => {
    const recheck = vi.fn();
    const spawn = vi.fn();
    const context = {
      ...resources(recheck),
      [flag]: true,
      runtimeStopping: true,
      spawn,
    };
    await previewRuntime(context).start();
    expect(recheck).not.toHaveBeenCalled();
    expect(spawn).not.toHaveBeenCalled();
    expect(context.runtimeStopping).toBe(true);
  },
);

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
