import fs from "node:fs/promises";
import { realpathSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, expect, it, vi } from "vitest";
import { admitStartup } from "../../apps/desktop/boot/startup";

const folder = vi.hoisted(() => ({ userData: "" }));
vi.mock("electron", () => ({
  app: {
    getPath: () => folder.userData,
    whenReady: async () => undefined,
    hasSingleInstanceLock: () => true,
    on: () => undefined,
  },
}));

let root = "";
afterEach(() => fs.rm(root, { recursive: true, force: true }));

const build = {
  schema: 1 as const,
  product: "Farol" as const,
  version: "0.1.0-preview.0",
  bundleId: "io.github.legrch.farol" as const,
  updateChannel: "local-preview-only" as const,
  builtAt: "2026-09-16T09:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  buildId: "c".repeat(64),
};

it("leaves the profile as it found it when the package is damaged", async () => {
  root = realpathSync(await fs.mkdtemp(path.join(os.tmpdir(), "farol-admit-")));
  const state = path.join(root, "profile", "state");
  await fs.mkdir(state, { recursive: true, mode: 0o700 });
  await fs.writeFile(path.join(state, "running.json"), "a crashed run");
  folder.userData = path.join(root, "profile");
  const app = path.join(root, "Farol.app", "Contents", "Resources", "app");
  await fs.mkdir(app, { recursive: true });
  const hold = vi.fn();

  await expect(
    admitStartup(
      {
        directory: app,
        declarations: {
          compiledGoCore: {
            schema: "farol-core-artifact/1",
            build: {
              buildId: build.buildId,
              sourceSHA: build.sourceCommit,
              sourceTreeDigest: build.sourceTreeDigest,
              platform: {
                goos: process.platform,
                goarch: process.arch === "x64" ? "amd64" : process.arch,
              },
            },
            binary: { path: "farol", size: 4, sha256: "d".repeat(64) },
          },
          compiledGoResources: {},
          compiledGoShell: undefined,
        },
        environment: {
          buildIdentity: build,
          runtimeEnvironment: "production",
          statePaths: () => ({ state }),
        },
        cells: { run: { stopping: { get: () => false } } },
      } as never,
      { desktopAdmission: {}, startupStage: () => undefined } as never,
      { hold } as never,
      () => true,
    ),
  ).rejects.toThrow();

  expect(await fs.readdir(path.join(root, "profile"))).toEqual(["state"]);
  expect(await fs.readdir(state)).toEqual(["running.json"]);
  expect(await fs.readFile(path.join(state, "running.json"), "utf8")).toBe(
    "a crashed run",
  );
  expect(hold).not.toHaveBeenCalled();
});
