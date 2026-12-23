import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ZodError } from "zod";

import table from "../../../../tests/fixtures/chatgpt-task-journal.json" with { type: "json" };
import { PrivateChatGptTaskJournal } from "./journal";
import { MAX_CHATGPT_TASK_JOURNAL_BYTES } from "./record";

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function temporaryRoot(): Promise<string> {
  const root = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-chatgpt-journal-"),
  );
  roots.push(root);
  return root;
}

describe("private ChatGPT task journal", () => {
  it("refuses an insecure shared state root without changing its permissions", async () => {
    const root = await temporaryRoot();
    await fs.chmod(root, 0o755);
    const operationId = randomUUID();
    const attempt = new PrivateChatGptTaskJournal({
      root,
      deepTestOperationId: operationId,
    });
    await expect(
      attempt.prepare({ operationId, kind: "readonly" }),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_UNSAFE");
    expect((await fs.stat(root)).mode & 0o777).toBe(0o755);
  });
  it("keeps independent flat attempts without replacing legacy or prior unknown records", async () => {
    const root = await temporaryRoot();
    const legacy = new PrivateChatGptTaskJournal({ root });
    const prior = randomUUID();
    await legacy.prepare({ operationId: prior, kind: "readonly" });
    const before = await fs.readFile(
      path.join(root, "chatgpt-task-journal.json"),
    );
    const firstId = randomUUID();
    const first = new PrivateChatGptTaskJournal({
      root,
      deepTestOperationId: firstId,
    });
    await first.prepare({ operationId: firstId, kind: "readonly" });
    await first.markDispatchIntent(firstId);
    expect(await first.reconcileAfterRestart()).toMatchObject({
      result: { state: "outcome_unknown" },
    });
    await first.acknowledgeDelivery(firstId);
    await expect(
      first.prepare({ operationId: firstId, kind: "readonly" }),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_ACTIVE");
    const secondId = randomUUID();
    await new PrivateChatGptTaskJournal({
      root,
      deepTestOperationId: secondId,
    }).prepare({ operationId: secondId, kind: "readonly" });
    expect(await first.load()).toMatchObject({
      phase: "delivery_acknowledged",
      result: { state: "outcome_unknown" },
    });
    expect(
      await fs.readFile(path.join(root, "chatgpt-task-journal.json")),
    ).toEqual(before);
    expect(
      () =>
        new PrivateChatGptTaskJournal({
          root,
          deepTestOperationId: "../escape",
        }),
    ).toThrow();
  });
  it("turns a restart after dispatch intent into one retained unknown result", async () => {
    const root = await temporaryRoot();
    const operationId = randomUUID();
    let now = 1_000;
    const first = new PrivateChatGptTaskJournal({ root }, { now: () => now });
    await first.prepare({ operationId, kind: "readonly" });
    now = 2_000;
    await first.markDispatchIntent(operationId);

    const restarted = new PrivateChatGptTaskJournal(
      { root },
      { now: () => 3_000 },
    );
    const recovered = await restarted.reconcileAfterRestart();

    expect(recovered).toMatchObject({
      operationId,
      kind: "readonly",
      phase: "result_retained",
      result: {
        state: "outcome_unknown",
        code: "CHATGPT_TASK_INTERRUPTED_AFTER_INTENT",
        deltaCount: 0,
        observedCharacters: 0,
      },
    });
    await expect(
      restarted.prepare({ operationId: randomUUID(), kind: "attachment" }),
    ).rejects.toThrow("CHATGPT_TASK_JOURNAL_ACTIVE");
  });

  it("redelivers a retained result until the renderer acknowledges it", async () => {
    const root = await temporaryRoot();
    const operationId = randomUUID();
    const first = new PrivateChatGptTaskJournal({ root });
    await first.prepare({ operationId, kind: "attachment" });
    await first.markDispatchIntent(operationId);
    await first.retainResult(operationId, {
      state: "completed",
      code: null,
      deltaCount: 3,
      observedCharacters: 147,
      attachmentCount: 2,
      totalBytes: 95,
      stagingCleanup: "removed",
    });

    const restarted = new PrivateChatGptTaskJournal({ root });
    const recovered = await restarted.reconcileAfterRestart();
    expect(recovered).toMatchObject({
      operationId,
      phase: "result_retained",
      result: { state: "completed", attachmentCount: 2 },
    });
    await restarted.acknowledgeDelivery(operationId);
    await expect(restarted.reconcileAfterRestart()).resolves.toBeNull();

    const serialized = await fs.readFile(
      path.join(root, "chatgpt-task-journal.json"),
      "utf8",
    );
    expect(serialized).not.toMatch(
      /prompt canary|answer canary|\/Users\/private|Bearer|cookie|token/iu,
    );
    expect((await fs.stat(root)).mode & 0o777).toBe(0o700);
    expect(
      (await fs.stat(path.join(root, "chatgpt-task-journal.json"))).mode &
        0o777,
    ).toBe(0o600);
  });

  it("drops an unsubmitted prepared preview after restart", async () => {
    const root = await temporaryRoot();
    const operationId = randomUUID();
    const first = new PrivateChatGptTaskJournal({ root });
    await first.prepare({ operationId, kind: "readonly" });

    const restarted = new PrivateChatGptTaskJournal({ root });
    await expect(restarted.reconcileAfterRestart()).resolves.toBeNull();
    await expect(
      restarted.prepare({ operationId: randomUUID(), kind: "readonly" }),
    ).resolves.toBeUndefined();
  });

  it("preserves the prior phase when an atomic commit fails", async () => {
    const root = await temporaryRoot();
    const operationId = randomUUID();
    const stable = new PrivateChatGptTaskJournal({ root });
    await stable.prepare({ operationId, kind: "readonly" });
    const beforeCommit = vi.fn().mockRejectedValue(new Error("disk full"));
    const interrupted = new PrivateChatGptTaskJournal(
      { root },
      { beforeCommit },
    );

    await expect(interrupted.markDispatchIntent(operationId)).rejects.toThrow(
      "disk full",
    );
    const loaded = await stable.load();
    expect(loaded).toMatchObject({ phase: "prepared", operationId });
  });

  it("refuses a journal past its decode bound before parsing it, even when the padded content is a valid record", async () => {
    const root = await temporaryRoot();
    const operationId = randomUUID();
    const journal = new PrivateChatGptTaskJournal({ root });
    await journal.prepare({ operationId, kind: "readonly" });
    const statePath = path.join(root, "chatgpt-task-journal.json");
    const record = await fs.readFile(statePath, "utf8");
    const paddedTo = (bytes: number) =>
      `${" ".repeat(bytes - Buffer.byteLength(record))}${record}`;

    expect(MAX_CHATGPT_TASK_JOURNAL_BYTES).toBe(64 * 1_024);
    await fs.writeFile(statePath, paddedTo(65 * 1_024), { mode: 0o600 });
    await expect(journal.load()).rejects.toThrow(
      "CHATGPT_TASK_JOURNAL_CORRUPT",
    );
    await fs.writeFile(statePath, paddedTo(MAX_CHATGPT_TASK_JOURNAL_BYTES), {
      mode: 0o600,
    });
    await expect(journal.load()).resolves.toMatchObject({
      operationId,
      phase: "prepared",
    });
  });

  it("rejects a symbolic-link journal", async () => {
    const root = await temporaryRoot();
    const outside = path.join(root, "outside.json");
    const stateRoot = path.join(root, "state");
    await fs.mkdir(stateRoot, { mode: 0o700 });
    await fs.writeFile(outside, "preserve\n", { mode: 0o600 });
    await fs.symlink(
      outside,
      path.join(stateRoot, "chatgpt-task-journal.json"),
    );
    const journal = new PrivateChatGptTaskJournal({ root: stateRoot });

    await expect(journal.load()).rejects.toThrow("CHATGPT_TASK_JOURNAL_UNSAFE");
    await expect(fs.readFile(outside, "utf8")).resolves.toBe("preserve\n");
  });
});

// The table the Go owner (modules/chat/app/services/operation and
// modules/chat/infra/repos/operation) is held to as well: the same clocks give
// the same bytes, and the same files the same verdicts.
describe("the ChatGPT journal as tests/fixtures/chatgpt-task-journal.json states it", () => {
  type Sequence = (typeof table.sequences)[number];
  type Step = Readonly<{
    do: string;
    at: string;
    id?: string;
    kind?: string;
    result?: unknown;
    expect: string;
    file?: string | null;
    outstanding?: string | null;
  }>;

  const fileName = (sequence: Sequence) =>
    sequence.journal === "deep"
      ? `deep-test-${sequence.attempt}.json`
      : "chatgpt-task-journal.json";

  function perform(journal: PrivateChatGptTaskJournal, step: Step) {
    const id = step.id!;
    switch (step.do) {
      case "prepare":
        return journal.prepare({ operationId: id, kind: step.kind as never });
      case "intent":
        return journal.markDispatchIntent(id);
      case "retain":
        return journal.retainResult(id, step.result as never);
      case "refuse":
        return journal.retainPreDispatchResult(id, step.result as never);
      case "acknowledge":
        return journal.acknowledgeDelivery(id);
      case "discard":
        return journal.discardPrepared(id);
      case "recover":
        return journal.reconcileAfterRestart();
      default:
        throw new Error(`unknown step ${step.do}`);
    }
  }

  async function read(target: string): Promise<string | null> {
    return fs.readFile(target, "utf8").catch((error: unknown) => {
      if ((error as NodeJS.ErrnoException).code === "ENOENT") return null;
      throw error;
    });
  }

  it.each(table.sequences)("$name", async (sequence) => {
    const root = await temporaryRoot();
    const target = path.join(root, fileName(sequence));
    let file: string | null = null;
    if ("seed" in sequence && sequence.seed !== undefined) {
      file = sequence.seed;
      await fs.writeFile(target, file, { mode: 0o600 });
    }
    for (const [index, step] of (sequence.steps as readonly Step[]).entries()) {
      const label = `step ${index + 1}, ${step.do}`;
      const journal = new PrivateChatGptTaskJournal(
        {
          root,
          ...("attempt" in sequence
            ? { deepTestOperationId: sequence.attempt }
            : {}),
        },
        { now: () => Date.parse(step.at) },
      );
      const outcome = perform(journal, step);
      if (step.expect === "ok") {
        const value = await outcome;
        if (step.do === "recover")
          expect(
            (value as { phase?: string } | null)?.phase ?? null,
            label,
          ).toBe(step.outstanding ?? null);
      } else if (step.expect === "invalid") {
        await expect(outcome, label).rejects.toBeInstanceOf(ZodError);
      } else {
        await expect(outcome, label).rejects.toThrow(step.expect);
      }
      if (step.file !== undefined) file = step.file;
      expect(await read(target), label).toBe(file);
    }
  });

  it.each(table.reading)("reads $name", async (vector) => {
    const root = await temporaryRoot();
    const target = path.join(root, "chatgpt-task-journal.json");
    const padding = "padding" in vector ? vector.padding! : 0;
    await fs.writeFile(target, vector.content + " ".repeat(padding), {
      mode: 0o600,
    });
    const loaded = new PrivateChatGptTaskJournal({ root }).load();
    if (vector.canonical === null) {
      await expect(loaded).rejects.toThrow("CHATGPT_TASK_JOURNAL_CORRUPT");
    } else {
      expect(`${JSON.stringify(await loaded, null, 2)}\n`).toBe(
        vector.canonical,
      );
    }
  });
});
