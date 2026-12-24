import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  inspectCodexHandoffHostContract,
  inspectCodexFollowupHostContract,
  inspectCodexInterruptHostContract,
  inspectCodexMessageHostContract,
  inspectCodexTaskTitleHostContract,
  inspectCodexProjectTasksHostContract,
} from "../../apps/desktop/provider/contract";

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

const fields = (...names: string[]): Record<string, unknown> =>
  Object.fromEntries(names.map((name) => [name, {}]));
const typed = (type: string) => ({ type });
const optional = (type: string) => ({ type: [type, "null"] });
const ref = (name: string) => ({ $ref: `#/definitions/${name}` });
const nullableRef = (name: string) => ({ anyOf: [ref(name), typed("null")] });
const list = (name: string) => ({ type: "array", items: ref(name) });
const thread = () => ({
  required: ["id", "projectId", "cwd"],
  properties: {
    id: typed("string"),
    projectId: optional("string"),
    cwd: { allOf: [ref("AbsolutePathBuf")] },
    model: optional("string"),
    name: optional("string"),
    parentThreadId: optional("string"),
  },
});

async function changeSchema(
  root: string,
  name: string,
  change: (schema: Record<string, any>) => void,
): Promise<void> {
  const file = path.join(root, name);
  const schema = JSON.parse(await fs.readFile(file, "utf8")) as Record<
    string,
    any
  >;
  change(schema);
  await fs.writeFile(file, `${JSON.stringify(schema)}\n`);
}

