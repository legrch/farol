// The observable behaviour of the Computer MCP server, frozen as golden files
// (tests/fixtures/mcp-golden/README.md). The server is a separate process named
// by one command, so that another implementation can be held to the same files.
// The engine is scripted: no Go engine, Codex, tunnel or app.
import fs from "node:fs";
import path from "node:path";
import prettier from "prettier";
import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import { bundleComputerMcp } from "../../fixtures/computer-mcp-process.ts";
import {
  answerData,
  challenge,
  codexSelection,
  command,
  receipt,
  revision,
  running,
  taskId,
} from "../../fixtures/mcp-golden-engine.ts";
import {
  startSession,
  type Asked,
  type Command,
  type Fields,
  type Options,
  type Reply,
  type Session,
} from "../../fixtures/mcp-golden-harness.ts";

const directory = path.resolve("tests/fixtures/mcp-golden");
// The command of the server under test, as a JSON array; the arguments the
// product passes follow it. Unset: the JavaScript server, bundled here.
const other = process.env.FAROL_MCP_GOLDEN_SERVER;
// Golden files are written only when this is asked for, and only from the
// JavaScript server, which is what they record.
const update = process.env.FAROL_MCP_GOLDEN_UPDATE === "1";
if (update && other)
  throw new Error("golden files are written from the JavaScript server only");

let server: Command;
let remove = () => {};
beforeAll(async () => {
  if (other) server = JSON.parse(other) as [string, ...string[]];
  else {
    const built = await bundleComputerMcp();
    server = [process.execPath, built.bundle];
    remove = built.remove;
  }
}, 60_000);
afterAll(() => remove());

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  while (cleanup.length) await cleanup.pop()!();
});

const session = (options: Options = {}) =>
  startSession(cleanup, server, options);

const written = new Set<string>();
async function golden(name: string, actual: unknown) {
  written.add(name);
  const file = path.join(directory, name);
  if (update) {
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(
      file,
      await prettier.format(JSON.stringify(actual), { parser: "json" }),
    );
    return;
  }
  expect(actual).toEqual(JSON.parse(fs.readFileSync(file, "utf8")));
}
/** Several processes in one file, each under its name. */
async function cases(
  name: string,
  list: readonly (readonly [string, () => Promise<Fields>])[],
) {
  const records: Fields = {};
  for (const [label, run] of list) {
    records[label] = await run();
    while (cleanup.length) await cleanup.pop()!();
  }
  await golden(`transcripts/${name}.json`, records);
}

const named = (prefix: string, names: string) =>
  names.split(" ").map((name) => prefix + name);
const mutations = named("computer.workspace.", "write edit mutation.read");
const removal = ["computer.workspace.remove"];
const processes = named("computer.process.", "start read cancel");
const connection = ["computer.connector.verification"];
const diagnostics = ["operation.log.lookup"];
const codex = ["task.codex.selected.read"];
const taskReads = named(
  "task.handoff.",
  "catalogue list status result operation",
);
const taskEffects = named("task.handoff.", "create message continue stop");
const everything = [
  ...mutations,
  ...removal,
  ...processes,
  ...connection,
  ...diagnostics,
  ...codex,
  ...taskReads,
  ...taskEffects,
];
const selected = (value: Fields) => {
  (value.opened as Fields).codexRead = codexSelection;
};
const full = (script?: Options["script"]): Options => ({
  capabilities: everything,
  launch: selected,
  ...(script ? { script } : {}),
});

const file = { workspaceId: "workspace", relativePath: "a.ts" };
const hash = "a".repeat(64);
const uuid = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const target = { operationId: "command-1", handle: "process-1" };
const writeArgs = (operationId: string) => ({
  ...file,
  operationId,
  content: "x",
  expectedSha256: null,
});
const startArgs = (operationId: string) => ({
  operationId,
  workspaceId: "workspace",
  relativeCwd: ".",
  command: "true",
  write: false,
});

