import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { afterAll, beforeAll, expect, it, vi } from "vitest";
import {
  startDesktopGoCore,
  type DesktopGoCore,
} from "../../apps/desktop/core/host";
import {
  launchSettings,
  restartSettings,
} from "../../apps/desktop/core/launch";
import type { Client } from "../../apps/desktop/bridge/client";
import type { GoComputerAuthority } from "../../apps/desktop/core/authority";
import type { BrowserDriver } from "../../apps/desktop/bridge/chat/browser";
import { createFolderCommands } from "../../apps/desktop/configuration/computer/folder";
import { ownerSettingsComputerApproval } from "../support/approval";
import {
  type ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import type { BuildIdentity } from "../../src/pkg/build-info/identity";
import { firstSettings } from "../support/first-run";
import { openAdmission, coreAuthority } from "../support/desktop-admission";
import {
  approving,
  OwnerConfigurationService,
  tellCore,
  writeSettings,
} from "../support/settings";
import { previewForIntent } from "../support/read-intent";

// Real host composition, serialized pipes, Go process and disposable stores.
// The build declaration is synthetic test input, not package attestation. No
// Electron window, provider or owner profile is exercised. Empty-owner reopen
// uses actual origin retirement and child terminal observation through the host.
const settingsOwner = (stateRoot: string, home: string) =>
  new OwnerConfigurationService(new ProductSettingsStore({ root: stateRoot }), {
    homeDirectory: home,
  });
// The host's core is the only writer of the settings the desktop shows.
const connectSettings = async (
  host: DesktopGoCore,
  configuration: ProductConfigurationService,
) => {
  configuration.attachDocuments(approving(host.documents));
  // No desktop runs here to push what it knows.
  await tellCore((host as unknown as { client: Client }).client, 1);
};
// The folder commands as the desktop runs them over a started host, with
// `file` as what the owner picks for an edit.
function folderCommands(
  host: DesktopGoCore,
  configuration: ProductConfigurationService,
  file: string,
) {
  const idle = () => false;
  return createFolderCommands({
    configuration: () => configuration,
    configurationFailure: (error) => ({
      ok: false,
      error,
      snapshot: configuration.snapshot(),
    }),
    folderLink: () => host.documents,
    authority: coreAuthority(host),
    desktopAdmission: openAdmission({
      chatGptReadonlyTask: idle,
      directChatStart: idle,
      workspaceEdit: idle,
      connectorStart: idle,
      engineRestart: () => false,
      engineDown: () => false,
    }),
    selectedWorkspace: async () => "cancelled",
    pickedWorkspaceFile: async () => ({ path: file }),
    getPreviewedEdit: () => null,
    setPreviewedEdit: () => undefined,
  }).configureAdmittedFolder;
}

async function previewed(
  folder: ReturnType<typeof folderCommands>,
  workspaceId: string,
) {
  const result = await folder({
    kind: "computer.prepare-workspace-edit",
    workspaceId,
  });
  if (!result.ok || result.evidence?.kind !== "computer.workspace-edit-preview")
    throw new Error(result.ok ? "preview missing" : result.error);
  return result.evidence;
}

let root: string;
let artifactRoot: string;
let artifact: unknown;
let cleanupConfirmed = false;
const build: BuildIdentity = {
  schema: 1,
  product: "Farol",
  version: "0.0.0",
  bundleId: "io.github.legrch.farol",
  updateChannel: "local-preview-only",
  builtAt: "2026-10-04T00:00:00.000Z",
  sourceCommit: "b".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  sourceDirty: false,
  buildId: "a".repeat(64),
};
beforeAll(() => {
  if (process.platform !== "darwin" || process.arch !== "arm64")
    throw new Error("DARWIN_ARM64_HOST_TEST_REQUIRED");
  const parent = path.resolve("_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  root = fs.realpathSync(fs.mkdtempSync(path.join(parent, "go-host-startup-")));
  artifactRoot = path.join(root, "artifact");
  fs.mkdirSync(artifactRoot, { mode: 0o700 });
  const executable = path.join(artifactRoot, "farol-backend");
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${build.buildId}`,
      "-o",
      executable,
      "./apps/engine/cmd/farol",
    ],
    {
      timeout: 120_000,
      env: {
        ...process.env,
        GOTOOLCHAIN: "local",
        GOPROXY: "off",
        GOSUMDB: "off",
        GOAUTH: "off",
      },
    },
  );
  const bytes = fs.readFileSync(executable);
  artifact = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: build.buildId,
      sourceSHA: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: {
      path: "farol-backend",
      size: bytes.length,
      sha256: createHash("sha256").update(bytes).digest("hex"),
    },
  };
  fs.writeFileSync(
    path.join(artifactRoot, "core-artifact.json"),
    JSON.stringify(artifact),
  );
}, 150_000);
afterAll(() => {
  if (root && cleanupConfirmed) fs.rmSync(root, { recursive: true });
  else if (root)
    console.info(`Unconfirmed startup/cleanup fixture retained: ${root}`);
});

it("starts the normal host with fresh default settings before any workspace is configured", async () => {
  const stateRoot = path.join(root, "state");
  const home = path.join(root, "home");
  fs.mkdirSync(stateRoot, { mode: 0o700 });
  fs.mkdirSync(home, { mode: 0o700 });
  const configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const settings = () => {
    const snapshot = configuration.snapshot();
    if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return snapshot.settings;
  };
  expect(settings).toThrow("SETTINGS_UNAVAILABLE");
  let browserCalls = 0;
  const forbidden = async (): Promise<never> => {
    browserCalls++;
    throw new Error("BROWSER_DISPATCH_FORBIDDEN");
  };
  const driver: BrowserDriver = {
    prepare: forbidden,
    verifySend: forbidden,
    send: forbidden,
    observe: forbidden,
    cancel: forbidden,
    dispose: forbidden,
  };
  const host = await startDesktopGoCore({
    previousHostDrainConfirmed: true,
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot,
    home,
    settings,
    computerId: () => launchSettings(configuration).computerId(),
    browser: () => ({ driver, withdraw: () => undefined }),
  });
  try {
    expect(host.chat).toBeDefined();
    await expect(
      previewForIntent(host, "absent", "note.md"),
    ).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    await connectSettings(host, configuration);
    // The first document shown is the engine's own, as it saved it.
    expect(settings()).toEqual(firstSettings(settings().computer.computerId));
    expect(
      JSON.parse(fs.readFileSync(path.join(stateRoot, "config.json"), "utf8")),
    ).toEqual(settings());
    // An engine in place of this one would be started for the same Computer.
    expect(restartSettings(configuration).computerId()).toBe(
      settings().computer.computerId,
    );
    const workspace = path.join(root, "workspace");
    fs.mkdirSync(workspace, { mode: 0o700 });
    fs.writeFileSync(path.join(workspace, "note.md"), "Configured Go read.\n");
    fs.writeFileSync(path.join(workspace, "private.md"), "Excluded.\n");
    const stat = fs.lstatSync(workspace, { bigint: true });
    const added = await configuration.addReadonlyWorkspace({
      root: workspace,
      label: "Disposable workspace",
      rootIdentity: { device: String(stat.dev), inode: String(stat.ino) },
    });
    expect(added.ok).toBe(true);
    const workspaceId = settings().computer.workspaces[0]!.workspaceId;
    // Go read the whole configured file.
    const readWhole = {
      status: "done",
      value: { bytes: "20", contextCharacters: 20 },
    };
    const read = await previewForIntent(host, workspaceId, "note.md");
    expect(read.answer).toMatchObject(readWhole);
    expect(await host.readonlyTask.discard(read.operationId)).toMatchObject({
      status: "done",
    });
    // An excluded file of the folder is not read, and no preview is kept.
    expect(
      (
        await configuration.updateWorkspaceExclusions(workspaceId, [
          path.join(workspace, "private.md"),
        ])
      ).ok,
    ).toBe(true);
    expect(
      (await previewForIntent(host, workspaceId, "private.md")).answer,
    ).toEqual({ status: "refused", code: "WORKSPACE_PATH_EXCLUDED" });
    // A settings change reaches Go between the publication and the admission,
    // and the desktop has not heard of it: Go refuses the admission, which
    // changed nothing, so the next read is served.
    const second = path.join(root, "second");
    fs.mkdirSync(second, { mode: 0o700 });
    const other = fs.lstatSync(second, { bigint: true });
    const { authority } = host as unknown as { authority: GoComputerAuthority };
    const publishCurrent = host.publishCurrent.bind(host);
    const crossed = vi
      .spyOn(host, "publishCurrent")
      .mockImplementationOnce(async () => {
        await publishCurrent();
        const unheard = vi
          .spyOn(authority, "serve")
          .mockImplementation(() => {});
        try {
          const changed = await configuration.addReadonlyWorkspace({
            root: second,
            label: "Second workspace",
            rootIdentity: {
              device: String(other.dev),
              inode: String(other.ino),
            },
          });
          expect(changed.ok).toBe(true);
        } finally {
          unheard.mockRestore();
        }
      });
    expect(
      (await previewForIntent(host, workspaceId, "note.md")).answer,
    ).toEqual({ status: "refused", code: "CHATGPT_TASK_REQUIRES_REVIEW" });
    crossed.mockRestore();
    expect(
      (await previewForIntent(host, workspaceId, "note.md")).answer,
    ).toMatchObject(readWhole);
    const secondId = settings().computer.workspaces[1]!.workspaceId;
    expect((await configuration.removeWorkspace(secondId)).ok).toBe(true);
    expect((await configuration.removeWorkspace(workspaceId)).ok).toBe(true);
    await expect(
      previewForIntent(host, workspaceId, "note.md"),
    ).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(browserCalls).toBe(0);
  } finally {
    // The held preview still owns a Chat admission. Cleanup closes the child but must
    // not misreport that unsettled owner as eligible for successor retirement.
    await expect(host.close()).rejects.toMatchObject({
      code: "core_retirement_prepare_unconfirmed",
    });
    cleanupConfirmed = true;
  }
});

it("reopens the exact empty profile across actual graceful child lifetimes", async () => {
  cleanupConfirmed = false;
  const stateRoot = path.join(root, "reopen-state");
  const home = path.join(root, "reopen-home");
  fs.mkdirSync(stateRoot, { mode: 0o700 });
  fs.mkdirSync(home, { mode: 0o700 });
  let configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const settings = () => {
    const value = configuration.snapshot();
    if (value.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return value.settings;
  };
  let browserCalls = 0;
  const forbidden = async (): Promise<never> => {
    browserCalls++;
    throw new Error("PROVIDER_FORBIDDEN");
  };
  const driver: BrowserDriver = {
    prepare: forbidden,
    verifySend: forbidden,
    send: forbidden,
    observe: forbidden,
    cancel: forbidden,
    dispose: forbidden,
  };
  let identity: string | undefined;
  let physical: string | undefined;
  const generations = new Set<string>();
  for (let cycle = 0; cycle < 3; cycle++) {
    if (cycle > 0) {
      configuration = settingsOwner(stateRoot, home);
      await configuration.initialize();
    }
    const host = await startDesktopGoCore({
      previousHostDrainConfirmed: true,
      compiledArtifact: artifact,
      build,
      artifactRoot,
      stateRoot,
      home,
      settings,
      computerId: () => launchSettings(configuration).computerId(),
      browser: (context) => {
        expect(generations.has(context.backendGeneration)).toBe(false);
        generations.add(context.backendGeneration);
        identity ??= context.profileId;
        expect(context.profileId).toBe(identity);
        return { driver, withdraw: () => undefined };
      },
    });
    await connectSettings(host, configuration);
    const stat = fs.lstatSync(path.join(stateRoot, "go-core"), {
      bigint: true,
    });
    const current = `${stat.dev}:${stat.ino}`;
    physical ??= current;
    expect(current).toBe(physical);
    expect(host.chat).toBeDefined();
    await host.close();
    await host.close(); // cached completion, no second recorder or publication
  }
  expect(generations.size).toBe(3);
  expect(browserCalls).toBe(0);
  cleanupConfirmed = true;
});

it("finishes a first run that ended between the profile and the settings", async () => {
  cleanupConfirmed = false;
  const stateRoot = path.join(root, "interrupted-state");
  const home = path.join(root, "interrupted-home");
  fs.mkdirSync(stateRoot, { mode: 0o700 });
  fs.mkdirSync(home, { mode: 0o700 });
  const file = path.join(stateRoot, "config.json");
  const launch = async () => {
    const configuration = settingsOwner(stateRoot, home);
    await configuration.initialize();
    const { settings, computerId } = launchSettings(configuration);
    const named = computerId();
    const host = await startDesktopGoCore({
      previousHostDrainConfirmed: false,
      startupPurpose: "fresh",
      compiledArtifact: artifact,
      build,
      artifactRoot,
      stateRoot,
      home,
      settings,
      computerId,
      browser: () => ({ driver: {} as BrowserDriver, withdraw: () => {} }),
    });
    await connectSettings(host, configuration);
    const shown = settings();
    await host.close();
    return { named, shown };
  };
  // What a kill before the first save leaves: the profile, never approved, and
  // no document.
  execFileSync(
    path.join(artifactRoot, "farol-backend"),
    [
      "serve",
      "--state-directory",
      stateRoot,
      "--owner",
      "owner-desktop",
      "--home",
      home,
      "--host-lifetime",
      "earlier-host",
      "--child-launch",
      "earlier-child",
    ],
    { input: "", timeout: 30_000 },
  );
  fs.rmSync(file, { force: true });
  const { computerId } = JSON.parse(
    fs.readFileSync(path.join(stateRoot, "go-core", "profile.json"), "utf8"),
  ) as { computerId: string };
  const first = await launch();
  const later = await launch();
  expect([first.named, later.named]).toEqual([undefined, computerId]);
  expect(first.shown).toEqual(firstSettings(computerId));
  expect(later.shown.computer.computerId).toBe(computerId);
  cleanupConfirmed = true;
}, 40000);

it("cleans a post-connect startup abort without publishing a retirement", async () => {
  cleanupConfirmed = false;
  const stateRoot = path.join(root, "aborted-state");
  const home = path.join(root, "aborted-home");
  fs.mkdirSync(stateRoot, { mode: 0o700 });
  fs.mkdirSync(home, { mode: 0o700 });
  const configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const settings = () => {
    const value = configuration.snapshot();
    if (value.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return value.settings;
  };
  const forbidden = async (): Promise<never> => {
    throw new Error("PROVIDER_FORBIDDEN");
  };
  const driver: BrowserDriver = {
    prepare: forbidden,
    verifySend: forbidden,
    send: forbidden,
    observe: forbidden,
    cancel: forbidden,
    dispose: forbidden,
  };
  const selected = {
    previousHostDrainConfirmed: true,
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot,
    home,
    settings,
    computerId: () => launchSettings(configuration).computerId(),
    browser: () => ({ driver, withdraw: () => undefined }),
  };
  const host = await startDesktopGoCore(selected);
  expect(host.chat).toBeDefined();
  await host.abortStartup();
  await host.close();
  const chatRoot = path.join(stateRoot, "go-core", "chat");
  const before = fs.readdirSync(chatRoot).sort();
  expect(before.filter((name) => /^chat-handoff-/.test(name))).toEqual([]);
  // The later normal host has no independent prior-drain witness. It refuses
  // before creating a child, without trying to revive the retained claim.
  await expect(
    startDesktopGoCore({ ...selected, previousHostDrainConfirmed: false }),
  ).rejects.toMatchObject({ code: "previous_host_drain_unconfirmed" });
  expect(fs.readdirSync(chatRoot).sort()).toEqual(before);
  cleanupConfirmed = true;
});

it("opens, as the desktop does, a profile the engine made for the saved Computer", async () => {
  cleanupConfirmed = false;
  const stateRoot = path.join(root, "saved-state");
  const home = path.join(root, "saved-home");
  fs.mkdirSync(stateRoot, { mode: 0o700 });
  fs.mkdirSync(home, { mode: 0o700 });
  const saved = randomUUID();
  writeSettings(stateRoot, firstSettings(saved));
  const configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  // A hosted start that names no Computer; its input ends at once.
  execFileSync(
    path.join(artifactRoot, "farol-backend"),
    [
      "serve",
      "--state-directory",
      stateRoot,
      "--owner",
      "owner-desktop",
      "--home",
      home,
      "--host-lifetime",
      "earlier-host",
      "--child-launch",
      "earlier-child",
    ],
    { input: "", timeout: 30_000 },
  );
  const stored = (...names: string[]) =>
    fs.readFileSync(path.join(stateRoot, "go-core", ...names), "utf8");
  expect(JSON.parse(stored("profile.json")).computerId).toBe(saved);
  expect(stored("computer", "computer-access.json")).toContain(saved);
  const forbidden = async (): Promise<never> => {
    throw new Error("PROVIDER_FORBIDDEN");
  };
  // The earlier start retired nothing, so the desktop takes a fresh session.
  const host = await startDesktopGoCore({
    previousHostDrainConfirmed: false,
    startupPurpose: "fresh",
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot,
    home,
    ...launchSettings(configuration),
    browser: () => ({
      driver: {
        prepare: forbidden,
        verifySend: forbidden,
        send: forbidden,
        observe: forbidden,
        cancel: forbidden,
        dispose: forbidden,
      },
      withdraw: () => undefined,
    }),
  });
  await host.close();
  cleanupConfirmed = true;
}, 40000);

it("saves Go pending before one native edit and reopens to exact Go result ACK", async () => {
  cleanupConfirmed = false;
  const stateRoot = path.join(root, "delivery-state"),
    home = path.join(root, "delivery-home"),
    workspace = path.join(root, "delivery-workspace");
  for (const directory of [stateRoot, home, workspace])
    fs.mkdirSync(directory, { mode: 0o700 });
  const target = path.join(workspace, "note.md");
  fs.writeFileSync(target, "one old fragment\n", { mode: 0o600 });
  const original = fs.readFileSync(target),
    beforeHash = createHash("sha256").update(original).digest("hex");
  let configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const settings = () => {
    const v = configuration.snapshot();
    if (v.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return v.settings;
  };
  let providerCalls = 0;
  const forbidden = async (): Promise<never> => {
    providerCalls++;
    throw new Error("PROVIDER_FORBIDDEN");
  };
  const driver: BrowserDriver = {
    prepare: forbidden,
    verifySend: forbidden,
    send: forbidden,
    observe: forbidden,
    cancel: forbidden,
    dispose: forbidden,
  };
  const selected = {
    previousHostDrainConfirmed: true,
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot,
    home,
    settings,
    computerId: () => launchSettings(configuration).computerId(),
    browser: () => ({ driver, withdraw: () => undefined }),
  };
  const host = await startDesktopGoCore(selected);
  await connectSettings(host, configuration);
  const stat = fs.lstatSync(workspace, { bigint: true });
  expect(
    (
      await configuration.addReadonlyWorkspace({
        root: workspace,
        label: "Disposable edit",
        rootIdentity: { device: String(stat.dev), inode: String(stat.ino) },
      })
    ).ok,
  ).toBe(true);
  const workspaceId = settings().computer.workspaces[0]!.workspaceId;
  expect(
    (await configuration.updateWorkspaceAccess(workspaceId, "write")).ok,
  ).toBe(true);
  const folder = folderCommands(host, configuration, target);
  const { operationId, offered, journal, entries, saved } = await (async () => {
    try {
      await expect(
        folder({
          kind: "computer.guide-folder",
          workspaceId,
          operationId: randomUUID(),
          buildId: build.buildId,
          generation: settings().computer.generation,
          folderIds: [workspaceId],
          connectorGeneration: settings().connectors.secureMcp.generation,
          credential: "missing",
        }),
      ).resolves.toMatchObject({ ok: true });
      const generation = settings().computer.generation;
      const preview = await previewed(folder, workspaceId);
      expect(preview.beforeSha256).toBe(beforeHash);
      const apply = () =>
        folder({
          kind: "computer.apply-workspace-edit",
          operationId: preview.operationId,
          oldText: "old",
          newText: "new",
        });
      const offered = await apply();
      expect(offered).toMatchObject({
        ok: true,
        evidence: {
          kind: "computer.workspace-mutation",
          resultRetention: "durable",
          redelivered: false,
        },
      });
      expect(settings().computer.pendingEdit).toMatchObject({
        operationId: preview.operationId,
        profileId: host.settingsMutationProfile(),
        computerGeneration: generation,
        beforeSha256: beforeHash,
      });
      expect(fs.readFileSync(target, "utf8")).toBe("one new fragment\n");
      const journal = path.join(stateRoot, "go-core", "computer", "mutations");
      const entries = fs.readdirSync(journal);
      expect(entries).toHaveLength(1);
      const saved = fs.readFileSync(path.join(journal, entries[0]!));
      // The preview is spent: nothing is sent a second time.
      await expect(apply()).resolves.toMatchObject({ ok: false });
      return {
        operationId: preview.operationId,
        offered,
        journal,
        entries,
        saved,
      };
    } finally {
      await host.close(); // Known durable effect may retain unacknowledged delivery.
    }
  })();
  configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const next = await startDesktopGoCore(selected);
  await connectSettings(next, configuration);
  try {
    const later = folderCommands(next, configuration, target);
    const observed = await later({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    if (!offered.ok || !observed.ok) throw new Error("outcome missing");
    expect(observed.evidence).toEqual({
      ...offered.evidence,
      redelivered: true,
    });
    const revision = settings().revision;
    await expect(
      later({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(settings().computer.pendingEdit).toBeNull();
    expect(settings().revision).toBe(revision + 1);
    expect(fs.readdirSync(journal)).toEqual(entries);
    expect(fs.readFileSync(path.join(journal, entries[0]!))).toEqual(saved);
    expect(fs.readFileSync(target, "utf8")).toBe("one new fragment\n");
    expect(providerCalls).toBe(0);
  } finally {
    await next.close();
  }
  cleanupConfirmed = true;
}, 25000);

// A saved Computer whose one folder has Shell, published to the real access
// store by a running core. `verify` is the owner's folder check.
async function shellFolder(name: string) {
  const stateRoot = path.join(root, `${name}-state`),
    home = path.join(root, `${name}-home`),
    workspace = path.join(root, `${name}-workspace`);
  for (const directory of [stateRoot, home, workspace])
    fs.mkdirSync(directory, { mode: 0o700 });
  fs.writeFileSync(path.join(workspace, "note.md"), "one old fragment\n", {
    mode: 0o600,
  });
  const forbidden = async (): Promise<never> => {
    throw new Error("PROVIDER_FORBIDDEN");
  };
  const driver: BrowserDriver = {
    prepare: forbidden,
    verifySend: forbidden,
    send: forbidden,
    observe: forbidden,
    cancel: forbidden,
    dispose: forbidden,
  };
  let configuration = settingsOwner(stateRoot, home);
  await configuration.initialize();
  const settings = () => {
    const value = configuration.snapshot();
    if (value.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return value.settings;
  };
  const selected = {
    previousHostDrainConfirmed: true,
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot,
    home,
    settings,
    computerId: () => launchSettings(configuration).computerId(),
    browser: () => ({ driver, withdraw: () => undefined }),
  };
  let host = await startDesktopGoCore(selected);
  await connectSettings(host, configuration);
  const stat = fs.lstatSync(workspace, { bigint: true });
  const rootIdentity = {
    device: String(stat.dev),
    inode: String(stat.ino),
  };
  expect(
    (
      await configuration.addReadonlyWorkspace({
        root: workspace,
        label: "Shell folder",
        rootIdentity,
      })
    ).ok,
  ).toBe(true);
  const workspaceId = settings().computer.workspaces[0]!.workspaceId;
  const verify = () =>
    configuration.recordComputerVerification(
      workspaceId,
      {
        profile: "computer.local.read/1",
        runtimeGeneration: "runtime-1",
        buildId: build.buildId,
        protocol: "readonly-workspace/1",
      },
      { rootIdentity },
    );
  for (const result of [
    await configuration.updateWorkspaceAccess(workspaceId, "write"),
    await configuration.updateComputerFilePolicy("approved-roots-v1"),
    await configuration.updateComputerCommands("workspace"),
    await verify(),
  ])
    expect(result.ok).toBe(true);
  return {
    stateRoot,
    workspace,
    workspaceId,
    settings,
    verify,
    service: () => configuration,
    host: () => host,
    async reopen() {
      await host.close().catch(() => undefined);
      configuration = settingsOwner(stateRoot, home);
      await configuration.initialize();
      host = await startDesktopGoCore(selected);
      await connectSettings(host, configuration);
    },
    shell: () =>
      ownerSettingsComputerApproval(settings(), 0).workspaces[0]!.shellVerified,
  };
}

// The unknown mark takes Shell away, so it changes what is approved. The store
// accepts a changed approval only under a new generation.
it("offers, acknowledges and checks an unknown edit of a Shell folder through the real access store", async () => {
  cleanupConfirmed = false;
  const f = await shellFolder("edit");
  try {
    const note = path.join(f.workspace, "note.md");
    const generation = f.settings().computer.generation;
    const folder = folderCommands(f.host(), f.service(), note);
    const { operationId } = await previewed(folder, f.workspaceId);
    await expect(
      folder({
        kind: "computer.apply-workspace-edit",
        operationId,
        oldText: "old",
        newText: "new",
      }),
    ).resolves.toMatchObject({ ok: true });
    // Without its journal entry the edit's outcome cannot be known again.
    const journal = path.join(f.stateRoot, "go-core", "computer", "mutations");
    await f.reopen();
    for (const entry of fs.readdirSync(journal))
      fs.rmSync(path.join(journal, entry));
    const later = folderCommands(f.host(), f.service(), note);
    await expect(
      later({ kind: "computer.observe-workspace-edit", operationId }),
    ).resolves.toMatchObject({
      ok: false,
      error: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
    });
    expect(f.settings().setup.computer.outcomeUnknown).toBe(true);
    expect(f.shell()).toBe(false);
    expect(f.settings().computer.generation).toBe(generation + 1);
    await expect(
      later({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(f.settings().computer.pendingEdit).toBeNull();
    expect(await f.verify()).toMatchObject({ ok: true });
    expect(f.settings().setup.computer.outcomeUnknown).toBe(false);
    expect(f.shell()).toBe(true);
  } finally {
    // A core that published an approval may refuse retirement; the assertions
    // above are what this case is about.
    await f
      .host()
      .close()
      .catch(() => undefined);
  }
  cleanupConfirmed = true;
}, 40000);