async function schemaRoot(
  overrides: Partial<Record<string, unknown>> = {},
): Promise<string> {
  const root = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-handoff-host-schema-"),
  );
  roots.push(root);
  await fs.mkdir(path.join(root, "v2"));
  const files: Record<string, unknown> = {
    "v2/ThreadStartParams.json": {
      properties: {
        projectId: optional("string"),
        cwd: optional("string"),
        ephemeral: optional("boolean"),
        model: optional("string"),
        allowProviderModelFallback: typed("boolean"),
        sandbox: nullableRef("SandboxMode"),
        approvalPolicy: nullableRef("AskForApproval"),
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
      oneOf: [
        "thread/compact/start",
        "project/list",
        "thread/start",
        "thread/read",
        "thread/turns/list",
        "thread/items/list",
        "turn/start",
        "turn/steer",
        "thread/name/set",
        "thread/list",
      ].map((method) => ({
        type: "object",
        required: ["id", "method", "params"],
        properties: {
          method: { type: "string", enum: [method] },
          params: ref(
            {
              "project/list": "ProjectListParams",
              "thread/start": "ThreadStartParams",
              "thread/read": "ThreadReadParams",
              "thread/turns/list": "ThreadTurnsListParams",
              "thread/items/list": "ThreadItemsListParams",
              "turn/start": "TurnStartParams",
              "turn/steer": "TurnSteerParams",
              "thread/name/set": "ThreadSetNameParams",
              "thread/list": "ThreadListParams",
            }[method] ?? "ThreadCompactStartParams",
          ),
        },
      })),
    },
    "v2/ThreadListParams.json": {
      properties: {
        ...fields("parentThreadId", "ancestorThreadId"),
        projectId: optional("string"),
        cwd: nullableRef("ThreadListCwdFilter"),
        useStateDbOnly: typed("boolean"),
        archived: optional("boolean"),
        cursor: optional("string"),
        limit: optional("integer"),
        sortKey: nullableRef("ThreadSortKey"),
        sortDirection: nullableRef("SortDirection"),
      },
    },
    "v2/ThreadListResponse.json": {
      required: ["data"],
      properties: { data: list("Thread"), nextCursor: optional("string") },
      definitions: {
        Thread: {
          ...thread(),
          required: ["id", "projectId", "cwd", "updatedAt"],
          properties: { ...thread().properties, updatedAt: typed("integer") },
        },
      },
    },
    "v2/ProjectListResponse.json": {
      required: ["data"],
      properties: { data: list("Project"), nextCursor: optional("string") },
      definitions: {
        Project: {
          required: ["id", "roots"],
          properties: { id: typed("string"), roots: list("ProjectRoot") },
        },
        ProjectRoot: {
          required: ["path"],
          properties: { path: ref("AbsolutePathBuf") },
        },
      },
    },
    "v2/ProjectListParams.json": {
      properties: { cursor: optional("string"), limit: optional("integer") },
    },
    "v2/ThreadStartResponse.json": {
      required: ["thread", "cwd", "model", "sandbox", "approvalPolicy"],
      properties: {
        thread: ref("Thread"),
        cwd: ref("AbsolutePathBuf"),
        model: typed("string"),
        sandbox: { allOf: [ref("SandboxPolicy")] },
        approvalPolicy: ref("AskForApproval"),
      },
      definitions: { Thread: thread() },
    },
    "v2/TurnStartParams.json": {
      required: ["threadId", "input"],
      properties: {
        threadId: typed("string"),
        input: list("UserInput"),
        cwd: optional("string"),
        model: optional("string"),
        effort: nullableRef("ReasoningEffort"),
        sandboxPolicy: nullableRef("SandboxPolicy"),
        approvalPolicy: nullableRef("AskForApproval"),
      },
    },
    "v2/TurnStartResponse.json": {
      required: ["turn"],
      properties: { turn: ref("Turn") },
      definitions: {
        Turn: { required: ["id"], properties: { id: typed("string") } },
      },
    },
    "v2/ThreadSetNameParams.json": {
      required: ["threadId", "name"],
      properties: { threadId: typed("string"), name: typed("string") },
    },
    "v2/ThreadSetNameResponse.json": {},
    "v2/TurnSteerParams.json": {
      required: ["threadId", "expectedTurnId", "input"],
      properties: {
        threadId: typed("string"),
        expectedTurnId: typed("string"),
        input: list("UserInput"),
        clientUserMessageId: optional("string"),
      },
    },
    "v2/TurnSteerResponse.json": {
      required: ["turnId"],
      properties: { turnId: typed("string") },
    },
    "v2/ThreadReadParams.json": {
      required: ["threadId"],
      properties: { threadId: typed("string"), includeTurns: typed("boolean") },
    },
    "v2/ThreadReadResponse.json": {
      required: ["thread"],
      properties: { thread: ref("Thread") },
      definitions: {
        Thread: thread(),
        ThreadItem: {
          oneOf: [{ properties: { type: { enum: ["collabAgentToolCall"] } } }],
        },
      },
    },
    "v2/ThreadTurnsListParams.json": {
      required: ["threadId"],
      properties: {
        threadId: typed("string"),
        cursor: optional("string"),
        limit: optional("integer"),
        itemsView: nullableRef("TurnItemsView"),
      },
    },
    "v2/ThreadTurnsListResponse.json": {
      required: ["data"],
      properties: { data: list("Turn"), nextCursor: optional("string") },
      definitions: {
        TurnStatus: {
          type: "string",
          enum: ["completed", "interrupted", "failed", "inProgress"],
        },
        Turn: {
          required: ["id", "status"],
          properties: { id: typed("string"), status: ref("TurnStatus") },
        },
      },
    },
    "v2/ThreadItemsListParams.json": {
      required: ["threadId"],
      properties: {
        threadId: typed("string"),
        turnId: optional("string"),
        cursor: optional("string"),
        limit: optional("integer"),
      },
    },
    "v2/ThreadItemsListResponse.json": {
      required: ["data"],
      properties: {
        data: list("ThreadItemEntry"),
        nextCursor: optional("string"),
      },
      definitions: {
        ThreadItemEntry: {
          required: ["item", "turnId"],
          properties: { item: ref("ThreadItem"), turnId: typed("string") },
        },
        ThreadItem: {
          oneOf: [
            {
              required: ["id", "text", "type"],
              properties: {
                id: typed("string"),
                text: typed("string"),
                type: { type: "string", enum: ["agentMessage"] },
                phase: nullableRef("MessagePhase"),
              },
            },
          ],
        },
        MessagePhase: {
          oneOf: [{ type: "string", enum: ["commentary", "final_answer"] }],
        },
      },
    },
    ...overrides,
  };
  for (const [name, value] of Object.entries(files)) {
    if (!name.startsWith("v2/")) continue;
    const schema = value as Record<string, any>;
    schema.type ??= "object";
    for (const definition of [
      "Project",
      "ProjectRoot",
      "Thread",
      "Turn",
      "ThreadItemEntry",
    ]) {
      if (schema.definitions?.[definition]) {
        schema.definitions[definition].type ??= "object";
      }
    }
  }
  const sharedDefinitions = {
    ThreadListCwdFilter: {
      anyOf: [typed("string"), { type: "array", items: typed("string") }],
    },
    ThreadSortKey: { type: "string", enum: ["updated_at", "created_at"] },
    SortDirection: { type: "string", enum: ["asc", "desc"] },
    SandboxMode: { type: "string", enum: ["read-only", "workspace-write"] },
    AskForApproval: {
      oneOf: [{ type: "string", enum: ["untrusted", "on-request"] }],
    },
    DynamicToolSpec: { type: "object" },
    UserInput: {
      oneOf: [
        {
          type: "object",
          required: ["type", "text"],
          properties: {
            type: { type: "string", enum: ["text"] },
            text: typed("string"),
          },
        },
      ],
    },
    ReasoningEffort: typed("string"),
    SandboxPolicy: {
      oneOf: [
        {
          type: "object",
          required: ["type"],
          properties: {
            type: { type: "string", enum: ["readOnly"] },
            networkAccess: typed("boolean"),
          },
        },
        {
          type: "object",
          required: ["type"],
          properties: {
            type: { type: "string", enum: ["workspaceWrite"] },
            networkAccess: typed("boolean"),
            writableRoots: list("AbsolutePathBuf"),
          },
        },
      ],
    },
    AbsolutePathBuf: typed("string"),
    TurnItemsView: { oneOf: [{ type: "string", enum: ["notLoaded"] }] },
  };
  const threadStart = files["v2/ThreadStartParams.json"] as Record<string, any>;
  threadStart.definitions = {
    SandboxMode: sharedDefinitions.SandboxMode,
    AskForApproval: sharedDefinitions.AskForApproval,
    DynamicToolSpec: sharedDefinitions.DynamicToolSpec,
  };
  const turnStart = files["v2/TurnStartParams.json"] as Record<string, any>;
  turnStart.definitions = {
    UserInput: sharedDefinitions.UserInput,
    ReasoningEffort: sharedDefinitions.ReasoningEffort,
    SandboxPolicy: sharedDefinitions.SandboxPolicy,
    AbsolutePathBuf: sharedDefinitions.AbsolutePathBuf,
    AskForApproval: sharedDefinitions.AskForApproval,
  };
  const turnSteer = files["v2/TurnSteerParams.json"] as Record<string, any>;
  turnSteer.definitions = { UserInput: sharedDefinitions.UserInput };
  const turnsList = files["v2/ThreadTurnsListParams.json"] as Record<
    string,
    any
  >;
  turnsList.definitions = { TurnItemsView: sharedDefinitions.TurnItemsView };
  const threadList = files["v2/ThreadListParams.json"] as Record<string, any>;
  threadList.definitions = {
    ThreadListCwdFilter: sharedDefinitions.ThreadListCwdFilter,
    ThreadSortKey: sharedDefinitions.ThreadSortKey,
    SortDirection: sharedDefinitions.SortDirection,
  };
  const client = files["ClientRequest.json"] as Record<string, any>;
  client.definitions = Object.fromEntries(
    [
      "ProjectListParams",
      "ThreadStartParams",
      "ThreadReadParams",
      "ThreadTurnsListParams",
      "ThreadItemsListParams",
      "TurnStartParams",
      "TurnSteerParams",
      "ThreadSetNameParams",
      "ThreadListParams",
    ].map((name) => {
      const { definitions: _definitions, ...shape } = files[
        `v2/${name}.json`
      ] as Record<string, unknown>;
      return [name, shape];
    }),
  );
  Object.assign(client.definitions, sharedDefinitions);
  for (const name of [
    "ProjectListResponse",
    "ThreadStartResponse",
    "ThreadReadResponse",
    "ThreadListResponse",
  ]) {
    const response = files[`v2/${name}.json`] as Record<string, any>;
    response.definitions.AbsolutePathBuf = sharedDefinitions.AbsolutePathBuf;
    if (name === "ThreadStartResponse") {
      response.definitions.SandboxPolicy = sharedDefinitions.SandboxPolicy;
    }
  }
  await Promise.all(
    Object.entries(files).map(([relativePath, value]) =>
      fs.writeFile(
        path.join(root, relativePath),
        `${JSON.stringify(value)}\n`,
        {
          mode: 0o600,
        },
      ),
    ),
  );
  return root;
}

