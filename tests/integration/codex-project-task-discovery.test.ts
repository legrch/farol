import { describe, expect, it } from "vitest";
import {
  PersistentCodexHandoff,
  type HandoffJournal,
  type HandoffRequestDigester,
  type HandoffMutationGate,
} from "../../src/modules/chat/app/service/codex";
const threadId = "019b0000-0000-4000-8000-000000000001";
const workspace = {
  root: "/fixture/writer",
  device: "1",
  inode: "2",
  gitCommonDirectory: "/fixture/project/.git",
  project: {
    root: "/fixture/project",
    device: "1",
    inode: "3",
    gitCommonDirectory: "/fixture/project/.git",
  },
  execution: {
    sandbox: "read-only" as const,
    approvalPolicy: "on-request" as const,
  },
};
const input = { workspaceId: "writer", projectId: "project" };
async function fixture() {
  let mode = "known";
  let now = 1000;
  let revoked = false;
  let canonicalChanged = false;
  const calls: string[] = [];
  const parameters: unknown[] = [];
  const never = new Proxy(
    {},
    {
      get() {
        throw new Error(
          "Discovery must not use journal/digester/mutation fence",
        );
      },
    },
  );
  const controller = new AbortController();
  const delegate = new PersistentCodexHandoff(
    {
      async resolve() {
        return revoked
          ? null
          : canonicalChanged
            ? { ...workspace, project: { ...workspace.project, inode: "4" } }
            : workspace;
      },
    },
    {
      async request(method, params) {
        calls.push(method);
        if (method === "project/list") {
          if (mode === "catalogue-revoke") revoked = true;
          if (mode === "canonical-drift-before") canonicalChanged = true;
          return {
            data: [
              { id: "project", roots: [{ path: workspace.project.root }] },
            ],
            nextCursor: null,
          };
        }
        if (method !== "thread/list") throw new Error("Unexpected task effect");
        parameters.push(params);
        if (mode === "canonical-drift-after") canonicalChanged = true;
        if (mode === "throw") throw new Error("No reply");
        if (mode === "expire") now = 2000;
        if (mode === "abort") controller.abort();
        if (mode === "revoke") revoked = true;
        return {
          data: [
            {
              id: threadId,
              projectId: mode === "foreign" ? "foreign" : "project",
              cwd:
                mode === "canonical" ? workspace.project.root : workspace.root,
              name: "Canary",
              model: "fixture-model",
              updatedAt: 123,
              preview: "PRIVATE",
            },
          ],
          nextCursor: null,
        };
      },
    },
    never as HandoffJournal,
    never as HandoffRequestDigester,
    2000,
    never as HandoffMutationGate,
    () => now,
  );
  return {
    delegate,
    calls,
    parameters,
    controller,
    setMode(value: string) {
      mode = value;
    },
  };
}
describe("project metadata discovery", () => {
  it("returns selected project metadata without observation or control", async () => {
    const f = await fixture();
    const result = await f.delegate.discoverTasks(input);
    expect(result).toMatchObject({
      status: "tasks",
      ...input,
      scope: "selected-writer",
      controlGranted: false,
      tasks: [
        { id: threadId, title: "Canary", configuredModel: "fixture-model" },
      ],
    });
    expect(JSON.stringify(result)).not.toContain("PRIVATE");
    expect(f.calls).toEqual(["project/list", "thread/list"]);
  });
  it.each([
    "foreign",
    "throw",
    "expire",
    "abort",
    "revoke",
    "catalogue-revoke",
  ])("does not disclose metadata after %s boundary failure", async (mode) => {
    const f = await fixture();
    f.setMode(mode);
    const result = await f.delegate.discoverTasks(input, {
      signal: f.controller.signal,
    });
    expect(result.status).not.toBe("tasks");
    expect(JSON.stringify(result)).not.toContain("Canary");
    if (mode === "catalogue-revoke")
      expect(f.calls).not.toContain("thread/list");
  });
});

describe("canonical metadata discovery", () => {
  const scope = "canonical-and-selected-writer" as const;
  it("reads canonical metadata via only its two physically verified roots", async () => {
    const f = await fixture();
    f.setMode("canonical");
    const result = await f.delegate.discoverTasks({ ...input, scope });
    expect(result).toMatchObject({
      status: "tasks",
      scope,
      controlGranted: false,
      tasks: [{ id: threadId }],
    });
    expect(f.parameters).toMatchObject([
      {
        cwd: [workspace.root, workspace.project.root],
        projectId: input.projectId,
        useStateDbOnly: true,
      },
    ]);
    expect(f.calls).toEqual(["project/list", "thread/list"]);
  });
  it.each([
    "canonical-drift-before",
    "canonical-drift-after",
    "expire",
    "revoke",
    "abort",
  ])("discloses no canonical metadata after %s", async (mode) => {
    const f = await fixture();
    f.setMode(mode);
    const result = await f.delegate.discoverTasks(
      { ...input, scope },
      { signal: f.controller.signal },
    );
    expect(result.status).not.toBe("tasks");
    expect(JSON.stringify(result)).not.toContain("Canary");
    if (mode === "canonical-drift-before")
      expect(f.calls).not.toContain("thread/list");
  });
  it("rejects an unknown scope before host I/O", async () => {
    const f = await fixture();
    expect(
      await f.delegate.discoverTasks({
        ...input,
        scope: "all-project",
      } as never),
    ).toMatchObject({
      status: "refused",
      code: "HANDOFF_PROJECT_TASKS_INPUT_INVALID",
    });
    expect(f.calls).toEqual([]);
  });
});
