// The record of earlier local tests, or one original result of it. It reads
// only: nothing is run again.
import type { RendererFacade } from "../../contract/facade";
import {
  SelfTestResponseSchema,
  type SelfTestCommand,
} from "../../../ipc/computer/selftest";

export type Selection = Extract<
  SelfTestCommand,
  { kind: "observe" }
>["selection"];
export type Entry = Readonly<{ selection: Selection; phase: string }>;
type Observation = Extract<
  ReturnType<typeof SelfTestResponseSchema.parse>,
  { kind: "start" | "observe" }
>["observation"];

export type Earlier =
  /** The place has moved on: the answer belongs to nothing shown. */
  | Readonly<{ kind: "superseded" }>
  | Readonly<{ kind: "unavailable" }>
  | Readonly<{ kind: "history"; records: readonly Entry[] }>
  | Readonly<{ kind: "result"; observation: Observation }>;

/** With a selection, its original result; without one, the workspace's record. */
export async function read(
  facade: RendererFacade,
  workspaceId: string,
  selection: Selection | undefined,
  superseded: () => boolean,
): Promise<Earlier> {
  try {
    const raw = await facade.selfTest!(
      selection
        ? { kind: "observe", workspaceId, selection }
        : { kind: "history", workspaceId },
    );
    const parsed = SelfTestResponseSchema.safeParse(raw);
    if (superseded()) return { kind: "superseded" };
    if (!parsed.success || !parsed.data.ok) return { kind: "unavailable" };
    if (selection && parsed.data.kind === "observe") {
      const observation = parsed.data.observation;
      // An answer about another selection crossed this one.
      return JSON.stringify(observation.selection) === JSON.stringify(selection)
        ? { kind: "result", observation }
        : { kind: "unavailable" };
    }
    if (!selection && parsed.data.kind === "history") {
      const history = parsed.data.history;
      const all = [
        ...history.records,
        ...history.unresolved.map((item) => ({
          selection: item,
          phase: "outcome_unknown",
        })),
        ...(history.pending
          ? [{ selection: history.pending, phase: "outcome_unknown" }]
          : []),
      ];
      // Another workspace's entry, markers included, refuses the whole record.
      if (
        [...history.markers, ...all].some(
          (entry) => entry.selection.workspaceId !== workspaceId,
        )
      )
        return { kind: "unavailable" };
      return {
        kind: "history",
        records: [
          ...new Map(
            all.map((entry) => [entry.selection.operationId, entry]),
          ).values(),
        ],
      };
    }
    return { kind: "unavailable" };
  } catch {
    return superseded() ? { kind: "superseded" } : { kind: "unavailable" };
  }
}