// One good call of every tool, in an order a model could make them.
const calls: readonly (readonly [string, Fields])[] = [
  ["computer_connection_status", {}],
  ["computer_connection_status", { checkId: uuid(1) }],
  ["farol_connector_verify_catalogue", { challenge }],
  ["farol_connector_verify", { challenge, workspaceId: "workspace" }],
  ["computer_workspace_catalogue", {}],
  [
    "computer_workspace_bootstrap",
    { workspaceId: "workspace", relativeDirectory: "." },
  ],
  ["computer_workspace_list", { workspaceId: "workspace", relativePath: "." }],
  ["computer_workspace_read", file],
  ["computer_workspace_read", { ...file, offset: 0, length: 10 }],
  [
    "computer_workspace_search",
    { workspaceId: "workspace", relativePath: ".", pattern: "needle" },
  ],
  ["computer_workspace_diagnostic_read", { requestId: uuid(2), ...file }],
  ["computer_workspace_write", writeArgs("write-1")],
  [
    "computer_workspace_edit",
    {
      ...file,
      operationId: "edit-1",
      expectedSha256: hash,
      edits: [{ oldText: "a", newText: "b" }],
    },
  ],
  [
    "computer_workspace_remove",
    { ...file, operationId: "remove-1", expectedSha256: hash },
  ],
  ["computer_mutation_read", { ...file, operationId: "write-1" }],
  ["computer_shell_start", startArgs("command-1")],
  ["computer_shell_read", target],
  ["computer_shell_cancel", { ...target, cancelOperationId: "cancel-1" }],
  ["codex_selected_thread_read", {}],
  ["codex_selected_thread_read", { includeResult: true }],
  ["coding_project_list", {}],
  ["coding_task_list", { limit: 10 }],
  [
    "coding_task_status",
    { taskId, includeEvidence: true, includeResult: true },
  ],
  ["coding_task_operation_read", { operationId: uuid(3) }],
  [
    "coding_task_create",
    {
      operationId: uuid(3),
      projectId: "project",
      expectedRevision: revision,
      message: "Synthetic task.",
    },
  ],
  [
    "coding_task_message",
    {
      operationId: uuid(4),
      taskId,
      dispatchId: "dispatch-1",
      message: "Synthetic correction.",
    },
  ],
  [
    "coding_task_continue",
    {
      operationId: uuid(5),
      taskId,
      dispatchId: "dispatch-1",
      message: "Synthetic next step.",
    },
  ],
  [
    "coding_task_stop",
    { operationId: uuid(6), taskId, dispatchId: "dispatch-1" },
  ],
];

async function callAll(s: Session) {
  await s.initialize();
  for (const [name, args] of calls) await s.call(name, args);
  s.end();
  return s.record();
}

const toolSets: readonly (readonly [string, Options])[] = [
  ["none", {}],
  ["mutations", { capabilities: mutations }],
  ["mutations-removal", { capabilities: [...mutations, ...removal] }],
  ["removal-without-mutations", { capabilities: removal }],
  ["processes", { capabilities: processes }],
  ["connection-status", { capabilities: connection }],
  ["diagnostic-lookup", { capabilities: diagnostics }],
  ["codex-read", { capabilities: codex, launch: selected }],
  ["tasks-catalogue", { capabilities: ["task.handoff.catalogue"] }],
  [
    "tasks-reads-without-result",
    {
      capabilities: named("task.handoff.", "catalogue list status operation"),
    },
  ],
  ["tasks-reads", { capabilities: taskReads }],
  [
    "tasks-create-stop",
    {
      capabilities: [...taskReads, "task.handoff.create", "task.handoff.stop"],
    },
  ],
  ["tasks", { capabilities: [...taskReads, ...taskEffects] }],
  ["all", full()],
];

it.each(toolSets)("lists the tools of %s", async (name, options) => {
  const s = await session(options);
  await s.initialize();
  const out = await s.request("tools/list");
  s.end();
  expect(await s.exited()).toEqual({ code: 0, signal: null });
  await golden(`tools-list/${name}.json`, out.result);
});

it("initializes with each protocol version", async () => {
  await cases(
    "initialize",
    [
      "2025-11-25",
      "2025-06-18",
      "2025-03-26",
      "2024-11-05",
      "2024-10-07",
      "1999-01-01",
    ].map((version) => [
      version,
      async () => {
        const s = await session();
        await s.initialize(version);
        await s.request("ping");
        s.end();
        return s.record();
      },
    ]),
  );
});

const modern = {
  _meta: {
    "io.modelcontextprotocol/protocolVersion": "2026-07-28",
    "io.modelcontextprotocol/clientInfo": { name: "golden", version: "1" },
    "io.modelcontextprotocol/clientCapabilities": {},
  },
};

it("answers messages outside the usual exchange", async () => {
  const catalogue = { name: "computer_workspace_catalogue", arguments: {} };
  await cases("protocol", [
    [
      "out of order and unknown",
      async () => {
        const s = await session();
        await s.request("tools/call", catalogue);
        await s.initialize();
        await s.request("resources/list");
        await s.request("golden/unknown");
        await s.request("tools/call", { name: "golden_unknown" });
        s.line("this is not JSON");
        s.line('{"jsonrpc":"2.0"}');
        await s.request("ping");
        s.end();
        return s.record();
      },
    ],
    [
      "the 2026-07-28 form",
      async () => {
        const s = await session();
        await s.request("server/discover", modern);
        await s.request("tools/call", { ...catalogue, ...modern });
        s.end();
        return s.record();
      },
    ],
  ]);
});

it("answers a good call of every tool", async () => {
  await golden(
    "transcripts/tools-success.json",
    await callAll(await session(full())),
  );
});

