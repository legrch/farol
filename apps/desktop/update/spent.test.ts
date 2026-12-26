import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { desktopStatePaths } from "../host/paths";
import { recordAbsent } from "./adoption";
import { readRecord } from "./records";
import {
  installedProcessPaths,
  releaseSpentImages,
  type SpentImages,
} from "./spent";

// Disposable trees only: no process is listed, nothing outside the temporary
// profile is read or removed.
const UPDATES = 20;
const BUNDLE_BYTES = 4096;
// Unrelated names, as real ones are: none is part of another.
const hex = (name: string, length: number) =>
  createHash("sha256").update(name).digest("hex").slice(0, length);
const operationId = (n: number) => hex(`operation ${n}`, 32);
// Build 0 is the first installation; update n goes from build n-1 to build n.
const accepted = (n: number) => ({
  digest: hex(`image ${n}`, 64),
  version: `0.1.${n}`,
  buildId: hex(`build ${n}`, 64),
});
const operation = (n: number) => ({
  operationId: operationId(n),
  source: accepted(n - 1),
  target: accepted(n),
});

let home: string;
let userData: string;
let root: string;
// The owners of the two layouts saved configuration lies in. The Go core writes
// tunnel profiles under the connector root it is given, in "profiles".
const layout = () => desktopStatePaths({ userData });
const profiles = () => path.join(layout().secureMcpConnector, "profiles");
const codexConfig = () => path.join(home, ".codex/config.toml");
const directory = (file: string) =>
  fs.mkdir(file, { recursive: true, mode: 0o700 });
const at = (...parts: string[]) => path.join(root, ...parts);

async function record(file: string, value: unknown) {
  await fs.mkdir(path.dirname(file), { recursive: true, mode: 0o700 });
  await fs.writeFile(file, JSON.stringify(value) + "\n", { mode: 0o600 });
}
async function bundle(directory: string) {
  await fs.mkdir(path.join(directory, "Contents/Resources"), {
    recursive: true,
    mode: 0o700,
  });
  for (const name of ["Contents/executable", "Contents/Resources/app.asar"])
    await fs.writeFile(
      path.join(directory, name),
      Buffer.alloc(BUNDLE_BYTES / 2),
      { mode: 0o600 },
    );
}
const journal = (n: number, phase = "completed") =>
  record(at(operationId(n), "journal.json"), {
    schema: "farol.installed-update-journal/1",
    ...operation(n),
    phase,
  });
const receipt = (changed: Record<string, unknown> = {}) =>
  record(at("last-update.json"), {
    schema: "farol.ready-update/1",
    handle: "/private/retained.zip",
    manifest: {},
    operation: operation(UPDATES),
    observedAt: "2026-12-24T00:00:00.000Z",
    phase: "completed",
    runningBuildId: accepted(UPDATES).buildId,
    ...changed,
  });

/** The profile of an owner who has taken twenty updates. */
async function twentyUpdates() {
  for (let n = 1; n <= UPDATES; n++) {
    await journal(n);
    await record(at(operationId(n), "settled-receipt.json"), { kept: n });
    await bundle(at(operationId(n), "previous.app"));
  }
  for (let n = 0; n <= UPDATES; n++)
    await bundle(at("installed-execution", accepted(n).digest, "Farol.app"));
  await receipt();
  await record(path.join(layout().state, "config.json"), {});
}

/** Every file below the profile with its size. */
async function files(directory = userData): Promise<Map<string, number>> {
  const found = new Map<string, number>();
  for (const entry of await fs.readdir(directory, { withFileTypes: true })) {
    const file = path.join(directory, entry.name);
    if (entry.isDirectory())
      for (const [name, size] of await files(file)) found.set(name, size);
    else found.set(path.relative(userData, file), (await fs.lstat(file)).size);
  }
  return found;
}
const bytes = async (suffix: RegExp) =>
  [...(await files())]
    .filter(([name]) => suffix.test(name))
    .reduce((sum, [, size]) => sum + size, 0);
