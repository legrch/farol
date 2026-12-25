// A live task whose saves fail stays visible as unconfirmed and fails closed.
// The built application and its Go core run hidden over a disposable profile;
// the provider is the loopback ChatGPT page. The fault is real: the directory
// of the task registry is made read-only, so Go cannot write its next record.
import assert from "node:assert/strict";
import fs from "node:fs/promises";
import path from "node:path";
import { runLiveTaskLane, until } from "./lib/live-task-application.mjs";

const { clean } = await runLiveTaskLane(
  "persistence-fault",
  async (profile) => {
    // Home names a task that needs attention only once Setup is finished.
    const first = await profile.launch();
    await first.signIn();
    await profile.quit();
    await profile.finishSetup();

    const app = await profile.launch();
    await app.signIn();
    const created = await app.task({ kind: "task.create-chatgpt" });
    assert.equal(created.ok, true, JSON.stringify(created));
    const taskId = created.selectedTaskId;
    const surface = await app.surfaceOf(taskId);
    const shown = async () =>
      (await app.tasks()).find((task) => task.taskId === taskId);
    const { label } = await shown();

    // The admission is on disk. From here every save fails: the Go owner cannot
    // create its temporary file beside the record.
    const directory = path.join(profile.stateRoot, "live-tasks");
    const record = path.join(directory, "live-tasks.json");
    const saved = await fs.readFile(record, "utf8");
    const files = await fs.readdir(directory);
    const durable = JSON.parse(saved);
    assert.equal(durable.tasks.length, 1);
    assert.equal(durable.tasks[0].taskId, taskId);
    assert.equal(durable.tasks[0].label, label);
    assert.equal(durable.tasks[0].lifecycle, "idle");
    assert.equal(durable.tasks[0].conversationUrl, null);
    await fs.chmod(directory, 0o500);
    try {
      await assert.rejects(
        fs.writeFile(path.join(directory, "probe"), ""),
        { code: "EACCES" },
        "PERSISTENCE_FAULT_NOT_EFFECTIVE",
      );

      // An idle task's conversation gets its address: the first failed save.
      await app.inSurface(
        surface.id,
        `history.replaceState(null, "", ${JSON.stringify(`/chatgpt/c/${taskId}`)})`,
      );
      await until(
        async () => (await shown()).lifecycle === "outcome_unknown",
        "UNSAVED_ADDRESS_SHOWN_AS_UNKNOWN",
      );
      const { window } = app;
      await window.getByRole("button", { name: "Home", exact: true }).click();
      const row = window
        .locator(".home-attention .home-row")
        .filter({ hasText: label });
      await row.getByText("Result unconfirmed", { exact: true }).waitFor();

      // The provider goes on: a turn runs and ends. Its lifecycle cannot be saved
      // either, so the task may not read as running or idle again.
      await app.inSurface(
        surface.id,
        `(() => {
        const composer = document.querySelector("#prompt-textarea");
        composer.textContent = "Farol live persistence failure canary";
        composer.dispatchEvent(new Event("input", { bubbles: true }));
        document.querySelector('[data-testid="send-button"]').click();
      })()`,
      );
      const page = await until(async () => {
        const state = await app.inSurface(
          surface.id,
          `({
          submits: window.__farolSubmitCount,
          stopHidden: document.querySelector('[data-testid="stop-button"]').hidden,
          answer: document.querySelector('[data-message-author-role="assistant"]')?.textContent ?? "",
        })`,
        );
        assert.notEqual((await shown()).lifecycle, "running");
        return state.stopHidden && state.answer.length > 0 && state;
      }, "PROVIDER_ANSWER_COMPLETE");
      assert.equal(page.submits, 1);
      assert.equal((await shown()).lifecycle, "outcome_unknown");
      await row.getByText("Result unconfirmed", { exact: true }).waitFor();

      const rename = await app.task({
        kind: "task.rename",
        taskId,
        label: "Must not look durable",
      });
      assert.equal(rename.ok, false);
      assert.equal(rename.error, "TASK_STATE_UNAVAILABLE");
      const after = await shown();
      assert.equal(after.label, label);
      assert.equal(after.lifecycle, "outcome_unknown");
      assert.equal(await fs.readFile(record, "utf8"), saved);

      // Quit says that the saves are not confirmed instead of ending as clean.
      await profile.quit(["live-task-saves"]);
      assert.equal(await fs.readFile(record, "utf8"), saved);
      assert.deepEqual(await fs.readdir(directory), files);
    } finally {
      await fs.chmod(directory, 0o700);
    }
    return {
      status: "PASS",
      evidence: "SIMULATED_FAULT",
      fault: "live task directory is read-only after the initial admission",
      cases: [
        "conversation-url-save-failure-is-visible",
        "lifecycle-save-failure-is-outcome-unknown",
        "later-mutation-fails-closed",
        "last-durable-snapshot-is-not-advanced",
      ],
    };
  },
);
process.stdout.write(
  `Live task persistence fault: ${clean ? "PASS" : "FAIL"}\n`,
);
