// The desktop over the real core, which alone writes the settings document:
// what each side does at a first run, between two callers, over a file it
// cannot read, without a core, and beside an installed update.
import fs from "node:fs/promises";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import type { Client } from "../../apps/desktop/bridge/client";
import { BridgeError } from "../../apps/desktop/bridge/errors";
import { createFolderCommands } from "../../apps/desktop/configuration/computer/folder";
import {
  ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import { DesktopGoCore } from "../../apps/desktop/core/host";
import { launchSettings } from "../../apps/desktop/core/launch";
import {
  acquirePromotionLease,
  releasePromotionLease,
} from "../../apps/desktop/update/lease";
import {
  goCoreExecutable,
  RuledConfigurationService,
  startSettingsCore,
  stopSettingsCore,
} from "../support/rules";
import { launchFolders } from "../support/connection";
import { firstSettings } from "../support/first-run";
import { openAdmission, openAuthority } from "../support/desktop-admission";
import {
  approving,
  openSettingsCore,
  OwnerConfigurationService,
  tellCore,
  profileParent,
} from "../support/settings";

const roots: string[] = [];
const services: RuledConfigurationService[] = [];
afterEach(async () => {
  for (const service of services.splice(0)) await service.stopCore();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function directory(): Promise<string> {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(profileParent(), "farol-switch-")),
  );
  roots.push(root);
  return root;
}

async function served(root: string): Promise<RuledConfigurationService> {
  const service = new RuledConfigurationService(
    new ProductSettingsStore({ root }),
  );
  services.push(service);
  await service.initialize();
  return service;
}

function ready(service: ProductConfigurationService) {
  const snapshot = service.snapshot();
  if (snapshot.status !== "ready")
    throw new Error(`settings are ${snapshot.error}`);
  return snapshot.settings;
}

const file = (root: string) => path.join(root, "config.json");
const bytes = (root: string) => fs.readFile(file(root), "utf8");
const rail = (service: ProductConfigurationService) =>
  service.updateGeneral({
    ...ready(service).general,
    sidebarDefault: "rail",
  });

describe("a first run", () => {
  it("shows no document before the core and then the one Go made and saved", async () => {
    const root = await directory();
    const store = new ProductSettingsStore({ root });
    const before = new ProductConfigurationService(store);
    await before.initialize();
    expect(() => ready(before)).toThrow("SETTINGS_NOT_FOUND");
    await expect(fs.readdir(root)).resolves.toEqual([]);

    const core = await startSettingsCore(
      root,
      launchSettings(before).computerId(),
    );
    try {
      before.attachDocuments(core.documents);
      await core.documents.publish();
      const shown = ready(before);
      expect(shown).toEqual(firstSettings(shown.computer.computerId));
      expect(JSON.parse(await bytes(root))).toEqual(shown);
      expect((await fs.stat(file(root))).mode & 0o777).toBe(0o600);
    } finally {
      await stopSettingsCore(core);
    }
  });
});

describe("an approval Go withdraws around its own write", () => {
  it("reaches the desktop as another publication of the narrowed document", async () => {
    const root = await directory();
    const core = await startSettingsCore(root);
    const service = new OwnerConfigurationService(
      new ProductSettingsStore({ root }),
    );
    await service.initialize();
    service.attachDocuments(approving(core.documents));
    await core.documents.publish();
    const folder = await fs.realpath(await directory());
    const stat = await fs.lstat(folder, { bigint: true });
    await service.addReadonlyWorkspace({
      root: folder,
      label: "Folder",
      rootIdentity: { device: String(stat.dev), inode: String(stat.ino) },
    });
    const before = core.served.at(-1)!;

    const added = ready(service).computer.workspaces[0]!;
    await expect(
      service.removeWorkspace(added.workspaceId),
    ).resolves.toMatchObject({ ok: true });

    const after = core.served.at(-1)!;
    expect(after.publication!.fence).not.toBe(before.publication!.fence);
    expect(after.publication!.approvalDigest).not.toBe(
      before.publication!.approvalDigest,
    );
    await stopSettingsCore(core);
  });
});

// The model policy is the owner's own text: its numbers and its depth are not
// the wire's to judge.
describe("a document the wire could not carry as values", () => {
  // Written as text into a frame, every "<" took six bytes and every backslash
  // four: a document near the file's limit did not fit.
  it("is shown and written over when it is near the file's limit", async () => {
    const root = await directory();
    const service = await served(root);
    const tasks = { text: `${"<".repeat(200_000)}${"\\".repeat(20_000)}` };
    await service.seed({ ...ready(service), tasks });

    expect((await fs.stat(file(root))).size).toBeGreaterThan(240_000);
    expect(ready(service).tasks).toEqual(tasks);
    await expect(rail(service)).resolves.toMatchObject({ ok: true });
    await expect(service.core!.documents.publish()).resolves.toMatchObject({
      status: "done",
    });
    expect(ready(service).tasks).toEqual(tasks);
  });

  it("is shown and written over as the file holds it", async () => {
    const root = await directory();
    const service = await served(root);
    let deep: unknown = 2 ** 60;
    // Deeper than a frame's values may nest.
    for (let level = 0; level < 24; level += 1) deep = [{ deep }];
    const tasks = { large: 2 ** 60, deep };
    await service.seed({ ...ready(service), tasks });

    expect(ready(service).tasks).toEqual(tasks);
    await expect(rail(service)).resolves.toMatchObject({ ok: true });
    expect(ready(service).general.sidebarDefault).toBe("rail");
    expect(ready(service).tasks).toEqual(tasks);
    expect(JSON.parse(await bytes(root)).tasks).toEqual(tasks);
  });
});

describe("two callers", () => {
  it("land both changes, one after the other", async () => {
    const root = await directory();
    const service = await served(root);
    const before = ready(service).revision;

    const answers = await Promise.all([
      rail(service),
      service.markSetupVisited("verify"),
    ]);

    expect(answers.map((answer) => answer.ok)).toEqual([true, true]);
    const saved = JSON.parse(await bytes(root)) as ReturnType<typeof ready>;
    expect(saved.revision).toBe(before + 2);
    expect(saved.general.sidebarDefault).toBe("rail");
    expect(saved.setup.verify.visited).toBe(true);
    expect(ready(service)).toEqual(saved);
  });

  it("refuse the one decided over a revision that has moved", async () => {
    const root = await directory();
    const service = await served(root);
    const clicked = ready(service);
    await service.markSetupVisited("verify");
    const saved = await bytes(root);

    const reply = await service.core!.documents.change(
      "general",
      new Date().toISOString(),
      JSON.stringify({ ...clicked.general, sidebarDefault: "rail" }),
      clicked.revision,
    );

    expect(reply.status).toBe("refused");
    await expect(bytes(root)).resolves.toBe(saved);
  });
});

describe("no core", () => {
  it("refuses every change, saves nothing and keeps the document readable", async () => {
    const root = await directory();
    await served(root);
    const saved = await bytes(root);
    const service = new ProductConfigurationService(
      new ProductSettingsStore({ root }),
    );
    await service.initialize();
    const shown = ready(service);

    for (const answer of [
      await rail(service),
      await service.markSetupVisited("verify"),
    ])
      expect(answer).toMatchObject({
        ok: false,
        error: "SETTINGS_UNAVAILABLE",
      });

    expect(ready(service)).toEqual(shown);
    await expect(bytes(root)).resolves.toBe(saved);
  });

  it("refuses a change after the core is gone and keeps the last shown document", async () => {
    const root = await directory();
    const service = await served(root);
    await rail(service);
    const shown = ready(service);
    const saved = await bytes(root);
    await service.core!.client.close();

    await expect(service.markSetupVisited("verify")).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(ready(service)).toEqual(shown);
    await expect(bytes(root)).resolves.toBe(saved);
  });

  it("answers unknown when the core dies after the write, and the next start shows it", async () => {
    const root = await directory();
    const service = await served(root);
    const client = service.core!.client as {
      request: Client["request"];
      close: () => Promise<void>;
    };
    const request = client.request.bind(client);
    let asked = 0;
    client.request = async (...args) => {
      const outcome = await request(...args);
      if (args[0] !== "computer.settings.document.change") return outcome;
      // Go has renamed the new file over the old one; its answer never arrives.
      asked += 1;
      await client.close();
      throw new BridgeError("unknown", "backend_unavailable");
    };

    await expect(rail(service)).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
    });
    expect(asked).toBe(1);

    const next = await served(root);
    expect(ready(next).general.sidebarDefault).toBe("rail");
  });
});