it("says why it refuses arguments", async () => {
  const bad: readonly (readonly [string, Fields])[] = [
    ...[...new Set(calls.map(([name]) => name))].map(
      (name) => [name, { golden: 1 }] as const,
    ),
    ["computer_connection_status", { checkId: "x" }],
    ["farol_connector_verify_catalogue", { challenge: "with space" }],
    ["computer_workspace_list", { workspaceId: "", relativePath: "/absolute" }],
    [
      "computer_workspace_list",
      { workspaceId: "w".repeat(121), relativePath: "a/../b" },
    ],
    [
      "computer_workspace_search",
      { workspaceId: "workspace", relativePath: ".", pattern: "a\nb" },
    ],
    [
      "computer_workspace_read",
      { ...file, relativePath: ".", offset: -1, length: 3 },
    ],
    ["computer_workspace_read", { ...file, offset: 1.5, length: 262145 }],
    ["computer_workspace_diagnostic_read", { requestId: "x", ...file }],
    ["computer_workspace_write", { ...writeArgs("!bad"), content: "a\u0000b" }],
    [
      "computer_workspace_write",
      { ...writeArgs("write-1"), expectedSha256: "A" },
    ],
    [
      "computer_workspace_edit",
      {
        ...file,
        operationId: "edit-1",
        expectedSha256: hash,
        edits: [{ oldText: "a", newText: "a" }],
      },
    ],
    [
      "computer_workspace_edit",
      { ...file, operationId: "edit-1", expectedSha256: hash, edits: [] },
    ],
    [
      "computer_workspace_edit",
      {
        ...file,
        operationId: "edit-1",
        expectedSha256: hash,
        edits: [{ oldText: "a".repeat(131073), newText: "b".repeat(131073) }],
      },
    ],
    [
      "computer_shell_start",
      { ...startArgs("command-1"), command: "", stdin: 1 },
    ],
    [
      "computer_shell_start",
      { ...startArgs("command-1"), command: "x".repeat(65537) },
    ],
    ["computer_shell_read", { ...target, stdoutOffset: 4194305 }],
    ["computer_shell_cancel", { ...target, cancelOperationId: "command-1" }],
    ["coding_task_list", { limit: 51, cursor: "c".repeat(129) }],
    ["coding_task_status", { taskId: "t-1" }],
    [
      "coding_task_create",
      {
        operationId: "not-a-uuid",
        projectId: "-",
        expectedRevision: "main",
        message: "m".repeat(8193),
      },
    ],
  ];
  const s = await session(full());
  await s.initialize();
  for (const [name, args] of bad) await s.call(name, args);
  await s.request("tools/call", { name: "computer_workspace_list" });
  s.end();
  const record = await s.record();
  // Nothing refused for its arguments reaches the engine or the log.
  expect(record.log).toEqual([]);
  await golden("transcripts/validation.json", record);
});

const isAdapter = (method: string) =>
  method === "core.handshake" ||
  method.startsWith("computer.member.") ||
  (method.startsWith("operation.log.") && method !== "operation.log.lookup");
/** Every module call gets this answer; the adapter's own stay as they are. */
const every = (out: () => Reply) => (asked: Asked) =>
  isAdapter(asked.method) ? undefined : out();

it("passes on what the engine refuses", async () => {
  const codes: Readonly<Record<string, string>> = {
    "computer.workspace.write": "WORKSPACE_MUTATION_CONFLICT",
    "computer.workspace.edit": "WORKSPACE_EDIT_NO_MATCH",
    "computer.workspace.read": "WORKSPACE_PATH_REFUSED",
    "computer.workspace.search": "WORKSPACE_INVALID_REQUEST",
    "computer.process.start": "AUTHORITY_COMMAND_DENIED",
    "task.handoff.create": "TASK_PROJECT_BUSY",
  };
  await golden(
    "transcripts/engine-refusal.json",
    await callAll(
      await session(
        full((asked) =>
          isAdapter(asked.method)
            ? undefined
            : { code: codes[asked.method] ?? "AUTHORITY_PATH_DENIED" },
        ),
      ),
    ),
  );
});

it("names a Read only workspace in a refused change", async () => {
  const s = await session(
    full((asked) =>
      asked.method === "operation.log.labels" && !asked.body.workspaces
        ? {
            data: {
              workspaces: [{ id: "workspace", label: "Synthetic project" }],
              saved: true,
            },
          }
        : isAdapter(asked.method)
          ? undefined
          : {
              code: "AUTHORITY_CAPABILITY_DENIED",
              refusalReason: "workspace_read_only",
            },
    ),
  );
  await s.initialize();
  await s.call("computer_workspace_write", writeArgs("write-1"));
  await s.call("computer_workspace_remove", {
    ...file,
    operationId: "remove-1",
    expectedSha256: hash,
  });
  s.end();
  await golden("transcripts/read-only.json", await s.record());
});

it("says what an unavailable engine leaves", async () => {
  await golden(
    "transcripts/engine-unavailable.json",
    await callAll(
      await session(
        full(
          every(() => ({
            status: "unavailable",
            code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
          })),
        ),
      ),
    ),
  );
});

