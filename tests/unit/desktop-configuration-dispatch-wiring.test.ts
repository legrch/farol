import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The product configuration dispatch lives in
// apps/desktop/configuration/dispatch.ts and is tested there with injected
// ports. Nothing else checks which main-process owner each port reads, that
// the E2E reply fault is still the one process-wide budget, or that every
// consumer still reaches the dispatch through main's old names, so a swapped
// accessor or a port left on a stale copy would pass every other test. This
// asserts the wiring as text; it executes nothing from the composition.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const dispatchSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/dispatch.ts",
);

function flat(text: string): string {
  return text.replace(/\s+/g, " ");
}

async function factoryBody(): Promise<{ source: string; body: string }> {
  const source = await readFile(configurationAssemblySource, "utf8");
  const begin = source.indexOf("function configurationDispatch() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = flat(source.slice(begin, source.indexOf("\n  }\n", begin) + 4));
  return { source, body };
}

async function lentTo(assembly: string): Promise<string> {
  const source = composition("configuration");
  const begin = source.indexOf(` = ${assembly}({`);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source
    .slice(begin, source.indexOf("\n});\n", begin) + 1)
    .replace(/\s+/g, " ");
}

describe("configuration dispatch wiring in main", () => {
  it("lends the settings let as a late getter and keeps it declared", async () => {
    const { source, body } = await factoryBody();
    expect(body).toContain("({ configuration, configurationFailure,");
    expect(await lentTo("assembleConfiguration")).toContain(
      lends("configuration"),
    );
    expect(composition("startup")).toContain(
      "cells.desk.configuration.set(configuration);",
    );
    expect(source).toContain("let configurationDispatchCache");
  });

  it("lends each configuration accessor late, read at the moment a command arrives", async () => {
    const { body } = await factoryBody();
    expect(body).toContain("connectorCheck: () => connector.check(),");
    for (const name of [
      "configurationDeep",
      "configurationComputer",
      "configurationChatgpt",
      "configurationSupport",
      "configurationConnector",
      "devProof",
      "configurationHost",
      "configurationModel",
    ])
      expect(body).toContain(`${name}: () => ${name}(),`);
    expect(body).toContain(
      "configureProductObserved: (value) => configurationObserved().configureProductObserved(value),",
    );
  });

  it("lends the helpers and the one reply fault by reference, never a copy", async () => {
    const { source, body } = await factoryBody();
    for (const name of [
      "configurationFailure",
      "operationsStore",
      "configurationReplyFault",
    ])
      expect(body).toContain(` ${name},`);
    // The fault's dropped-reply count is one budget for the whole process:
    // main builds one host, and the host one fault from main's environment.
    expect(
      source.match(
        /\n {2}const configurationReplyFault = createConfigurationReplyFault\(ports\.env\);/g,
      ),
    ).toHaveLength(1);
    expect(source.match(/createConfigurationReplyFault\(/g)).toHaveLength(1);
    const main = everyStep();
    expect(main.match(/assembleConfiguration\(\{/g)).toHaveLength(1);
    expect(main).not.toContain("createConfigurationReplyFault(");
    expect(await lentTo("assembleConfiguration")).toContain(
      " env: process.env,",
    );
  });

  it("keeps thin wrappers under the old names for every remaining caller", async () => {
    const { source } = await factoryBody();
    for (const wrapper of [
      // The file mark owner looks again after every command's reply.
      "function configureProduct( value: unknown, ): Promise<ProductConfigurationResult> { return markRecheck().around(value, () => configurationDispatch().configureProduct(value), ); }",
      "function deliverConfigurationReply( commandKind: string, result: ProductConfigurationResult, ): ProductConfigurationResult | Promise<ProductConfigurationResult> { return configurationDispatch().deliverConfigurationReply( commandKind, result, ); }",
      "async function configureAdmittedProduct( command: ProductConfigurationCommand, ): Promise<ProductConfigurationResult> { return configurationDispatch().configureAdmittedProduct(command); }",
    ])
      expect(flat(source)).toContain(wrapper);
    // Each consumer still receives the wrapper, not a dispatch member: the
    // IPC table through the host, the launch resume from the composed steps.
    expect(composition("host")).toContain(
      "configureProduct: (value) => configuration.configureProduct(value),",
    );
    expect(composition("status")).toContain(
      "configureProduct: later.configureProduct,",
    );
    expect(composition("quit")).toContain(
      'done.configureProduct({ kind: "computer.verify-workspace", workspaceId })',
    );
    expect(source.match(/\n {6}configureAdmittedProduct,\n/g)).toHaveLength(2);
    expect(source.match(/\n {6}deliverConfigurationReply,\n/g)).toHaveLength(2);
  });

  it("no longer holds the dispatch's own bodies", async () => {
    const source =
      everyStep() + (await readFile(configurationAssemblySource, "utf8"));
    for (const gone of [
      "farol-e2e:reply-dropped",
      "CODEX_HOST_MODEL_UNAVAILABLE",
      "switch (command.kind)",
      "ProductConfigurationCommandSchema",
      "async function configureProductObserved(",
    ])
      expect(source).not.toContain(gone);
  });

  it("imports nothing from the module trees", async () => {
    const source = await readFile(dispatchSource, "utf8");
    expect(source).not.toMatch(/from "[^"]*\/modules\//u);
  });
});