describe("a file that cannot be read", () => {
  const valid = async (): Promise<string> => {
    const root = await directory();
    await served(root);
    return bytes(root);
  };
  const states: ReadonlyArray<
    readonly [string, (root: string) => Promise<void>]
  > = [
    ["is not JSON", (root) => fs.writeFile(file(root), "{", { mode: 0o600 })],
    [
      "is too large",
      (root) =>
        fs.writeFile(file(root), " ".repeat(256 * 1024 + 1), { mode: 0o600 }),
    ],
    [
      "is open to others",
      async (root) => {
        await fs.writeFile(file(root), await valid(), { mode: 0o600 });
        await fs.chmod(file(root), 0o644);
      },
    ],
    [
      "is a link",
      async (root) => {
        const target = path.join(root, "elsewhere.json");
        await fs.writeFile(target, await valid(), { mode: 0o600 });
        await fs.symlink(target, file(root));
      },
    ],
    ["is a directory", (root) => fs.mkdir(file(root), { mode: 0o700 })],
    [
      "has a newer schema",
      async (root) =>
        fs.writeFile(
          file(root),
          JSON.stringify({ ...JSON.parse(await valid()), schema: 2 }),
          { mode: 0o600 },
        ),
    ],
    [
      "sits beside the legacy name",
      (root) =>
        fs.writeFile(path.join(root, "product-settings.json"), "{}", {
          mode: 0o600,
        }),
    ],
  ];

  it.each(states)(
    "shows why when it %s and writes nothing",
    async (_, make) => {
      const root = await directory();
      await make(root);
      const listed = async () =>
        Promise.all(
          (await fs.readdir(root)).sort().map(async (name) => {
            const stat = await fs.lstat(path.join(root, name));
            return [name, stat.mode, stat.size, stat.mtimeMs];
          }),
        );
      const before = await listed();
      const early = new ProductConfigurationService(
        new ProductSettingsStore({ root }),
      );
      await early.initialize();
      expect(early.snapshot().status).toBe("error");

      const service = await served(root);
      expect(service.snapshot().status).toBe("error");
      await expect(service.markSetupVisited("verify")).resolves.toMatchObject({
        ok: false,
      });
      await expect(listed()).resolves.toEqual(before);
    },
  );
});