// Every code that answers.ts has words for, and one that it has not.
const codes = `COMPUTER_MCP_STOPPING computer_mcp_aborted_before_dispatch
computer_mcp_aborted_after_dispatch WORKSPACE_REQUEST_CANCELLED
WORKSPACE_MUTATION_CANCELLED TASK_REQUEST_CANCELLED PROCESS_CANCELLED
computer_mcp_handler_failed owner_outcome_unknown backpressure
handler_backpressure request_deadline_expired invalid_computer_result
crossed_computer_response owner_output_bound capability_unavailable
connector_method_unsupported invalid_computer_request WORKSPACE_INVALID_REQUEST
PROCESS_INPUT_INVALID TASK_INPUT_INVALID AUTHORITY_EXPIRED
AUTHORITY_OWNER_MISMATCH COMPUTER_APPROVAL_NOT_FOUND AUTHORITY_PATH_DENIED
AUTHORITY_CAPABILITY_DENIED AUTHORITY_COMMAND_DENIED
AUTHORITY_MUTATION_OWNERSHIP_DENIED AUTHORITY_CHANGE_IN_PROGRESS
AUTHORITY_STOP_UNFINISHED COMPUTER_MUTATION_STORE_UNAVAILABLE
COMPUTER_UPDATE_DRAIN_ACTIVE COMPUTER_SUMMARY_PHASE_ACTIVE
COMPUTER_FENCE_UNHELD WORKSPACE_EDIT_NO_MATCH WORKSPACE_EDIT_NOT_UNIQUE
WORKSPACE_EDIT_OVERLAP WORKSPACE_MUTATION_CONFLICT WORKSPACE_METADATA_NOT_KEPT
WORKSPACE_NOT_TEXT WORKSPACE_NOT_FOUND WORKSPACE_NOT_A_FILE
WORKSPACE_FILE_TOO_LARGE WORKSPACE_PATH_REFUSED WORKSPACE_ROOT_CHANGED
WORKSPACE_RACE_DETECTED WORKSPACE_SEARCH_TIMEOUT WORKSPACE_POLICY_TOO_LARGE
WORKSPACE_HELPER_FAILED COMPUTER_INSTRUCTION_BYTE_LIMIT
COMPUTER_WORKSPACE_CATALOGUE_INVALID COMPUTER_MUTATION_IN_PROGRESS
COMPUTER_MUTATION_OPERATION_CONFLICT COMPUTER_MUTATION_OPERATION_NOT_FOUND
PROCESS_NATIVE_REFUSED PROCESS_PREPARATION_UNAVAILABLE PROCESS_UNAVAILABLE
PROCESS_PREPARATION_POLICY_MISMATCH PROCESS_PREPARATION_WORKSPACE_STALE
PROCESS_PREPARATION_SCOPE_REFUSED PROCESS_FILESYSTEM_UNSUPPORTED
PROCESS_INVOCATION_CONFLICT PROCESS_HANDLE_MISMATCH
PROCESS_CONTROL_LIFETIME_MISMATCH PROCESS_ALREADY_EXITED
PROCESS_RESULT_UNAVAILABLE TASK_NOT_FOUND TASK_OPERATION_CONFLICT
TASK_OPERATION_IN_PROGRESS TASK_PROJECT_BUSY TASK_REVISION_CHANGED
TASK_STATE_REFUSED TASK_CAPABILITY_UNAVAILABLE TASK_UNAVAILABLE
selected_codex_read_unavailable COMPUTER_CONNECTION_CHECK_BUSY
COMPUTER_CONNECTION_CHECK_REFUSED CONNECTOR_VERIFICATION_CHALLENGE_MISMATCH
connector_unavailable response_timeout GOLDEN_UNKNOWN_CODE`.split(/\s+/u);