const IMAGE = /\.app\//u;
/** The images still under the name an update reads. */
async function images(): Promise<string[]> {
  return [
    ...new Set(
      [...(await files()).keys()]
        .map((name) => /^(.*?\.app)\//u.exec(name)?.[1])
        .filter((name) => name !== undefined),
    ),
  ]
    .filter((name) => !name.includes(".spent-"))
    .sort();
}
const image = (n: number, name = "previous.app") =>
  `installed-updates/${operationId(n)}/${name}`;
const capture = (n: number) =>
  `installed-updates/installed-execution/${accepted(n).digest}/Farol.app`;
const KEPT = () => [capture(UPDATES)];

const ports = (changed: Partial<SpentImages> = {}): SpentImages => ({
  userData,
  runningDigest: async () => accepted(UPDATES).digest,
  readRecord: (file) => readRecord(file),
  recordAbsent,
  processPaths: async () => [],
  codexConfig: codexConfig(),
  files: fs,
  removeDirectory: (directory, force) =>
    fs.rm(directory, { recursive: true, force }),
  exclusive: async (remove) => {
    await remove();
    return true;
  },
  ...changed,
});

beforeEach(async () => {
  home = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-spent-")),
  );
  userData = path.join(home, "profile");
  root = path.join(userData, "installed-updates");
  await directory(root);
});
afterEach(async () => {
  await fs.rm(home, { recursive: true, force: true });
});

