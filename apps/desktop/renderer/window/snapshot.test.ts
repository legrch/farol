import { describe, expect, it } from "vitest";
import { bootstrap } from "../../../../tests/renderer/fixture";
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
  it("carries the retained credential recovery as an optional pair", () => {
    for (const credentialRecovery of [
      undefined,
      null,
      { generation: 3, revision: 5, tunnelId: "replacement-7" },
      { generation: 3, revision: 5, tunnelId: null },
    ]) {
      const parsed = BootstrapProjectionSchema.safeParse({
        ...bootstrap(),
        credentialRecovery,
      });
      expect(parsed.success).toBe(true);
      if (parsed.success)
        expect(parsed.data.credentialRecovery).toEqual(credentialRecovery);
    }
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
    ["missing window state", { windowState: undefined }],
    [
      "recovery without a generation",
      { credentialRecovery: { revision: 2, tunnelId: null } },
    ],
    [
      "recovery without a tunnel field",
      { credentialRecovery: { generation: 1, revision: 2 } },
    ],
    [
      "recovery with a tunnel that is not an identifier",
      { credentialRecovery: { generation: 1, revision: 2, tunnelId: "a b" } },
    ],
    [
      "recovery with a zero revision",
      { credentialRecovery: { generation: 1, revision: 0, tunnelId: null } },
    ],
    [
      "recovery with an extra key",
      {
        credentialRecovery: {
          generation: 1,
          revision: 2,
          tunnelId: null,
          key: "x",
        },
      },
    ],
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
    expect(initial.update).toEqual({
      phase: "unavailable",
      code: "UPDATE_STATUS_PENDING",
    });
  });
});
