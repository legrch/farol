import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, entry, everyStep, lends } from "../support/composition";

// The runtime status lives in apps/desktop/runtime/status.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads, that the wrappers main keeps still reach the one owner, or that
// every consumer still gets them by their old names, so a swapped getter or a
// port left on a stale copy would pass every other test. This asserts the
// wiring as text; it executes nothing from the composition.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = composition("status");
  const begin = source.indexOf("function runtimeStatus() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n}\n", begin) + 2)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("runtime status wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await read();
    for (const name of [
      "runtime",
      "runtimeState",
      "runtimeError",
      "window",
      "desktopGoCore",
      "configuration",
      "selectedTaskId",
      "chatGptRoute",
    ] as const)
      expect(body).toContain(lends(name));
    // The recovered task and the sign-in outcome are host cells: only their
    // getters are lent.
    const state = await readFile(stateSource, "utf8");
    expect(body).toContain("recoverableChatGptTask: cells.recovery.task.get,");
    expect(state).toContain("recovery: recoveryCells(),");
    expect(body).toContain("chatGptSignInOutcome: cells.signIn.outcome.get,");
    expect(state).toContain("signIn: signInCells(),");
  });

  it("shares the const owners and the function ports by reference", async () => {
    const { source, body } = await read();
    expect(body).toContain(
      " liveTaskRoutes: done.liveTaskRoutes, recoverableChatGptTask: cells.recovery.task.get, chatGptSignInOutcome: cells.signIn.outcome.get, chatGptSignInBlocked: done.chatGptSignInBlocked, nativeImage,",
    );
    expect(body).toContain(
      " directory, env: process.env, versions: process.versions, productName: base.productName, bundleId: base.bundleId, activeDesktopIdentity, buildIdentity, demoMode, legacySetupTestMode, compiledGoCore: base.declarations.compiledGoCore, WORKSPACE_EDIT_ACK_HOLD_ENV, WORKSPACE_EDIT_ACK_HOLD_INVALID, e2eBudget, productTasksState: done.productTasksState, currentConnectionStatus: connectorHost.currentConnectionStatus, chatGptConversationState: done.chatGptConversationState, productAgentCapabilityAvailable: done.productAgentCapabilityAvailable, currentWindowState: done.currentWindowState, credentialRecovery: later.credentialRecovery, }",
    );
    expect(composition("host").replace(/\s+/g, " ")).toContain(
      "credentialRecovery: () => configuration.credentialRecovery(),",
    );
    // Nothing is retained before the connector step exists.
    expect(
      (await readFile(configurationAssemblySource, "utf8")).replace(
        /\s+/g,
        " ",
      ),
    ).toContain(
      "credentialRecovery: () => configurationConnectorCache?.credentialRecovery() ?? null,",
    );
    expect(composition("services")).toContain(
      "const chatGptSignInBlocked = new ChatGptSignInBlockLedger();",
    );
    const base = composition("base");
    expect(base).toContain("productName: buildIdentity.product,");
    expect(base).toContain("bundleId: buildIdentity.bundleId,");
    // The launch flags are read once, at import time, by the launch host.
    expect(entry()).toContain(
      "\nconst environment = readDesktopEnvironment({ directory, app, process });\n",
    );
    expect(source).toMatch(
      /\n {2}demoMode,\n {2}legacySetupTestMode,\n[^}]*\} = base\.environment;/,
    );
    // Each comes from the step that owns it, spread from its one assembly.
    expect(composition("tasks")).toContain("...tasks,");
    expect(composition("chat")).toContain("...chatTasks,");
    expect(composition("services")).toContain(
      "const connectorHost = assembleConnector({",
    );
    // The environment guard stays the module's own, never a copy.
    expect(source).toContain(
      'import {\nWORKSPACE_EDIT_ACK_HOLD_ENV,\nWORKSPACE_EDIT_ACK_HOLD_INVALID,\ne2eBudget,\n} from "../../../src/apps/desktop/configuration-reply-fault";',
    );
  });

  it("reaches the request function at the call, through the global", async () => {
    const { body } = await read();
    // A stub installed on the global after start is still the one called.
    expect(body).toContain("fetch: (input, init) => fetch(input, init),");
  });

  it("builds the status lazily and caches it", async () => {
    const { source, body } = await read();
    expect(body).toContain("(runtimeStatusCache ??= createRuntimeStatus({");
    expect(source).toContain("let runtimeStatusCache");
  });

  it("keeps thin wrappers that delegate to the one status under the old names", async () => {
    const { flat } = await read();
    for (const wrapper of [
      "function runtimeBase(): string | null { return runtimeStatus().runtimeBase(); }",
      "function bootstrap() { return runtimeStatus().bootstrap(); }",
      "function publishRuntimeStatus(): void { runtimeStatus().publishRuntimeStatus(); }",
      'function runtimeJson( pathname: string, method = "GET", body?: unknown, ): Promise<unknown> { return runtimeStatus().runtimeJson(pathname, method, body); }',
    ])
      expect(flat).toContain(wrapper);
  });

  it("no longer owns the payload, the status event, the mark or the runtime call", async () => {
    const source = everyStep();
    for (const moved of [
      "schema: 3,",
      "e2eWorkspaceEditAckHold",
      "function currentRuntimeStatus",
      "RUNTIME_OFFLINE",
      "DESKTOP_BRAND_IMAGE_INVALID",
      "farol-dev-mark.png",
      "farol-preview-mark.png",
      "nativeImage.createFromPath",
      "channels.runtimeState",
      "authorization: `Bearer",
    ])
      expect(source).not.toContain(moved);
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    const flat = (step: string) => composition(step).replace(/\s+/g, " ");
    // The task surfaces take the base address.
    expect(flat("views")).toContain(
      " runtimePartition: activeDesktopIdentity.runtimePartition, signInSurfaceId: base.signInSurfaceId, session, runtimeBase: later.runtimeBase,",
    );
    // The preview runtime publishes the status event.
    expect(flat("views")).toContain(
      " publishRuntimeStatus: later.publishRuntimeStatus,",
    );
    const host = flat("host");
    expect(host).toContain("runtimeBase: () => status.runtimeBase(),");
    expect(host).toContain(
      "publishRuntimeStatus: () => status.publishRuntimeStatus(),",
    );
    // The IPC table takes the payload and the runtime call.
    expect(flat("status")).toContain(
      " bootstrap, runtimeJson, configureProduct: later.configureProduct,",
    );
    // The About panel, the Dock and the splash take the mark, the first and
    // last through the window chrome, which the host lends the one status.
    expect(host).toContain("brandImage: () => status.brandImage(),");
    expect(flat("status")).toContain(
      "function brandImage() { return runtimeStatus().desktopBrandImage(); }",
    );
    expect(flat("startup")).toContain(
      "app.dock?.setIcon(done.desktopBrandImage());",
    );
    const chrome = (
      await readFile(
        path.resolve(import.meta.dirname, "../../apps/desktop/shell/chrome.ts"),
        "utf8",
      )
    ).replace(/\s+/g, " ");
    expect(chrome).toContain(
      "function desktopBrandImage() { return ports.brandImage(); }",
    );
    expect(chrome).toContain("icon: () => desktopBrandImage().toDataURL(),");
    expect(chrome).toContain(
      "iconDataUrl: () => desktopBrandImage().toDataURL(),",
    );
  });
});
