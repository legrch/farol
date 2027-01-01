import fs from "node:fs/promises";
import path from "node:path";
import { afterEach, afterAll, beforeAll, describe, expect, it } from "vitest";
import { ProductSettingsStore } from "../support/settings";
import {
  RuledConfigurationService as ProductConfigurationService,
  buildEngine,
  stopSettingsCores,
} from "../support/rules";
import { writeSettings, profileParent } from "../support/settings";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";

let engine: ReturnType<typeof buildEngine>;
let directory: string;
beforeAll(async () => {
  directory = await fs.mkdtemp(
    path.join(profileParent(), "farol-evidence-core-"),
  );
  engine = buildEngine(directory, fixtureBuildId);
}, 300_000);
afterAll(async () => {
  if (directory) await fs.rm(directory, { recursive: true, force: true });
});

const roots: string[] = [];
afterEach(async () => {
  await stopSettingsCores();
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});
// Even a refusal may restart the core and advance the publication counters.
function evidence(service: ProductConfigurationService) {
  const reply = service.snapshot();
  if (reply.status !== "ready") throw new Error("Missing settings");
  return { settings: reply.settings, assessment: reply.assessment };
}

async function fixture() {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(profileParent(), "farol-setup-evidence-")),
  );
  roots.push(root);
  const store = new ProductSettingsStore({ root: path.join(root, "state") });
  const settings = guidedSettingsFixture();
  settings.computer.workspaces.push({
    ...structuredClone(settings.computer.workspaces[0]!),
    workspaceId: "00000000-0000-4000-8000-000000000099",
    root: path.join(root, "another-project"),
    accessCheck: null,
  });
  writeSettings(path.join(root, "state"), settings);
  const service = new ProductConfigurationService(store, {
    now: () => "2026-09-23T18:00:00.000Z",
  });
  service.engine = engine;
  await service.initialize();
  return { root, store, service, settings };
}