it("has its words for every code and outcome", async () => {
  let reply: Reply = { code: "GOLDEN_UNKNOWN_CODE" };
  const s = await session(full(every(() => reply)));
  await s.initialize();
  const answers: Fields[] = [];
  let made = 0;
  const ask = async (
    tool: string,
    out: Exclude<Reply, "cut" | "hold" | { raw: Buffer }>,
    again?: number,
  ) => {
    reply = out;
    const n = again ?? ++made;
    const task = {
      operationId: uuid(n),
      taskId,
      dispatchId: "dispatch-1",
    };
    const args: Readonly<Record<string, Fields>> = {
      computer_workspace_list: {
        workspaceId: "workspace",
        relativePath: ".",
      },
      computer_workspace_read: file,
      computer_workspace_search: {
        workspaceId: "workspace",
        relativePath: ".",
        pattern: "needle",
      },
      computer_workspace_write: writeArgs(`op-${n}`),
      computer_mutation_read: { ...file, operationId: "op-1" },
      computer_shell_start: { ...startArgs(`op-${n}`), write: true },
      computer_shell_read: target,
      computer_shell_cancel: { ...target, cancelOperationId: `op-${n}` },
      codex_selected_thread_read: {},
      coding_task_operation_read: { operationId: uuid(1) },
      coding_task_message: { ...task, message: "Synthetic." },
      coding_task_stop: task,
      farol_connector_verify_catalogue: { challenge },
      computer_connection_status: {},
    };
    const said = await s.call(tool, args[tool]);
    const value = (said.result as { structuredContent: Fields })
      .structuredContent;
    answers.push({
      tool,
      engine: out as Fields,
      status: value.status,
      code: value.code,
      message: value.message,
    });
  };
  for (const code of codes) {
    await ask("computer_workspace_list", { code });
    await ask("computer_workspace_write", { code });
  }
  const statuses = [
    "refused",
    "unknown",
    "unavailable",
    "unsupported",
  ] as const;
  for (const tool of [
    "computer_workspace_list",
    "computer_workspace_write",
    "computer_mutation_read",
    "computer_shell_start",
    "computer_shell_read",
    "computer_shell_cancel",
    "coding_task_operation_read",
    "coding_task_message",
    "coding_task_stop",
    "farol_connector_verify_catalogue",
    "computer_connection_status",
  ])
    for (const status of statuses)
      for (const code of ["GOLDEN_UNKNOWN_CODE", "connector_unavailable"])
        await ask(tool, { status, code });
  // Where one tool has another next step for the same code.
  for (const [tool, code] of [
    ["computer_mutation_read", "COMPUTER_MUTATION_IN_PROGRESS"],
    ["computer_mutation_read", "COMPUTER_MUTATION_OPERATION_CONFLICT"],
    ["computer_workspace_read", "WORKSPACE_FILE_TOO_LARGE"],
    ["computer_workspace_search", "WORKSPACE_FILE_TOO_LARGE"],
    ["computer_workspace_search", "WORKSPACE_INVALID_REQUEST"],
    ["coding_task_operation_read", "TASK_NOT_FOUND"],
    ["codex_selected_thread_read", "TASK_UNAVAILABLE"],
    ["computer_shell_start", "AUTHORITY_PATH_DENIED"],
  ] as const)
    await ask(tool, { code });
  for (const nativeRefusalReason of [
    "cwd_fence",
    "workspace_root_identity",
    "unclassified",
  ])
    await ask("computer_shell_start", {
      code: "PROCESS_NATIVE_REFUSED",
      nativeRefusalReason,
    });
  // An operation ID this connection sent before and may have had its effect.
  for (const tool of [
    "computer_workspace_write",
    "computer_shell_start",
    "coding_task_message",
  ]) {
    const n = ++made;
    await ask(tool, { status: "unknown", code: "GOLDEN_UNKNOWN_CODE" }, n);
    await ask(tool, { code: "AUTHORITY_PATH_DENIED" }, n);
  }
  s.end();
  await s.exited();
  await golden("failure-words.json", answers);
}, 120_000);

/** Holds what is asked of these methods, for the scenario to answer. */
function holding(...methods: readonly string[]) {
  const held: Asked[] = [];
  return {
    held,
    script: (asked: Asked): Reply | undefined => {
      if (!methods.includes(asked.method)) return undefined;
      held.push(asked);
      return "hold";
    },
  };
}
const good = (s: Session, asked: Asked) => {
  const opened = JSON.parse(fs.readFileSync(s.launch, "utf8")) as {
    opened: { endpoint: { binding: Fields }; execution: Fields };
  };
  asked.reply({
    data: answerData(asked.method, asked.body, asked.operationId, {
      binding: opened.opened.endpoint.binding,
      execution: opened.opened.execution,
    }),
  });
};

it("says that a lost reply leaves the outcome unknown", async () => {
  const lost: readonly (readonly [string, Fields, string])[] = [
    ["computer_workspace_read", file, "computer.workspace.read"],
    [
      "computer_workspace_write",
      writeArgs("write-1"),
      "computer.workspace.write",
    ],
    ["computer_shell_start", startArgs("command-1"), "computer.process.start"],
    [
      "computer_shell_cancel",
      { ...target, cancelOperationId: "cancel-1" },
      "computer.process.cancel",
    ],
    [
      "coding_task_create",
      {
        operationId: uuid(3),
        projectId: "project",
        expectedRevision: revision,
        message: "Synthetic task.",
      },
      "task.handoff.create",
    ],
  ];
  await cases(
    "lost-reply",
    lost.map(([name, args, method]) => [
      name,
      async () => {
        const hold = holding(method);
        const s = await session(full(hold.script));
        await s.initialize();
        const id = s.start(name, args);
        await s.asked(method);
        // The start of the call is in the log before its link is cut.
        await s.logged(1);
        hold.held[0]!.reply("cut");
        await s.answer(id);
        return s.record();
      },
    ]),
  );
});

it("says of a repeated operationId that the first may have run", async () => {
  const replies: Reply[] = [
    { status: "unknown", code: "GOLDEN_UNKNOWN_CODE" },
    { code: "COMPUTER_MUTATION_OPERATION_CONFLICT" },
    { code: "AUTHORITY_PATH_DENIED" },
  ];
  const s = await session(full(every(() => replies.shift()!)));
  await s.initialize();
  for (let n = 0; n < 3; n++)
    await s.call("computer_workspace_write", writeArgs("write-1"));
  s.end();
  await golden("transcripts/resent.json", await s.record());
});

