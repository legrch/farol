import fs from "node:fs";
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

// What the tool list says, held against the Go core: every number in a live
// tool's description is one of Go's limits, or one the MCP process enforces and
// this file walks up to; and a refused argument is told what it broke.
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

const refuse = (): Scripted => ({ code: "PROCESS_UNAVAILABLE" });

async function chat(answer: (body: Fields) => Scripted = refuse) {
  const asked: [string, Fields][] = [];
  const { launch } = await connectorRoot(cleanup, (path, binding, token) =>
    serveConnector(path, binding, token, methods, (method, body) => {
      asked.push([method, body]);
      return answer(body);
    }),
  );
  return { asked, ...(await computerMcp(cleanup, adapter.command, launch)) };
}

// A limit as Go writes it: a number or a product of numbers.
const number = "([0-9]+(?: ?\\* ?[0-9]+)*)";
function go(file: string, written: string): number {
  const found = fs
    .readFileSync(`apps/engine/modules/computer/${file}.go`, "utf8")
    .match(new RegExp(written.replace("N", number)))?.[1];
  expect(found, `${file}: ${written}`).toBeDefined();
  return found!.split("*").reduce((all, factor) => all * Number(factor), 1);
}
const size = (bytes: number) =>
  bytes % (1024 * 1024) === 0
    ? `${bytes / (1024 * 1024)} MiB`
    : `${bytes / 1024} KiB`;

// The MCP process's own limits, which nothing in Go enforces as such; the test
// below walks up to each of them.
const argumentBytes = 256 * 1024;
const readLength = 65536;

const fileBytes = () => go("domain/mutation/operation", "MaxBytes = N");
const output = () => go("domain/process/observation", "MaximumOutput = N");
const window = () => go("domain/process/observation", "WindowBytes = N");
const searchFile = () =>
  go("infra/clients/filesystem/internal/scan/limit", "searchFileBytes +=\\s*N");
const whole = () => go("infra/clients/filesystem/client", "maxReadBytes = N");
const commandBytes = () =>
  go("infra/clients/shell/client", "len\\(request\\.Command\\) > N");
const stdinBytes = () =>
  go("infra/clients/shell/client", "len\\(request\\.Stdin\\) > N");

// The limits of the task module, whose tools every connection lists too.
const task = (file: string, written: string) => go(`../task/${file}`, written);
const followUp = () =>
  `at most ${size(task("app/capabilities/effect/send", "maxMessage = N"))}`;

