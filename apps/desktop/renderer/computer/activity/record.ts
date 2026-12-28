// The events of the runtime as activity, where the host keeps no log of them.
import { ClientEventSchema } from "../../../../../src/modules/chat/contract/events";
import type { ActivityEntry } from "./entry";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Change } from "../../kit/change";
import { appendActivity, eventEntry } from "./events";
import type { Log } from "./list";

export type RecordPorts = Readonly<{
  api: Log;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  booting: () => boolean;
  /** Keeps an event of the start; false when there is no more room. */
  buffer: (entry: ActivityEntry) => boolean;
  /** An event of the start was lost. */
  missed: () => void;
  /** What the window shows may no longer be so. */
  stale: () => void;
}>;

export function createRecord(ports: RecordPorts): (value: unknown) => void {
  let ordinal = 0;
  return (value) => {
    if (ports.api.operations) return;
    const parsed = ClientEventSchema.safeParse(value);
    if (!parsed.success) return ports.stale();
    const event = parsed.data;
    if (event.kind === "text.delta") return; // Transcript bodies never enter UI history.
    const { tasks, activity } = ports.snapshot();
    const task = tasks.tasks.find(
      (item) => item.taskId === event.taskId && item.turnId === event.turnId,
    );
    if (!ports.booting() && !task) return;
    const entry = eventEntry(event, task?.label, ++ordinal);
    if (!ports.booting())
      ports.patch({ activity: appendActivity(activity, entry) });
    else if (!ports.buffer(entry)) ports.missed();
  };
}