const idle = () => false;
const admission = () =>
  openAdmission({
    chatGptReadonlyTask: idle,
    directChatStart: idle,
    workspaceEdit: idle,
    connectorStart: idle,
    engineRestart: () => false,
    engineDown: () => false,
  });

describe("Quit and an installed update around a change", () => {
  it("withdraws no vanished folder once Quit has claimed", async () => {
    const root = await directory();
    const service = await served(root);
    const gone = path.join(await directory(), "gone");
    expect(
      (
        await service.addReadonlyWorkspace({
          root: gone,
          label: "Gone",
          rootIdentity: { device: "1", inode: "2" },
        })
      ).ok,
    ).toBe(true);
    const saved = await bytes(root);
    const gate = admission();
    gate.beginQuit();
    await tellCore(service.core!.client, 2, gate.closed());

    const launched = await launchFolders(service.core!);
    expect(launched).toMatchObject({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(launched.answer?.folders?.withdrawn ?? false).toBe(false);
    await expect(bytes(root)).resolves.toBe(saved);
  });

  it("holds its admission until Go has answered, whoever claims meanwhile", async () => {
    const root = await directory();
    const service = await served(root);
    let answer!: () => void;
    let sent!: () => void;
    const reached = new Promise<void>((resolve) => (sent = resolve));
    service.intercept = async (_kind, send) => {
      const reply = await send();
      sent();
      await new Promise<void>((resolve) => (answer = resolve));
      return reply;
    };
    const gate = admission();
    const reservation = gate.acquire("workspace-mutation");
    expect(reservation).not.toBeNull();
    const change = rail(service).finally(() => reservation!.release());

    await reached;
    gate.beginQuit();
    // The write has landed; an update and Quit still see the call in flight.
    expect(gate.working()).toBe(true);
    expect(gate.occupied("workspace-mutation")).toBe(true);
    answer();
    await expect(change).resolves.toMatchObject({ ok: true });
    expect(gate.working()).toBe(false);
    expect(gate.occupied("workspace-mutation")).toBe(false);
    expect(gate.acquire("workspace-mutation")).toBeNull();
  });
});

describe("a guarded edit and an installed update", () => {
  it("never hold the lease at once", async () => {
    const root = await directory();
    const userData = root;
    const state = path.join(userData, "farol-state");
    const work = await directory();
    const note = path.join(work, "note.md");
    await fs.writeFile(note, "before\n", { mode: 0o600 });
    const identity = await fs.lstat(work, { bigint: true });
    const rootIdentity = {
      device: String(identity.dev),
      inode: String(identity.ino),
    };
    const prepared = await served(state);
    expect(
      (
        await prepared.addWorkspace(
          { root: work, label: "Work", rootIdentity },
          "write",
        )
      ).ok,
    ).toBe(true);
    const workspaceId = ready(prepared).computer.workspaces[0]!.workspaceId;
    expect(
      (
        await prepared.recordComputerVerification(
          workspaceId,
          {
            profile: "computer.local.write/1",
            runtimeGeneration: "runtime-1",
            buildId: "a".repeat(64),
            protocol: "mutable-workspace/1",
          },
          { rootIdentity },
        )
      ).ok,
    ).toBe(true);
    await prepared.stopCore();
    const { computerId } = ready(prepared).computer;
    const core = await startSettingsCore(state, computerId, {
      mutations: true,
    });
    try {
      const service = new ProductConfigurationService(
        new ProductSettingsStore({ root: state }),
      );
      await service.initialize();
      const host = new DesktopGoCore(
        core.client,
        () => ready(service),
        undefined,
        true,
      );
      service.attachDocuments(host.documents);
      await host.publishCurrent();
      const folders = createFolderCommands({
        configuration: () => service,
        configurationFailure: (error) => ({
          ok: false,
          error,
          snapshot: service.snapshot(),
        }),
        folderLink: () => host.documents,
        authority: openAuthority(),
        desktopAdmission: admission(),
        runtime: () => null,
        selectedWorkspace: async () => "cancelled",
        pickedWorkspaceFile: async () => ({ path: note }),
        getPreviewedEdit: () => null,
        setPreviewedEdit: () => undefined,
      });
      const edit = async () => {
        const previewed = await folders.configureAdmittedFolder({
          kind: "computer.prepare-workspace-edit",
          workspaceId,
        });
        if (
          !previewed.ok ||
          previewed.evidence?.kind !== "computer.workspace-edit-preview"
        )
          throw new Error("preview missing");
        return folders.configureAdmittedFolder({
          kind: "computer.apply-workspace-edit",
          operationId: previewed.evidence.operationId,
          oldText: "before",
          newText: "after",
        });
      };

      // The updater, still TypeScript, holds the one lease.
      const update = await acquirePromotionLease(
        userData,
        "next-build",
        "promotion",
      );
      expect(update).not.toBeNull();
      expect((await edit()).ok).toBe(false);
      await expect(fs.readFile(note, "utf8")).resolves.toBe("before\n");
      await releasePromotionLease(update!);

      await expect(edit()).resolves.toMatchObject({
        ok: true,
        evidence: { kind: "computer.workspace-mutation", operation: "edit" },
      });
      await expect(fs.readFile(note, "utf8")).resolves.toBe("after\n");
      // Go gave its hold up with the answer.
      const after = await acquirePromotionLease(
        userData,
        "next-build",
        "promotion",
      );
      expect(after).not.toBeNull();
      await releasePromotionLease(after!);
    } finally {
      await stopSettingsCore(core);
    }
  });
});

it("starts no core over one whose end is not confirmed", async () => {
  const input = {
    executable: goCoreExecutable(),
    stateDirectory: await directory(),
  };
  const first = await openSettingsCore(input);
  const end = first.client.close.bind(first.client);
  first.client.close = () =>
    Promise.reject(new BridgeError("unknown", "backend_cleanup_unconfirmed"));
  try {
    for (let start = 0; start < 2; start++)
      await expect(openSettingsCore(input)).rejects.toMatchObject({
        code: "backend_cleanup_unconfirmed",
      });
    await expect(fs.stat(first.profileRoot)).resolves.toBeDefined();
  } finally {
    await end();
  }
});
