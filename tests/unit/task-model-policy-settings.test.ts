import fs from "node:fs/promises";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import {
  RuledConfigurationService as ProductConfigurationService,
  stopSettingsCores,
} from "../support/rules";
import type { TaskModelPolicyResolver } from "../../apps/desktop/bridge/task/policy";
import { fixtureTaskModelPolicy, taskPolicy } from "../fixtures/task-policy";
import { profileParent } from "../support/settings";

const roots: string[] = [];
afterEach(async () => {
  await stopSettingsCores();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function fixture(resolve?: TaskModelPolicyResolver) {
  const root = await fs.mkdtemp(
    path.join(profileParent(), "farol-task-model-settings-"),
  );
  roots.push(root);
  const store = new ProductSettingsStore({ root: path.join(root, "state") });
  const owner = new ProductConfigurationService(
    store,
    resolve ? { taskModelPolicy: resolve } : {},
  );
  await owner.initialize();
  const initial = owner.snapshot();
  if (initial.status !== "ready")
    throw new Error("settings fixture unavailable");
  await owner.seed({
    ...initial.settings,
    tasks: taskPolicy(),
    revision: initial.settings.revision + 1,
  });
  const saved = () =>
    fs.readFile(path.join(root, "state", "config.json"), "utf8");
  return { owner, saved };
}

describe("selected Task policy settings boundary", () => {
  it("refuses valid config when the Go policy port is absent", async () => {
    const { owner, saved } = await fixture();
    const before = await saved();
    await expect(owner.resolveTaskModel({ harness: "codex" })).resolves.toEqual(
      { status: "unavailable" },
    );
    await expect(saved()).resolves.toBe(before);
  });

  it("keeps the original Go loss unavailable and never retries or writes", async () => {
    const resolve = vi.fn(async () => {
      throw new Error("original reply lost");
    });
    const { owner, saved } = await fixture(resolve);
    const before = await saved();
    await expect(owner.resolveTaskModel({})).resolves.toEqual({
      status: "unavailable",
    });
    expect(resolve).toHaveBeenCalledOnce();
    await expect(saved()).resolves.toBe(before);
  });

  it("captures requests before joining the queue and excludes settings writes during Go resolution", async () => {
    let release!: () => void;
    let enter!: () => void;
    const entered = new Promise<void>((resolve) => {
      enter = resolve;
    });
    const wait = new Promise<void>((resolve) => {
      release = resolve;
    });
    const resolve = vi.fn<TaskModelPolicyResolver>(
      async (revision, config, request) => {
        enter();
        await wait;
        return fixtureTaskModelPolicy(revision, config, request);
      },
    );
    const { owner } = await fixture(resolve);
    const sent = vi.fn();
    owner.intercept = (kind, send) => {
      sent(kind);
      return send();
    };
    const before = owner.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    const requested = { effort: "high" };
    const selection = owner.resolveTaskModel(requested);
    requested.effort = "low";
    await entered;
    const write = owner.updateGeneral({
      ...before.settings.general,
      openAtLaunch: "settings",
    });
    await Promise.resolve();
    expect(sent).not.toHaveBeenCalled();
    release();
    await expect(selection).resolves.toMatchObject({
      status: "ready",
      selection: { effort: "high" },
    });
    expect((await write).ok).toBe(true);
    expect(resolve).toHaveBeenCalledExactlyOnceWith(
      before.settings.revision,
      before.settings.tasks,
      { effort: "high" },
    );
    expect(sent).toHaveBeenCalledExactlyOnceWith("general");
  });

  it("rejects an old Go reply once a newer document is shown", async () => {
    let release!: () => void;
    let enter!: () => void;
    const entered = new Promise<void>((resolve) => {
      enter = resolve;
    });
    const wait = new Promise<void>((resolve) => {
      release = resolve;
    });
    const resolve: TaskModelPolicyResolver = async (...args) => {
      enter();
      await wait;
      return fixtureTaskModelPolicy(...args);
    };
    const { owner } = await fixture(resolve);
    const selection = owner.resolveTaskModel({});
    await entered;
    // A write outside this service's queue, as Go's own writes are.
    const written = await owner.core!.documents.change(
      "visitStep",
      new Date().toISOString(),
      JSON.stringify({ step: "chatgpt" }),
    );
    expect(written.status).toBe("done");
    release();
    await expect(selection).resolves.toEqual({ status: "unavailable" });
  });
});
