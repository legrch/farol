import { describe, expect, it } from "vitest";
import {
  buildId,
  otherBuild,
  op,
  otherOp,
  confirmation,
  workspaceId,
  snapshot,
  answeredResult,
  answer,
} from "../../../../../tests/renderer/adopt-fixture";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { ProductConfigurationEvidence } from "../../../ipc/configuration/contract";
import { cancelTask, readAccountReceipt, readPreviewReceipt } from "./adopt";

type Evidence<K extends string> = Extract<
  ProductConfigurationEvidence,
  { kind: K }
>;

const taskPreview: Evidence<"chatgpt.readonly-task-preview"> = {
  kind: "chatgpt.readonly-task-preview",
  operationId: op,
  workspaceId,
  workspaceLabel: "w",
  relativePath: "a.txt",
  bytes: 1,
  contextCharacters: 1,
  contextLimit: 24_000,
  contextTruncated: false,
  excludedPaths: [],
  expiresAt: "2026-10-04T20:05:00.000Z",
};

describe("receipts", () => {
  const revision = 1;
  const base = () => snapshot();
  describe("readPreviewReceipt", () => {
    const prepare = {
      kind: "chatgpt.prepare-readonly-task",
      workspaceId,
    } as const;
    const run = (
      overrides: {
        value?: ProductConfigurationEvidence | undefined;
        retained?: WindowSnapshot["readPreview"];
        current?: WindowSnapshot;
        revision?: number | null;
      } = {},
    ) =>
      readPreviewReceipt(
        prepare,
        "i",
        "value" in overrides ? overrides.value : taskPreview,
        overrides.retained ?? null,
        base(),
        overrides.current ?? base(),
        "revision" in overrides ? (overrides.revision ?? null) : revision,
      );
    it("retains the first preview under this intention", () =>
      expect(run()).toEqual({
        change: {
          readPreview: {
            engineRestarts: 0,
            prepareIntention: "i",
            evidenceIntention: "i",
            buildId,
            revision,
            value: taskPreview,
          },
        },
      }));
    it.each([
      ["no revision", { revision: null }],
      ["another revision", { revision: 9 }],
      [
        "another workspace",
        { value: { ...taskPreview, workspaceId: otherOp } },
      ],
      [
        "an account already attached",
        {
          value: {
            ...taskPreview,
            account: {
              confirmationId: confirmation,
              state: "observed" as const,
            },
          },
        },
      ],
      [
        "another kind of evidence",
        { value: { kind: "computer.workspace-pick" } as never },
      ],
      ["a build that changed", { current: snapshot({ buildId: otherBuild }) }],
      [
        "a preview already retained",
        {
          retained: {
            prepareIntention: "p",
            evidenceIntention: "p",
            buildId,
            revision,
            value: taskPreview,
          },
        },
      ],
    ])("is unconfirmed for %s", (_label, overrides) =>
      expect(run(overrides)).toEqual({
        ends: { id: "i", state: "unknown", code: "READ_PREVIEW_UNCONFIRMED" },
      }),
    );
  });

  describe("readAccountReceipt", () => {
    const retained: NonNullable<WindowSnapshot["readPreview"]> = {
      prepareIntention: "p",
      evidenceIntention: "p",
      buildId,
      revision,
      value: taskPreview,
    };
    const observed = {
      ...taskPreview,
      account: { confirmationId: confirmation, state: "observed" as const },
    };
    const approved = {
      ...taskPreview,
      account: { confirmationId: confirmation, state: "approved" as const },
    };
    const inspectAccount = {
      kind: "chatgpt.inspect-readonly-account",
      operationId: op,
    } as const;
    const approve = {
      kind: "chatgpt.approve-readonly-account",
      operationId: op,
      confirmationId: confirmation,
    } as const;
    const run = (
      command: typeof inspectAccount | typeof approve,
      value: ProductConfigurationEvidence | undefined,
      held: WindowSnapshot["readPreview"] = retained,
      overrides: {
        before?: WindowSnapshot;
        current?: WindowSnapshot;
        revision?: number | null;
      } = {},
    ) =>
      readAccountReceipt(
        command,
        "i",
        value,
        held,
        overrides.before ?? snapshot({ readPreview: held }),
        overrides.current ?? snapshot({ readPreview: held }),
        "revision" in overrides ? (overrides.revision ?? null) : revision,
      );
    const unconfirmed = {
      ends: { id: "i", state: "unknown", code: "READ_ACCOUNT_UNCONFIRMED" },
    };

    it("retains an observed account from an inspection", () =>
      expect(run(inspectAccount, observed)).toEqual({
        change: {
          readPreview: { ...retained, evidenceIntention: "i", value: observed },
        },
      }));
    it("retains an approved account from an approval of the observed one", () => {
      const held = { ...retained, value: observed };
      expect(run(approve, approved, held)).toEqual({
        change: {
          readPreview: { ...held, evidenceIntention: "i", value: approved },
        },
      });
    });
    it.each([
      ["no retained preview", () => run(inspectAccount, observed, null)],
      [
        "a preview replaced during the call",
        () =>
          run(inspectAccount, observed, retained, {
            before: snapshot({ readPreview: { ...retained } }),
          }),
      ],
      [
        "another operation",
        () => run({ ...inspectAccount, operationId: otherOp }, observed),
      ],
      [
        "a build that changed",
        () =>
          run(inspectAccount, observed, retained, {
            current: snapshot({ buildId: otherBuild, readPreview: retained }),
          }),
      ],
      [
        "another revision",
        () => run(inspectAccount, observed, retained, { revision: 9 }),
      ],
      [
        "no revision",
        () => run(inspectAccount, observed, retained, { revision: null }),
      ],
      ["no evidence", () => run(inspectAccount, undefined)],
      [
        "changed metadata",
        () => run(inspectAccount, { ...observed, bytes: 2 }),
      ],
      ["no account on the reply", () => run(inspectAccount, taskPreview)],
      [
        "an inspection that reports approval",
        () => run(inspectAccount, approved),
      ],
      [
        "a different confirmation than the held one",
        () =>
          run(
            inspectAccount,
            {
              ...observed,
              account: { confirmationId: otherOp, state: "observed" },
            },
            { ...retained, value: observed },
          ),
      ],
      [
        "a downgrade from approved",
        () => run(inspectAccount, observed, { ...retained, value: approved }),
      ],
      ["an approval with nothing observed", () => run(approve, approved)],
      [
        "an approval of another confirmation",
        () =>
          run({ ...approve, confirmationId: otherOp }, approved, {
            ...retained,
            value: observed,
          }),
      ],
      [
        "an approval that stays observed",
        () => run(approve, observed, { ...retained, value: observed }),
      ],
    ])("is unconfirmed for %s", (_label, call) =>
      expect(call()).toEqual(unconfirmed),
    );
  });
});

