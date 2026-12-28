import { describe, expect, it } from "vitest";
import { operationsPatch, operationsReadFailure } from "./rows";

describe("operationsPatch", () => {
  const snapshot = (entries: unknown[], extra: object = {}) =>
    ({ entries, corruptLines: 0, ...extra }) as never;
  const row = (patch: object) => ({
    kind: "computer.read_file",
    outcome: "applied",
    code: null,
    target: {},
    ...patch,
  });
  it("labels rows and joins their targets", () => {
    const patch = operationsPatch(
      snapshot([
        row({
          target: {
            workspace: "w",
            relativePath: "p",
            handle: "h",
            start: "unknown",
          },
        }),
        row({ outcome: "unknown" }),
        row({ code: "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN" }),
      ]),
    );
    const [first, second, third] = patch.activity ?? [];
    expect(first?.label).toBe("computer read file");
    expect(first?.operation).toBe("w · p · Handle h (start unknown)");
    expect(second?.phase).toBe("outcome_unknown");
    expect(second?.operation).toBeNull();
    expect(third?.label).toBe("Interrupted command: outcome unknown");
    expect(patch.connectionChecking).toBe(false);
  });
  it("marks only a started lifecycle that is still active", () => {
    const id = "00000000-0000-4000-8000-000000000001";
    const patch = operationsPatch(
      snapshot(
        [
          row({ lifecycle: { phase: "started", id } }),
          row({ lifecycle: { phase: "started", id: "other" } }),
        ],
        { activeLifecycleIds: [id], connectionChecking: true },
      ),
    );
    expect(patch.activity?.[0]?.inFlight).toBe(true);
    expect(patch.activity?.[1]?.inFlight).toBeUndefined();
    expect(patch.connectionChecking).toBe(true);
  });
  it("projects diagnostics, with a fresh object per read failure", () => {
    const patch = operationsPatch(
      snapshot([], {
        corruptLines: 3,
        readPending: true,
        readIncomplete: true,
      }),
    );
    expect(patch.activityDiagnostics?.readIncomplete).toBe(true);
    expect(patch.activityDiagnostics?.corruptLines).toBe(3);
    expect(patch.activityDiagnostics?.readPending).toBe(true);
    expect(operationsReadFailure().activityDiagnostics).toEqual({
      corruptLines: 0,
      writeFailures: 1,
    });
    expect(operationsReadFailure().activityDiagnostics).not.toBe(
      operationsReadFailure().activityDiagnostics,
    );
  });
});
