import { describe, expect, it, vi } from "vitest";
import {
  buildId,
  otherBuild,
  op,
  otherOp,
  workspaceId,
  ready,
  snapshot,
  answeredResult,
  answer,
} from "../../../../../tests/renderer/adopt-fixture";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { ProductConfigurationEvidence } from "../../../../../src/pkg/product-settings/contract";
import type { Command } from "../../kit/steps";
import {
  acknowledgeEdit,
  applyEdit,
  prepareEdit,
  settledOriginalPatch,
  workspaceEditPreviewOwner,
  workspaceReadbackFor,
} from "./adopt";

type Evidence<K extends string> = Extract<
  ProductConfigurationEvidence,
  { kind: K }
>;

const state = snapshot;
const result = (s: Intent["state"]): Intent => ({
  id: "k",
  state: s,
  code: null,
});

describe("workspaceReadbackFor", () => {
  it.each(["computer.verify-workspace", "computer.check-folder"] as const)(
    "binds %s to a ready snapshot",
    (kind) => {
      const command = { kind, workspaceId } as const;
      const binding = workspaceReadbackFor(command, snapshot());
      expect(binding).toMatchObject({ command, buildId, generation: 1 });
    },
  );
  it.each([
    ["no configuration", { configuration: null }],
    [
      "a configuration that is not ready",
      { configuration: { status: "unavailable" } as never },
    ],
    ["no build", { buildId: null }],
  ])("binds nothing for %s", (_label, overrides) =>
    expect(
      workspaceReadbackFor(
        { kind: "computer.verify-workspace", workspaceId },
        snapshot(overrides),
      ),
    ).toBeNull(),
  );
});

describe("workspaceEditPreviewOwner", () => {
  const prepare = {
    kind: "computer.prepare-workspace-edit",
    workspaceId,
  } as unknown as Command<"computer.prepare-workspace-edit">;
  const preview: Evidence<"computer.workspace-edit-preview"> = {
    kind: "computer.workspace-edit-preview",
    operationId: "op-1",
    workspaceId,
    relativePath: "file.txt",
    bytes: 10,
    beforeSha256: "b".repeat(64),
    expiresAt: "2026-10-04T20:05:00.000Z",
  };
  const run = (
    overrides: {
      value?: ProductConfigurationEvidence | undefined;
      before?: WindowSnapshot;
      current?: WindowSnapshot;
      revision?: number | null;
      latest?: boolean;
    } = {},
  ) =>
    workspaceEditPreviewOwner(
      prepare,
      "value" in overrides ? overrides.value : preview,
      overrides.before ?? snapshot(),
      overrides.current ?? snapshot(),
      "revision" in overrides ? (overrides.revision ?? null) : 1,
      overrides.latest ?? true,
    );

  it("owns the preview by build, computer and generation", () =>
    expect(run()).toEqual({
      preview,
      owner: {
        buildId,
        computerId: "11111111-1111-4111-8111-111111111111",
        generation: 1,
      },
    }));

  const changedComputer = (patch: Record<string, unknown>) => {
    const configuration = ready();
    if (configuration?.status !== "ready") throw new Error("fixture");
    configuration.settings.computer = {
      ...configuration.settings.computer,
      ...patch,
    };
    return snapshot({ configuration });
  };
  it.each([
    ["no evidence", { value: undefined }],
    ["another workspace", { value: { ...preview, workspaceId: otherOp } }],
    [
      "a window not ready before",
      { before: snapshot({ configuration: null }) },
    ],
    ["a window not ready now", { current: snapshot({ configuration: null }) }],
    ["a reply that is no longer the latest", { latest: false }],
    ["no revision", { revision: null }],
    ["another revision", { revision: 2 }],
    ["no build before", { before: snapshot({ buildId: null }) }],
    ["a build that changed", { current: snapshot({ buildId: otherBuild }) }],
    [
      "a computer that changed",
      { current: changedComputer({ computerId: otherOp }) },
    ],
    [
      "a generation that changed",
      { current: changedComputer({ generation: 9 }) },
    ],
    [
      "a window that is not current",
      { current: snapshot({ status: "stale" }) },
    ],
  ])("owns nothing for %s", (_label, overrides) =>
    expect(run(overrides)).toBeNull(),
  );
});

describe("settledOriginalPatch", () => {
  const acknowledged = {
    submitted: { intention: "orig" },
    state: "applied" as const,
    code: null,
  };
  it("settles only an original intent still unknown", () => {
    const base = state({ intents: { orig: result("unknown") } as never });
    const patch = settledOriginalPatch(base, acknowledged);
    expect(patch?.intents?.k?.state).toBe("applied");
    expect(
      settledOriginalPatch(
        state({ intents: { orig: result("applied") } as never }),
        acknowledged,
      ),
    ).toBeNull();
    expect(settledOriginalPatch(state(), acknowledged)).toBeNull();
  });
});

describe("the steps of a guarded edit", () => {
  it("sends no Apply that was consumed", () => {
    const steps = applyEdit({ submit: () => "consumed" })(
      {
        kind: "computer.apply-workspace-edit",
        operationId: op,
        oldText: "a",
        newText: "b",
      },
      "i",
      snapshot(),
    );
    expect(steps.prepare?.(snapshot())).toEqual({
      ends: {
        id: "i",
        state: "refused",
        code: "WORKSPACE_EDIT_ALREADY_CONSUMED",
      },
    });
  });
  it("calls a preview that is not retained unknown", () => {
    const steps = prepareEdit({ retainPreview: () => "unconfirmed" })(
      {
        kind: "computer.prepare-workspace-edit",
        workspaceId,
      } as Command<"computer.prepare-workspace-edit">,
      "i",
      snapshot(),
    );
    const evidence: Evidence<"computer.workspace-edit-preview"> = {
      kind: "computer.workspace-edit-preview",
      operationId: "op-1",
      workspaceId,
      relativePath: "file.txt",
      bytes: 10,
      beforeSha256: "b".repeat(64),
      expiresAt: "2026-10-04T20:05:00.000Z",
    };
    const reply = answer(answeredResult({}), { evidence });
    expect(steps.settle?.(reply, result("applied"))).toEqual({
      ends: {
        id: "i",
        state: "unknown",
        code: "WORKSPACE_EDIT_PREVIEW_UNCONFIRMED",
      },
    });
  });
  it("records an acknowledged delivery once it was the pending one", () => {
    const steps = acknowledgeEdit({
      observed: () => undefined,
      forgetObserved: vi.fn(),
    })(
      { kind: "computer.ack-workspace-edit", operationId: op },
      "i",
      snapshot(),
    );
    const reply = answeredResult({});
    expect(steps.deliver?.(answer(reply))).toBeNull();
    const before = snapshot({ workspaceEditDelivery: op });
    expect(steps.deliver?.(answer(reply, { before }))).toEqual({
      deliveredEdits: [op],
    });
  });
});
