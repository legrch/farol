import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { connectorSetupCodes } from "../../apps/desktop/ipc/configuration/receipt";
import { ProductConfigurationResultSchema } from "../../apps/desktop/ipc/configuration/result";

// The window reads a code of Go only where its own list names it: one that is
// missing is told as a plain failed start, or as a save with no known end.
// The codes are read from the Go owners of Start, Repair, Save-and-connect and
// Stop, so a new one fails here until it has its place.
const computer = "apps/engine/modules/computer";
const owners = [
  "app/services/start",
  "app/services/connection",
  "app/services/custody",
  "app/services/authority",
  "domain/connector",
];
// The files of those packages that answer none of these commands, each with what
// it answers instead. Every other file of theirs is read, a new one included.
const elsewhere = new Map([
  ["app/services/authority/acquire.go", "the desktop's hold for an update"],
  ["app/services/authority/codex.go", "the owner's choice of a Codex"],
  ["app/services/custody/begin.go", "whether the ChatGPT app's check goes on"],
  ["app/services/custody/claim.go", "the claim of the ChatGPT app's check"],
  ["app/services/custody/attach.go", "the proof of the ChatGPT app"],
  ["app/services/custody/check.go", "the record of a connection check"],
  ["app/services/custody/clear.go", "the end of the ChatGPT app's claim"],
  ["app/services/custody/report.go", "how the ChatGPT app's check ended"],
  ["app/services/custody/confirm.go", "the end of the ChatGPT app's check"],
  ["app/services/connection/admit.go", "whether a health check may begin"],
  ["app/services/connection/client.go", "the choice of a tunnel client"],
  ["app/services/connection/judge.go", "what a health check found"],
  ["domain/connector/check.go", "the connection check"],
  ["domain/connector/close.go", "why a recovery starts nothing"],
  ["domain/connector/health.go", "the health check of the window"],
  ["domain/connector/publication.go", "the publication of a session"],
  ["domain/connector/selection.go", "the choice of the ChatGPT app"],
  ["domain/connector/stop.go", "the saved mark of a drained runtime"],
]);
const stop = ["app/services/connection/stop.go"];
const start = owners
  .flatMap((directory) =>
    fs
      .readdirSync(path.join(computer, directory))
      .filter((name) => name.endsWith(".go") && !name.endsWith("_test.go"))
      .map((name) => `${directory}/${name}`),
  )
  .filter((file) => !elsewhere.has(file) && !stop.includes(file));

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
// A record that was saved: the command goes on, and its success may carry it.
const saved = "SETTINGS_SAVED_ACCESS_HELD";
// Codes of the settings service that no write of the connector's records can
// answer: they belong to folders and to serving.
const folders = new Set([
  "SETUP_INCOMPLETE",
  // Only a check of the saved Codex is answered with this.
  "CODEX_HOST_NOT_CONFIGURED",
  "WORKSPACE_MUTATION_NOT_PENDING",
  "WORKSPACE_MUTATION_PROMOTION_PENDING",
  "COMPUTER_AUTHORITY_ALREADY_BOUND",
  // Only a change that the owner makes of his access is answered with these.
  "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
  "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
]);

// Answered to a Stop, to a change of access or to a recovery, from files that a
// start shares with them: the receipt of Save-and-connect never carries them.
const neverSaveAndConnect = new Set([
  "AUTHORITY_STOP_UNFINISHED",
  "CONNECTOR_RECOVERY_UNAVAILABLE",
  // To the start of the folder flow alone.
  "CONNECTOR_STOPPED_BY_OWNER",
]);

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
    (code) => !folders.has(code) && code !== saved,
  );
  return [...new Set([...files.flatMap(codesOf), ...records])]
    .filter((code) => !inputs.has(code))
    .sort();
}

describe("the codes of the connector's commands", () => {
  const known: readonly string[] =
    ProductConfigurationResultSchema.options[1].shape.error.options;

  it("leaves out only files that are there", () => {
    const gone = [...elsewhere.keys()].filter(
      (file) => !fs.existsSync(path.join(computer, file)),
    );
    expect(gone).toEqual([]);
  });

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
      (code) => !receipt.includes(code) && !neverSaveAndConnect.has(code),
    );
    expect(unkept).toEqual([]);
  });
});
