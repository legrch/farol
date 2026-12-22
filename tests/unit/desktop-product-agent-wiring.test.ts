import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The native Product Agent host lives in apps/desktop/task/agent.ts and is
// tested there with injected ports. Nothing else checks which main-process
// state each port reads or writes, so a swapped getter or setter would pass
// every other test. This asserts the wiring as text; it executes nothing from
// main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const nativeSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/native.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

const statusSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/status.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(nativeSource, "utf8");
  const begin = owner.indexOf("function productAgentHost() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("} = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  const assembly = await readFile(assemblySource, "utf8");
  const at = assembly.indexOf("assembleProductAgent({");
  expect(at).toBeGreaterThanOrEqual(0);
  const passed = assembly
    .slice(at, assembly.indexOf("\n  });\n", at) + 6)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent, passed };
}

describe("product agent host wiring in main", () => {
  it("lends each cell and main let as a late getter", async () => {
    const { source, owner, body, lent, passed } = await factoryBody();
    expect(body).toContain(" configuration: ports.configuration,");
    expect(passed).toContain(" configuration: ports.configuration,");
    expect(lent).toContain(" configuration: () => configuration,");
    for (const [port, member] of Object.entries({
      productAgentStore: "agent.store.get",
      activeProductAgentSession: "agent.session.get",
      persistedProductAgentExpiry: "agent.expiry.get",
    }))
      expect(body).toContain(` ${port}: ${member},`);
    expect(source).toContain(
      "let configuration: ProductConfigurationService | null = null;",
    );
    expect(source).toContain("const agent = agentCells();");
    expect(owner).toContain("let productAgentHostCache");
  });

  it("gives each setter the cell it names", async () => {
    const { body } = await factoryBody();
    expect(body).toContain(" setActiveProductAgentSession: agent.session.set,");
    expect(body).toContain(
      " setPersistedProductAgentExpiry: agent.expiry.set,",
    );
  });

  it("shares each const owner and main helper by reference", async () => {
    const { owner, body, lent, passed } = await factoryBody();
    for (const name of [
      "liveTaskRegistry",
      "probeCodexHost",
      "launchCodexAppServer",
      "runProductAgentAssignment",
      "CodexAgentWorkspaceProbe",
      "randomUUID",
    ]) {
      expect(body).toContain(` ${name},`);
      // A shared owner must stay a const or a function, not become a lent `let`.
      expect(owner).not.toMatch(new RegExp(`\\blet ${name}\\b`));
    }
    for (const name of [
      "taskFailure",
      "taskSuccess",
      "buildIdentity",
      "taskMutations",
      "persistLiveTaskState",
      "publishTasksState",
      "statePaths",
      "nativeWorkspace",
      "tempPath",
      "codexHostRuntimeRoot",
      "codexHostProcessHomePath",
      "codexHostHomeOption",
    ])
      expect(body).toContain(` ${name}: ports.${name},`);
    for (const name of [
      "taskFailure",
      "taskSuccess",
      "buildIdentity",
      "taskMutations",
      "persistLiveTaskState",
      "publishTasksState",
      "statePaths",
    ])
      expect(passed).toContain(` ${name},`);
    // The agent module's classes are imported by main and lent through.
    for (const name of [
      "CodexNativeAgentHost",
      "PrivateAssignmentStore",
      "CancelAgentAssignment",
      "AcknowledgeAgentResult",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(passed).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name},`);
    }
    for (const name of [
      "codexHostRuntimeRoot",
      "codexHostProcessHomePath",
      "codexHostHomeOption",
      "nativeWorkspace",
      "statePaths",
      "buildIdentity",
    ])
      expect(lent).toContain(` ${name},`);
    expect(body).toContain(
      "authorityTransitions: ports.authorityTransitions(),",
    );
    expect(lent).toContain(
      " authorityTransitions: () => authorityTransitions,",
    );
    expect(body).toContain(
      "productAgentEnabled: FAROL_BACKED_PRODUCT_AGENT_ENABLED,",
    );
    expect(body).toContain(
      "farolBackedProductAgentRoute: () => farolBackedProductAgentRoute(),",
    );
    expect(lent).toContain(' tempPath: () => app.getPath("temp"),');
    expect(body).toContain("clock: () => Date.now(),");
    expect(body).toContain(
      "setTimer: (callback, delayMs) => setTimeout(callback, delayMs),",
    );
    expect(body).toContain("clearTimer: (timer) => { clearTimeout(timer); },");
  });

  it("keeps only thin wrappers, each reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    const flat = owner.replace(/\s+/g, " ");
    for (const [name, args] of [
      ["productAgentCapabilityAvailable", ""],
      ["persistProductAgentSummary", "taskId, summary"],
      ["productAgentUnknownSummaryFromTask", "value"],
      ["productAgentAssignmentBinding", "input"],
      ["productAgentAssignmentMatches", "value, input"],
      ["recoverProductAgentExpiry", ""],
      ["cancelProductAgentTask", "task"],
    ]) {
      const call = `{ return productAgentHost().${name}(${args}); },`;
      const begin = flat.indexOf(` ${name}(`, flat.indexOf("return { pending"));
      expect(begin, name).toBeGreaterThanOrEqual(0);
      expect(flat.slice(flat.indexOf("{ return", begin))).toMatch(
        new RegExp(`^${call.replace(/[(){}.]/g, "\\$&")}`),
      );
    }
    expect(flat).toContain(
      "return productAgentHost().executeProductAgent( task, input, context, admission, );",
    );
    // The bootstrap payload moved with the runtime status; it still reads the
    // capability through the main binding that is lent to it by its old name.
    const status = await readFile(statusSource, "utf8");
    expect(status).toContain("nativeAgent: productAgentCapabilityAvailable(),");
    expect(source.replace(/\s+/g, " ")).toContain(
      " chatGptConversationState, productAgentCapabilityAvailable, currentWindowState,",
    );
    // The call sites that remain in main still reach them by the same names.
    expect(source).toContain("await recoverProductAgentExpiry();");
  });

  it("leaves none of the moved bodies behind", async () => {
    const { source, owner } = await factoryBody();
    for (const fragment of [
      "async function openProductAgentSession(",
      "function openAdmittedProductAgentSession(",
      "function closeProductAgentSession(",
      "function productAgentSummary(",
      "function productAgentIdentity(",
      "function productAgentUnknownSummary(",
      "function armProductAgentExpiry(",
      "function schedulePersistedProductAgentExpiry(",
      "function performProductAgentCancellation(",
      "function cancelProductAgentSession(",
      "function tombstoneUnavailableProductAgent(",
      "const unavailableProductAgentHost",
      "const legacyProductAgentCleanupRoute",
      "const productAgentSessionReservation",
      "PRODUCT_AGENT_SESSION_BUSY",
      "PRODUCT_AGENT_HOST_CHANGED",
      "PRODUCT_AGENT_HOST_UNAVAILABLE",
      "productAgentSessionExpiryVerdict",
      "productAgentExpiryRecoveryVerdict",
      "new CancelAgentAssignment(",
      "new AcknowledgeAgentResult(",
      "farol-product-agent-binding-v1",
    ])
      expect(source + owner).not.toContain(fragment);
    // The pending-task lookup is shared with the quit and admission guards.
    expect(owner).toContain("function pendingProductAgentTaskId()");
    expect(source).toMatch(
      /\nconst \{[^}]*\bpendingProductAgentTaskId,[^}]*\} = assembleTasks\(/,
    );
  });
});
