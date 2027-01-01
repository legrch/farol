import { mkdtemp, readFile, rm } from "node:fs/promises";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { ProductSettingsStore, unordered } from "../support/settings";
import { RuledConfigurationService, stopSettingsCore } from "../support/rules";
import {
  ProductConfigurationCommandSchema,
  ProductSettingsSchema,
} from "../../apps/desktop/ipc/configuration/contract";
import { ownerSettingsComputerApproval } from "../support/approval";
import { profileParent } from "../support/settings";

// The file policy and folder choices over the real Go writer. The order around
// a write (withdraw, save, readback, publish) is Go's own and tested there.
const roots: string[] = [];
const services: RuledConfigurationService[] = [];
afterEach(async () => {
  for (const service of services.splice(0))
    if (service.core) await stopSettingsCore(service.core);
  for (const root of roots.splice(0))
    await rm(root, { recursive: true, force: true });
});

async function fixture() {
  const root = await mkdtemp(path.join(profileParent(), "farol-publication-"));
  roots.push(root);
  const service = new RuledConfigurationService(
    new ProductSettingsStore({ root }),
    { homeDirectory: "/synthetic/home" },
  );
  services.push(service);
  await service.initialize();
  const settings = () => {
    const snapshot = service.snapshot();
    if (snapshot.status !== "ready") throw new Error("fixture");
    return snapshot.settings;
  };
  const bytes = () => readFile(path.join(root, "config.json"), "utf8");
  return { service, settings, bytes };
}
const workspace = {
  root: "/synthetic/work",
  label: "Work",
  rootIdentity: { device: "1", inode: "2" },
};

describe("settings changes that move the Computer approval", () => {
  it("keeps missing file policy legacy and rejects unknown caller choices", async () => {
    const f = await fixture();
    const before = f.service.snapshot();
    const saved = await f.bytes();
    expect(f.settings().computer.filePolicy ?? "").toBe("");
    expect(ownerSettingsComputerApproval(f.settings(), 0)).not.toHaveProperty(
      "filePolicy",
    );
    expect(
      ProductSettingsSchema.safeParse({
        ...f.settings(),
        computer: { ...f.settings().computer, filePolicy: "full-access" },
      }).success,
    ).toBe(false);
    const workspaceId = "00000000-0000-4000-8000-000000000001";
    const guide = {
      kind: "computer.guide-folder",
      operationId: "00000000-0000-4000-8000-000000000002",
      workspaceId,
      folderIds: [workspaceId],
      buildId: "a".repeat(64),
      generation: 1,
      connectorGeneration: 1,
      credential: "missing",
      filePolicy: "approved-roots-v1",
    };
    expect(ProductConfigurationCommandSchema.parse(guide)).toEqual(guide);
    expect(
      ProductConfigurationCommandSchema.safeParse({
        ...guide,
        filePolicy: "full-access",
      }).success,
    ).toBe(false);
    expect(
      (await f.service.updateComputerFilePolicy("full-access" as never)).ok,
    ).toBe(false);
    expect((await f.service.updateComputerFilePolicy("")).ok).toBe(true);
    expect(unordered(f.service.snapshot())).toEqual(unordered(before));
    await expect(f.bytes()).resolves.toBe(saved);
  });

  it("moves the file-policy generation without clearing grants or credentials", async () => {
    const f = await fixture();
    await f.service.addReadonlyWorkspace(workspace);
    const before = f.settings();
    const result =
      await f.service.updateComputerFilePolicy("approved-roots-v1");
    expect(result.ok).toBe(true);
    const next = f.settings();
    expect(next.computer.generation).toBe(before.computer.generation + 1);
    expect(next.computer.workspaces).toEqual(before.computer.workspaces);
    expect(next.computer.commands).toBe(before.computer.commands);
    expect(next.connectors.secureMcp.credential).toBe(
      before.connectors.secureMcp.credential,
    );
    expect(next.connectors.secureMcp.tunnelId).toBe(
      before.connectors.secureMcp.tunnelId,
    );
    expect(next.setup.computer.verified).toBeNull();
    expect(next.setup.computer.reachable).toBe("unknown");
    expect(ownerSettingsComputerApproval(next, 0).filePolicy).toBe(
      "approved-roots-v1",
    );
    const saved = await f.bytes();
    expect(
      (await f.service.updateComputerFilePolicy("approved-roots-v1")).ok,
    ).toBe(true);
    await expect(f.bytes()).resolves.toBe(saved);
  });

  it("writes one of two identical concurrent choices", async () => {
    const f = await fixture();
    const before = f.settings().revision;
    const result = await Promise.all([
      f.service.updateComputerFilePolicy("approved-roots-v1"),
      f.service.updateComputerFilePolicy("approved-roots-v1"),
    ]);
    expect(result.every((r) => r.ok)).toBe(true);
    expect(f.settings().revision).toBe(before + 1);
  });

  it("writes nothing for an approval that does not move or a folder that is not one", async () => {
    const f = await fixture();
    await f.service.addReadonlyWorkspace(workspace);
    const saved = await f.bytes();
    expect((await f.service.addReadonlyWorkspace(workspace)).ok).toBe(true);
    expect(
      (await f.service.addReadonlyWorkspace({ root: "relative" } as never)).ok,
    ).toBe(false);
    await expect(f.bytes()).resolves.toBe(saved);
  });

  it("does not replace the attached writer", async () => {
    const f = await fixture();
    expect(() => f.service.attachDocuments(undefined as never)).toThrow(
      "COMPUTER_AUTHORITY_ALREADY_BOUND",
    );
  });
});
