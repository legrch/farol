import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { ProductConfigurationResultSchema } from "../../../ipc/configuration/result";
import type { ConfigurationOutcome } from "../../command/outcome";
import {
  workspaceEditRefusalMessage,
  workspaceEditToAcknowledge,
} from "./delivery";

const operationId = "00000000-0000-4000-8000-000000000002";
const workspaceId = "00000000-0000-4000-8000-000000000001";

function snapshot(pendingOperationId: string | null) {
  return {
    status: "ready" as const,
    settings: {
      computer: {
        pendingEdit:
          pendingOperationId === null
            ? null
            : {
                operationId: pendingOperationId,
                workspaceId,
                relativePath: "README.md",
                computerGeneration: 2,
                submittedAt: "2026-09-18T09:00:00.000Z",
              },
      },
    },
  };
}

function applied(pending: string | null): ConfigurationOutcome {
  return {
    kind: "applied",
    result: {
      ok: true,
      offered: operationId,
      snapshot: snapshot(pending),
      evidence: {
        kind: "computer.workspace-mutation",
        operationId,
        workspaceId,
      },
    },
  } as unknown as ConfigurationOutcome;
}

function refused(
  error: string,
  pending: string | null,
  offered?: string,
): ConfigurationOutcome {
  return {
    kind: "refused",
    result: { ok: false, error, snapshot: snapshot(pending), offered },
  } as unknown as ConfigurationOutcome;
}

const apply = {
  kind: "computer.apply-workspace-edit" as const,
  operationId,
  oldText: "a",
  newText: "b",
};
const observe = {
  kind: "computer.observe-workspace-edit" as const,
  operationId,
};

describe("guarded edit delivery acknowledgement", () => {
  it("does not acknowledge evidence from another edit or workspace", () => {
    const result = applied(operationId);
    if (
      result.kind !== "applied" ||
      result.result.evidence?.kind !== "computer.workspace-mutation"
    )
      throw new Error("FIXTURE_INVALID");
    result.result.evidence.operationId = "00000000-0000-4000-8000-000000000009";
    expect(workspaceEditToAcknowledge(observe, result)).toBeNull();
    result.result.evidence.operationId = operationId;
    result.result.evidence.workspaceId = "00000000-0000-4000-8000-000000000009";
    expect(workspaceEditToAcknowledge(observe, result)).toBeNull();
  });

  it("acknowledges a delivered result of the pending operation", () => {
    expect(workspaceEditToAcknowledge(apply, applied(operationId))).toBe(
      operationId,
    );
    expect(workspaceEditToAcknowledge(observe, applied(operationId))).toBe(
      operationId,
    );
  });

  it("uses the offer even for an unfamiliar refusal", () => {
    const code = "NEW_EDIT_FAILURE";
    expect(
      workspaceEditToAcknowledge(
        observe,
        refused(code, operationId, operationId),
      ),
    ).toBe(operationId);
    expect(
      workspaceEditToAcknowledge(observe, refused(code, operationId)),
    ).toBeNull();
    expect(
      workspaceEditToAcknowledge(
        observe,
        refused(code, operationId, workspaceId),
      ),
    ).toBeNull();
  });

  it("keeps the record when the reply is lost, unrelated or not about the edit", () => {
    expect(
      workspaceEditToAcknowledge(apply, {
        kind: "unconfirmed",
        reason: "transport-rejected",
      }),
    ).toBeNull();
    expect(
      workspaceEditToAcknowledge(
        apply,
        refused("WORKSPACE_MUTATION_IN_PROGRESS", operationId),
      ),
    ).toBeNull();
    expect(
      workspaceEditToAcknowledge(
        apply,
        applied("00000000-0000-4000-8000-000000000009"),
      ),
    ).toBeNull();
    expect(workspaceEditToAcknowledge(apply, applied(null))).toBeNull();
    expect(
      workspaceEditToAcknowledge(
        { kind: "computer.cancel-workspace-edit", operationId },
        applied(operationId),
      ),
    ).toBeNull();
  });
});

describe("A6 unknown guarded-edit outcome message", () => {
  it("never calls an unknown edit outcome not applied and says what was kept", () => {
    const message = workspaceEditRefusalMessage(
      "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
    );
    expect(message).not.toBeNull();
    expect(message).not.toMatch(/not applied/iu);
    expect(message).toMatch(/may already be in the file/u);
    expect(message).toMatch(/will not repeat it/u);
    expect(message).toMatch(/deleted nothing/u);
    expect(message).toMatch(/\.farol-stage/u);
    // Content-free: no path of the owner's machine and no file content.
    expect(message).not.toMatch(/\/Users\/|~\/|README/u);
  });

  it("says that an edit that would lose metadata left the file alone", () => {
    const message = workspaceEditRefusalMessage("WORKSPACE_METADATA_NOT_KEPT");
    expect(message).toMatch(/not applied/u);
    expect(message).toMatch(/untouched/u);
  });

  it("leaves every other refusal to its own sentence", () => {
    expect(
      workspaceEditRefusalMessage("WORKSPACE_MUTATION_CONFLICT"),
    ).toBeNull();
    expect(workspaceEditRefusalMessage("WORKSPACE_PATH_REFUSED")).toBeNull();
  });
});

// Every code a failed edit record may hold, and what the observation of that
// record answers. After a restart the answer comes from the stored record, and
// each one is the outcome of the edit: the window must be able to record it.
const storedRefusals = JSON.parse(
  readFileSync("tests/fixtures/stored-edit-refusals.json", "utf8"),
) as Record<string, string>;

describe("observing a stored refusal", () => {
  it.each(Object.entries(storedRefusals))(
    "delivers the edit refused with %s",
    (_stored, answered) => {
      // A code the result cannot carry would reach the window as another one.
      expect(
        ProductConfigurationResultSchema.safeParse({
          ok: false,
          error: answered,
          offered: operationId,
          snapshot: { status: "error", error: "SETTINGS_CORRUPT" },
        }).success,
      ).toBe(true);
      expect(
        workspaceEditToAcknowledge(
          observe,
          refused(answered, operationId, operationId),
        ),
      ).toBe(operationId);
    },
  );
});
