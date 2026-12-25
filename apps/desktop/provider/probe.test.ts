import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { probeCodexHost, type CodexProbeRunner } from "./probe";

import {
  inspectCodexHostContract,
  inspectCodexHandoffHostContract,
  inspectCodexFollowupHostContract,
  inspectCodexMessageHostContract,
} from "./contract";

import * as hostContracts from "./contract";
import * as schemaReader from "../hostschema/read";
import { CodexTaskSourceSchema } from "../../../src/pkg/product-settings/codex";

const roots: string[] = [];

function running(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

afterEach(async () => {
  vi.restoreAllMocks();
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function fixture(): Promise<{
  root: string;
  executablePath: string;
  executableSha256: string;
  scratchRoot: string;
}> {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-codex-probe-"));
  roots.push(root);
  const bin = path.join(root, "bin");
  const lib = path.join(root, "lib");
  await fs.mkdir(bin);
  await fs.mkdir(lib);
  const target = path.join(lib, "codex.js");
  const bytes = "#!/usr/bin/env node\n";
  await fs.writeFile(target, bytes, { mode: 0o755 });
  const executablePath = path.join(bin, "codex");
  await fs.symlink(target, executablePath);
  return {
    root,
    executablePath,
    executableSha256: createHash("sha256").update(bytes).digest("hex"),
    scratchRoot: path.join(root, "scratch"),
  };
}

async function writeCompatibleSchema(root: string): Promise<void> {
  await fs.mkdir(path.join(root, "v2"), { recursive: true });
  const files: Record<string, unknown> = {
    "v2/ThreadStartParams.json": {
      properties: {
        dynamicTools: { items: { $ref: "#/definitions/DynamicToolSpec" } },
      },
    },
    "DynamicToolCallParams.json": {
      required: ["threadId", "turnId", "callId", "tool", "arguments"],
    },
    "ServerRequest.json": {
      oneOf: [{ properties: { method: { enum: ["item/tool/call"] } } }],
    },
    "ClientRequest.json": {
      oneOf: [{ properties: { method: { enum: ["thread/compact/start"] } } }],
    },
    "v2/ThreadListParams.json": {
      properties: { parentThreadId: {}, ancestorThreadId: {} },
    },
    "v2/ThreadReadResponse.json": {
      definitions: {
        Thread: { properties: { parentThreadId: {} } },
        ThreadItem: {
          oneOf: [{ properties: { type: { enum: ["collabAgentToolCall"] } } }],
        },
      },
    },
  };
  await Promise.all(
    Object.entries(files).map(([relativePath, value]) =>
      fs.writeFile(
        path.join(root, relativePath),
        `${JSON.stringify(value)}\n`,
        { mode: 0o600 },
      ),
    ),
  );
}

// Synthetic schema bytes only. The selected fixture executable is never run.
async function writeTaskSchema(root: string, followup: boolean): Promise<void> {
  await writeCompatibleSchema(root);
  const typed = (type: string) => ({ type });
  const optional = (type: string) => ({ type: [type, "null"] });
  const ref = (name: string) => ({ $ref: `#/definitions/${name}` });
  const nullable = (name: string) => ({ anyOf: [ref(name), typed("null")] });
  const list = (name: string) => ({ type: "array", items: ref(name) });
  const object = (
    properties: Record<string, unknown>,
    required: string[] = [],
  ) => ({ type: "object", properties, required });
  const thread = object(
    {
      id: typed("string"),
      projectId: optional("string"),
      cwd: ref("AbsolutePathBuf"),
      model: optional("string"),
      name: optional("string"),
      parentThreadId: optional("string"),
    },
    ["id", "projectId", "cwd"],
  );
  const shared = {
    AbsolutePathBuf: typed("string"),
    DynamicToolSpec: { type: "object" },
    SandboxMode: { type: "string", enum: ["read-only", "workspace-write"] },
    AskForApproval: { type: "string", enum: ["untrusted", "on-request"] },
    ReasoningEffort: typed("string"),
    TurnItemsView: { type: "string", enum: ["notLoaded"] },
    SortDirection: { type: "string", enum: ["asc", "desc"] },
    UserInput: {
      oneOf: [
        object(
          { type: { type: "string", enum: ["text"] }, text: typed("string") },
          ["type", "text"],
        ),
      ],
    },
    SandboxPolicy: {
      oneOf: [
        object(
          {
            type: { type: "string", enum: ["readOnly"] },
            networkAccess: typed("boolean"),
          },
          ["type"],
        ),
        object(
          {
            type: { type: "string", enum: ["workspaceWrite"] },
            networkAccess: typed("boolean"),
            writableRoots: list("AbsolutePathBuf"),
          },
          ["type"],
        ),
      ],
    },
  };
  const files: Record<string, Record<string, unknown>> = {
    ProjectListParams: object({
      cursor: optional("string"),
      limit: optional("integer"),
    }),
    ProjectListResponse: {
      ...object({ data: list("Project"), nextCursor: optional("string") }, [
        "data",
      ]),
      definitions: {
        Project: object({ id: typed("string"), roots: list("ProjectRoot") }, [
          "id",
          "roots",
        ]),
        ProjectRoot: object({ path: ref("AbsolutePathBuf") }, ["path"]),
      },
    },
    ThreadStartParams: object({
      projectId: optional("string"),
      cwd: optional("string"),
      ephemeral: optional("boolean"),
      model: optional("string"),
      allowProviderModelFallback: typed("boolean"),
      sandbox: nullable("SandboxMode"),
      approvalPolicy: nullable("AskForApproval"),
      dynamicTools: { items: ref("DynamicToolSpec") },
    }),
    ThreadStartResponse: {
      ...object(
        {
          thread: ref("Thread"),
          cwd: ref("AbsolutePathBuf"),
          model: typed("string"),
          sandbox: ref("SandboxPolicy"),
          approvalPolicy: ref("AskForApproval"),
        },
        ["thread", "cwd", "model", "sandbox", "approvalPolicy"],
      ),
      definitions: { Thread: thread },
    },
    TurnStartParams: object(
      {
        threadId: typed("string"),
        input: list("UserInput"),
        cwd: optional("string"),
        model: optional("string"),
        effort: nullable("ReasoningEffort"),
        sandboxPolicy: nullable("SandboxPolicy"),
        approvalPolicy: nullable("AskForApproval"),
        clientUserMessageId: optional("string"),
      },
      ["threadId", "input"],
    ),
    TurnStartResponse: {
      ...object({ turn: ref("Turn") }, ["turn"]),
      definitions: { Turn: object({ id: typed("string") }, ["id"]) },
    },
    TurnSteerParams: object(
      {
        threadId: typed("string"),
        expectedTurnId: typed("string"),
        input: list("UserInput"),
        clientUserMessageId: optional("string"),
      },
      ["threadId", "expectedTurnId", "input"],
    ),
    TurnSteerResponse: object({ turnId: typed("string") }, ["turnId"]),
    ThreadReadParams: object(
      { threadId: typed("string"), includeTurns: typed("boolean") },
      ["threadId"],
    ),
    ThreadReadResponse: {
      ...object({ thread: ref("Thread") }, ["thread"]),
      definitions: {
        Thread: thread,
        ThreadItem: {
          oneOf: [{ properties: { type: { enum: ["collabAgentToolCall"] } } }],
        },
      },
    },
    ThreadTurnsListParams: object(
      {
        threadId: typed("string"),
        cursor: optional("string"),
        limit: optional("integer"),
        itemsView: nullable("TurnItemsView"),
        ...(followup ? { sortDirection: nullable("SortDirection") } : {}),
      },
      ["threadId"],
    ),
    ThreadTurnsListResponse: {
      ...object({ data: list("Turn"), nextCursor: optional("string") }, [
        "data",
      ]),
      definitions: {
        Turn: object({ id: typed("string"), status: ref("TurnStatus") }, [
          "id",
          "status",
        ]),
        TurnStatus: {
          type: "string",
          enum: ["completed", "interrupted", "failed", "inProgress"],
        },
      },
    },
    ThreadItemsListParams: object(
      {
        threadId: typed("string"),
        turnId: optional("string"),
        cursor: optional("string"),
        limit: optional("integer"),
        sortDirection: nullable("SortDirection"),
      },
      ["threadId"],
    ),
    ThreadItemsListResponse: {
      ...object(
        { data: list("ThreadItemEntry"), nextCursor: optional("string") },
        ["data"],
      ),
      definitions: {
        ThreadItemEntry: object(
          { item: ref("ThreadItem"), turnId: typed("string") },
          ["item", "turnId"],
        ),
        ThreadItem: {
          oneOf: [
            object(
              {
                id: typed("string"),
                text: typed("string"),
                type: { type: "string", enum: ["agentMessage"] },
                phase: nullable("MessagePhase"),
              },
              ["id", "text", "type"],
            ),
            object(
              {
                id: typed("string"),
                type: { type: "string", enum: ["userMessage"] },
                clientId: optional("string"),
              },
              ["id", "type"],
            ),
          ],
        },
        MessagePhase: { type: "string", enum: ["commentary", "final_answer"] },
      },
    },
  };
  for (const schema of Object.values(files)) {
    schema.definitions = {
      ...shared,
      ...(schema.definitions as Record<string, unknown> | undefined),
    };
  }
  const methods = {
    "project/list": "ProjectListParams",
    "thread/start": "ThreadStartParams",
    "thread/read": "ThreadReadParams",
    "thread/turns/list": "ThreadTurnsListParams",
    "thread/items/list": "ThreadItemsListParams",
    "turn/start": "TurnStartParams",
    "turn/steer": "TurnSteerParams",
  };
  const client = {
    oneOf: [
      { properties: { method: { enum: ["thread/compact/start"] } } },
      ...Object.entries(methods).map(([method, params]) =>
        object(
          { method: { type: "string", enum: [method] }, params: ref(params) },
          ["id", "method", "params"],
        ),
      ),
    ],
    definitions: {
      ...shared,
      ...Object.fromEntries(
        Object.entries(methods).map(([, name]) => {
          const shape = { ...files[name] };
          delete shape.definitions;
          return [name, shape];
        }),
      ),
    },
  };
  await fs.writeFile(
    path.join(root, "ClientRequest.json"),
    JSON.stringify(client),
  );
  await Promise.all(
    Object.entries(files).map(([name, schema]) =>
      fs.writeFile(
        path.join(root, "v2", `${name}.json`),
        JSON.stringify(schema),
      ),
    ),
  );
}

describe("Codex host probe", () => {
  it("refuses discovery byte drift before starting the executable", async () => {
    const selected = await fixture();
    const runner = vi.fn<CodexProbeRunner>();

    await expect(
      probeCodexHost(
        {
          executablePath: selected.executablePath,
          scratchRoot: selected.scratchRoot,
          expectedDiscovery: {
            canonicalPath: await fs.realpath(selected.executablePath),
            sha256: "f".repeat(64),
          },
        },
        { run: runner },
      ),
    ).rejects.toThrow("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
    expect(runner).not.toHaveBeenCalled();
  });

  it("proves one selected executable against a generated bounded schema", async () => {
    const selected = await fixture();
    const canonicalPath = await fs.realpath(selected.executablePath);
    const runner = vi.fn<CodexProbeRunner>(async (command) => {
      expect(command.executablePath).toBe(canonicalPath);
      expect(command.environment.PATH?.split(":")[0]).toBe(
        path.dirname(canonicalPath),
      );
      if (command.arguments[0] === "--version") {
        return { stdout: "codex-cli 0.153.4\n", stderr: "" };
      }
      expect(command.arguments.slice(0, 4)).toEqual([
        "app-server",
        "generate-json-schema",
        "--experimental",
        "--out",
      ]);
      const schemaRoot = command.arguments[4];
      if (!schemaRoot) throw new Error("missing schema root");
      await writeCompatibleSchema(schemaRoot);
      return { stdout: "", stderr: "" };
    });

    const result = await probeCodexHost(
      {
        executablePath: selected.executablePath,
        scratchRoot: selected.scratchRoot,
      },
      { run: runner },
    );

    expect(result).toMatchObject({
      executablePath: canonicalPath,
      executableSha256: selected.executableSha256,
      version: "0.153.4",
      protocol: "codex-app-server/v2",
      schemaSha256: expect.stringMatching(/^[a-f0-9]{64}$/u),
      capabilities: {
        dynamicTools: true,
        correlatedToolCalls: true,
        descendantObservation: true,
        collabObservation: true,
        compaction: true,
      },
    });
    expect(runner).toHaveBeenCalledTimes(2);
    await expect(fs.readdir(selected.scratchRoot)).resolves.toEqual([]);
  });

  it("removes the folders that killed probes left and nothing newer", async () => {
    const selected = await fixture();
    const seed = async (name: string, days: number) => {
      const directory = path.join(selected.scratchRoot, name);
      await fs.mkdir(path.join(directory, "schema"), { recursive: true });
      await fs.writeFile(path.join(directory, "schema", "v2.json"), "{}");
      const at = new Date(Date.now() - days * 24 * 60 * 60 * 1000);
      await fs.utimes(directory, at, at);
    };
    await fs.mkdir(selected.scratchRoot, { mode: 0o700 });
    for (let n = 0; n < 20; n++) await seed(`probe-killed${n}`, 2);
    await seed("probe-running", 0);
    await seed("another", 2);

    await probeCodexHost(selected, {
      run: fakeSchemaRunner(writeCompatibleSchema),
    });

    expect((await fs.readdir(selected.scratchRoot)).sort()).toEqual([
      "another",
      "probe-running",
    ]);
  });

  it("follows no link and probes when an old folder cannot be removed", async () => {
    const selected = await fixture();
    const at = new Date(Date.now() - 2 * 24 * 60 * 60 * 1000);
    const seed = async (directory: string) => {
      await fs.mkdir(path.join(directory, "schema"), { recursive: true });
      await fs.writeFile(path.join(directory, "schema", "v2.json"), "{}");
      await fs.utimes(directory, at, at);
      return directory;
    };
    await fs.mkdir(selected.scratchRoot, { mode: 0o700 });
    const outside = await seed(path.join(selected.root, "outside"));
    const link = path.join(selected.scratchRoot, "probe-linked");
    await fs.symlink(outside, link);
    await fs.lutimes(link, at, at);
    const stuck = await seed(path.join(selected.scratchRoot, "probe-stuck"));
    await fs.chmod(path.join(stuck, "schema"), 0o500);
    await seed(path.join(selected.scratchRoot, "probe-removable"));

    let result;
    try {
      result = await probeCodexHost(selected, {
        run: fakeSchemaRunner(writeCompatibleSchema),
      });
    } finally {
      await fs.chmod(path.join(stuck, "schema"), 0o700);
    }

    expect(result.schemaSha256).toMatch(/^[a-f0-9]{64}$/u);
    await expect(
      fs.readFile(path.join(outside, "schema", "v2.json"), "utf8"),
    ).resolves.toBe("{}");
    expect((await fs.readdir(selected.scratchRoot)).sort()).toEqual([
      "probe-linked",
      "probe-stuck",
    ]);
  });

  // A Codex, or a wrapper of one, that does not end on the request to end must
  // not hold the check, and with it the owner's action, for as long as it runs.
  it("ends a Codex that ignores the request to end", async () => {
    const selected = await fixture();
    const stubborn = path.join(selected.root, "bin", "stubborn");
    await fs.writeFile(
      stubborn,
      "#!/bin/sh\ntrap '' TERM\ni=0\nwhile [ $i -lt 40 ]; do sleep 1; i=$((i+1)); done\n",
      { mode: 0o700 },
    );
    const started = Date.now();
    await expect(
      probeCodexHost({
        executablePath: stubborn,
        scratchRoot: selected.scratchRoot,
      }),
    ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    expect(Date.now() - started).toBeLessThan(15_000);
  }, 30_000);

  // The npm entry of Codex is a wrapper around the native program. Ending the
  // wrapper alone would leave that program running after every refused check.
  it.each([
    ["hangs", "wait"],
    ["floods the output", "while :; do echo output; done"],
  ])(
    "ends what a wrapper that %s has started with it",
    async (_case, then) => {
      const selected = await fixture();
      const wrapper = path.join(selected.root, "bin", "wrapper");
      const noted = path.join(selected.root, "native.pid");
      // The native program here ignores the request to end; the wrapper does not.
      await fs.writeFile(
        wrapper,
        `#!/bin/sh\n(trap '' TERM; exec sleep 40) &\necho $! > '${noted}'\n${then}\n`,
        { mode: 0o700 },
      );
      await expect(
        probeCodexHost({
          executablePath: wrapper,
          scratchRoot: selected.scratchRoot,
        }),
      ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
      const native = Number(await fs.readFile(noted, "utf8"));
      expect(native).toBeGreaterThan(1);
      await expect.poll(() => running(native), { timeout: 5_000 }).toBe(false);
    },
    30_000,
  );

  // A check that is given up, as by Quit, ends like one past its time.
  it("ends a running command and what it started when it is given up", async () => {
    const selected = await fixture();
    const wrapper = path.join(selected.root, "bin", "wrapper");
    const noted = path.join(selected.root, "native.pid");
    await fs.writeFile(
      wrapper,
      `#!/bin/sh\n(trap '' TERM; exec sleep 40) &\necho $! > '${noted}'\nwait\n`,
      { mode: 0o700 },
    );
    const given = new AbortController();
    const failed = expect(
      probeCodexHost({
        executablePath: wrapper,
        scratchRoot: selected.scratchRoot,
        signal: given.signal,
      }),
    ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    let native = 0;
    await expect
      .poll(
        async () =>
          (native = Number(await fs.readFile(noted, "utf8").catch(() => 0))),
        { timeout: 3_000 },
      )
      .toBeGreaterThan(1);
    given.abort();
    await failed;
    await expect.poll(() => running(native), { timeout: 5_000 }).toBe(false);
    expect(await fs.readdir(selected.scratchRoot)).toEqual([]);
  }, 30_000);

  it("starts no command for a check given up beforehand", async () => {
    const selected = await fixture();
    const noting = path.join(selected.root, "bin", "noting");
    const noted = path.join(selected.root, "started");
    await fs.writeFile(noting, `#!/bin/sh\necho > '${noted}'\n`, {
      mode: 0o700,
    });
    await expect(
      probeCodexHost({
        executablePath: noting,
        scratchRoot: selected.scratchRoot,
        signal: AbortSignal.abort(),
      }),
    ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    await expect(fs.access(noted)).rejects.toThrow("ENOENT");
  });

  it("refuses a writable selected executable before starting it", async () => {
    const selected = await fixture();
    const target = await fs.realpath(selected.executablePath);
    await fs.chmod(target, 0o777);
    const runner = vi.fn<CodexProbeRunner>();

    await expect(
      probeCodexHost(
        {
          executablePath: selected.executablePath,
          scratchRoot: selected.scratchRoot,
        },
        { run: runner },
      ),
    ).rejects.toThrow("CODEX_HOST_EXECUTABLE_UNSAFE");
    expect(runner).not.toHaveBeenCalled();
  });

  it("accepts an executable between the old 128 MiB cap and the new 512 MiB cap", async () => {
    // Real Codex binaries run 210-224 MiB; the old 128 MiB ceiling refused
    // every genuine install. Truncate creates a sparse file instantly —
    // reading it back still exercises the real chunked hash loop.
    const selected = await fixture();
    const target = await fs.realpath(selected.executablePath);
    await fs.truncate(target, 200 * 1024 * 1024);
    const runner = vi.fn<CodexProbeRunner>(async (command) => {
      if (command.arguments[0] === "--version") {
        return { stdout: "codex-cli 0.153.4\n", stderr: "" };
      }
      const schemaRoot = command.arguments[4];
      if (!schemaRoot) throw new Error("missing schema root");
      await writeCompatibleSchema(schemaRoot);
      return { stdout: "", stderr: "" };
    });

    const result = await probeCodexHost(
      {
        executablePath: selected.executablePath,
        scratchRoot: selected.scratchRoot,
      },
      { run: runner },
    );

    expect(result.version).toBe("0.153.4");
    expect(runner).toHaveBeenCalledTimes(2);
  }, 120_000);

  it("refuses an executable over the 512 MiB cap before starting it", async () => {
    const selected = await fixture();
    const target = await fs.realpath(selected.executablePath);
    await fs.truncate(target, 512 * 1024 * 1024 + 1);
    const runner = vi.fn<CodexProbeRunner>();

    await expect(
      probeCodexHost(
        {
          executablePath: selected.executablePath,
          scratchRoot: selected.scratchRoot,
        },
        { run: runner },
      ),
    ).rejects.toThrow("CODEX_HOST_EXECUTABLE_UNSAFE");
    expect(runner).not.toHaveBeenCalled();
  });

  it("maps an incompatible generated contract without retaining schema files", async () => {
    const selected = await fixture();
    const runner = vi.fn<CodexProbeRunner>(async (command) => {
      if (command.arguments[0] === "--version") {
        return { stdout: "codex-cli 0.153.4\n", stderr: "" };
      }
      const schemaRoot = command.arguments[4];
      if (!schemaRoot) throw new Error("missing schema root");
      await writeCompatibleSchema(schemaRoot);
      await fs.writeFile(
        path.join(schemaRoot, "v2/ThreadStartParams.json"),
        '{"properties":{}}\n',
        { mode: 0o600 },
      );
      return { stdout: "", stderr: "" };
    });

    await expect(
      probeCodexHost(
        {
          executablePath: selected.executablePath,
          scratchRoot: selected.scratchRoot,
        },
        { run: runner },
      ),
    ).rejects.toMatchObject({
      message: "CODEX_HOST_INCOMPATIBLE",
      // Which check of the baseline inspector refused, and of what version.
      refused: {
        code: "CODEX_HOST_DYNAMIC_TOOLS_UNAVAILABLE",
        version: "0.153.4",
      },
    });
    await expect(fs.readdir(selected.scratchRoot)).resolves.toEqual([]);
  });
});

// What a host that can stop one exact turn adds to the Task schema.
async function writeInterruptSchema(root: string): Promise<void> {
  const params = {
    type: "object",
    required: ["threadId", "turnId"],
    properties: { threadId: { type: "string" }, turnId: { type: "string" } },
  };
  await fs.writeFile(
    path.join(root, "v2/TurnInterruptParams.json"),
    JSON.stringify(params),
  );
  await fs.writeFile(
    path.join(root, "v2/TurnInterruptResponse.json"),
    JSON.stringify({ type: "object" }),
  );
  const file = path.join(root, "ClientRequest.json");
  const client = JSON.parse(await fs.readFile(file, "utf8")) as {
    oneOf: unknown[];
    definitions: Record<string, unknown>;
  };
  client.oneOf.push({
    type: "object",
    required: ["id", "method", "params"],
    properties: {
      method: { type: "string", enum: ["turn/interrupt"] },
      params: { $ref: "#/definitions/TurnInterruptParams" },
    },
  });
  client.definitions.TurnInterruptParams = params;
  await fs.writeFile(file, JSON.stringify(client));
  const list = path.join(root, "v2/ThreadTurnsListResponse.json");
  const turns = JSON.parse(await fs.readFile(list, "utf8")) as {
    definitions: Record<string, unknown>;
  };
  turns.definitions.TurnStatus = {
    type: "string",
    enum: ["completed", "interrupted", "failed", "inProgress"],
  };
  await fs.writeFile(list, JSON.stringify(turns));
}

function fakeSchemaRunner(
  write: (schemaRoot: string) => Promise<void>,
): ReturnType<typeof vi.fn<CodexProbeRunner>> {
  return vi.fn<CodexProbeRunner>(async (command) => {
    if (command.arguments[0] === "--version")
      return { stdout: "codex-cli 0.153.4\n", stderr: "" };
    expect(command.arguments.slice(0, 4)).toEqual([
      "app-server",
      "generate-json-schema",
      "--experimental",
      "--out",
    ]);
    const root = command.arguments[4];
    if (!root) throw new Error("missing fixture schema root");
    await write(root);
    return { stdout: "", stderr: "" };
  });
}

async function taskProbe(write: (root: string) => Promise<void>) {
  const selected = await fixture();
  const runner = fakeSchemaRunner(write);
  const result = await probeCodexHost(selected, { run: runner });
  expect(runner).toHaveBeenCalledTimes(2);
  await expect(fs.readdir(selected.scratchRoot)).resolves.toEqual([]);
  return { result, selected, runner };
}

describe("Task source witnesses from the original generated schema run", () => {
  it("retains the exact valid base when Task schema files are missing", async () => {
    let base: Awaited<ReturnType<typeof inspectCodexHostContract>> | undefined;
    const { result, selected } = await taskProbe(async (root) => {
      await writeCompatibleSchema(root);
      base = await inspectCodexHostContract(root, "codex-cli 0.153.4");
    });
    const {
      taskSource,
      taskControls,
      taskControlsRefused,
      executablePath,
      executableSha256,
      ...contract
    } = result;
    expect(contract).toEqual(base);
    expect(taskControls).toEqual({});
    // The handoff's own refusal is the one to name.
    expect(taskControlsRefused).toEqual({ message: null, interrupt: null });
    expect(taskSource.handoff).toEqual({
      executablePath,
      executableSha256: selected.executableSha256,
      baseSchemaSha256: result.schemaSha256,
      status: "unavailable",
      code: "CODEX_HOST_SCHEMA_UNSAFE",
    });
    expect(taskSource.followup).toEqual(taskSource.handoff);
    expect(executableSha256).toBe(selected.executableSha256);
  });

  it("returns real independent parser witnesses bound to one binary and base", async () => {
    let expectedHandoff:
      Awaited<ReturnType<typeof inspectCodexHandoffHostContract>> | undefined;
    let expectedFollowup:
      Awaited<ReturnType<typeof inspectCodexFollowupHostContract>> | undefined;
    const { result, selected } = await taskProbe(async (root) => {
      await writeTaskSchema(root, true);
      expectedHandoff = await inspectCodexHandoffHostContract(
        root,
        "codex-cli 0.153.4",
      );
      expectedFollowup = await inspectCodexFollowupHostContract(
        root,
        "codex-cli 0.153.4",
      );
    });
    const binding = {
      executablePath: await fs.realpath(selected.executablePath),
      executableSha256: selected.executableSha256,
      baseSchemaSha256: result.schemaSha256,
    };
    expect(result.taskSource.handoff).toEqual({
      ...binding,
      status: "supported",
      contract: expectedHandoff,
    });
    expect(result.taskSource.followup).toEqual({
      ...binding,
      status: "supported",
      contract: expectedFollowup,
    });
    expect(expectedHandoff?.schemaSha256).not.toBe(result.schemaSha256);
    expect(expectedFollowup?.schemaSha256).not.toBe(
      expectedHandoff?.schemaSha256,
    );
    expect(expectedFollowup?.baseSchemaSha256).toBe(
      expectedHandoff?.schemaSha256,
    );
  });

  it.each([
    ["with all of it", null],
    ["without the two ID fields", "fields"],
    ["without an item sort direction", "direction"],
    ["without the ascending order", "order"],
  ])(
    "holds the message fact apart from the Task source %s",
    async (_name, lacking) => {
      let expected: Awaited<
        ReturnType<typeof inspectCodexMessageHostContract>
      > | null = null;
      const { result } = await taskProbe(async (root) => {
        await writeTaskSchema(root, true);
        type Shape = { properties: Record<string, unknown> };
        type Edited = Shape & {
          definitions: {
            TurnStartParams: Shape;
            ThreadItemsListParams: Shape;
            ThreadItem: { oneOf: Shape[] };
            SortDirection: { enum: string[] };
          };
        };
        const edit = async (
          file: string,
          change: (schema: Edited) => void,
        ): Promise<void> => {
          const target = path.join(root, file);
          const schema = JSON.parse(
            await fs.readFile(target, "utf8"),
          ) as Edited;
          change(schema);
          await fs.writeFile(target, JSON.stringify(schema));
        };
        if (lacking === null) {
          expected = await inspectCodexMessageHostContract(
            root,
            "codex-cli 0.153.4",
          );
        } else if (lacking === "fields") {
          await edit("v2/TurnStartParams.json", (schema) => {
            delete schema.properties.clientUserMessageId;
          });
          await edit("ClientRequest.json", (schema) => {
            delete schema.definitions.TurnStartParams.properties
              .clientUserMessageId;
          });
          await edit("v2/ThreadItemsListResponse.json", (schema) => {
            for (const variant of schema.definitions.ThreadItem.oneOf)
              delete variant.properties.clientId;
          });
        } else if (lacking === "direction") {
          await edit("v2/ThreadItemsListParams.json", (schema) => {
            delete schema.properties.sortDirection;
          });
          await edit("ClientRequest.json", (schema) => {
            delete schema.definitions.ThreadItemsListParams.properties
              .sortDirection;
          });
        } else {
          for (const file of [
            "ClientRequest.json",
            "v2/ThreadTurnsListParams.json",
            "v2/ThreadItemsListParams.json",
          ])
            await edit(file, (schema) => {
              schema.definitions.SortDirection.enum = ["desc"];
            });
        }
      });
      expect(result.taskSource.handoff.status).toBe("supported");
      expect(result.taskSource.followup.status).toBe("supported");
      expect(result.taskControls.message ?? null).toEqual(expected);
      expect("message" in result.taskControls).toBe(lacking === null);
      expect(result.taskControlsRefused.message).toBe(
        lacking === null ? null : "CODEX_HOST_MESSAGE_UNAVAILABLE",
      );
      expect(result.taskControls.messageLacking).toBe(
        lacking === null ? undefined : true,
      );
    },
  );

  // The handoff reads every file the message proof reads, so only a read that
  // fails for a while can fail the message proof alone. It says nothing of
  // Codex: a lost message is given up only where its schema was read.
  it("does not call the message proof lacking when its own read failed", async () => {
    vi.spyOn(
      hostContracts,
      "inspectCodexMessageHostContract",
    ).mockRejectedValueOnce(
      Object.assign(new Error("EMFILE: too many open files"), {
        code: "EMFILE",
      }),
    );
    const { result } = await taskProbe(async (root) => {
      await writeTaskSchema(root, true);
    });
    expect(result.taskSource.handoff.status).toBe("supported");
    expect(result.taskControlsRefused.message).toBe(
      "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
    );
    expect("message" in result.taskControls).toBe(false);
    expect("messageLacking" in result.taskControls).toBe(false);
  });

  it("does not call the message proof lacking over a mixed snapshot", async () => {
    const read = schemaReader.readSchemaFile;
    await taskProbe(async (root) => {
      await writeTaskSchema(root, true);
      // No ID comes back, so the proof is not there either.
      const lacking = "v2/ThreadItemsListResponse.json";
      const file = path.join(root, lacking);
      const schema = JSON.parse(await fs.readFile(file, "utf8")) as {
        definitions: {
          ThreadItem: { oneOf: { properties: Record<string, unknown> }[] };
        };
      };
      for (const variant of schema.definitions.ThreadItem.oneOf)
        delete variant.properties.clientId;
      await fs.writeFile(file, JSON.stringify(schema));
      // Its second read is the message proof's own: the snapshot moves under it.
      let reads = 0;
      const moving = vi
        .spyOn(schemaReader, "readSchemaFile")
        .mockImplementation(async (from, relative) => {
          const value = await read(from, relative);
          if (relative === lacking && ++reads === 2)
            await fs.appendFile(
              path.join(from, "v2/ProjectListParams.json"),
              "\n",
            );
          return value;
        });
      await expect(
        inspectCodexMessageHostContract(root, "codex-cli 0.153.4"),
      ).rejects.toThrow("CODEX_HOST_TASK_SOURCE_CHANGED");
      expect(reads).toBe(3);
      moving.mockRestore();
    });
  });

  it.each([
    ["with its own schema", null],
    ["without its schema", "CODEX_HOST_SCHEMA_UNSAFE"],
  ])("holds the interrupt fact in memory %s", async (_name, refused) => {
    const { result } = await taskProbe(async (root) => {
      await writeTaskSchema(root, true);
      if (refused === null) await writeInterruptSchema(root);
    });
    expect(result.taskSource.handoff.status).toBe("supported");
    expect(result.taskControlsRefused.interrupt).toBe(refused);
    expect(result.taskControls.interrupt?.kind ?? null).toBe(
      refused === null ? "codex-interrupt-schema/v1" : null,
    );
    expect(result.taskSource).not.toHaveProperty("interrupt");
  });

  it("keeps create/status supported when optional completed-parent follow-up is absent", async () => {
    const { result } = await taskProbe((root) => writeTaskSchema(root, false));
    expect(result.taskSource.handoff.status).toBe("supported");
    expect(result.taskSource.followup).toMatchObject({
      status: "unavailable",
      code: "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
    });
    expect(result.taskSource.followup).not.toHaveProperty("contract");
  });

  it.each([
    ["invalid-json", "CODEX_HOST_SCHEMA_INVALID"],
    ["unsupported", "CODEX_HOST_HANDOFF_UNAVAILABLE"],
    ["linked", "CODEX_HOST_SCHEMA_UNSAFE"],
  ])(
    "classifies %s Task source without rejecting the unrelated valid base",
    async (mode, code) => {
      const { result } = await taskProbe(async (root) => {
        await writeTaskSchema(root, true);
        const file = path.join(root, "v2/ProjectListParams.json");
        if (mode === "invalid-json") await fs.writeFile(file, "{invalid");
        else if (mode === "unsupported") await fs.writeFile(file, "{}");
        else {
          await fs.rename(file, `${file}.fixture`);
          await fs.symlink(`${file}.fixture`, file);
        }
      });
      expect(result.protocol).toBe("codex-app-server/v2");
      expect(result.taskSource.handoff).toMatchObject({
        status: "unavailable",
        code,
      });
      expect(result.taskSource.followup).toMatchObject({
        status: "unavailable",
        code,
      });
      expect(result.taskSource.handoff).not.toHaveProperty("contract");
    },
  );

  it.each(["bytes", "selected-link"])(
    "refuses Task evidence after executable %s drift with no re-execution",
    async (mode) => {
      const selected = await fixture();
      const runner = fakeSchemaRunner(async (root) => {
        await writeTaskSchema(root, true);
        const target = await fs.realpath(selected.executablePath);
        if (mode === "bytes") await fs.appendFile(target, "// changed\n");
        else {
          const other = path.join(selected.root, "other");
          await fs.copyFile(target, other);
          await fs.chmod(other, 0o755);
          await fs.unlink(selected.executablePath);
          await fs.symlink(other, selected.executablePath);
        }
      });
      const result = await probeCodexHost(selected, { run: runner });
      expect(result.executableSha256).toBe(selected.executableSha256);
      expect(result.taskControls).toEqual({});
      expect(result.taskSource.handoff).toMatchObject({
        status: "unavailable",
        code: "CODEX_HOST_TASK_SOURCE_CHANGED",
      });
      expect(result.taskSource.followup).toEqual(result.taskSource.handoff);
      expect(runner).toHaveBeenCalledTimes(2);
      await expect(fs.readdir(selected.scratchRoot)).resolves.toEqual([]);
    },
  );

  it("refuses mixed Task snapshots even when each inspected shape is valid", async () => {
    const inspect = hostContracts.inspectCodexFollowupHostContract;
    vi.spyOn(
      hostContracts,
      "inspectCodexFollowupHostContract",
    ).mockImplementationOnce(async (root, version) => {
      const witness = await inspect(root, version);
      await fs.appendFile(path.join(root, "v2/ProjectListParams.json"), "\n");
      return witness;
    });
    const { result } = await taskProbe((root) => writeTaskSchema(root, true));
    expect(result.taskSource.handoff).toMatchObject({
      status: "unavailable",
      code: "CODEX_HOST_TASK_SOURCE_CHANGED",
    });
    expect(result.taskSource.followup).toEqual(result.taskSource.handoff);
  });

  it("withdraws both witnesses when only the follow-up saw the files move", async () => {
    vi.spyOn(
      hostContracts,
      "inspectCodexFollowupHostContract",
    ).mockRejectedValueOnce(new Error("CODEX_HOST_TASK_SOURCE_CHANGED"));
    const { result } = await taskProbe((root) => writeTaskSchema(root, true));
    expect(result.taskSource.handoff).toMatchObject({
      status: "unavailable",
      code: "CODEX_HOST_TASK_SOURCE_CHANGED",
    });
    expect(result.taskSource.followup).toEqual(result.taskSource.handoff);
    expect(result.taskControls).toEqual({});
    // The settings refuse a host with only one of the two withdrawn.
    expect(CodexTaskSourceSchema.safeParse(result.taskSource).success).toBe(
      true,
    );
  });

  it("contains unexpected parser diagnostics in an unavailable source result", async () => {
    vi.spyOn(
      hostContracts,
      "inspectCodexFollowupHostContract",
    ).mockRejectedValueOnce(new Error("private fixture diagnostic"));
    const { result } = await taskProbe((root) => writeTaskSchema(root, true));
    expect(result.taskSource.handoff.status).toBe("supported");
    expect(result.taskSource.followup).toMatchObject({
      status: "unavailable",
      code: "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
    });
    expect(JSON.stringify(result)).not.toContain("private fixture diagnostic");
  });
});