describe("durable setup evidence, without changing workspace authority", () => {
  it.each(["verification", "folder access"] as const)(
    "persists only the issued %s identity and never attributes an old or another check to it",
    async (kind) => {
      const { service, settings, store } = await fixture();
      const target = settings.computer.workspaces[0]!;
      const priorId = "00000000-0000-4000-8000-000000000090";
      const issuedId = "00000000-0000-4000-8000-000000000091";
      const otherId = "00000000-0000-4000-8000-000000000092";
      const prior = await service.recordFolderAccessCheck(
        target.workspaceId,
        settings.computer.generation,
        fixtureBuildId,
        target.rootIdentity!,
        true,
        priorId,
      );
      if (!prior.ok || prior.snapshot.status !== "ready")
        throw new Error("fixture prior check failed");
      const before = prior.snapshot.settings;
      const confirms = (saved: typeof before) => {
        const snapshot = service.snapshot();
        const folder = saved.computer.workspaces[0]!;
        return (
          folder.accessCheck?.checkId === issuedId &&
          snapshot.status === "ready" &&
          snapshot.assessment?.folders[0]?.checked === true &&
          (kind === "folder access" ||
            (saved.setup.computer.verified?.workspaceId ===
              target.workspaceId &&
              saved.setup.computer.verified.configRevision ===
                before.computer.generation &&
              saved.setup.computer.verified.buildId === fixtureBuildId &&
              saved.setup.computer.reachable === "reachable" &&
              !saved.setup.computer.outcomeUnknown))
        );
      };
      // This request never reaches the native check. Reopening unchanged
      // durable settings must not turn the prior success into its receipt.
      const unchanged = await store.loadExisting();
      expect(confirms(unchanged!)).toBe(false);
      const record = (checkId: string) =>
        kind === "folder access"
          ? service.recordFolderAccessCheck(
              target.workspaceId,
              before.computer.generation,
              fixtureBuildId,
              target.rootIdentity!,
              true,
              checkId,
            )
          : service.recordComputerVerification(
              target.workspaceId,
              {
                profile: "computer.local.read/1",
                runtimeGeneration: "fixture-runtime",
                buildId: fixtureBuildId,
                protocol: "readonly-workspace/1",
              },
              {
                rootIdentity: target.rootIdentity!,
                expectedGeneration: before.computer.generation,
                expectedRoot: target.root,
                checkId,
              },
            );
      expect((await record(otherId)).ok).toBe(true);
      const other = await store.loadExisting();
      expect(other!.computer.workspaces[0]!.accessCheck?.checkId).toBe(otherId);
      expect(confirms(other!)).toBe(false);
      expect((await record(issuedId)).ok).toBe(true);
      const issued = await store.loadExisting();
      expect(issued!.computer.workspaces[0]!.accessCheck?.checkId).toBe(
        issuedId,
      );
      expect(confirms(issued!)).toBe(true);
      const restarted = new ProductConfigurationService(store);
      restarted.engine = engine;
      await restarted.initialize();
      expect(restarted.snapshot()).toMatchObject({
        status: "ready",
        settings: issued,
      });
      const frozen = evidence(service);
      expect((await record("not-a-check-id")).ok).toBe(false);
      expect(evidence(service)).toEqual(frozen);
    },
  );

  it("checks another folder without changing the selected witness or grant generation", async () => {
    const { service, settings, store } = await fixture();
    const other = settings.computer.workspaces[1]!;
    const result = await service.recordFolderAccessCheck(
      other.workspaceId,
      settings.computer.generation,
      fixtureBuildId,
      other.rootIdentity!,
      true,
    );
    expect(result.ok).toBe(true);
    if (result.snapshot.status !== "ready") throw new Error("missing snapshot");
    expect(result.snapshot.settings.computer.generation).toBe(
      settings.computer.generation,
    );
    expect(result.snapshot.settings.setup.computer.verified).toEqual(
      settings.setup.computer.verified,
    );
    expect(
      result.snapshot.settings.computer.workspaces.map((folder) => [
        folder.workspaceId,
        folder.root,
        folder.access,
      ]),
    ).toEqual(
      settings.computer.workspaces.map((folder) => [
        folder.workspaceId,
        folder.root,
        folder.access,
      ]),
    );
    expect(result.snapshot.assessment?.folders).toEqual(
      settings.computer.workspaces.map(({ workspaceId }) =>
        expect.objectContaining({ workspaceId, checked: true }),
      ),
    );
    const reloaded = new ProductConfigurationService(store);
    reloaded.engine = engine;
    await reloaded.initialize();
    expect(evidence(reloaded)).toEqual({
      settings: result.snapshot.settings,
      assessment: result.snapshot.assessment,
    });
  });
  it("persists a failed check instead of falling back to a green legacy witness", async () => {
    const { service, settings, store } = await fixture();
    const first = settings.computer.workspaces[0]!;
    const failed = await service.recordFolderAccessCheck(
      first.workspaceId,
      settings.computer.generation,
      fixtureBuildId,
      first.rootIdentity!,
      false,
    );
    expect(failed.ok).toBe(true);
    const persisted = await store.loadExisting();
    if (!persisted) throw new Error("missing settings");
    expect(persisted.setup.computer.verified).toEqual(
      settings.setup.computer.verified,
    );
    expect(failed.snapshot).toMatchObject({
      status: "ready",
      assessment: {
        folders: [
          expect.objectContaining({
            workspaceId: first.workspaceId,
            checked: false,
          }),
          expect.anything(),
        ],
      },
    });
  });
  // A stale device or inode is diagnostic under path-bound approval and is
  // covered by the renumbered-reboot tests below; generation and folder
  // identity still refuse.
  it.each(["generation", "unknown-folder"])(
    "refuses stale %s evidence without altering settings",
    async (field) => {
      const { service, settings } = await fixture();
      const first = settings.computer.workspaces[0]!;
      const identity = { ...first.rootIdentity! };
      if (field === "device") identity.device = "99";
      if (field === "inode") identity.inode = "99";
      const before = evidence(service);
      const result = await service.recordFolderAccessCheck(
        field === "unknown-folder"
          ? "00000000-0000-4000-8000-000000000088"
          : first.workspaceId,
        settings.computer.generation + (field === "generation" ? 1 : 0),
        fixtureBuildId,
        identity,
        true,
      );
      expect(result.ok).toBe(false);
      expect(evidence(service)).toEqual(before);
    },
  );
});

describe("path-bound approval keeps the saved root pair as diagnostic evidence", () => {
  it.each(["verification", "folder access"] as const)(
    "records %s after a renumbering reboot without rewriting the saved pair",
    async (kind) => {
      const { service, settings } = await fixture();
      const target = settings.computer.workspaces[0]!;
      const saved = target.rootIdentity!;
      // What the folder at the same path measures after the reboot.
      const renumbered = {
        device: String(Number(saved.device) + 2),
        inode: saved.inode,
      };
      const result =
        kind === "folder access"
          ? await service.recordFolderAccessCheck(
              target.workspaceId,
              settings.computer.generation,
              fixtureBuildId,
              renumbered,
              true,
            )
          : await service.recordComputerVerification(
              target.workspaceId,
              {
                profile: "computer.local.read/1",
                runtimeGeneration: "fixture-runtime",
                buildId: fixtureBuildId,
                protocol: "readonly-workspace/1",
              },
              {
                rootIdentity: renumbered,
                expectedGeneration: settings.computer.generation,
                expectedRoot: target.root,
              },
            );
      if (!result.ok || result.snapshot.status !== "ready")
        throw new Error(
          `renumbered ${kind} refused: ${JSON.stringify(result)}`,
        );
      const after = result.snapshot.settings.computer.workspaces.find(
        (workspace) => workspace.workspaceId === target.workspaceId,
      )!;
      expect(after.rootIdentity).toEqual(saved);
      expect(after.accessCheck?.rootIdentity).toEqual(saved);
    },
  );
});
