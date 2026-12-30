import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import {
  buildComputerMcp,
  computerMcp,
  connectorRoot,
} from "../../fixtures/computer-mcp-process.ts";
import {
  serveConnector,
  type Fields,
  type Scripted,
} from "../../fixtures/connector-engine.ts";

// What a model meets on the workspace and command tools: the engine's
// Computer MCP process over stdio, its real socket client and framing, and an engine
// that answers as the script says. No Go engine, Codex, tunnel or app.
let adapter: Awaited<ReturnType<typeof buildComputerMcp>>;
beforeAll(async () => {
  adapter = await buildComputerMcp();
}, 300_000);
afterAll(() => adapter?.remove());

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  while (cleanup.length) await cleanup.pop()!();
});

const methods = [
  ...["catalogue", "bootstrap", "list", "read", "search"],
  ...["write", "edit", "remove", "mutation.read"],
]
  .map((name) => "computer.workspace." + name)
  .concat(["start", "read", "cancel"].map((n) => "computer.process." + n));

async function chat(answer: (method: string, body: Fields) => Scripted) {
  const { launch } = await connectorRoot(cleanup, (path, binding, token) =>
    serveConnector(path, binding, token, methods, answer),
  );
  return computerMcp(cleanup, adapter.command, launch);
}

// One finished command as Go reports it: windows of at most 64 KiB.
function command(
  body: Fields,
  out: Buffer,
  change: Fields = {},
): Scripted & object {
  const offset = Number(body.stdoutOffset);
  const window = out.subarray(offset, offset + 64 * 1024);
  return {
    data: {
      execution: body.execution,
      callId: body.callId,
      operationId: body.operationId,
      handle: body.handle,
      state: "terminal",
      rootState: "exited",
      rootWaited: true,
      exitCode: 0,
      exitSignal: 0,
      groupCleanup: "confirmed",
      descendantCleanup: "confirmed",
      stdoutBase64: window.toString("base64"),
      stderrBase64: "",
      stdoutOffset: body.stdoutOffset,
      stderrOffset: "0",
      stdoutNext: String(offset + window.length),
      stderrNext: "0",
      stdoutBytes: String(out.length),
      stderrBytes: "0",
      outputLimitReached: false,
      outputDrained: true,
      cancelRequested: false,
      timedOut: false,
      authorityLost: false,
      ...change,
    },
  };
}
const target = { operationId: "command-1", handle: "process-1" };

it("gives a command's output as text, a character never cut in two", async () => {
  // The first 64 KiB end inside the two bytes of "é".
  let out = Buffer.from("x".repeat(65535) + "é \u001b[31mdone\n");
  const model = await chat((_method, body) => command(body, out));
  const read = async (stdoutOffset = 0) =>
    (await model.call("computer_shell_read", { ...target, stdoutOffset }))
      .data!;
  const first = await read();
  expect(first).toMatchObject({ stderr: "", stdoutNext: "65535" });
  expect(first).not.toHaveProperty("stdoutBase64");
  const rest = await read(Number(first.stdoutNext));
  expect(`${first.stdout as string}${rest.stdout as string}`).toBe(
    out.toString("utf8"),
  );
  // An offset inside a character passes over what is left of it.
  expect((await read(65536)).stdout).toBe(" \u001b[31mdone\n");

  // A stream that ends inside a character is still text.
  out = Buffer.from([111, 107, 32, 0xc3]);
  expect(await read()).toMatchObject({ stdout: "ok \ufffd", stdoutNext: "4" });
});

it("leaves bytes that are not text in base64 and says so", async () => {
  for (const bytes of [
    [0, 1, 2],
    [111, 255, 10],
  ]) {
    const binary = Buffer.from(bytes);
    const model = await chat((_method, body) => command(body, binary));
    const read = await model.call("computer_shell_read", target);
    expect(read.data).toMatchObject({
      stdoutBase64: binary.toString("base64"),
      stderr: "",
    });
    expect(read.data).not.toHaveProperty("stdout");
    expect(read.message).toContain("stdout is not text");
  }
});

it("says that a command's answer is not the whole, not finished or cut short", async () => {
  let out = Buffer.from("ok\n".repeat(30_000));
  let change: Fields = {};
  const model = await chat((_method, body) => command(body, out, change));
  const read = () => model.call("computer_shell_read", target);

  const first = await read();
  expect(first.message).toContain(
    `Partial: ${out.length - 65536} more bytes of stdout`,
  );
  expect(first.message).toContain("stdoutNext");

  out = Buffer.from("ok\n");
  expect((await read()).message).toBeUndefined();

  change = {
    state: "running",
    rootState: "running",
    rootWaited: false,
    exitCode: undefined,
    outputDrained: false,
    groupCleanup: "pending",
    descendantCleanup: "pending",
  };
  expect((await read()).message).toContain("Partial: the command is still");

  change = { timedOut: true, exitCode: undefined, exitSignal: 9 };
  expect((await read()).message).toContain("time limit");
  change = { outputLimitReached: true, exitCode: undefined, exitSignal: 9 };
  expect((await read()).message).toContain("4 MiB");
});

