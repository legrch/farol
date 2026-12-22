import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The connector verification lives in apps/desktop/connector/verify.ts and is
// tested there with injected ports. Nothing else checks which main-process
// state each port reads, that the wrappers main keeps still reach the one
// owner, or that every consumer still gets them by their old names, so a swapped
// getter or a port left on a stale copy would pass every other test. This
// asserts the wiring as text; it executes nothing from main.ts.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = await readFile(connectorAssemblySource, "utf8");
  const begin = source.indexOf("function connectorVerify() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

async function lentTo(assembly: string): Promise<string> {
  const source = await readFile(mainSource, "utf8");
  const begin = source.indexOf(` = ${assembly}({`);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source
    .slice(begin, source.indexOf("\n});\n", begin) + 1)
    .replace(/\s+/g, " ");
}

describe("connector verify wiring in main", () => {
  it("lends each main let as a late getter and keeps every let declared", async () => {
    const { body } = await read();
    const main = await readFile(mainSource, "utf8");
    const lent = await lentTo("assembleConnector");
    for (const name of [
      "configuration",
      "chatGptRoute",
      "desktopGoCore",
      "window",
      "selectedTaskId",
    ]) {
      expect(body).toContain(`${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
      // A lent variable stays a `let` main owns, not a copy taken at creation.
      expect(main).toMatch(new RegExp(`\\nlet ${name}\\b`));
    }
    expect(body).toContain("secureMcpConnectorRuntime: state.runtime.get,");
    expect(lent).toContain(" state: connectorState,");
  });

  it("shares the const owners and the function ports by reference", async () => {
    const { source, body } = await read();
    const main = await readFile(mainSource, "utf8");
    const lent = await lentTo("assembleConnector");
    expect(body).toContain(
      " desktopAdmission, buildIdentity, runtimeEnvironment: ports.runtimeEnvironment, randomUUID, statePaths,",
    );
    expect(body).toContain(
      " randomUUID, statePaths, configurationFailure, embeddedBrowserEnabled, chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,",
    );
    expect(body).toContain(
      " connectorCheck, connectorConnection: supervisor.connectorConnection, currentConnectionStatus: supervisor.currentConnectionStatus, connectorVerificationProof, connectorAppVerificationAttemptExists, confirmSeparateAppVerificationAttempt, prepareConnectorAppVerificationAttempt, prepareConnectorCheckDocument, waitForConnectorAppReceipt, }",
    );
    for (const name of [
      "desktopAdmission",
      "buildIdentity",
      "runtimeEnvironment",
      "statePaths",
      "configurationFailure",
      "embeddedBrowserEnabled",
      "chatGptTaskAdmissionReady",
    ])
      expect(lent).toContain(` ${name},`);
    expect(main).toMatch(/\nconst desktopAdmission\b/);
    expect(main).toMatch(/\nconst \{\n  buildIdentity,/);
    // The boot identity fixes the runtime environment once, at import time.
    expect(main).toMatch(
      /\nconst \{[^}]*\bruntimeEnvironment,[^}]*\} = readDesktopEnvironment\(/,
    );
    expect(main).toMatch(/\n  statePaths,\n[^}]*\} = readDesktopEnvironment\(/);
    for (const fn of [
      "configurationFailure",
      "embeddedBrowserEnabled",
      "chatGptTaskAdmissionReady",
    ])
      expect(main).toMatch(new RegExp(`\\nfunction ${fn}\\(`));
    expect(source).toMatch(/\n {2}function connectorCheck\(/);
    // The effectful steps are the modules' own, never a copy in the assembly.
    expect(source).toContain(
      'import { connectorVerificationProof } from "../../../src/apps/desktop/connector-verification-proof";',
    );
    expect(source).toContain(
      'import { prepareConnectorCheckDocument } from "../bridge/connector-check-readiness";',
    );
  });

  it("reaches the dialog through main's own module and no longer takes stderr or the environment", async () => {
    const { body } = await read();
    expect(body).toContain("showMessageBox: ports.showMessageBox,");
    expect(await lentTo("assembleConnector")).toContain(
      "showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),",
    );
    // The startup maintenance report and its stderr and environment ports
    // are retired; the verification no longer receives them.
    expect(body).not.toContain("writeStderr");
    expect(body).not.toContain("env: process.env");
  });

  it("builds the verification lazily and caches it", async () => {
    const { source, body } = await read();
    expect(body).toContain("(connectorVerifyCache ??= createConnectorVerify({");
    expect(source).toContain("let connectorVerifyCache");
  });

  it("keeps thin wrappers that delegate to the one verification under the old names", async () => {
    const { flat } = await read();
    expect(flat).toContain(
      "function verifySecureMcpApp( separate?: SeparateAppVerificationScope, ): Promise<ProductConfigurationResult> { return connectorVerify().verifySecureMcpApp(separate); }",
    );
  });

  it("no longer owns the verification's sequence, its refusals or its report", async () => {
    const source = (await read()).source + (await readFile(mainSource, "utf8"));
    for (const moved of [
      '"FAROL_STARTUP_MAINTENANCE:"',
      "FAROL_CONNECTOR_CHECK_PREFLIGHT",
      "FAROL_CONNECTOR_CHECK_TIMING",
      "farol_connector_verify",
      "Test this connection in ChatGPT",
      "CONNECTOR_APP_TARGET_REQUIRED",
      "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
      "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
      "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
      "recordSecureMcpAppPending",
      "clearSecureMcpAppPendingBeforeSubmit",
    ])
      expect(source).not.toContain(moved);
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    const configuration = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    // The configuration connector takes the verification.
    expect(configuration).toContain(
      " verifySecureMcpApp: connector.verifySecureMcpApp,",
    );
    // Startup no longer runs a preserving maintenance, so nothing in main
    // reports its observations.
    expect(await readFile(mainSource, "utf8")).not.toContain(
      "reportMaintenanceObservation",
    );
  });
});