it("handles a cancelled request before and after dispatch", async () => {
  const cancelled = (requestId: number) => ({
    method: "notifications/cancelled",
    params: { requestId, reason: "golden" },
  });
  await cases("cancellation", [
    [
      "before dispatch",
      async () => {
        const s = await session();
        await s.initialize();
        s.together(
          {
            id: 100,
            method: "tools/call",
            params: { name: "computer_workspace_read", arguments: file },
          },
          cancelled(100),
        );
        await s.request("ping");
        s.end();
        return s.record();
      },
    ],
    ...(
      [
        ["computer_workspace_read", file, "computer.workspace.read"],
        [
          "computer_workspace_write",
          writeArgs("write-1"),
          "computer.workspace.write",
        ],
      ] as const
    ).map(
      ([name, args, method]) =>
        [
          `${name} after dispatch`,
          async () => {
            const hold = holding(method);
            const s = await session(full(hold.script));
            await s.initialize();
            const id = s.start(name, args);
            await s.asked(method);
            s.send(cancelled(id));
            await s.request("ping");
            good(s, hold.held[0]!);
            await s.logged(2);
            await s.request("ping");
            s.end();
            return s.record();
          },
        ] as const,
    ),
  ]);
});

it("waits for a running command and pages its output", async () => {
  const waits = async (
    answer: (body: Fields) => Fields,
    offsets: readonly number[] = [0],
  ) => {
    const s = await session(
      full((asked) =>
        asked.method === "computer.process.read"
          ? { data: answer(asked.body) }
          : undefined,
      ),
    );
    await s.initialize();
    for (const stdoutOffset of offsets) {
      const began = performance.now();
      await s.call("computer_shell_read", { ...target, stdoutOffset }, 30_000);
      const spent = performance.now() - began;
      s.note({
        answeredAfter:
          spent >= 8_000
            ? "8 s or more"
            : spent >= 1_000
              ? "1 to 8 s"
              : "< 1 s",
      });
    }
    s.end();
    return s.record();
  };
  const long = Buffer.from("x".repeat(70_000));
  await cases("shell-read", [
    ["silent", () => waits((body) => running(body, Buffer.alloc(0)))],
    [
      "output, then quiet",
      () => waits((body) => running(body, Buffer.from("ready\n"))),
    ],
    ["a full page while running", () => waits((body) => running(body, long))],
    [
      "64 KiB pages of an ended command",
      () => waits((body) => command(body, long), [0, 65536]),
    ],
  ]);
}, 60_000);

it("bounds what it reads and what it is sent", async () => {
  const huge = "x".repeat(11 * 1024 * 1024);
  await cases("oversized", [
    [
      "a request line over 10 MiB, then a good one",
      async () => {
        const s = await session(full());
        await s.initialize();
        s.send({
          id: 100,
          method: "tools/call",
          params: {
            name: "computer_workspace_write",
            arguments: { ...writeArgs("write-1"), content: huge },
          },
        });
        await s.answer(100);
        await s.call("computer_workspace_catalogue");
        s.end();
        return s.record();
      },
    ],
    [
      "a line over 10 MiB without an id",
      async () => {
        const s = await session();
        await s.initialize();
        s.send({ method: "golden/notification", params: { huge } });
        return s.record();
      },
    ],
    [
      "arguments past the request bound of the engine",
      async () => {
        const s = await session(full());
        await s.initialize();
        // Within the schema's UTF-8 bound, six bytes each once escaped.
        const escaped = "\u0001".repeat(262144);
        await s.call("computer_workspace_write", {
          ...writeArgs("write-1"),
          content: escaped,
        });
        await s.call("computer_shell_start", {
          ...startArgs("command-1"),
          stdin: escaped,
        });
        s.end();
        return s.record();
      },
    ],
    [
      "a frame over 1 MiB from the engine",
      async () => {
        const header = Buffer.alloc(4);
        header.writeUInt32BE(1024 * 1024 + 1);
        const hold = holding("computer.workspace.read");
        const s = await session(full(hold.script));
        await s.initialize();
        const id = s.start("computer_workspace_read", file);
        await s.asked("computer.workspace.read");
        await s.logged(1);
        hold.held[0]!.reply({ raw: header });
        await s.answer(id);
        return s.record();
      },
    ],
  ]);
});

