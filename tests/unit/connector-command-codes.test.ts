import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { connectorSetupCodes } from "../../src/pkg/product-settings/connector-setup-receipt";
import { ProductConfigurationResultSchema } from "../../src/pkg/product-settings/result";

// The window reads a code of Go only where its own list names it: one that is
// missing is told as a plain failed start, or as a save with no known end.
// The codes are read from the Go owners of Start, Repair, Save-and-connect and
// Stop, so a new one fails here until it has its place.
const computer = "modules/computer";
const start = [
  "app/services/start/start.go",
  "app/services/start/stop.go",
  "app/services/start/service.go",
  "app/services/connection/start.go",
  "app/services/connection/service.go",
  "app/services/custody/credential.go",
  "app/services/authority/admission.go",
  "domain/connector/start.go",
];
const stop = ["app/services/connection/stop.go"];

// Never an answer: what a start classifies into an answer of its own.
const inputs = new Set([
  "CONNECTOR_ADMISSION_WITHDRAWN",
  "CONNECTOR_CREDENTIAL_MISSING",
  // The tunnel owner's last look keeps no code: the start is answered failed.
  "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED",
  "EXECUTION_FENCE_UNRECONCILED",
  "SECURE_MCP_WORKSPACE_LIMIT",
  "SECURE_MCP_WORKSPACE_REQUIRED",
]);
// Codes of the settings service that no write of the connector's records can
// answer: they belong to folders and to serving.
const folders = new Set([
  "SETUP_INCOMPLETE",
  "WORKSPACE_MUTATION_NOT_PENDING",
  "WORKSPACE_MUTATION_PROMOTION_PENDING",
  "COMPUTER_AUTHORITY_ALREADY_BOUND",
]);

// Answered to a Stop alone, from the file that a start's Stop shares: the
// receipt of Save-and-connect never carries it.
const stopsAlone = new Set(["AUTHORITY_STOP_UNFINISHED"]);

const source = (file: string) =>
  fs
    .readFileSync(path.join(computer, file), "utf8")
    .replace(/\/\/[^\n]*/gu, "");

/** The code constants one Go package declares, by name. */
function constants(directory: string): Map<string, string> {
  const found = new Map<string, string>();
  for (const name of fs.readdirSync(path.join(computer, directory))) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    for (const match of source(`${directory}/${name}`).matchAll(
      /\b((?:code|Code|Refused)\w*)\s*(?:Refusal\s*)?=\s*"([A-Z0-9_]+)"/gu,
    ))
      found.set(match[1]!, match[2]!);
  }
  return found;
}

/** The codes one file answers: its literals and the constants it names. */
function codesOf(file: string): string[] {
  const shared = {
    connector: constants("domain/connector"),
    capability: constants("app/ports/capability"),
  };
  const local = constants(path.posix.dirname(file));
  // A declaration alone answers nothing.
  const body = source(file).replace(/const \([^)]*\)/gu, "");
  const found = [...body.matchAll(/"([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)"/gu)].map(
    (match) => match[1]!,
  );
  for (const match of body.matchAll(
    /\b(connector|capability)\.((?:Refused|Code)\w*)\b/gu,
  )) {
    const code = shared[match[1] as keyof typeof shared].get(match[2]!);
    if (code) found.push(code);
  }
  for (const match of body.matchAll(/(?<![.\w])((?:code|Refused)[A-Z]\w*)\b/gu))
    if (local.has(match[1]!)) found.push(local.get(match[1]!)!);
  return found;
}

function answers(files: readonly string[]): string[] {
  // A record that refuses is answered with the settings service's own code.
  const records = [...constants("app/services/settings").values()].filter(
    (code) => !folders.has(code),
  );
  return [...new Set([...files.flatMap(codesOf), ...records])]
    .filter((code) => !inputs.has(code))
    .sort();
}

describe("the codes of the connector's commands", () => {
  const known: readonly string[] =
    ProductConfigurationResultSchema.options[1].shape.error.options;

  it("reads every code a command of the window can be answered", () => {
    const all = answers([...start, ...stop]);
    // The reading itself still finds the owners' codes.
    expect(all).toEqual(
      expect.arrayContaining([
        "CONNECTOR_START_LIMIT",
        "CONNECTOR_STOP_UNCONFIRMED",
        "TUNNEL_CLIENT_PROBE_FAILED",
        "SETTINGS_READ_FAILED",
        "CONNECTOR_ATTACHMENT_INVALID",
      ]),
    );
    expect(all.filter((code) => !known.includes(code))).toEqual([]);
  });

  it("keeps every code of Save-and-connect in its receipt", () => {
    const receipt: readonly string[] = connectorSetupCodes;
    const unkept = answers(start).filter(
      (code) => !receipt.includes(code) && !stopsAlone.has(code),
    );
    expect(unkept).toEqual([]);
  });
});