describe("installed Codex saved-project handoff schema", () => {
  it("checks optional database-only project task metadata without qualifying the serving host", async () => {
    const root = await schemaRoot();
    expect(
      await inspectCodexProjectTasksHostContract(root, "codex-cli 0.153.4"),
    ).toMatchObject({ projectTaskMetadata: true });
  });
  it.each(["state-db-only", "cwd", "updated-at", "method"])(
    "refuses unqualified project task metadata shape: %s",
    async (mode) => {
      const root = await schemaRoot();
      if (mode === "state-db-only")
        await changeSchema(root, "v2/ThreadListParams.json", (schema) => {
          delete schema.properties.useStateDbOnly;
        });
      if (mode === "cwd")
        await changeSchema(root, "v2/ThreadListParams.json", (schema) => {
          schema.definitions.ThreadListCwdFilter = {
            type: "array",
            items: typed("string"),
          };
        });
      if (mode === "updated-at")
        await changeSchema(root, "v2/ThreadListResponse.json", (schema) => {
          schema.definitions.Thread.properties.updatedAt = typed("string");
        });
      if (mode === "method")
        await changeSchema(root, "ClientRequest.json", (schema) => {
          schema.oneOf = schema.oneOf.filter(
            (entry: any) => entry.properties.method.enum[0] !== "thread/list",
          );
        });
      await expect(
        inspectCodexProjectTasksHostContract(root, "codex-cli 0.153.4"),
      ).rejects.toThrow("CODEX_HOST_PROJECT_TASKS_UNAVAILABLE");
    },
  );
  it("checks the optional title setter without making it mandatory for ordinary tasks", async () => {
    const root = await schemaRoot();
    expect(
      await inspectCodexTaskTitleHostContract(root, "codex-cli 0.153.4"),
    ).toMatchObject({
      titleUpdate: true,
      schemaSha256: expect.stringMatching(/^[a-f0-9]{64}$/u),
    });
    await changeSchema(root, "v2/ThreadSetNameParams.json", (schema) => {
      schema.properties.name = typed("integer");
    });
    await expect(
      inspectCodexTaskTitleHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_TITLE_UNAVAILABLE");
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).resolves.toMatchObject({ projectBoundCreateStatus: true });
  });
  it.each(["method", "required", "response", "definition"])(
    "refuses unverified optional title contract: %s",
    async (mode) => {
      const root = await schemaRoot();
      if (mode === "method")
        await changeSchema(root, "ClientRequest.json", (schema) => {
          schema.oneOf = schema.oneOf.filter(
            (entry: any) =>
              entry.properties.method.enum[0] !== "thread/name/set",
          );
        });
      if (mode === "required") {
        await changeSchema(root, "v2/ThreadSetNameParams.json", (schema) => {
          schema.required = ["threadId"];
        });
        await changeSchema(root, "ClientRequest.json", (schema) => {
          schema.definitions.ThreadSetNameParams.required = ["threadId"];
        });
      }
      if (mode === "response")
        await changeSchema(root, "v2/ThreadSetNameResponse.json", (schema) => {
          schema.type = "string";
        });
      if (mode === "definition")
        await changeSchema(root, "ClientRequest.json", (schema) => {
          schema.definitions.ThreadSetNameParams.properties.name =
            typed("integer");
        });
      await expect(
        inspectCodexTaskTitleHostContract(root, "codex-cli 0.153.4"),
      ).rejects.toThrow("CODEX_HOST_TITLE_UNAVAILABLE");
    },
  );
  it.each(["missing", "wrong-type"])(
    "requires the supported nullable Thread.name readback field: %s",
    async (mode) => {
      const root = await schemaRoot();
      await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
        if (mode === "missing")
          delete schema.definitions.Thread.properties.name;
        else schema.definitions.Thread.properties.name = typed("integer");
        schema.definitions.Thread.properties.title = optional("string");
      });
      await expect(
        inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
      ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    },
  );
  it.skipIf(
    !process.env.FAROL_CODEX_SCHEMA_ROOT ||
      !process.env.FAROL_CODEX_SCHEMA_VERSION,
  )(
    "accepts a selected real generated schema without starting the host",
    async () => {
      const root = process.env.FAROL_CODEX_SCHEMA_ROOT;
      const version = process.env.FAROL_CODEX_SCHEMA_VERSION;
      if (!root || !version) throw new Error("SCHEMA_ROOT_REQUIRED");
      await expect(
        inspectCodexHandoffHostContract(root, version),
      ).resolves.toMatchObject({ projectBoundCreateStatus: true });
      await expect(
        inspectCodexTaskTitleHostContract(root, version),
      ).resolves.toMatchObject({ titleUpdate: true });
      await expect(
        inspectCodexProjectTasksHostContract(root, version),
      ).resolves.toMatchObject({ projectTaskMetadata: true });
    },
  );
  it("recognizes the exact project-bound create and metadata-only status methods", async () => {
    const root = await schemaRoot();
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).resolves.toMatchObject({
      version: "0.153.4",
      protocol: "codex-app-server/v2",
      projectBoundCreateStatus: true,
      schemaSha256: expect.stringMatching(/^[a-f0-9]{64}$/u),
    });
  });

  // Offline generated-schema shapes only; no serving host or model call.
  async function linkedItemsCursor(
    root: string,
    mutate?: (schema: Record<string, any>) => void,
  ): Promise<void> {
    await changeSchema(root, "v2/ThreadItemsListParams.json", (schema) => {
      schema.properties.cursor = nullableRef("ThreadItemsListCursor");
      schema.definitions = {
        ThreadItemsListCursor: {
          anyOf: [typed("string"), ref("ThreadItemsListAnchor")],
          description: "Starting position for an item-history page.",
        },
        ThreadItemsListAnchor: {
          oneOf: [
            {
              type: "object",
              required: ["type", "itemId"],
              properties: {
                type: { type: "string", enum: ["item"] },
                itemId: typed("string"),
              },
            },
          ],
        },
      };
      mutate?.(schema);
    });
    const { definitions, ...params } = JSON.parse(
      await fs.readFile(
        path.join(root, "v2/ThreadItemsListParams.json"),
        "utf8",
      ),
    ) as Record<string, any>;
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.ThreadItemsListParams = params;
      Object.assign(schema.definitions, definitions);
    });
  }

  it("accepts the generated string-or-anchor request cursor while retaining string response cursors", async () => {
    const root = await schemaRoot();
    await linkedItemsCursor(root);
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.159.2"),
    ).resolves.toMatchObject({ projectBoundCreateStatus: true });
    await expect(
      inspectCodexProjectTasksHostContract(root, "codex-cli 0.159.2"),
    ).resolves.toMatchObject({ projectTaskMetadata: true });
  });

  it.each([
    [
      "anchor-only",
      (schema: Record<string, any>) => {
        schema.definitions.ThreadItemsListCursor.anyOf = [
          ref("ThreadItemsListAnchor"),
        ];
      },
    ],
    [
      "integer instead of string",
      (schema: Record<string, any>) => {
        schema.definitions.ThreadItemsListCursor.anyOf[0] = typed("integer");
      },
    ],
    [
      "missing null",
      (schema: Record<string, any>) => {
        schema.properties.cursor.anyOf = [ref("ThreadItemsListCursor")];
      },
    ],
    [
      "missing cursor definition",
      (schema: Record<string, any>) => {
        delete schema.definitions.ThreadItemsListCursor;
      },
    ],
    [
      "unsupported reference",
      (schema: Record<string, any>) => {
        schema.properties.cursor = nullableRef("ThreadItemsListAnchor");
      },
    ],
    [
      "restricted string",
      (schema: Record<string, any>) => {
        schema.definitions.ThreadItemsListCursor.anyOf[0] = {
          type: "string",
          enum: ["one-cursor"],
        };
      },
    ],
    [
      "outer cursor constraint",
      (schema: Record<string, any>) => {
        schema.properties.cursor.not = typed("string");
      },
    ],
    [
      "definition constraint",
      (schema: Record<string, any>) => {
        schema.definitions.ThreadItemsListCursor.not = typed("string");
      },
    ],
  ] as const)(
    "refuses unusable generated item cursors: %s",
    async (_name, mutate) => {
      const root = await schemaRoot();
      await linkedItemsCursor(root, mutate);
      await expect(
        inspectCodexHandoffHostContract(root, "codex-cli 0.159.2"),
      ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
      await expect(
        inspectCodexProjectTasksHostContract(root, "codex-cli 0.159.2"),
      ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    },
  );

  it("refuses divergent embedded item cursor definitions", async () => {
    const root = await schemaRoot();
    await linkedItemsCursor(root);
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.ThreadItemsListCursor.anyOf[0] = typed("integer");
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.159.2"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("retains the strict string-or-null item response cursor contract", async () => {
    const root = await schemaRoot();
    await linkedItemsCursor(root);
    await changeSchema(root, "v2/ThreadItemsListResponse.json", (schema) => {
      schema.properties.nextCursor = nullableRef("ThreadItemsListCursor");
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.159.2"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("binds the ClientRequest capability check to its hashed bytes", async () => {
    const root = await schemaRoot();
    const before = await inspectCodexHandoffHostContract(
      root,
      "codex-cli 0.153.4",
    );
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.description = "same methods, different source bytes";
    });
    const after = await inspectCodexHandoffHostContract(
      root,
      "codex-cli 0.153.4",
    );
    expect(after.schemaSha256).not.toBe(before.schemaSha256);
  });

  it("refuses active messaging when the selected host lacks exact turn/steer", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.oneOf = schema.oneOf.filter(
        (entry: { properties?: { method?: { enum?: string[] } } }) =>
          !entry.properties?.method?.enum?.includes("turn/steer"),
      );
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses result APIs without a typed final answer phase", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadItemsListResponse.json", (schema) => {
      schema.definitions.MessagePhase.oneOf[0].enum = ["commentary"];
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  // Names what the rows of thread/turns/list refer to, as a newer Codex does,
  // and leaves no definition called Turn behind.
  const renamedRows = async (
    change: (row: Record<string, any>) => void = () => undefined,
  ) => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadTurnsListResponse.json", (schema) => {
      const row = schema.definitions.Turn;
      delete schema.definitions.Turn;
      schema.definitions.ThreadTurnsListTurn = row;
      schema.properties.data.items = ref("ThreadTurnsListTurn");
      change(row);
    });
    return root;
  };

  it("proves the turn rows by the definition they name", async () => {
    await expect(
      inspectCodexHandoffHostContract(
        await renamedRows((row) => {
          row.properties.metadata = { anyOf: [ref("Page"), typed("null")] };
        }),
        "codex-cli 0.177.4",
      ),
    ).resolves.toMatchObject({ projectBoundCreateStatus: true });
  });

  it.each<[string, (row: Record<string, any>) => void]>([
    ["no id", (row) => delete row.properties.id],
    ["an id that is no string", (row) => (row.properties.id = typed("number"))],
    ["no status", (row) => delete row.properties.status],
    ["a status of another kind", (row) => (row.properties.status = ref("X"))],
    ["an optional id", (row) => (row.required = ["status"])],
    ["an optional status", (row) => (row.required = ["id"])],
    ["no object type", (row) => delete row.type],
  ])("refuses renamed turn rows with %s", async (_name, change) => {
    await expect(
      inspectCodexHandoffHostContract(
        await renamedRows(change),
        "codex-cli 0.177.4",
      ),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  // A sound definition called Turn says nothing about rows that name another.
  it.each([
    ["a definition that is not there", ref("Missing")],
    ["a definition that lacks the fields", ref("Empty")],
    ["no definition", { type: "object" }],
    ["a reference out of the schema", { $ref: "Turn.json" }],
  ])("refuses turn rows that name %s", async (_name, items) => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadTurnsListResponse.json", (schema) => {
      schema.definitions.Empty = { type: "object", properties: {} };
      schema.properties.data.items = items;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.177.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a host without project-bound thread creation", async () => {
    const root = await schemaRoot({
      "v2/ThreadStartParams.json": {
        properties: {
          dynamicTools: { items: { $ref: "#/definitions/DynamicToolSpec" } },
          ...fields(
            "cwd",
            "ephemeral",
            "model",
            "allowProviderModelFallback",
            "sandbox",
            "approvalPolicy",
          ),
        },
      },
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a host without project discovery", async () => {
    const root = await schemaRoot({
      "ClientRequest.json": {
        oneOf: [
          "thread/compact/start",
          "thread/start",
          "thread/read",
          "thread/turns/list",
          "turn/start",
        ].map((method) => ({ properties: { method: { enum: [method] } } })),
      },
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a host without exact turn status metadata", async () => {
    const root = await schemaRoot({
      "v2/ThreadTurnsListResponse.json": {
        properties: fields("data", "nextCursor"),
        definitions: { Turn: { properties: fields("id") } },
      },
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a host that cannot request metadata-only thread reads", async () => {
    const root = await schemaRoot({
      "v2/ThreadReadParams.json": { properties: fields("threadId") },
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses symlinked schema evidence", async () => {
    const root = await schemaRoot();
    const file = path.join(root, "v2/ProjectListResponse.json");
    const source = path.join(root, "source.json");
    await fs.writeFile(source, "{}\n", { mode: 0o600 });
    await fs.rm(file);
    await fs.symlink(source, file);
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_SCHEMA_UNSAFE");
  });

  it("refuses a wrong project binding type", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadStartParams.json", (schema) => {
      schema.properties.projectId = false;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a method with mismatched parameter schema", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      const method = schema.oneOf.find((entry: any) =>
        entry.properties.method.enum.includes("thread/start"),
      );
      method.properties.params = ref("TurnStartParams");
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a method whose parameters are optional in the host schema", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      const method = schema.oneOf.find((entry: any) =>
        entry.properties.method.enum.includes("thread/start"),
      );
      method.required = ["id", "method"];
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a missing or mismatched embedded parameter definition", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      delete schema.definitions.ThreadStartParams;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.ThreadStartParams = {
        type: "object",
        properties: { projectId: false },
      };
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses missing or incompatible nested parameter definitions", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      delete schema.definitions.SandboxMode;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.SandboxMode = false;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.SandboxMode = {
        type: "string",
        enum: ["read-only", "workspace-write"],
      };
      delete schema.definitions.UserInput;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses an unusable turn status definition", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadTurnsListResponse.json", (schema) => {
      schema.definitions.TurnStatus = false;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses matching but unusable sandbox policy definitions", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "ClientRequest.json", (schema) => {
      schema.definitions.SandboxPolicy = typed("string");
    });
    await changeSchema(root, "v2/TurnStartParams.json", (schema) => {
      schema.definitions.SandboxPolicy = typed("string");
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses sandbox variants with string type despite object properties", async () => {
    const root = await schemaRoot();
    for (const file of ["ClientRequest.json", "v2/TurnStartParams.json"]) {
      await changeSchema(root, file, (schema) => {
        for (const variant of schema.definitions.SandboxPolicy.oneOf) {
          variant.type = "string";
        }
      });
    }
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a status response whose outer type is not an object", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.type = "string";
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses optional status and turn payloads", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.required = [];
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.required = ["thread"];
      schema.definitions.Thread.required = ["id", "cwd"];
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.definitions.Thread.required = ["id", "projectId", "cwd"];
    });
    await changeSchema(root, "v2/ThreadTurnsListResponse.json", (schema) => {
      schema.definitions.Turn.required = ["id"];
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a read response with a missing thread payload or model", async () => {
    const root = await schemaRoot();
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.properties.thread = false;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
    await changeSchema(root, "v2/ThreadReadResponse.json", (schema) => {
      schema.properties.thread = ref("Thread");
      schema.definitions.Thread.properties.model = false;
    });
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_HANDOFF_UNAVAILABLE");
  });

  it("refuses a symlinked schema directory", async () => {
    const root = await schemaRoot();
    await fs.rename(path.join(root, "v2"), path.join(root, "real-v2"));
    await fs.symlink(path.join(root, "real-v2"), path.join(root, "v2"));
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.153.4"),
    ).rejects.toThrow("CODEX_HOST_SCHEMA_UNSAFE");
  });
});

async function followupSchemaRoot(): Promise<string> {
  const root = await schemaRoot();
  await changeSchema(root, "v2/ThreadTurnsListParams.json", (schema) => {
    schema.properties.sortDirection = nullableRef("SortDirection");
    schema.definitions.SortDirection = {
      type: "string",
      enum: ["asc", "desc"],
    };
  });
  await changeSchema(root, "ClientRequest.json", (schema) => {
    schema.definitions.ThreadTurnsListParams.properties.sortDirection =
      nullableRef("SortDirection");
  });
  return root;
}

describe("independent completed-parent follow-up schema witness", () => {
  it("leaves baseline create/status valid without qualifying descending follow-up", async () => {
    const root = await schemaRoot();
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.200.0"),
    ).resolves.toMatchObject({ projectBoundCreateStatus: true });
    await expect(
      inspectCodexFollowupHostContract(root, "codex-cli 0.200.0"),
    ).rejects.toThrow("CODEX_HOST_FOLLOWUP_UNAVAILABLE");
  });

  it("names a separate stable digest bound to the baseline snapshot", async () => {
    const root = await followupSchemaRoot();
    const base = await inspectCodexHandoffHostContract(
      root,
      "codex-cli 0.200.0",
    );
    const witness = await inspectCodexFollowupHostContract(
      root,
      "codex-cli 0.200.0",
    );
    expect(witness).toEqual({
      kind: "codex-followup-schema/v1",
      protocol: "codex-app-server/v2",
      baseSchemaSha256: base.schemaSha256,
      schemaSha256: expect.stringMatching(/^[0-9a-f]{64}$/u),
    });
    expect(witness.schemaSha256).not.toBe(base.schemaSha256);
    expect(
      await inspectCodexFollowupHostContract(root, "codex-cli 0.200.0"),
    ).toEqual(witness);
  });

  it.each([
    "missing",
    "wrong-shape",
    "no-desc",
    "wrong-enum-type",
    "missing-definition",
    "client-mismatch",
  ])("refuses %s sort direction evidence", async (mode) => {
    const root = await followupSchemaRoot();
    const mutate = (schema: Record<string, any>) => {
      if (mode === "missing") delete schema.properties.sortDirection;
      if (mode === "wrong-shape")
        schema.properties.sortDirection = typed("string");
      if (mode === "no-desc") schema.definitions.SortDirection.enum = ["asc"];
      if (mode === "wrong-enum-type")
        schema.definitions.SortDirection.type = "integer";
      if (mode === "missing-definition")
        delete schema.definitions.SortDirection;
    };
    await changeSchema(root, "v2/ThreadTurnsListParams.json", mutate);
    await changeSchema(root, "ClientRequest.json", (schema) => {
      if (mode === "client-mismatch") {
        delete schema.definitions.ThreadTurnsListParams.properties
          .sortDirection;
        return;
      }
      const standalone = {
        ...schema.definitions.ThreadTurnsListParams,
        definitions: schema.definitions,
      };
      mutate(standalone);
    });
    await expect(
      inspectCodexFollowupHostContract(root, "codex-cli 0.200.0"),
    ).rejects.toThrow(/CODEX_HOST_(HANDOFF|FOLLOWUP)_UNAVAILABLE/u);
  });

  it("changes its digest when response bytes or the baseline change", async () => {
    const root = await followupSchemaRoot();
    const before = await inspectCodexFollowupHostContract(
      root,
      "codex-cli 0.200.0",
    );
    await changeSchema(root, "v2/TurnStartResponse.json", (schema) => {
      schema.description = "source fixture revision";
    });
    const after = await inspectCodexFollowupHostContract(
      root,
      "codex-cli 0.200.0",
    );
    expect(after.baseSchemaSha256).not.toBe(before.baseSchemaSha256);
    expect(after.schemaSha256).not.toBe(before.schemaSha256);
    const version = await inspectCodexFollowupHostContract(
      root,
      "codex-cli 0.200.1",
    );
    expect(version.schemaSha256).not.toBe(after.schemaSha256);
  });
});

const noClientMessageId = async (root: string) => {
  await changeSchema(root, "v2/TurnStartParams.json", (schema) => {
    delete schema.properties.clientUserMessageId;
  });
  await changeSchema(root, "ClientRequest.json", (schema) => {
    delete schema.definitions.TurnStartParams.properties.clientUserMessageId;
  });
};
const noSteerMessageId = (root: string) =>
  changeSchema(root, "v2/TurnSteerParams.json", (schema) => {
    delete schema.properties.clientUserMessageId;
  });
const noClientId = (root: string) =>
  changeSchema(root, "v2/ThreadItemsListResponse.json", (schema) => {
    for (const variant of schema.definitions.ThreadItem.oneOf)
      delete variant.properties.clientId;
  });

const noItemOrder = async (root: string) => {
  await changeSchema(root, "v2/ThreadItemsListParams.json", (schema) => {
    delete schema.properties.sortDirection;
  });
  await changeSchema(root, "ClientRequest.json", (schema) => {
    delete schema.definitions.ThreadItemsListParams.properties.sortDirection;
  });
};

/**
 * A follow-up host that also takes a client message ID, gives it back and lists
 * a turn's items oldest first.
 */
async function messageSchemaRoot(): Promise<string> {
  const root = await followupSchemaRoot();
  await changeSchema(root, "v2/ThreadItemsListParams.json", (schema) => {
    schema.properties.sortDirection = nullableRef("SortDirection");
    schema.definitions = {
      ...schema.definitions,
      SortDirection: { type: "string", enum: ["asc", "desc"] },
    };
  });
  await changeSchema(root, "ClientRequest.json", (schema) => {
    schema.definitions.ThreadItemsListParams.properties.sortDirection =
      nullableRef("SortDirection");
  });
  await changeSchema(root, "v2/TurnStartParams.json", (schema) => {
    schema.properties.clientUserMessageId = optional("string");
  });
  await changeSchema(root, "ClientRequest.json", (schema) => {
    schema.definitions.TurnStartParams.properties.clientUserMessageId =
      optional("string");
  });
  await changeSchema(root, "v2/ThreadItemsListResponse.json", (schema) => {
    schema.definitions.ThreadItem.oneOf.push({
      type: "object",
      required: ["id", "type"],
      properties: {
        id: typed("string"),
        type: { type: "string", enum: ["userMessage"] },
        clientId: optional("string"),
      },
    });
  });
  return root;
}

describe("independent lost-start message schema witness", () => {
  it("names a separate digest bound to the baseline snapshot", async () => {
    const root = await messageSchemaRoot();
    const base = await inspectCodexHandoffHostContract(
      root,
      "codex-cli 0.200.0",
    );
    const witness = await inspectCodexMessageHostContract(
      root,
      "codex-cli 0.200.0",
    );
    expect(witness).toEqual({
      kind: "codex-message-schema/v1",
      protocol: "codex-app-server/v2",
      baseSchemaSha256: base.schemaSha256,
      schemaSha256: expect.stringMatching(/^[0-9a-f]{64}$/u),
    });
    expect(witness.schemaSha256).not.toBe(base.schemaSha256);
  });

  it.each([
    ["neither field", [noClientMessageId, noClientId]],
    ["a turn start that takes no client message ID", [noClientMessageId]],
    ["a user message that gives none back", [noClientId]],
    ["an item list that takes no order", [noItemOrder]],
  ])(
    "keeps handoff and follow-up and refuses only itself for %s",
    async (_name, without) => {
      const root = await messageSchemaRoot();
      for (const drop of without) await drop(root);
      await expect(
        inspectCodexHandoffHostContract(root, "codex-cli 0.200.0"),
      ).resolves.toMatchObject({ projectBoundCreateStatus: true });
      await expect(
        inspectCodexFollowupHostContract(root, "codex-cli 0.200.0"),
      ).resolves.toMatchObject({ kind: "codex-followup-schema/v1" });
      await expect(
        inspectCodexMessageHostContract(root, "codex-cli 0.200.0"),
      ).rejects.toThrow("CODEX_HOST_MESSAGE_UNAVAILABLE");
    },
  );

  // The handoff itself asks a steer for the field, so no proof stands without it.
  it("serves no handoff and no message proof where a steer takes no client message ID", async () => {
    const root = await messageSchemaRoot();
    await noSteerMessageId(root);
    for (const inspect of [
      inspectCodexHandoffHostContract,
      inspectCodexMessageHostContract,
    ])
      await expect(inspect(root, "codex-cli 0.200.0")).rejects.toThrow(
        "CODEX_HOST_HANDOFF_UNAVAILABLE",
      );
  });
});

const interruptParams = () => ({
  type: "object",
  required: ["threadId", "turnId"],
  properties: { threadId: typed("string"), turnId: typed("string") },
});

// The same change to the standalone request and to its copy in ClientRequest.
async function changeInterruptParams(
  root: string,
  change: (params: Record<string, any>) => void,
): Promise<void> {
  await changeSchema(root, "v2/TurnInterruptParams.json", change);
  await changeSchema(root, "ClientRequest.json", (schema) => {
    change(schema.definitions.TurnInterruptParams);
  });
}

async function interruptSchemaRoot(): Promise<string> {
  const root = await schemaRoot();
  await fs.writeFile(
    path.join(root, "v2/TurnInterruptParams.json"),
    JSON.stringify(interruptParams()),
    { mode: 0o600 },
  );
  await fs.writeFile(
    path.join(root, "v2/TurnInterruptResponse.json"),
    JSON.stringify({ type: "object" }),
    { mode: 0o600 },
  );
  await changeSchema(root, "ClientRequest.json", (schema) => {
    schema.oneOf.push({
      type: "object",
      required: ["id", "method", "params"],
      properties: {
        method: { type: "string", enum: ["turn/interrupt"] },
        params: ref("TurnInterruptParams"),
      },
    });
    schema.definitions.TurnInterruptParams = interruptParams();
  });
  return root;
}

describe("independent turn interrupt schema witness", () => {
  it("names a separate digest bound to the baseline snapshot", async () => {
    const root = await interruptSchemaRoot();
    const base = await inspectCodexHandoffHostContract(
      root,
      "codex-cli 0.200.0",
    );
    const witness = await inspectCodexInterruptHostContract(
      root,
      "codex-cli 0.200.0",
    );
    expect(witness).toEqual({
      kind: "codex-interrupt-schema/v1",
      protocol: "codex-app-server/v2",
      baseSchemaSha256: base.schemaSha256,
      schemaSha256: expect.stringMatching(/^[0-9a-f]{64}$/u),
    });
    expect(witness.schemaSha256).not.toBe(base.schemaSha256);
    await changeSchema(root, "v2/TurnInterruptResponse.json", (schema) => {
      schema.description = "source fixture revision";
    });
    const revised = await inspectCodexInterruptHostContract(
      root,
      "codex-cli 0.200.0",
    );
    expect(revised.baseSchemaSha256).toBe(witness.baseSchemaSha256);
    expect(revised.schemaSha256).not.toBe(witness.schemaSha256);
  });

  it("leaves baseline create/status valid on a host without it", async () => {
    const root = await schemaRoot();
    await expect(
      inspectCodexHandoffHostContract(root, "codex-cli 0.200.0"),
    ).resolves.toMatchObject({ projectBoundCreateStatus: true });
    await expect(
      inspectCodexInterruptHostContract(root, "codex-cli 0.200.0"),
    ).rejects.toThrow();
  });

  it.each([
    "no-method",
    "third-field",
    "optional-turn",
    "turn-not-string",
    "client-mismatch",
    "reply-not-object",
  ])("refuses %s", async (mode) => {
    const root = await interruptSchemaRoot();
    if (mode === "no-method")
      await changeSchema(root, "ClientRequest.json", (schema) => {
        schema.oneOf = schema.oneOf.filter(
          (entry: any) => entry.properties.method.enum[0] !== "turn/interrupt",
        );
      });
    if (mode === "third-field")
      await changeInterruptParams(root, (params) => {
        params.properties.force = typed("boolean");
      });
    if (mode === "optional-turn")
      await changeInterruptParams(root, (params) => {
        params.required = ["threadId"];
      });
    if (mode === "turn-not-string")
      await changeInterruptParams(root, (params) => {
        params.properties.turnId = optional("string");
      });
    if (mode === "client-mismatch")
      await changeSchema(root, "ClientRequest.json", (schema) => {
        schema.definitions.TurnInterruptParams.properties.turnId =
          typed("integer");
      });
    if (mode === "reply-not-object")
      await changeSchema(root, "v2/TurnInterruptResponse.json", (schema) => {
        schema.type = "string";
      });
    await expect(
      inspectCodexInterruptHostContract(root, "codex-cli 0.200.0"),
    ).rejects.toThrow("CODEX_HOST_INTERRUPT_UNAVAILABLE");
  });
});