it("ends where its membership is refused, revoked or stopped", async () => {
  const at =
    (method: string, out: Reply) =>
    (asked: Asked): Reply | undefined =>
      asked.method === method ? out : undefined;
  const started = async (script: Options["script"]) => {
    const s = await session({ script: script! });
    return s.record();
  };
  const revoked = async (out: Reply, leave?: Reply) => {
    const observing: Asked[] = [];
    const s = await session({
      script: (asked) => {
        if (asked.method === "computer.member.observe") {
          observing.push(asked);
          return "hold";
        }
        return asked.method === "computer.member.leave" ? leave : undefined;
      },
    });
    await s.initialize();
    await s.asked("computer.member.observe");
    observing[0]!.reply(out);
    return s.record();
  };
  let busy = 2;
  await cases("member", [
    [
      "join refused",
      () =>
        started(
          at("computer.member.join", {
            code: "COMPUTER_MCP_MEMBER_REFUSED",
          }),
        ),
    ],
    [
      "join unavailable",
      () =>
        started(
          at("computer.member.join", {
            status: "unavailable",
            code: "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE",
          }),
        ),
    ],
    [
      "revoked",
      () =>
        revoked(
          { code: "COMPUTER_MCP_MEMBER_REVOKED" },
          { code: "COMPUTER_MCP_MEMBER_REVOKED" },
        ),
    ],
    ["stop", () => revoked({ data: { stopping: true } })],
    ["observe answers nonsense", () => revoked({ data: {} })],
    [
      "leave busy twice",
      async () => {
        const s = await session({
          script: (asked) =>
            asked.method === "computer.member.leave" && busy-- > 0
              ? { code: "COMPUTER_MCP_MEMBER_BUSY" }
              : undefined,
        });
        await s.initialize();
        s.end();
        return s.record();
      },
    ],
    [
      "leave refused",
      async () => {
        const s = await session({
          script: at("computer.member.leave", { code: "GOLDEN_UNKNOWN_CODE" }),
        });
        await s.initialize();
        s.end();
        return s.record();
      },
    ],
  ]);
});

it("drains the calls under way when it shuts down", async () => {
  const inFlight = async (
    close: (s: Session) => void,
    after: (s: Session, held: readonly Asked[], ids: number[]) => unknown,
  ) => {
    const hold = holding("computer.workspace.read", "computer.workspace.write");
    const s = await session(full(hold.script));
    await s.initialize();
    const read = s.start("computer_workspace_read", file);
    await s.asked("computer.workspace.read");
    const write = s.start("computer_workspace_write", writeArgs("write-1"));
    await s.asked("computer.workspace.write");
    await s.logged(2);
    close(s);
    await after(s, hold.held, [read, write]);
    return s.record();
  };
  const end = (s: Session) => s.end();
  const answerAll = (s: Session, held: readonly Asked[]) => {
    for (const asked of held) good(s, asked);
  };
  const late = async (s: Session, held: readonly Asked[], ids: number[]) => {
    for (const id of ids) await s.answer(id);
    answerAll(s, held);
  };
  const idle = async (close: (s: Session) => void) => {
    const s = await session();
    await s.initialize();
    await s.asked("computer.member.observe");
    close(s);
    return s.record();
  };
  await cases("shutdown", [
    ["idle, end of stdin", () => idle(end)],
    ["idle, SIGTERM", () => idle((s) => s.signal("SIGTERM"))],
    ["idle, SIGINT", () => idle((s) => s.signal("SIGINT"))],
    ["idle, engine Stop", () => idle((s) => s.stop())],
    ["calls answered within the grace", () => inFlight(end, answerAll)],
    ["calls answered after the grace", () => inFlight(end, late)],
    ["calls never answered", () => inFlight(end, () => {})],
    [
      "calls never answered, SIGTERM",
      () =>
        inFlight(
          (s) => s.signal("SIGTERM"),
          () => {},
        ),
    ],
    [
      "a Stop the engine settles",
      () =>
        inFlight(
          (s) => s.stop(),
          (_s, held) => {
            for (const asked of held)
              asked.reply({ code: "COMPUTER_MCP_STOPPING" });
          },
        ),
    ],
    ["a Stop, calls answered after it", () => inFlight((s) => s.stop(), late)],
  ]);
}, 90_000);

