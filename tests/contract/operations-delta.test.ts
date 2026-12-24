import { execFileSync } from "node:child_process";
import { mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, expect, it } from "vitest";
import { spawnCore, type Client } from "../../apps/desktop/bridge/client.ts";
import type { Json } from "../../apps/desktop/bridge/wire.ts";
import {
  OperationsStore,
  type OperationsLink,
} from "../../apps/desktop/operations/store.ts";
import type { WindowSnapshot } from "../../src/ui/renderer/contract.ts";
import { journalReader } from "../../src/ui/renderer/journal.ts";

// The desktop's store and the window's reader against the real Go log, its
// files and the real frames, while the log is written and renamed at random,
// answers go missing and the backend starts again. After every answer the
// window receives, what it holds is what a window reading the whole log for the
// first time would. The peer is the tests/fixtures/operations-log command:
// `farol serve` takes a state directory only with a macOS profile.

let directory: string;
let executable: string;
beforeAll(() => {
  directory = realpathSync(mkdtempSync(join(tmpdir(), "farol-operations-")));
  executable = join(directory, "operations-log");
  execFileSync(
    "go",
    ["build", "-o", executable, "./tests/fixtures/operations-log"],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

const launch = (stateDirectory: string): Promise<Client> =>
  spawnCore(executable, "profile", "operations-log-cpu", 15_000, {
    profile: {
      beforeSpawn: () => ({
        state: "qualified",
        binding: {
          profileId: "profile",
          root: stateDirectory,
          home: stateDirectory,
          device: "1",
          inode: "1",
        },
      }),
      close: () => ({ state: "closed" }),
    },
    ownerId: "owner",
    computerId: "computer",
    storeMode: "open",
    stateDirectory,
  });

/** A fixed seed, so a failure repeats. */
function random(seed: number) {
  return (below: number) => {
    seed = (Math.imul(seed, 1_664_525) + 1_013_904_223) >>> 0;
    return Math.floor((seed / 2 ** 32) * below);
  };
}

const folders = ["w0", "w1", "w2", "w3"];

it.each([1, 2])(
  "keeps the window equal to a full read (run %i)",
  async (seed) => {
    const pick = random(seed);
    const state = mkdtempSync(join(directory, "state-"));
    let client = await launch(state);
    const seen = {
      delta: 0,
      full: 0,
      held: 0,
      coreDelta: 0,
      pagedDelta: 0,
      restarts: 0,
      lost: 0,
      unread: 0,
    };
    let writer = "";
    let losing = false;
    const link: OperationsLink = {
      request: async (method, body, options) => {
        const outcome = await client.request(method, body, options);
        if (method !== "operation.log.snapshot") return outcome;
        const asked = body as { writer: string; cursor?: string };
        writer = asked.writer;
        if (losing) throw new Error("answer lost");
        if (
          outcome.status === "ok" &&
          (outcome.data as { since?: string }).since
        )
          asked.cursor ? seen.pagedDelta++ : seen.coreDelta++;
        return outcome;
      },
    };
    let clock = Date.now() - 3_600_000;
    let at = clock;
    const store = new OperationsStore(
      () => link,
      () => at,
      10_000,
      32 * 1024 * 1024,
    );
    // Long paths, so that the log and a large delta take several pages.
    const about = () => ({
      source: "ChatGPT" as const,
      kind: "computer_workspace_read" as const,
      target: {
        workspace: folders[pick(folders.length)]!,
        relativePath: `file-${pick(1_000_000)}-${"x".repeat(400)}`,
      },
    });
    const add = () => {
      at = ++clock;
      store.record(about(), "done", null, 1);
    };
    const running: ReturnType<OperationsStore["begin"]>[] = [];
    const rename = () =>
      store.setWorkspaceLabels(
        folders
          .filter(() => pick(6) !== 0)
          .map((workspaceId) => ({
            workspaceId,
            // Names the core and the desktop must digest alike.
            label:
              workspaceId === "w3"
                ? `Проект \u200b🗂 <&> ${pick(3)} ${"long ".repeat(40)}`
                : `${workspaceId}-${pick(3)}`,
          })),
      );
    const writes = [
      add,
      add,
      // A row that ends late stands among the earlier ones.
      () => {
        at = clock - pick(1000);
        store.record(about(), "failed", null, 1);
      },
      () => {
        at = ++clock;
        running.push(store.begin(about()));
      },
      // Its start leaves the log and its end takes a place.
      () => {
        at = ++clock;
        running.splice(pick(running.length), 1)[0]?.("done", null, 2);
      },
      () => {
        if (pick(3) === 0) for (let n = 0; n < 100; n++) add();
      },
      rename,
      () => {},
    ];
    const whole = async () => {
      const rows: unknown[] = [];
      let cursor: string | undefined;
      do {
        const outcome = await client.request(
          "operation.log.snapshot",
          { writer, ...(cursor ? { cursor } : {}) } as Json,
          { timeoutMs: 30_000 },
        );
        if (outcome.status !== "ok") throw new Error(outcome.status);
        const page = outcome.data as { entries: unknown[]; next?: string };
        rows.push(...page.entries);
        cursor = page.next;
      } while (cursor);
      return rows;
    };

    let journal = journalReader();
    let held: Partial<WindowSnapshot> = {};
    try {
      rename();
      for (let n = 0; n < 1500; n++) add();
      for (let step = 0; step < 150; step++) {
        for (let more = 1 + pick(3); more > 0; more--)
          writes[pick(writes.length)]!();
        expect(await store.flush(30_000), `step ${step}`).toBe(true);
        const fate = pick(20);
        // The window could not read, or was opened anew.
        if (fate === 0) held = { ...held, ...journal.fail() };
        if (fate === 1) [journal, held] = [journalReader(), {}];
        // The backend started again over the same files.
        if (fate === 2) {
          seen.restarts++;
          await client.close();
          client = await launch(state);
        }
        // The core's answer never reaches the desktop: the next ask is older.
        losing = fate === 3;
        const answer = structuredClone(
          await store.view(journal.known(), 30_000),
        ) as Record<string, unknown>;
        if (losing) {
          losing = false;
          seen.unread++;
          held = { ...held, ...journal.read(answer) };
          continue;
        }
        // The answer never reaches the window.
        if (fate === 4) {
          seen.lost++;
          continue;
        }
        // The core answered under the names the owner holds: nothing was
        // resolved here, which would name the rows by both.
        expect(answer.revision, `step ${step}`).not.toContain("/");
        if (answer.delta) seen.delta++;
        else if (answer.entries) seen.full++;
        else seen.held++;
        held = { ...held, ...journal.read(answer) };
        const {
          revision: _,
          since: __,
          delta: ___,
          entries: ____,
          ...rest
        } = (await store.view("", 30_000)) as Record<string, unknown>;
        const expected = journalReader().read(
          structuredClone({ ...rest, entries: await whole() }),
        );
        expect(held, `step ${step}`).toStrictEqual(expected);
      }
    } finally {
      await client.close();
    }
    // Each way was taken, and most changes crossed as a delta both times.
    expect(seen.delta).toBeGreaterThan(40);
    expect(seen.coreDelta).toBeGreaterThan(40);
    for (const way of Object.values(seen)) expect(way).toBeGreaterThan(0);
  },
  180_000,
);
