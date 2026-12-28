import { describe, expect, it } from "vitest";

import {
  QUIT_FORCE_GRACE_MS,
  createQuitProgress,
  presentQuitProgress,
  reduceQuitProgress,
  type QuitProgressStage,
} from "./progress";

const run = (stages: QuitProgressStage[]) =>
  stages.reduce(reduceQuitProgress, createQuitProgress());

describe("Quit progress shows only what the drain reports", () => {
  it("groups still-running owners in plain words", () => {
    const state = run([
      { stage: "drain-entered" },
      { stage: "collect-end", closers: 3 },
      { stage: "closer-begin", closer: 0, name: "connector" },
      { stage: "closer-begin", closer: 1, name: "live-task-saves" },
      { stage: "closer-begin", closer: 2, name: "live-task-saves" },
      {
        stage: "closer-end",
        closer: 1,
        name: "live-task-saves",
        result: "confirmed",
      },
    ]);
    const view = presentQuitProgress(state, 1_000);
    expect(view.lines).toEqual([
      "ChatGPT connection is stopping",
      "Task saving is stopping",
    ]);
    expect(view.footer).not.toMatch(/within|\bs\b/u);
  });

  it("names the update step only once the updater preparation runs", () => {
    const lines = (stages: Parameters<typeof run>[0]) =>
      presentQuitProgress(run(stages), 1_000).lines;
    // Preparation may still be waiting for a startup step.
    expect(lines([{ stage: "preparation-begin" }])).toEqual(["Finishing up"]);
    expect(
      lines([
        { stage: "preparation-begin" },
        { stage: "update-preparation-begin" },
      ]),
    ).toEqual(["Preparing the update"]);
    // The drain moved on without it.
    expect(
      lines([
        { stage: "preparation-begin" },
        { stage: "preparation-end", result: "timed-out" },
        { stage: "update-preparation-begin" },
      ]),
    ).toEqual(["Finishing up"]);
  });

  it("names the startup and attachment cleanup owners", () => {
    const state = run([
      { stage: "closer-begin", closer: 0, name: "startup" },
      { stage: "closer-begin", closer: 1, name: "attachment-staging" },
      { stage: "closer-end", closer: 0, name: "startup", result: "failed" },
    ]);
    expect(presentQuitProgress(state, 1_000).lines).toEqual([
      "Attachment cleanup is stopping",
      "Startup did not confirm it stopped",
    ]);
  });

  it("names a task save that did not confirm", () => {
    const failed = run([
      { stage: "closer-begin", closer: 0, name: "live-task-saves" },
      {
        stage: "closer-end",
        closer: 0,
        name: "live-task-saves",
        result: "failed",
      },
    ]);
    expect(presentQuitProgress(failed, 3_000).lines).toEqual([
      "Task saving did not confirm it stopped",
    ]);
  });

  it("names an owner that failed to confirm", () => {
    const failed = run([
      { stage: "closer-begin", closer: 0, name: "go-core" },
      { stage: "closer-end", closer: 0, name: "go-core", result: "failed" },
    ]);
    expect(presentQuitProgress(failed, 3_000).lines).toEqual([
      "Farol core did not confirm it stopped",
    ]);
  });

  it("maps unknown names to local helpers and never claims a reason", () => {
    const state = run([
      { stage: "closer-begin", closer: 0, name: "local-runtime-3" },
    ]);
    expect(presentQuitProgress(state, 10_000).lines).toEqual([
      "Local helper is stopping",
    ]);
  });

  it("updates one closer per event without copying the model", () => {
    const state = createQuitProgress();
    const closers = state.closers;
    reduceQuitProgress(state, {
      stage: "closer-begin",
      closer: 0,
      name: "connector",
    });
    reduceQuitProgress(state, {
      stage: "closer-end",
      closer: 0,
      name: "connector",
      result: "confirmed",
    });
    expect(state.closers).toBe(closers);
    expect(presentQuitProgress(state, 1_000).lines).toEqual(["Finishing up"]);
  });

  it("offers Force Quit only after the grace period and promises no duration", () => {
    const state = run([
      { stage: "closer-begin", closer: 0, name: "connector" },
    ]);
    const early = presentQuitProgress(state, QUIT_FORCE_GRACE_MS - 1);
    const late = presentQuitProgress(state, QUIT_FORCE_GRACE_MS);
    expect(early.force).toBe(false);
    expect(late.force).toBe(true);
    // The old window told the owner Farol closes "within" about a minute.
    expect(JSON.stringify([early, late])).not.toMatch(/within|minute/u);
    expect(late.footer).toContain("Force Quit");
    expect(late.lines).toEqual(["ChatGPT connection is stopping"]);
  });
});
