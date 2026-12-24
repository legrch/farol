import { expect, it } from "vitest";
import { revisions } from "../../apps/desktop/operations/revision";
import { OperationsStore } from "../../apps/desktop/operations/store";
import {
  OperationEntrySchema,
  type OperationEntry,
} from "../../apps/desktop/renderer/operations-contract";
import type { WindowSnapshot } from "../../src/ui/renderer/contract";
import { journalReader } from "../../src/ui/renderer/journal";
import { fakeOperationsLog, identity } from "../support/operations-log";

// The store, the revisions and the window's reader as they are wired, over a log
// that is written, rewritten and pruned at random while the owner renames
// folders and answers go missing. After every answer the window receives, what
// it holds is what a window reading the whole log for the first time would.

/** A fixed seed, so a failure repeats. */
function random(seed: number) {
  return (below: number) => {
    seed = (Math.imul(seed, 1_664_525) + 1_013_904_223) >>> 0;
    return Math.floor((seed / 2 ** 32) * below);
  };
}

const folders = ["w0", "w1", "w2", "w3"];
const uuid = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

it.each([1, 2, 3, 4])(
  "keeps the window equal to a full read (run %i)",
  async (seed) => {
    const pick = random(seed);
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    let written = 0;
    let clock = 1000;
    const row = (at: number): OperationEntry => {
      const n = ++written;
      const folder = pick(folders.length + 1);
      return OperationEntrySchema.parse({
        id: uuid(n),
        at,
        source: "ChatGPT",
        kind: "computer_workspace_read",
        target:
          folder === folders.length
            ? {}
            : {
                workspace: "Stored",
                workspaceIdentity: identity(folders[folder]!),
                relativePath: `file-${n}`,
              },
        outcome: "done",
        code: null,
        durationMs: 1,
        ...(pick(5) === 0
          ? { lifecycle: { id: uuid(n), phase: "started" } }
          : {}),
      });
    };
    const rename = () =>
      store.setWorkspaceLabels(
        folders
          .filter(() => pick(6) !== 0)
          .map((workspaceId) => ({
            workspaceId,
            label: `${workspaceId}-${pick(3)}`,
          })),
      );
    const some = () => pick(log.entries.length);
    let running: string[] = [];
    let checking = false;
    let failures = 0;

    const writes = [
      () => void log.entries.push(row(clock++)),
      // A row another writer finished late stands among the earlier ones.
      () => void log.entries.push(row(1000 + pick(clock - 999))),
      () => {
        const at = some();
        const was = log.entries[at];
        if (was) log.entries[at] = { ...was, durationMs: pick(1000) };
      },
      () => void log.entries.splice(some(), 1),
      () => void log.entries.splice(0, 1 + pick(3), row(clock++)),
      // Most of the log at once: more than a difference is worth.
      () =>
        log.entries.forEach((was, at) => {
          if (pick(10)) log.entries[at] = { ...was, durationMs: pick(1000) };
        }),
      rename,
      () => {
        running = log.entries
          .flatMap((each) => (each.lifecycle ? [each.lifecycle.id] : []))
          .filter(() => pick(2));
      },
      () => void (checking = !checking),
      () => {
        log.take("operation.log.flush", {
          writer: "another",
          diagnostics: {
            unmappedCodes: 0,
            writeFailures: ++failures,
            droppedEntries: 0,
            unrecordedUncertainEntries: 0,
            rejectedMetadata: 0,
            recentRejections: [],
          },
        });
      },
      () => {},
    ];

    const view = async () => ({
      ...(await store.snapshot(60_000)),
      activeLifecycleIds: running,
      connectionChecking: checking,
    });
    let told = revisions<Awaited<ReturnType<typeof view>>>();
    const journal = journalReader();
    let held: Partial<WindowSnapshot> = {};
    const seen = { delta: 0, full: 0, unchanged: 0, lost: 0 };

    for (let n = 0; n < 40; n++) log.entries.push(row(clock++));
    rename();
    for (let step = 0; step < 400; step++) {
      // One to three writes fall between two reads.
      for (let more = 1 + pick(3); more > 0; more--)
        writes[pick(writes.length)]!();
      const fate = pick(20);
      // The window could not read: it must ask anew.
      if (fate === 0) held = { ...held, ...journal.fail() };
      // The desktop started again: its names mean nothing to the new run.
      if (fate === 1) told = revisions();
      const answer = structuredClone(
        told(await view(), journal.known()),
      ) as Record<string, unknown>;
      // The answer was made and never arrived.
      if (fate === 2 || fate === 3) {
        seen.lost++;
        continue;
      }
      if (answer.unchanged) seen.unchanged++;
      else if (answer.delta) seen.delta++;
      else seen.full++;
      held = { ...held, ...journal.read(answer) };
      const full = journalReader().read(structuredClone(await view()));
      expect(held, `step ${step}`).toEqual(full);
    }
    // Each way of answering was taken, and most changes crossed as a delta.
    expect(seen.delta).toBeGreaterThan(100);
    expect(seen.full).toBeGreaterThan(20);
    expect(seen.unchanged).toBeGreaterThan(5);
    expect(seen.lost).toBeGreaterThan(20);
  },
  60_000,
);