describe("spent app images", () => {
  it("leaves only the running copy after twenty updates", async () => {
    await twentyUpdates();
    const records = [...(await files()).keys()].filter(
      (name) => !IMAGE.test(name),
    );
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);

    await releaseSpentImages(ports());

    expect(await images()).toEqual(KEPT());
    expect(await bytes(IMAGE)).toBe(BUNDLE_BYTES);
    expect(
      [...(await files()).keys()].filter((name) => !IMAGE.test(name)),
    ).toEqual(records);
  });

  it.each([
    "installed-updates/restore-pending.json",
    "installed-updates/download-pending.json",
    "installed-updates/package-cleanup-pending.json",
    "farol-state/installed-replacement.pending",
  ])("removes nothing beside %s", async (name) => {
    await twentyUpdates();
    await record(path.join(userData, name), {});
    await releaseSpentImages(ports());
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  it.each([
    ["a ready operation", { operation: operation(UPDATES) }],
    ["a ready preparation", { operation: null, preparation: operation(1) }],
  ])("removes nothing beside %s", async (_name, ready) => {
    await twentyUpdates();
    await record(at("ready.json"), {
      schema: "farol.ready-update/1",
      handle: "/private/next.zip",
      manifest: {},
      ...ready,
    });
    await releaseSpentImages(ports());
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  it("removes beside a download that waits to be installed", async () => {
    await twentyUpdates();
    await record(at("ready.json"), {
      schema: "farol.ready-update/1",
      handle: "/private/next.zip",
      manifest: {},
      operation: null,
    });
    await releaseSpentImages(ports());
    expect(await images()).toEqual(KEPT());
  });

  it("removes nothing while the running build is in doubt", async () => {
    await twentyUpdates();
    await expect(
      releaseSpentImages(
        ports({
          runningDigest: async () => {
            throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
          },
        }),
      ),
    ).rejects.toThrow("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  it("removes nothing beside a ready record that cannot be read", async () => {
    await twentyUpdates();
    await record(at("ready.json"), { schema: "other" });
    await expect(releaseSpentImages(ports())).rejects.toThrow();
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  it("keeps an earlier build's copy when that build runs again", async () => {
    await twentyUpdates();
    await releaseSpentImages(
      ports({ runningDigest: async () => accepted(1).digest }),
    );
    expect(await images()).toEqual([capture(1)]);
  });

  it("keeps what an unfinished or unreadable operation holds", async () => {
    await twentyUpdates();
    await journal(1, "launch_requested");
    await record(at(operationId(2), "journal.json"), { schema: "other" });
    await fs.rm(at(operationId(3), "journal.json"));
    await record(at(operationId(4), "rejected-target.json"), {});
    await journal(4, "rolled_back");
    await bundle(at(operationId(4), "failed.app"));
    await journal(5, "cancelled");
    await bundle(at(operationId(5), "staged.app"));
    await journal(6, "rollback_completed");
    await bundle(at(operationId(6), "failed.app"));
    // The image an update of an earlier version was relaunched from.
    await bundle(at(operationId(7), "launch-Farol.app"));

    const kept = await releaseSpentImages(ports());

    expect(await images()).toEqual(
      [...KEPT(), image(1), image(2), image(3)].sort(),
    );
    expect(kept).toEqual(
      expect.arrayContaining(
        [2, 3].map((n) => `${operationId(n)}: its journal cannot be read`),
      ),
    );
  });

  it("keeps what a live process holds or names", async () => {
    await twentyUpdates();
    await releaseSpentImages(
      ports({
        processPaths: async () => [
          path.join(userData, image(1), "Contents/executable"),
          path.join(userData, capture(2)),
          `/usr/bin/env node ${path.join(userData, capture(3))}/entry.js`,
        ],
      }),
    );
    expect(await images()).toEqual(
      [...KEPT(), image(1), capture(2), capture(3)].sort(),
    );
  });

  it("removes nothing when the processes cannot be listed", async () => {
    await twentyUpdates();
    await releaseSpentImages(ports({ processPaths: async () => null }));
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  const naming = () => ({
    command: `'${path.join(userData, capture(7))}/Contents/executable'`,
  });

  it.each([
    ["the tunnel profile", () => path.join(profiles(), "farol.yaml")],
    ["Farol's settings", () => path.join(layout().state, "config.json")],
    ["the Codex configuration", codexConfig],
  ])("keeps what %s names", async (_name, file) => {
    await twentyUpdates();
    await record(file(), naming());
    expect(await releaseSpentImages(ports())).toEqual([
      `installed-updates/installed-execution/${accepted(7).digest}: in use`,
    ]);
    expect(await images()).toEqual([...KEPT(), capture(7)].sort());
  });

  it("follows a linked Codex configuration", async () => {
    await twentyUpdates();
    const elsewhere = path.join(home, "dotfiles/codex.toml");
    await record(elsewhere, naming());
    await directory(path.dirname(codexConfig()));
    await fs.symlink(elsewhere, codexConfig());
    expect(await releaseSpentImages(ports())).toEqual([
      `installed-updates/installed-execution/${accepted(7).digest}: in use`,
    ]);
    expect(await images()).toEqual([...KEPT(), capture(7)].sort());
  });

  const unread = ["the saved configuration cannot be read"];

  it.each([
    [
      "a profile is a link",
      async () => {
        await directory(profiles());
        await fs.symlink("/nonexistent", path.join(profiles(), "farol.yaml"));
      },
    ],
    [
      "the Codex link dangles",
      async () => {
        await directory(path.dirname(codexConfig()));
        await fs.symlink("/nonexistent", codexConfig());
      },
    ],
    [
      "the state folder is missing",
      () => fs.rm(layout().state, { recursive: true }),
    ],
    [
      "Farol's settings are missing",
      () => fs.rm(path.join(layout().state, "config.json")),
    ],
    [
      "the Codex folder is a link that leads nowhere",
      () =>
        fs.symlink(path.join(home, "unmounted"), path.dirname(codexConfig())),
    ],
    [
      "the connector root is a link that leads nowhere",
      () => fs.symlink("/nonexistent", layout().secureMcpConnector),
    ],
    ...["state", "runtime", "client.lock"].map(
      (mark) =>
        [
          `the profiles are gone beside the connector's ${mark}`,
          () => directory(path.join(layout().secureMcpConnector, mark)),
        ] as const,
    ),
  ] as const)("removes nothing when %s", async (_name, spoil) => {
    await twentyUpdates();
    await spoil();
    expect(await releaseSpentImages(ports())).toEqual(unread);
    expect(await bytes(IMAGE)).toBe(41 * BUNDLE_BYTES);
  });

  it("removes where the connector never wrote a profile", async () => {
    await twentyUpdates();
    await directory(layout().secureMcpLaunch);
    expect(await releaseSpentImages(ports())).toEqual([]);
    expect(await images()).toEqual(KEPT());
  });

  /** As if a volume were mounted on one folder. */
  const mountedAt = (mount: string): SpentImages["files"] => ({
    readdir: fs.readdir,
    rename: fs.rename,
    lstat: (async (file: string) => {
      const info = await fs.lstat(file);
      return file === mount ? Object.assign(info, { dev: info.dev + 1 }) : info;
    }) as SpentImages["files"]["lstat"],
  });

  it.each(["previous.app", ".spent-previous.app"])(
    "leaves a %s that holds another volume",
    async (name) => {
      await twentyUpdates();
      const held = at(operationId(1), name);
      if (name.startsWith(".spent-"))
        await fs.rename(at(operationId(1), "previous.app"), held);
      expect(
        await releaseSpentImages(
          ports({ files: mountedAt(path.join(held, "Contents/Resources")) }),
        ),
      ).toEqual([
        `installed-updates/${operationId(1)}/${name}: changed or holds another volume`,
      ]);
      expect(
        [...(await files()).keys()].filter((file) =>
          file.startsWith(`installed-updates/${operationId(1)}/${name}/`),
        ),
      ).toHaveLength(2);
      expect(await bytes(IMAGE)).toBe(2 * BUNDLE_BYTES);
    },
  );

  it("says why it could not remove, and the next start finishes", async () => {
    await twentyUpdates();
    const kept = await releaseSpentImages(
      ports({
        removeDirectory: async () => {
          throw new Error("EPERM");
        },
      }),
    );
    expect(kept).toHaveLength(40);
    expect(kept.every((why) => why.endsWith(": EPERM"))).toBe(true);
    expect(
      await releaseSpentImages(ports({ processPaths: async () => null })),
    ).toEqual(["the processes cannot be listed"]);
    expect(await releaseSpentImages(ports())).toEqual([]);
    expect(await images()).toEqual(KEPT());
    expect(await bytes(IMAGE)).toBe(BUNDLE_BYTES);
  });

  it("asks for nothing when nothing is to be removed", async () => {
    const asked = ports({
      processPaths: () => Promise.reject(new Error("asked")),
    });
    expect(await releaseSpentImages(asked)).toEqual([]);
    await twentyUpdates();
    expect(await releaseSpentImages(ports())).toEqual([]);
    expect(await releaseSpentImages(asked)).toEqual([]);
  });

  it("stops where an update takes over", async () => {
    await twentyUpdates();
    let left = 3;
    expect(
      await releaseSpentImages(
        ports({
          exclusive: async (remove) => {
            if (left-- === 0) return false;
            await remove();
            return true;
          },
        }),
      ),
    ).toEqual(["an update has begun"]);
    expect(await bytes(IMAGE)).toBe(38 * BUNDLE_BYTES);
  });

  it("removes nothing more once a record says that an update is open", async () => {
    await twentyUpdates();
    let left = 3;
    const kept = await releaseSpentImages(
      ports({
        exclusive: async (remove) => {
          if (left-- === 0) await record(at("restore-pending.json"), {});
          await remove();
          return true;
        },
      }),
    );
    expect(kept).toHaveLength(37);
    expect(await bytes(IMAGE)).toBe(38 * BUNDLE_BYTES);
  });

  it("gives another folder its name back", async () => {
    await twentyUpdates();
    const previous = at(operationId(1), "previous.app");
    const kept = await releaseSpentImages(
      ports({
        files: {
          lstat: fs.lstat,
          readdir: fs.readdir,
          rename: async (from, to) => {
            if (from === previous) {
              await fs.rename(previous, path.join(home, "moved.app"));
              await bundle(previous);
              await fs.writeFile(path.join(previous, "note"), "the owner's");
            }
            await fs.rename(from, to);
          },
        },
      }),
    );
    expect(kept).toEqual([
      `installed-updates/${operationId(1)}/previous.app: changed`,
    ]);
    expect(await fs.readFile(path.join(previous, "note"), "utf8")).toBe(
      "the owner's",
    );
  });

  it("follows no link", async () => {
    await twentyUpdates();
    const elsewhere = path.join(home, "elsewhere");
    await bundle(path.join(elsewhere, "previous.app"));
    await fs.rm(at(operationId(1), "previous.app"), { recursive: true });
    await fs.symlink(
      path.join(elsewhere, "previous.app"),
      at(operationId(1), "previous.app"),
    );
    // A whole operation directory that is a link.
    await fs.rename(at(operationId(2)), path.join(elsewhere, "operation"));
    await fs.symlink(path.join(elsewhere, "operation"), at(operationId(2)));
    await releaseSpentImages(ports());
    expect(await images()).toEqual(KEPT());
    for (const name of ["previous.app", "operation/previous.app"])
      expect(await fs.readdir(path.join(elsewhere, name))).toEqual([
        "Contents",
      ]);
  });

  it("touches only what the updater made", async () => {
    await twentyUpdates();
    const foreign = [
      image(1, "Farol.app"),
      "installed-updates/farol-closed-pair-1/previous.app",
      "installed-updates-quarantine-1/previous.app",
      `installed-updates/installed-execution/${"f".repeat(64)}/Other.app`,
    ];
    for (const name of foreign) await bundle(path.join(userData, name));

    await releaseSpentImages(ports());

    expect(await images()).toEqual([...KEPT(), ...foreign].sort());
  });

  // A process that dies makes no further call. Every earlier step is done, the
  // removal it was in is half done, and nothing after it happens.
  it("survives a kill at every step", async () => {
    let calls = 0;
    await twentyUpdates();
    await releaseSpentImages(
      ports({
        removeDirectory: async (directory, force) => {
          calls++;
          await fs.rm(directory, { recursive: true, force });
        },
      }),
    );
    expect(calls).toBe(40);
    for (let killed = 1; killed <= calls; killed += 3) {
      await fs.rm(root, { recursive: true, force: true });
      await directory(root);
      await twentyUpdates();
      let call = 0;
      await releaseSpentImages(
        ports({
          removeDirectory: async (directory, force) => {
            if (++call < killed)
              return fs.rm(directory, { recursive: true, force });
            if (call === killed)
              for (const half of ["", "Farol.app"])
                await fs.rm(path.join(directory, half, "Contents/executable"), {
                  force: true,
                });
            throw new Error("killed");
          },
        }),
      );
      // Nothing half removed is left under a name an update reads.
      for (const name of await images())
        expect([...(await files()).keys()]).toEqual(
          expect.arrayContaining([
            `${name}/Contents/executable`,
            `${name}/Contents/Resources/app.asar`,
          ]),
        );
      expect(await images()).toEqual(expect.arrayContaining(KEPT()));

      await releaseSpentImages(ports());
      expect(await images()).toEqual(KEPT());
      expect(await bytes(IMAGE)).toBe(BUNDLE_BYTES);
    }
  });
});

describe("process paths", () => {
  const listing = (open: string, commands = "") =>
    installedProcessPaths(async (file) => ({
      stdout: file === "/bin/ps" ? commands : open,
    }));

  it("returns every open name and command line", async () => {
    expect(
      await listing(
        `p1\nftxt\nn/a b/Farol.app/x\np${process.pid}\nfcwd\nn/c\n`,
        "node /d/entry.js\n",
      ),
    ).toEqual(["/a b/Farol.app/x", "/c", "node /d/entry.js", ""]);
  });

  it("proves nothing without this process or when a command fails", async () => {
    expect(await listing("p1\nn/a\n")).toBeNull();
    expect(
      await installedProcessPaths(async () => {
        throw new Error("lsof failed");
      }),
    ).toBeNull();
  });
});
