import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import {
  staleSentence,
  travelAllowed,
  updateButton,
  versionDetails,
} from "./model";

const window = (change: object) => change as unknown as WindowSnapshot;
const update = (change: object) =>
  change as unknown as WindowSnapshot["update"];

describe("the update button", () => {
  it("is absent while there is nothing to say", () => {
    expect(updateButton(update({ phase: "idle" }))).toBeNull();
  });
  it("names the version and an unseen notice", () => {
    expect(
      updateButton(
        update({
          phase: "available",
          version: "v1.2.3-owner.beta.4",
          notice: { seen: false },
        }),
      ),
    ).toMatchObject({
      name: "Update available, not seen yet",
      title: "Update available: v1.2.3 beta 4, not seen yet",
      description: "Version v1.2.3 beta 4",
      version: "v1.2.3 beta 4",
      icon: "download",
      unseen: true,
    });
  });
  it("describes no version after a failure", () => {
    expect(updateButton(update({ phase: "failed" }))).toMatchObject({
      title: "Update needs attention",
      description: undefined,
      version: null,
      icon: "attention",
      unseen: false,
    });
  });
});

it("tells the installed build", () => {
  expect(versionDetails(window({}))).toBeNull();
  const details = versionDetails(
    window({
      environment: "dev",
      installedVersion: {
        version: "1.0.0",
        builtAt: "2026-10-02T20:00:00.000Z",
        sourceCommit: "1".repeat(40),
        sourceDirty: true,
      },
    }),
  )!;
  expect(details.text).toContain("Farol 1.0.0 · Dev");
  expect(details.text).toContain(`Source ${"1".repeat(12)} (dirty)`);
});

it("travels the chat page's history only over its own task", () => {
  const chat = {
    destination: { area: "chatgpt", taskId: "t" },
    back: false,
    forward: false,
  };
  const page = { taskId: "t", back: true, forward: false };
  expect(travelAllowed(window({ ...chat, browserHistory: page }))).toEqual({
    back: true,
    forward: false,
  });
  expect(
    travelAllowed(
      window({ ...chat, browserHistory: { ...page, taskId: "o" } }),
    ),
  ).toEqual({ back: false, forward: false });
});

it("leaves a stale window to the engine only when it was just read", () => {
  expect(staleSentence(window({ status: "current" }))).toBeNull();
  expect(staleSentence(window({ status: "starting" }))).toBe(
    "Connecting to Farol…",
  );
  const stopped = { status: "stale", engine: "stopped" };
  expect(staleSentence(window(stopped))).toBeNull();
  expect(staleSentence(window({ ...stopped, readFailed: true }))).toContain(
    "State is stale.",
  );
});