// Every number a description may hold, with where it comes from.
const said = (): Record<string, string[]> => ({
  computer_workspace_write: [
    `${size(argumentBytes)} of UTF-8`,
    `at most ${size(fileBytes())}`,
  ],
  computer_workspace_remove: [`at most ${size(fileBytes())}`],
  computer_workspace_edit: [
    `1 to ${go("domain/mutation/operation", "MaxEdits = N")} exact`,
    `at most ${size(fileBytes())}`,
    `${size(argumentBytes)} of UTF-8`,
  ],
  computer_workspace_read: [
    `Whole reads are bounded to ${size(whole())}`,
    "offset defaults to 0",
    `length to ${readLength}`,
    `from ${go("infra/clients/filesystem/read", "Range\\.Length < N")} to ${whole()}`,
  ],
  computer_workspace_list: [
    `bounded to ${go("domain/workspace/list", "ListLimit = N")} entries`,
  ],
  computer_workspace_bootstrap: [
    `At most ${size(go("app/services/workspace/bootstrap", "bytes > N"))} of instructions`,
  ],
  computer_workspace_search: [
    `bounded to ${go("infra/clients/filesystem/internal/scan/input", "units > N")} UTF-8 bytes`,
    `over ${size(searchFile())}`,
    `at most ${size(go("infra/clients/filesystem/internal/scan/limit", "searchTotalBytes +=\\s*N"))}`,
    `about ${go("infra/clients/filesystem/internal/scan/limit", "SearchTime +=\\s*N \\* time\\.Second")} seconds`,
    `at most ${go("infra/clients/filesystem/internal/scan/limit", "searchMatches +=\\s*N")} matches`,
    `at most ${go("infra/clients/filesystem/internal/scan/limit", "searchLineRunes +=\\s*N")} Unicode scalars`,
  ],
  computer_shell_start: [
    `after ${go("domain/authority/lifetime", "ProcessExecutionLifetime = N \\* time\\.Minute")} minutes`,
    `reaches ${size(output())}`,
    `command takes at most ${size(commandBytes())} and stdin ${size(stdinBytes())}`,
    `up to ${go("domain/authority/lifetime", "FullExecutionLifetime = N \\* time\\.Hour")} hours`,
    `the last ${size(output() / 2)} of each stream`,
  ],
  computer_shell_read: [
    `up to ${size(window())} of each`,
    "waits up to 8 seconds",
  ],
  computer_shell_list: [
    `up to ${go("domain/process/list", "recentJobs = N")} Full commands`,
  ],
  // Where a sequence starts is no limit.
  computer_shell_input: ["sequence 0"],
  coding_project_list: [
    `at most ${task("app/services/handoff/catalogue", "maximumProjects = N")}`,
  ],
  coding_task_list: [
    `At most ${task("app/services/handoff/list", "maxRows = N")} rows`,
  ],
  coding_task_status: [
    `at most ${size(task("infra/clients/codex/client", "maxResultBytes = N"))}`,
  ],
  coding_task_create: [
    `(${size(task("app/capabilities/effect/send", "maxMessage = N"))} maximum)`,
  ],
  coding_task_message: [followUp()],
  coding_task_continue: [`of ${followUp()}`],
});

it("says no number that is not one of Go's limits", async () => {
  const model = await chat();
  const tools = await model.tools();
  const tied = said();
  expect(tools.map((tool) => tool.name)).toEqual(
    expect.arrayContaining(Object.keys(tied)),
  );
  for (const tool of tools) {
    let rest = tool.description!;
    for (const phrase of tied[tool.name] ?? []) {
      expect(rest, tool.name).toContain(phrase);
      rest = rest.replace(phrase, "");
    }
    // Digits that are part of a name.
    expect(
      rest.replace(/sha256|SHA-256|RE2|UTF-8|Base64/giu, ""),
      tool.name,
    ).not.toMatch(/[0-9]/u);
  }
});

it("names as refused only patterns that Go's own test refuses", async () => {
  const model = await chat();
  const described = (await model.tools()).find(
    (tool) => tool.name === "computer_workspace_search",
  )!.description!;
  const refused = fs.readFileSync(
    "apps/engine/modules/computer/infra/clients/filesystem/internal/scan/input_test.go",
    "utf8",
  );
  for (const pattern of ["(a+)+", "(ab|cd)+", "https?|ftp", "a+b+"]) {
    expect(described).toContain(pattern);
    expect(refused).toContain(`\`${pattern}\``);
  }
});

it("says in an answer the limits Go has", async () => {
  let data: (body: Fields) => Fields = (body) => body;
  const model = await chat((body) => ({ data: data(body) }));
  const message = async (name: string, args: Fields) =>
    (await model.call(name, args)).message;
  const search = async (found: Fields) => {
    data = (body) => ({
      ...body,
      matches: [],
      resultLimited: false,
      scanLimited: false,
      ...found,
    });
    return message("computer_workspace_search", {
      workspaceId: "workspace",
      relativePath: ".",
      pattern: "a",
    });
  };
  expect(await search({ scanLimited: true })).toContain(
    `over ${size(searchFile())}`,
  );
  const unshown = {
    links: 0,
    hardLinks: 0,
    special: 0,
    unnamed: 0,
    tooLarge: 1,
    notText: 0,
    stoppedEarly: false,
  };
  expect(await search({ unshown })).toContain(
    `1 file over ${size(searchFile())}`,
  );
  // A finished command that wrote one byte which this window does not hold.
  data = (body) => ({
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
    stdoutBase64: "",
    stderrBase64: "",
    stdoutOffset: body.stdoutOffset,
    stderrOffset: body.stderrOffset,
    stdoutNext: "0",
    stderrNext: "0",
    stdoutBytes: "1",
    stderrBytes: "0",
    outputLimitReached: true,
    outputDrained: true,
    cancelRequested: false,
    timedOut: false,
    authorityLost: false,
  });
  const read = await message("computer_shell_read", {
    operationId: "command-1",
    handle: "process-1",
  });
  expect(read).toContain(`${size(window())} of each`);
  expect(read).toContain(`reached ${size(output())}`);
});

