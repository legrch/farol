import { describe, expect, it } from "vitest";
import type { Intent, WindowSnapshot } from "../../../src/ui/renderer/contract";
import { initial } from "./snapshot";
import { earlierClientRowCause, unresolvedActions } from "./actions";
import { settings } from "../../../tests/renderer/fixture";

const DEFAULT =
  "Farol could not confirm the result. The action may have taken effect; do not repeat it.";

const taskView = (over: Record<string, unknown>) =>
  ({
    taskId: "task-1",
    sessionId: "session-1",
    turnId: "turn-1",
    label: "ChatGPT task 1",
    provider: "chatgpt",
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "outcome_unknown",
    ...over,
  }) as WindowSnapshot["tasks"]["tasks"][number];

function snapshotOf(
  intent: Intent,
  over: Record<string, unknown> = {},
): WindowSnapshot {
  return {
    ...initial,
    intents: { [intent.id]: intent },
    tasks: { revision: 1, tasks: [taskView(over)] },
  };
}
const unknown = (id: string, code: string): Intent => ({
  id,
  state: "unknown",
  code,
});
const causeOf = (snapshot: WindowSnapshot) =>
  unresolvedActions(snapshot).map((row) => row.cause);

describe("unresolved actions", () => {
  it("says that an unconfirmed Stop may be pressed again, and only that one", () => {
    const stop = "settings:connector.stop:";
    expect(causeOf(snapshotOf(unknown(stop, "SETTINGS_WRITE_FAILED")))).toEqual(
      [
        "Farol could not confirm that the connection stopped. You may press Disconnect again on Connect this Mac.",
      ],
    );
    expect(
      causeOf(
        snapshotOf(unknown("settings:connector.start:", "CONNECTOR_UNKNOWN")),
      ),
    ).toEqual([DEFAULT]);
  });

  it("does not forbid to repeat a change that a restart may undo", () => {
    const [cause] = causeOf(
      snapshotOf(
        unknown(
          "settings:computer.remove-workspace:one",
          "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
        ),
      ),
    );
    expect(cause).toContain("Make the change again.");
    expect(cause).not.toContain("do not repeat");
  });

  it("reports Farol's check of an unknown file outcome, then the folder's failure, without asking the owner to look", () => {
    // The window takes the owner's word, whatever the folders hold.
    const marked = (folderCheck?: string) =>
      ({
        ...initial,
        configuration: {
          status: "ready",
          folderCheck,
          settings: {
            setup: { computer: { outcomeUnknown: true } },
            computer: { pendingEdit: null, workspaces: [{ accessCheck: {} }] },
            connectors: { secureMcp: { runtime: null } },
          },
        },
      }) as unknown as WindowSnapshot;
    const rows = (check?: string) =>
      unresolvedActions(marked(check)).map(({ state, cause }) => ({
        state,
        cause,
      }));
    for (const check of ["checking", "waiting"])
      expect(rows(check)).toEqual([
        { state: "pending", cause: "Farol is checking folder access." },
      ]);
    for (const check of ["failed", undefined])
      expect(rows(check)).toEqual([
        {
          state: "unknown",
          cause: "Workspace access has not passed its check.",
        },
      ]);
    expect(rows("stop-unconfirmed")).toEqual([
      {
        state: "unknown",
        cause:
          "The connection stop is not confirmed, so folder access is not checked.",
      },
    ]);
  });

  it("does not invite a second Cancel of a turn that still runs", () => {
    const cancel = unknown("cancel:task-1", "TASK_CANCEL_FAILED");
    expect(causeOf(snapshotOf(cancel, { turnInFlight: true }))).toEqual([
      DEFAULT,
    ]);
  });

  it("keeps the default wording once the turn has settled or for any other unknown", () => {
    const cancel = unknown("cancel:task-1", "TASK_CANCEL_FAILED");
    expect(causeOf(snapshotOf(cancel))).toEqual([DEFAULT]);
    expect(causeOf(snapshotOf(cancel, { lifecycle: "running" }))).toEqual([
      DEFAULT,
    ]);
    expect(
      causeOf(
        snapshotOf(unknown("cancel:task-1", "TASK_OUTCOME_UNKNOWN"), {
          turnInFlight: true,
        }),
      ),
    ).toEqual([DEFAULT]);
    expect(
      causeOf(
        snapshotOf(unknown("rename:task-1", "TASK_CANCEL_FAILED"), {
          turnInFlight: true,
        }),
      ),
    ).toEqual([DEFAULT]);
    // Nor does a Cancel of another task's turn.
    expect(
      causeOf(
        snapshotOf(unknown("cancel:task-2", "TASK_CANCEL_FAILED"), {
          turnInFlight: true,
        }),
      ),
    ).toEqual([DEFAULT]);
  });
});

describe("an earlier connection's client", () => {
  const code = "CONNECTOR_EARLIER_CLIENT_ENDING";
  const row = (id: string, at: number, kind: string) =>
    ({
      id,
      at,
      kind,
      source: "You",
      label: kind,
      outcome: "unknown",
      code,
    }) as WindowSnapshot["activity"][number];
  const older = row("older", 1, "connection.stop");
  const newer = row("newer", 2, "connection.start");
  const receipt = unknown("settings:connector.stop:", code);
  const told = (
    earlierClient: "closing" | "open" | "closed",
    over: Partial<WindowSnapshot> = {},
  ): WindowSnapshot => ({
    ...initial,
    configuration: { status: "ready", settings: settings(), earlierClient },
    ...over,
  });

  it.each([
    [
      "closing",
      "The previous connection is still closing. Farol checks again by itself.",
    ],
    [
      "open",
      "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
    ],
  ] as const)("says on one row what Go says while %s", (phase, sentence) => {
    expect(
      causeOf(told(phase, { intents: { [receipt.id]: receipt } })),
    ).toEqual([sentence]);
  });

  it("settles the receipt and its rows once it closed", () => {
    expect(
      causeOf(
        told("closed", {
          intents: { [receipt.id]: receipt },
          activity: [newer, older],
        }),
      ),
    ).toEqual([]);
  });

  it("says it on the newest recorded row alone", () => {
    const rows = told("closing", { activity: [newer, older] });
    expect(causeOf(rows)).toEqual([
      "The previous connection is still closing. You may start again when it has closed.",
      "This earlier Stop was not confirmed. Check the current connection status.",
    ]);
    expect(earlierClientRowCause(rows, older)).toBeNull();
    expect(
      earlierClientRowCause({ ...rows, engine: "stopped" }, newer),
    ).toBeNull();
  });
});