it("does not start on a launch it cannot use", async () => {
  const rewrite = (change: (value: Fields) => unknown) => (launch: string) => {
    const value = JSON.parse(fs.readFileSync(launch, "utf8")) as Fields;
    fs.writeFileSync(launch, JSON.stringify(change(value) ?? value));
  };
  const text = (content: string) => (launch: string) =>
    fs.writeFileSync(launch, content);
  const mode = (bits: number) => (launch: string) => fs.chmodSync(launch, bits);
  const endpoint = (value: Fields) =>
    (value.opened as { endpoint: Fields }).endpoint;
  const given =
    (change: (launch: string) => void, to = (launch: string) => launch) =>
    (launch: string) => {
      change(launch);
      return ["--launch-contract", to(launch)];
    };
  const beside = (name: string) => (launch: string) =>
    path.join(path.dirname(launch), name);
  const broken: readonly (readonly [string, Options["args"]])[] = [
    ["no arguments", () => []],
    ["no file named", () => ["--launch-contract"]],
    ["another flag", (launch) => ["--launch", launch]],
    ["one argument too many", (launch) => ["--launch-contract", launch, "x"]],
    ["a relative path", () => ["--launch-contract", "computer-go-launch.json"]],
    ["missing file", given((launch) => fs.rmSync(launch))],
    ["file readable by others", given(mode(0o644))],
    ["file read only", given(mode(0o400))],
    [
      "folder readable by others",
      given((launch) => fs.chmodSync(path.dirname(launch), 0o755)),
    ],
    [
      "another file name",
      given(
        (launch) => fs.renameSync(launch, beside("launch.json")(launch)),
        beside("launch.json"),
      ),
    ],
    [
      "a symbolic link",
      given((launch) => {
        fs.renameSync(launch, beside("real.json")(launch));
        fs.symlinkSync(beside("real.json")(launch), launch);
      }),
    ],
    [
      "a second hard link",
      given((launch) => fs.linkSync(launch, beside("second.json")(launch))),
    ],
    ["empty", given(text(""))],
    ["over 16 KiB", given(text(" ".repeat(16385)))],
    ["not JSON", given(text("{"))],
    ["not an object", given(text("[]"))],
    ["a key twice", given(text('{"schema":"a","schema":"a"}'))],
    ["one key more", given(rewrite((value) => ({ ...value, golden: true })))],
    [
      "another schema",
      given(rewrite((value) => ({ ...value, schema: "farol-go-connector/2" }))),
    ],
    [
      "a bad challenge digest",
      given(rewrite((value) => ({ ...value, challengeSha256: "C" }))),
    ],
    [
      "a relative lifecycle root",
      given(rewrite((value) => ({ ...value, lifecycleRoot: "lifecycle" }))),
    ],
    [
      "a socket elsewhere",
      given(
        rewrite((value) => {
          endpoint(value).socketPath = "/nowhere/computer.sock";
        }),
      ),
    ],
    [
      "another socket name",
      given(
        rewrite((value) => {
          const socket = String(endpoint(value).socketPath);
          endpoint(value).socketPath = socket.replace(
            /computer(?=\.sock$)/u,
            "x",
          );
        }),
      ),
    ],
    [
      "a bad token",
      given(
        rewrite((value) => {
          endpoint(value).token = "short";
        }),
      ),
    ],
  ];
  const start = async (options: Options) => {
    const s = await session(options);
    return s.record();
  };
  await cases(
    "launch-refused",
    broken.map(([name, args]) => [name, () => start({ args: args! })]),
  );
});

it("does not serve an engine it cannot join", async () => {
  const start = async (options: Options) => {
    const s = await session(options);
    return s.record();
  };
  const identity = (change: Fields) => (asked: Asked) =>
    asked.method === "core.handshake"
      ? {
          data: {
            protocolMajor: 2,
            protocolMinor: 0,
            maxFrameBytes: 1048576,
            buildId: "build",
            profileId: "profile",
            backendGeneration: "backend",
            capabilities: [],
            ...change,
          },
        }
      : undefined;
  const offering =
    (...capabilities: string[]) =>
    () =>
      start({ capabilities });
  await cases("startup-refused", [
    ["no engine listens", () => start({ offline: true })],
    ["the hello is refused", () => start({ refuseHello: true })],
    [
      "another binding answers",
      () =>
        start({
          launch: (value) => {
            const opened = value.opened as { endpoint: { binding: Fields } };
            opened.endpoint.binding = {
              ...opened.endpoint.binding,
              runtimeId: "other",
            };
          },
        }),
    ],
    [
      "another build answers",
      () => start({ script: identity({ buildId: "other" }) }),
    ],
    [
      "another protocol answers",
      () => start({ script: identity({ protocolMajor: 3 }) }),
    ],
    ["part of the mutations", offering("computer.workspace.write")],
    ["part of the commands", offering("computer.process.start")],
    ["a task effect without the reads", offering("task.handoff.create")],
    [
      "a task method twice",
      offering("task.handoff.catalogue", "task.handoff.catalogue"),
    ],
    ["a Codex read not selected", offering(...codex)],
    ["a selection without the method", () => start({ launch: selected })],
  ]);
});

it("keeps what the engine and the model are told apart from receipts", async () => {
  // The same effect answered by receipts that are not a plain success.
  const states = [
    receipt({ state: "outcome_unknown", code: "" }),
    receipt({ state: "refused", code: "TASK_STATE_REFUSED" }),
    receipt({ result: "Synthetic worker text." }),
  ];
  const s = await session(
    full((asked) =>
      asked.method === "task.handoff.message"
        ? { data: { taskId, accepted: true, receipt: states.shift() } }
        : undefined,
    ),
  );
  await s.initialize();
  for (let n = 1; n <= 3; n++)
    await s.call("coding_task_message", {
      operationId: uuid(n),
      taskId,
      dispatchId: "dispatch-1",
      message: "Synthetic correction.",
    });
  s.end();
  await golden("transcripts/task-receipts.json", await s.record());
});

// Runs last: a file that no scenario writes is left over.
it("holds no golden file that nothing compares", () => {
  const found = fs
    .readdirSync(directory, { recursive: true, encoding: "utf8" })
    .filter((name) => name.endsWith(".json"))
    .sort();
  expect(found).toEqual([...written].sort());
});