describe("Discard receipts", () => {
  const retained = {
    prepareIntention: "p",
    evidenceIntention: "p",
    buildId,
    revision: 1,
    value: taskPreview,
  };
  const held = snapshot({ readPreview: retained });
  const steps = cancelTask(
    { kind: "chatgpt.cancel-readonly-task", operationId: op },
    "i",
    held,
  );
  const applied = answeredResult({ discarded: op });
  const refused = {
    id: "i",
    state: "refused" as const,
    code: "CHATGPT_TASK_IN_PROGRESS",
  };
  const busy = (operationId = op) =>
    answeredResult(
      {
        error: refused.code,
        discard: { operationId, next: "again" },
      },
      false,
    );
  it("retires only the exact preview on an older success", () => {
    const stale = answer(applied, {
      before: held,
      now: held,
      latest: false,
      revision: null,
    });
    expect(steps.confirm?.(stale)).toBeNull();
    expect(steps.adopt?.(stale)).toEqual({ change: { readPreview: null } });
    for (const discarded of [undefined, otherOp])
      expect(
        steps.confirm?.({ ...stale, outcome: answeredResult({ discarded }) })
          ?.state,
      ).toBe("unknown");
    for (const operationId of [op, otherOp]) {
      const replacement = snapshot({
        readPreview: {
          ...retained,
          prepareIntention: "replacement",
          value: { ...taskPreview, operationId },
        },
      });
      const late = { ...stale, now: replacement };
      expect(steps.confirm?.(late)?.state).toBe("unknown");
      expect(steps.adopt?.(late)).toBeNull();
      expect(steps.confirm?.({ ...late, outcome: busy() })?.state).toBe(
        "unknown",
      );
    }
  });
  it("records only a decision for the operation that was asked", () => {
    const reply = answer(busy(), { before: held, now: held });
    expect(steps.confirm?.(reply)).toBeNull();
    expect(steps.settle?.(reply, refused)).toEqual({
      ends: { ...refused, discard: { operationId: op, next: "again" } },
    });
    expect(steps.confirm?.({ ...reply, outcome: busy(otherOp) })?.state).toBe(
      "unknown",
    );
    expect(
      steps.confirm?.({ ...reply, outcome: answeredResult({}, false) })?.state,
    ).toBe("unknown");
  });
});
