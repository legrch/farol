import { writeFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import fixture from "../../../tests/fixtures/tunnel-command.json" with { type: "json" };
import {
  deriveGeneration,
  validateCredentialReference,
  validateTunnelId,
} from "./input";
import { healthUrlFile, pidFile, profileRoot, stateRoot } from "./layout";
import {
  absolutePath,
  commandBase,
  configureArguments,
  doctorArguments,
  mcpCommand,
  runArguments,
  runtimeError,
} from "./command";

// The connector command lines are the whole contract with the executable, so
// each vector is pinned exactly. Pure values; nothing runs.

const mcp = {
  electronPath: "/Applications/Farol.app/Contents/MacOS/Farol",
  entryPath: "/Applications/Farol.app/Contents/Resources/computer-mcp.cjs",
  launchContractPath: "/private/state/launch-contract.json",
};

describe("runtimeError", () => {
  it("throws a bare error carrying only the code", () => {
    expect(() => runtimeError("CONNECTOR_X")).toThrow(
      expect.objectContaining({ message: "CONNECTOR_X" }),
    );
  });
});

describe("absolutePath", () => {
  it.each(["/a", "/a/b c"])("admits %s", (value) =>
    expect(absolutePath(value)).toBe(true),
  );
  it.each(["a", "./a", "", "/a\0b"])("refuses %j", (value) =>
    expect(absolutePath(value)).toBe(false),
  );
});

describe("mcpCommand", () => {
  it("quotes every word of the electron-as-node command", () => {
    expect(mcpCommand(mcp)).toBe(
      "'/usr/bin/env' 'ELECTRON_RUN_AS_NODE=1' " +
        "'/Applications/Farol.app/Contents/MacOS/Farol' " +
        "'/Applications/Farol.app/Contents/Resources/computer-mcp.cjs' " +
        "'--launch-contract' '/private/state/launch-contract.json'",
    );
  });

  it("escapes a single quote inside a path", () => {
    expect(mcpCommand({ ...mcp, entryPath: "/a/it's.cjs" })).toContain(
      "'/a/it'\\''s.cjs'",
    );
  });

  it.each(["electronPath", "entryPath", "launchContractPath"] as const)(
    "refuses a relative %s",
    (key) =>
      expect(() => mcpCommand({ ...mcp, [key]: "relative" })).toThrow(
        "CONNECTOR_MCP_COMMAND_INVALID",
      ),
  );

  it.each(["\n", "\r"])("refuses a line break %j in a path", (control) =>
    expect(() => mcpCommand({ ...mcp, entryPath: `/a${control}b` })).toThrow(
      "CONNECTOR_MCP_COMMAND_INVALID",
    ),
  );
});

describe("commandBase", () => {
  const base = {
    root: "/r",
    homePath: "/h",
    tempPath: "/t",
    stateRoot: "/r/state",
  };

  it("runs in the root with a closed environment and the safe path", () => {
    expect(commandBase(base, "/bin-dir/tunnel-client")).toEqual({
      executablePath: "/bin-dir/tunnel-client",
      cwd: "/r",
      environment: {
        PATH: "/bin-dir:/usr/bin:/bin:/usr/sbin:/sbin",
        HOME: "/h",
        TMPDIR: "/t",
        TUNNEL_CLIENT_STATE_DIR: "/r/state",
        NO_COLOR: "1",
        TERM: "dumb",
        LANG: "en_US.UTF-8",
        LC_ALL: "en_US.UTF-8",
      },
      maxBufferBytes: 262_144,
    });
  });

  it("does not inherit the caller's environment", () => {
    process.env.FAROL_COMMAND_TEST_LEAK = "1";
    try {
      expect(
        commandBase(base, "/x/tunnel-client").environment,
      ).not.toHaveProperty("FAROL_COMMAND_TEST_LEAK");
    } finally {
      delete process.env.FAROL_COMMAND_TEST_LEAK;
    }
  });
});

describe("argument vectors", () => {
  it("initialises a forced sample profile with the credential reference", () => {
    expect(
      configureArguments({
        profileRoot: "/r/profiles",
        tunnelId: "tun_1",
        credentialReference: "file:/c",
        mcp,
      }),
    ).toEqual([
      "init",
      "--force",
      "--sample",
      "sample_mcp_stdio_local",
      "--profile",
      "farol",
      "--profile-dir",
      "/r/profiles",
      "--tunnel-id",
      "tun_1",
      "--control-plane-api-key-ref",
      "file:/c",
      "--health-listen-addr",
      "127.0.0.1:0",
      "--mcp-command",
      mcpCommand(mcp),
    ]);
  });

  it("refuses an invalid mcp command while building init", () => {
    expect(() =>
      configureArguments({
        profileRoot: "/p",
        tunnelId: "t",
        credentialReference: "file:/c",
        mcp: { ...mcp, entryPath: "relative" },
      }),
    ).toThrow("CONNECTOR_MCP_COMMAND_INVALID");
  });

  it("explains the doctor result as json", () => {
    expect(doctorArguments("/r/profiles")).toEqual([
      "doctor",
      "--profile",
      "farol",
      "--profile-dir",
      "/r/profiles",
      "--json",
      "--explain",
    ]);
  });

  it("runs on a loopback ephemeral port with url and pid files", () => {
    expect(
      runArguments({
        profileRoot: "/r/profiles",
        healthUrlFile: "/r/runtime/health.url",
        pidFile: "/r/runtime/tunnel-client.pid",
      }),
    ).toEqual([
      "run",
      "--profile",
      "farol",
      "--profile-dir",
      "/r/profiles",
      "--health.listen-addr",
      "127.0.0.1:0",
      "--health.url-file",
      "/r/runtime/health.url",
      "--pid.file",
      "/r/runtime/tunnel-client.pid",
      "--log.format",
      "json",
      "--log.level",
      "info",
    ]);
  });
});

// The rows modules/computer/infra/tunnel replays. Regenerate the file from
// these functions with FAROL_WRITE_FIXTURES=1, never by hand.
describe("shared golden rows", () => {
  const roots = [
    "/private/state/secure-mcp-connector",
    "/a//b/",
    "/Users/o/Library/Application Support/it's",
  ];
  const run = roots.map((root) => ({
    root,
    executablePath: "/opt/farol resources/tunnel-client",
    homePath: "/Users/owner",
    tempPath: "/private/tmp/t",
  }));
  const generations = [
    { nonce: "nonce-1", connectorGeneration: 1, computerGeneration: 1 },
    {
      nonce: "",
      connectorGeneration: 42,
      computerGeneration: Number.MAX_SAFE_INTEGER,
    },
  ];

  // Not `mcp` above: the fixture may not carry the product's name.
  const selected = {
    electronPath: "/opt/host app/electron",
    entryPath: "/opt/host app/computer-mcp.cjs",
    launchContractPath: "/private/state/launch-contract.json",
  };
  const quoted = {
    electronPath: "/Applications/Host App.app/Contents/MacOS/Host App",
    entryPath: "/a/it's/computer-mcp.cjs",
    launchContractPath: '/private/state/$HOME `x` "y"/launch.json',
  };
  const configurations = [
    {
      profileRoot: "/private/state/connector/profiles",
      tunnelId: "tun_1",
      credentialReference:
        "file:/private/state/connector/control-plane-api-key",
      mcp: selected,
    },
    {
      profileRoot: "/r/profiles",
      tunnelId: "A.b:c-9_",
      credentialReference: "file:/it's/key",
      mcp: quoted,
    },
  ];
  const refusedCommands = [
    { ...selected, electronPath: "electron" },
    { ...selected, entryPath: "" },
    { ...selected, launchContractPath: "./launch.json" },
    { ...selected, electronPath: "/a\0b" },
    { ...selected, entryPath: "/a\nb" },
    { ...selected, launchContractPath: "/a\rb" },
  ];
  const tunnelIds = [
    "t",
    "tun_1.x:y-z",
    "x".repeat(160),
    "x".repeat(161),
    "",
    "a b",
    "a/b",
    "a\n",
    "\u00e9",
  ];
  const references = [
    "file:/key",
    "file:/a b/key",
    "file:key",
    "file:",
    "/key",
    "env:KEY",
    "FILE:/key",
    "file:/a\0b",
    "sk-not-a-reference",
  ];
  const refusal = (check: () => unknown): string | null => {
    try {
      check();
      return null;
    } catch (error) {
      return (error as Error).message;
    }
  };

  it("matches what the current functions build", () => {
    const rows = {
      configure: configurations.map((input) => ({
        ...input,
        arguments: configureArguments(input),
        doctor: doctorArguments(input.profileRoot),
      })),
      refusedCommand: refusedCommands.map((selected) => ({
        mcp: selected,
        code: refusal(() => mcpCommand(selected)),
      })),
      tunnelId: tunnelIds.map((value) => ({
        value,
        code: refusal(() => validateTunnelId(value)),
      })),
      credentialReference: references.map((value) => ({
        value,
        code: refusal(() => validateCredentialReference(value)),
      })),
      run: run.map((selected) => {
        const base = commandBase(
          {
            root: selected.root,
            homePath: selected.homePath,
            tempPath: selected.tempPath,
            stateRoot: stateRoot(selected.root),
          },
          selected.executablePath,
        );
        return {
          ...selected,
          arguments: runArguments({
            profileRoot: profileRoot(selected.root),
            healthUrlFile: healthUrlFile(selected.root),
            pidFile: pidFile(selected.root),
          }),
          environment: base.environment,
          maxBufferBytes: base.maxBufferBytes,
        };
      }),
      generation: generations.map(({ nonce, ...numbers }) => {
        const input = {
          executablePath: "/opt/tunnel-client",
          executableSha256: "a".repeat(64),
          buildId: "b".repeat(64),
          launchContractSha256: "c".repeat(64),
          ...numbers,
        };
        return {
          nonce,
          ...numbers,
          executableSha256: input.executableSha256,
          buildId: input.buildId,
          launchContractSha256: input.launchContractSha256,
          generation: deriveGeneration(nonce, input),
        };
      }),
    };
    if (process.env.FAROL_WRITE_FIXTURES === "1")
      writeFileSync(
        "tests/fixtures/tunnel-command.json",
        `${JSON.stringify(rows, null, 2)}\n`,
      );
    else expect(rows).toEqual(fixture);
  });
});
