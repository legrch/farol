import { describe, expect, it } from "vitest";
import { buildId, published } from "../../../../tests/fixtures/steps";
import { bootstrap, settings } from "../../../../tests/renderer/fixture";
import { BootstrapProjectionSchema, initial } from "./snapshot";
import { home } from "../navigation/home";
import { defaultSidebarPreference } from "../shell/sidebar";

describe("BootstrapProjectionSchema", () => {
  it("accepts the renderer-safe projection and defaults the selected task", () => {
    const parsed = BootstrapProjectionSchema.safeParse(bootstrap());
    expect(parsed.success).toBe(true);
    if (!parsed.success) return;
    expect(parsed.data.selectedTaskId).toBe("");
    expect(parsed.data.schema).toBe(3);
    expect(parsed.data.independentSession).toBeUndefined();
  });
  it("accepts every environment and keeps optional context", () => {
    for (const environment of ["preview", "dev", "owner-preview"] as const) {
      const parsed = BootstrapProjectionSchema.safeParse({
        ...bootstrap(),
        environment,
        independentSession: true,
        selectedTaskId: "task-1",
        chatHistoryContext: null,
      });
      expect(parsed.success).toBe(true);
      if (parsed.success) {
        expect(parsed.data.environment).toBe(environment);
        expect(parsed.data.selectedTaskId).toBe("task-1");
        expect(parsed.data.independentSession).toBe(true);
        expect(parsed.data.chatHistoryContext).toBeNull();
      }
    }
  });
  it("reads a named or bare recovery only with its assessed settings", () => {
    const saved = settings();
    const configuration = published(saved);
    const parse = (recovery: unknown) =>
      BootstrapProjectionSchema.safeParse({
        ...bootstrap(),
        configuration: {
          ...configuration,
          sequence: "2",
          engineGeneration: 1,
          assessment: {
            buildId,
            runtimeCurrent: false,
            confirmed: false,
            connectorUncertain: true,
            folders: saved.computer.workspaces.map(({ workspaceId }) => ({
              workspaceId,
              checked: false,
              readCandidate: false,
            })),
            taskReady: false,
            holds: {
              ordinary: true,
              recovering: false,
              checking: true,
              chat: false,
            },
            recovery,
          },
        },
      });
    const bare = {
      generation: String(saved.connectors.secureMcp.generation),
      revision: String(saved.revision),
    };
    for (const recovery of [bare, { ...bare, tunnelId: "replacement-7" }]) {
      expect(parse(recovery).data?.configuration).toMatchObject({
        assessment: { recovery },
      });
    }
    for (const invalid of [
      { revision: bare.revision },
      { ...bare, revision: String(saved.revision + 1) },
      {
        ...bare,
        generation: String(saved.connectors.secureMcp.generation + 1),
      },
      { ...bare, tunnelId: "a b" },
      { ...bare, revision: "00" },
      { ...bare, key: "x" },
    ])
      expect(parse(invalid).success).toBe(false);
  });
  it("never retains keys outside the projection", () => {
    const parsed = BootstrapProjectionSchema.safeParse({
      ...bootstrap(),
      secretToken: "must-not-survive",
    });
    expect(parsed.success).toBe(true);
    if (parsed.success) expect("secretToken" in parsed.data).toBe(false);
  });
  it.each([
    ["wrong schema revision", { schema: 2 }],
    ["unknown environment", { environment: "production" }],
    ["unknown runtime state", { runtimeState: "paused" }],
    ["negative task revision", { taskRevision: -1 }],
    ["fractional task revision", { taskRevision: 1.5 }],
    ["non-string selected task", { selectedTaskId: 7 }],
    ["missing build identity", { build: undefined }],
    [
      "unknown update state",
      { updateState: { state: "surprise", version: "" } },
    ],
    [
      "missing staged version",
      { updateState: { state: "ready", version: "" } },
    ],
    [
      "extra update field",
      { updateState: { state: "idle", version: "", extra: true } },
    ],
    ["missing window state", { windowState: undefined }],
  ])("rejects %s", (_name, change) => {
    expect(
      BootstrapProjectionSchema.safeParse({ ...bootstrap(), ...change })
        .success,
    ).toBe(false);
  });
  it.each([null, undefined, "bootstrap", 3, []])(
    "rejects the non-object value %j",
    (value) => {
      expect(BootstrapProjectionSchema.safeParse(value).success).toBe(false);
    },
  );
});

describe("initial snapshot", () => {
  it("starts blank at Home with no history and no evidence", () => {
    expect(home).toEqual({ area: "home", page: "general", taskId: "" });
    expect(initial.destination).toBe(home);
    expect(initial).toMatchObject({
      status: "starting",
      environment: "preview",
      runtime: "starting",
      route: "loading",
      back: false,
      forward: false,
      overlay: "none",
      sidebar: defaultSidebarPreference,
      buildId: null,
      configuration: null,
      evidence: null,
      tasks: { revision: 0, tasks: [] },
      activity: [],
      intents: {},
      chatHistoryEpoch: 0,
    });
  });
  it("starts without any optional authority capability", () => {
    expect(initial.capabilities).toEqual({
      incarnation: false,
      sequence: false,
      operationQuery: "workspace-edit-only",
      overlayAcknowledgement: false,
    });
  });
});