it("takes an argument up to its limit and says what a refused one broke", async () => {
  const model = await chat();
  const file = { workspaceId: "workspace", relativePath: "a.txt" };
  const create = (content: string, operationId = "write-1") =>
    [
      "computer_workspace_write",
      { ...file, operationId, content, expectedSha256: null },
    ] as const;
  const start = (command: string, stdin?: string) =>
    [
      "computer_shell_start",
      {
        operationId: "command-1",
        workspaceId: "workspace",
        relativeCwd: ".",
        command,
        write: false,
        ...(stdin === undefined ? {} : { stdin }),
      },
    ] as const;
  const edit = (edits: unknown[]) =>
    [
      "computer_workspace_edit",
      { ...file, operationId: "edit-1", expectedSha256: "a".repeat(64), edits },
    ] as const;
  const search = (pattern: string, relativePath = ".") =>
    [
      "computer_workspace_search",
      { workspaceId: "workspace", relativePath, pattern },
    ] as const;
  const pair = (bytes: number) => ({
    oldText: "a",
    newText: "b".repeat(bytes - 1),
  });
  const most = go("domain/mutation/operation", "MaxEdits = N");
  const pattern = go(
    "infra/clients/filesystem/internal/scan/input",
    "units > N",
  );

  // At the limit the request leaves for Go.
  for (const [name, args] of [
    create("a".repeat(argumentBytes)),
    start("a".repeat(commandBytes()), "a".repeat(stdinBytes())),
    edit(Array.from({ length: most }, () => pair(2))),
    edit([pair(argumentBytes)]),
    search("a".repeat(pattern)),
    // The words promise bytes, and a letter may take two.
    search("é".repeat(pattern / 2)),
  ]) {
    const before = model.asked.length;
    await model.call(name, args);
    expect(model.asked.length, name).toBe(before + 1);
  }

  // Past it nothing is asked of Go, and the words say what broke.
  const before = model.asked.length;
  for (const [[name, args], words] of [
    [create("a".repeat(argumentBytes + 1)), "at most 256 KiB"],
    [create("a", "with a space"), "starting with a letter or digit"],
    [start("a".repeat(commandBytes() + 1)), "at most 64 KiB"],
    [start("a", "a".repeat(stdinBytes() + 1)), "at most 256 KiB"],
    [edit(Array.from({ length: most + 1 }, () => pair(2))), String(most)],
    [edit([pair(argumentBytes + 1)]), "together may take at most 256 KiB"],
    [edit([{ oldText: "a", newText: "a" }]), "must differ from newText"],
    [search("a".repeat(pattern + 1)), String(pattern)],
    [search("é".repeat(pattern / 2 + 1)), String(pattern)],
    [search("a", "../x"), "no . or .. part"],
    [search("a", "a//b"), "doubled /"],
    [search("a", "a\nb"), "control character"],
  ] as const)
    expect(await model.text(name, args), name).toContain(words);
  expect(model.asked.length).toBe(before);

  await model.call("computer_workspace_read", { ...file, offset: 0 });
  expect(model.asked.at(-1)![1]).toMatchObject({
    range: { length: readLength },
  });
});