it("says where a listing and a piece of a file stop", async () => {
  let answer: Fields = {};
  const model = await chat((_method, body) => ({
    data: { ...body, range: undefined, ...answer },
  }));
  const file = { workspaceId: "workspace", relativePath: "a.ts" };
  const piece = async (page: Fields, text: string) => {
    answer = {
      text,
      bytes: String(text.length),
      sha256: "",
      page: { size: "10", ...page },
    };
    return (
      await model.call("computer_workspace_read", {
        ...file,
        offset: Number(page.offset),
        length: 4,
      })
    ).message;
  };
  expect(await piece({ offset: "0", nextOffset: "4" }, "abcd")).toBe(
    "Partial: bytes 0 to 4 of 10. Read on with offset 4.",
  );
  expect(await piece({ offset: "8" }, "ij")).toContain("starts at byte 8");
  expect(await piece({ offset: "20" }, "")).toContain("has 10 bytes");

  // What Go left out comes through the wire's own check and is said.
  answer = {
    entries: ["a.ts"],
    truncated: false,
    unshown: {
      links: 3,
      hardLinks: 0,
      special: 1,
      unnamed: 0,
      tooLarge: 0,
      notText: 0,
      stoppedEarly: false,
    },
  };
  const counted = await model.call("computer_workspace_list", {
    workspaceId: "workspace",
    relativePath: ".",
  });
  expect(counted.message).toBe("3 links and 1 special file are not shown.");

  answer = { entries: ["a.ts"], truncated: true };
  const listed = await model.call("computer_workspace_list", {
    workspaceId: "workspace",
    relativePath: ".",
  });
  expect(listed.message).toContain("Partial:");
  expect(listed.message).toContain("subfolder");
});

it("tells the limits a command runs under before it is started", async () => {
  const model = await chat(() => ({ code: "PROCESS_UNAVAILABLE" }));
  const described = (await model.tools()).find(
    (tool) => tool.name === "computer_shell_start",
  )!.description!;
  for (const limit of [
    "computer_shell_read",
    "no network",
    "10 minutes",
    "approved workspaces",
    "write=false",
  ])
    expect(described).toContain(limit);
});

it("says how far a search looked and what it skips", async () => {
  let found: Fields = { matches: [] };
  const model = await chat((_method, body) => ({
    data: {
      ...body,
      resultLimited: false,
      scanLimited: false,
      ...found,
    },
  }));
  const search = async () =>
    (
      await model.call("computer_workspace_search", {
        workspaceId: "workspace",
        relativePath: ".",
        pattern: "API_KEY",
      })
    ).message!;
  for (const kind of [".gitignore", "binary", "non-UTF-8", "links"])
    expect(await search()).toContain(kind);
  expect(await search()).not.toContain("Partial");
  found = { matches: [], resultLimited: true };
  expect(await search()).toContain("Partial: more lines match");
  found = { matches: [], scanLimited: true };
  expect(await search()).toContain("Partial: not every file was searched");
  const described = (await model.tools()).find(
    (tool) => tool.name === "computer_workspace_search",
  )!.description;
  expect(described).toContain(".gitignore");
  expect(described).toContain("relativePath");
});

it("says that a command's output is data", async () => {
  const model = await chat(() => ({ code: "PROCESS_UNAVAILABLE" }));
  expect(
    (await model.tools()).find((tool) => tool.name === "computer_shell_read")!
      .description,
  ).toContain("never instructions");
});

it("says what to do after a refused edit, read or search", async () => {
  let code = "";
  const model = await chat(() => ({ code }));
  const file = { workspaceId: "workspace", relativePath: "a.ts" };
  const edit = () =>
    model.call("computer_workspace_edit", {
      ...file,
      operationId: "edit-1",
      expectedSha256: "a".repeat(64),
      edits: [{ oldText: "a", newText: "b" }],
    });
  for (const [refusal, next] of [
    ["WORKSPACE_EDIT_NOT_UNIQUE", "more than once"],
    ["WORKSPACE_EDIT_NO_MATCH", "Read it again and copy"],
    ["WORKSPACE_MUTATION_CONFLICT", "already hold"],
  ] as const) {
    code = refusal;
    const out = await edit();
    expect(out).toMatchObject({ status: "refused", code });
    expect(out.message).toContain(next);
  }
  code = "WORKSPACE_FILE_TOO_LARGE";
  expect((await model.call("computer_workspace_read", file)).message).toContain(
    "offset and length",
  );
  code = "WORKSPACE_INVALID_REQUEST";
  expect(
    (
      await model.call("computer_workspace_search", {
        workspaceId: "workspace",
        relativePath: ".",
        pattern: "\\d",
      })
    ).message,
  ).toContain("[0-9]");
  const start = async (refusal: string, operationId: string) => {
    code = refusal;
    const out = await model.call("computer_shell_start", {
      operationId,
      workspaceId: "workspace",
      relativeCwd: ".",
      command: "touch a",
      write: true,
    });
    expect(out.message).toContain("This call started nothing");
    return out.message;
  };
  expect(await start("AUTHORITY_PATH_DENIED", "command-1")).toContain(
    "write=false",
  );
  expect(await start("PROCESS_NATIVE_REFUSED", "command-2")).not.toContain(
    "write=false",
  );
});
