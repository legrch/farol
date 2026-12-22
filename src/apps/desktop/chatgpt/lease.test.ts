import { randomUUID } from "node:crypto";
import os from "node:os";
import { afterEach, describe, expect, it } from "vitest";

import { journalUnderPromotionLease, PromotionPendingRefusal } from "./lease";
import { PrivateChatGptTaskJournal } from "./journal";
import { LiveTaskRegistry } from "../live-task-registry";
import { desktopStatePaths } from "../../../../apps/desktop/host/paths";
import {
  racingLeaseGuard,
  releaseLeaseFixtures,
  stealLease,
  userData,
} from "../../../../tests/support/lease";

afterEach(releaseLeaseFixtures);

/**
 * The real journal `main.ts` builds, on a real private directory under the
 * same user-data root the lease lives in — the same layout
 * `desktopStatePaths().chatGptTaskJournal` names.
 */
function journalFor(root: string): PrivateChatGptTaskJournal {
  return new PrivateChatGptTaskJournal({
    root: desktopStatePaths({ userData: root, tmpdir: os.tmpdir() })
      .chatGptTaskJournal,
  });
}

describe("promotion lease: every durable write is fenced, not only the entry", () => {
  // The ChatGPT one-shot journal. `journalUnderPromotionLease` (in
  // `chatgpt-journal-lease.ts`) is the function `main.ts` calls at all four
  // journal call sites, and `work` IS the durable journal write, so the
  // fence sits immediately before it and a stolen lease refuses before the
  // write runs.
  //
  // S35-H1R2: these used to drive a test-local replica of that wrapper over
  // a mocked journal, which proved the replica fenced and said nothing
  // about the production call path. The real function, the real
  // `PrivateChatGptTaskJournal` on a real private directory, the real
  // registry and the real second process are all here now; the journal file
  // on disk is the evidence that no obligation was recorded.
  it("S35-H1R2 a journal prepare under a stolen lease refuses with CHATGPT_TASK_PROMOTION_PENDING and writes no record", async () => {
    const root = await userData();
    const journal = journalFor(root);
    const operationId = randomUUID();
    const guard = racingLeaseGuard(root, () => stealLease(root));
    const registry = new LiveTaskRegistry(5, guard);

    const refusal = await journalUnderPromotionLease(registry, () =>
      journal.prepare({ operationId, kind: "readonly" }),
    ).then(
      () => null,
      (error: unknown) => error,
    );

    // The exact refusal `main.ts` maps to `CHATGPT_TASK_PROMOTION_PENDING`
    // — by class, because that is what the call sites branch on.
    expect(refusal).toBeInstanceOf(PromotionPendingRefusal);
    expect((refusal as Error).message).toBe("CHATGPT_TASK_PROMOTION_PENDING");
    // Nothing was prepared: a promotion's drain check finds no
    // `CHATGPT_DISPATCH_PREPARED` obligation left behind by this attempt.
    expect(await journal.load()).toBeNull();
    // Two checks: the entry one (which passed) and the fence immediately
    // before the durable write (which refused).
    expect(guard.verifies()).toBe(2);
  });

  it("S35-H1R2 control: the same journal prepare lands when nobody steals the lease", async () => {
    const root = await userData();
    const journal = journalFor(root);
    const operationId = randomUUID();
    const guard = racingLeaseGuard(root, null);
    const registry = new LiveTaskRegistry(5, guard);

    await expect(
      journalUnderPromotionLease(registry, () =>
        journal.prepare({ operationId, kind: "readonly" }),
      ),
    ).resolves.toBeUndefined();

    expect(await journal.load()).toMatchObject({
      operationId,
      kind: "readonly",
      phase: "prepared",
    });
    expect(guard.verifies()).toBe(2);
  });

  // S35-H1R: the journal has TWO durable writes under the same wrapper —
  // `prepare` (`CHATGPT_DISPATCH_PREPARED`) and `markDispatchIntent`
  // (`CHATGPT_DELIVERY_PENDING`). Both are obligations a promotion's drain
  // check refuses on, so both must be fenced; only the first one was
  // covered here. The second write happens later in the same task, with
  // the window between its entry check and its write just as open.
  it("S35-H1R a dispatch-intent write under a stolen lease refuses and leaves the record prepared", async () => {
    const root = await userData();
    const journal = journalFor(root);
    const operationId = randomUUID();
    // The task's first durable write already landed; this is the second
    // one, which `main.ts` makes immediately before submission.
    await journal.prepare({ operationId, kind: "readonly" });
    const guard = racingLeaseGuard(root, () => stealLease(root));
    const registry = new LiveTaskRegistry(5, guard);

    const refusal = await journalUnderPromotionLease(registry, () =>
      journal.markDispatchIntent(operationId),
    ).then(
      () => null,
      (error: unknown) => error,
    );

    expect(refusal).toBeInstanceOf(PromotionPendingRefusal);
    expect((refusal as Error).message).toBe("CHATGPT_TASK_PROMOTION_PENDING");
    // Still merely prepared: no `CHATGPT_DELIVERY_PENDING` obligation was
    // recorded for a turn this process is not going to submit.
    expect(await journal.load()).toMatchObject({
      operationId,
      phase: "prepared",
    });
    expect(guard.verifies()).toBe(2);
  });

  it("S35-H1R control: the same dispatch-intent write lands when nobody steals the lease", async () => {
    const root = await userData();
    const journal = journalFor(root);
    const operationId = randomUUID();
    await journal.prepare({ operationId, kind: "readonly" });
    const guard = racingLeaseGuard(root, null);
    const registry = new LiveTaskRegistry(5, guard);

    await expect(
      journalUnderPromotionLease(registry, () =>
        journal.markDispatchIntent(operationId),
      ),
    ).resolves.toBeUndefined();

    expect(await journal.load()).toMatchObject({
      operationId,
      phase: "dispatch_intent",
    });
    expect(guard.verifies()).toBe(2);
  });
});
