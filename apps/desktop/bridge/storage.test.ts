import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  openNativeProfileStorage,
  refuseProfileNewerThanBuild,
  openExistingNativeProfileStorage,
  recordedComputerId,
} from "./storage.ts";

// CPU-only provisioning double: no real files, fsync, descriptors or native
// profile are used. This does not attest crash durability or installed startup.
// macOS is an explicit mocked host value, restored after each case. Neither
// successful doubles nor platform refusals qualify native Linux/macOS storage.
const platformDescriptor = Object.getOwnPropertyDescriptor(
  process,
  "platform",
)!;
const fixture = vi.hoisted(() => {
  type Node = {
    kind: "directory" | "file" | "symlink";
    dev: bigint;
    ino: bigint;
    uid: bigint;
    mode: bigint;
    content: string;
  };
  const nodes = new Map<string, Node>();
  const held = new Map<number, Node>();
  const mkdirs: string[] = [];
  const opened: number[] = [];
  const closed: number[] = [];
  const writes: string[] = [];
  const faults = new Map<string, string>();
  const synced: Node[] = [];
  let nextInode = 20n;
  let nextFd = 10;
  const error = (code: string): Error =>
    Object.assign(new Error("synthetic storage boundary"), { code });
  const directory = (path: string): void => {
    nodes.set(path, {
      kind: "directory",
      dev: 7n,
      ino: nextInode++,
      uid: 501n,
      mode: 0o40700n,
      content: "",
    });
  };
  const node = (path: string): Node => {
    const n = nodes.get(path);
    if (!n) throw error("ENOENT");
    return n;
  };
  const stat = (n: Node | undefined, options: unknown): object => {
    if (!n || (options as { bigint?: unknown }).bigint !== true)
      throw error("EBADF");
    return {
      dev: n.dev,
      ino: n.ino,
      uid: n.uid,
      mode: n.mode,
      nlink: 1n,
      size: BigInt(Buffer.byteLength(n.content)),
      mtimeNs: 1n,
      ctimeNs: 1n,
      isDirectory: () => n.kind === "directory",
      isSymbolicLink: () => n.kind === "symlink",
      isFile: () => n.kind === "file",
    };
  };
  const fs = {
    constants: {
      O_RDONLY: 0,
      O_WRONLY: 1,
      O_CREAT: 2,
      O_EXCL: 4,
      O_NOFOLLOW: 8,
      O_NONBLOCK: 16,
    },
    lstatSync: (path: string, options: unknown): object =>
      stat(node(path), options),
    fstatSync: (fd: number, options: unknown): object =>
      stat(held.get(fd), options),
    realpathSync: (path: string): string => {
      node(path);
      return path;
    },
    mkdirSync: (path: string, options: { mode: number }): void => {
      mkdirs.push(path);
      if (options.mode !== 0o700) throw error("EINVAL");
      const fault = faults.get(path);
      if (fault) throw error(fault);
      if (nodes.has(path)) throw error("EEXIST");
      directory(path);
    },
    openSync: (path: string, flags: number, mode?: number): number => {
      if (flags & 2) {
        if (nodes.has(path) || mode !== 0o600) throw error("EEXIST");
        nodes.set(path, {
          kind: "file",
          dev: 7n,
          ino: nextInode++,
          uid: 501n,
          mode: 0o100600n,
          content: "",
        });
      }
      const fd = nextFd++;
      held.set(fd, node(path));
      opened.push(fd);
      return fd;
    },
    writeFileSync: (fd: number, content: string): void => {
      const n = held.get(fd);
      if (!n) throw error("EBADF");
      n.content = content;
      writes.push(content);
    },
    readSync: (
      fd: number,
      output: Buffer,
      offset: number,
      length: number,
      position: number,
    ): number => {
      const n = held.get(fd);
      if (!n) throw error("EBADF");
      return Buffer.from(n.content).copy(
        output,
        offset,
        position,
        position + length,
      );
    },
    fsyncSync: (fd: number): void => {
      const n = held.get(fd);
      if (!n) throw error("EBADF");
      synced.push(n);
    },
    linkSync: (from: string, to: string): void => {
      if (faults.get(to) === "RACE") {
        // Another provisioner names the profile first.
        file(
          to,
          JSON.stringify({
            schema: "farol-native-profile/2",
            profileId: "other-profile",
            computerId: "computer",
          }) + "\n",
        );
      }
      if (nodes.has(to)) throw error("EEXIST");
      nodes.set(to, node(from));
    },
    closeSync: (fd: number): void => {
      closed.push(fd);
      held.delete(fd);
    },
    readdirSync: (path: string): string[] => {
      node(path);
      return [...nodes.keys()]
        .filter((name) => name.startsWith(path + "/"))
        .map((name) => name.slice(path.length + 1))
        .filter((name) => !name.includes("/"));
    },
    rmSync: (path: string): void => {
      nodes.delete(path);
    },
  };
  // A file another process of the profile left.
  const file = (path: string, content = ""): void => {
    nodes.set(path, {
      kind: "file",
      dev: 7n,
      ino: nextInode++,
      uid: 501n,
      mode: 0o100600n,
      content,
    });
  };
  const reset = (): void => {
    nodes.clear();
    held.clear();
    faults.clear();
    synced.length = 0;
    mkdirs.length = 0;
    opened.length = 0;
    closed.length = 0;
    writes.length = 0;
    nextInode = 20n;
    nextFd = 10;
    directory("/fixture/state");
  };
  const existing = (): void => {
    for (const path of [
      "/fixture/state/go-core",
      "/fixture/state/go-core/computer",
      "/fixture/state/go-core/chat",
      "/fixture/state/go-core/task",
    ])
      directory(path);
    nodes.set("/fixture/state/go-core/profile.json", {
      kind: "file",
      dev: 7n,
      ino: nextInode++,
      uid: 501n,
      mode: 0o100600n,
      content:
        JSON.stringify({
          schema: "farol-native-profile/1",
          profileId: "existing-profile",
          computerId: "computer",
        }) + "\n",
    });
    // A core has served this profile.
    file("/fixture/state/go-core/computer/computer-access.json", "{}");
  };
  return {
    fs,
    nodes,
    node,
    mkdirs,
    opened,
    closed,
    writes,
    faults,
    synced,
    reset,
    existing,
    file,
  };
});
vi.mock("node:fs", () => ({ default: fixture.fs }));
vi.mock("node:crypto", () => ({ randomUUID: () => "new-profile" }));
beforeEach(() => {
  fixture.reset();
  Object.defineProperty(process, "platform", {
    ...platformDescriptor,
    value: "darwin",
  });
  vi.spyOn(process, "getuid").mockReturnValue(501);
});
afterEach(() => {
  Object.defineProperty(process, "platform", platformDescriptor);
  vi.restoreAllMocks();
  expect(Object.getOwnPropertyDescriptor(process, "platform")).toEqual(
    platformDescriptor,
  );
});

it("provisions and reopens the same mocked storage on a Linux host", () => {
  Object.defineProperty(process, "platform", {
    ...platformDescriptor,
    value: "linux",
  });
  const created = openNativeProfileStorage("/fixture/state", "computer");
  expect(created).toEqual({
    profileId: "new-profile",
    root: "/fixture/state/go-core",
    storeMode: "create",
    settingsMutations: true,
  });
  // Until a core has published its store, every launch asks it to create.
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual(
    created,
  );
  fixture.file("/fixture/state/go-core/computer/computer-access.json", "{}");
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual({
    ...created,
    storeMode: "open",
  });
});

it.each(["win32", "freebsd"] as const)(
  "refuses the unsupported %s host without provisioning mocked storage",
  (platform) => {
    Object.defineProperty(process, "platform", {
      ...platformDescriptor,
      value: platform,
    });
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow(
      expect.objectContaining({
        state: "refused",
        code: "native_profile_storage_invalid",
      }),
    );
    expect(fixture.mkdirs).toEqual([]);
    expect(fixture.opened).toEqual([]);
    expect(fixture.closed).toEqual([]);
    expect(fixture.writes).toEqual([]);
    expect([...fixture.nodes.keys()]).toEqual(["/fixture/state"]);
  },
);

it("creates the version 2 mutation child only in known first provisioning", () => {
  const out = openNativeProfileStorage("/fixture/state", "computer");
  expect(out).toEqual({
    profileId: "new-profile",
    root: "/fixture/state/go-core",
    storeMode: "create",
    settingsMutations: true,
  });
  expect(fixture.mkdirs).toEqual([
    "/fixture/state/go-core",
    "/fixture/state/go-core/computer",
    "/fixture/state/go-core/computer/mutations",
    "/fixture/state/go-core/chat",
    "/fixture/state/go-core/task",
  ]);
  expect(fixture.node(out.root + "/task").mode).toBe(0o40700n);
  expect(JSON.parse(fixture.writes[0]!)).toEqual({
    schema: "farol-native-profile/2",
    profileId: "new-profile",
    computerId: "computer",
  });
  expect(fixture.closed).toEqual(fixture.opened);
  expect(Object.isFrozen(out)).toBe(true);
});

it("provisions Go storage beside retained desktop state without importing its authority", () => {
  // Synthetic pre-Go desktop data. Presence is not admission, a clean Quit,
  // a credential or a completed update. Those owners retain their own records.
  const retained = [
    ["configuration.json", "synthetic configuration with existing grants"],
    ["connector-reference.json", "synthetic stored credential reference"],
    ["last-quit.json", "synthetic unknown quit"],
    ["installed-updates/retained.json", "synthetic unfinished update"],
  ] as const;
  fixture.fs.mkdirSync("/fixture/state/installed-updates", { mode: 0o700 });
  for (const [name, content] of retained) {
    const fd = fixture.fs.openSync("/fixture/state/" + name, 2 | 4, 0o600);
    fixture.fs.writeFileSync(fd, content);
    fixture.fs.closeSync(fd);
  }
  const before = new Map(
    [...fixture.nodes].map(([name, node]) => [name, { ...node }]),
  );
  fixture.writes.length = 0;
  const selected = openNativeProfileStorage("/fixture/state", "computer");
  expect(selected.storeMode).toBe("create");
  for (const [name, value] of before) expect(fixture.node(name)).toEqual(value);
  expect(fixture.writes).toHaveLength(1);
  expect(JSON.parse(fixture.writes[0]!)).toEqual({
    schema: "farol-native-profile/2",
    profileId: "new-profile",
    computerId: "computer",
  });
  expect([...fixture.nodes.keys()].filter((name) => !before.has(name))).toEqual(
    [
      "/fixture/state/go-core",
      "/fixture/state/go-core/computer",
      "/fixture/state/go-core/computer/mutations",
      "/fixture/state/go-core/chat",
      "/fixture/state/go-core/task",
      "/fixture/state/go-core/profile.json",
    ],
  );
  expect(fixture.closed).toEqual(fixture.opened);
});

it.each([
  ["farol-native-profile/3", true],
  ["farol-native-profile/10", true],
  ["farol-native-profile/99999999999999999999999", true],
  ["farol-native-profile/3", false],
])(
  "refuses profile schema %s from a newer build with its own code and never rewrites it",
  (schema, extraField) => {
    fixture.existing();
    const profile = fixture.node("/fixture/state/go-core/profile.json");
    profile.content =
      JSON.stringify({
        schema,
        profileId: "existing-profile",
        computerId: "computer",
        ...(extraField ? { addedByNewerBuild: "x" } : {}),
      }) + "\n";
    const before = profile.content;
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow(
      expect.objectContaining({
        state: "refused",
        code: "FAROL_PROFILE_NEWER_THAN_BUILD",
      }),
    );
    expect(fixture.node("/fixture/state/go-core/profile.json").content).toBe(
      before,
    );
    expect(fixture.writes).toEqual([]);
    expect(fixture.closed).toEqual(fixture.opened);
  },
);

const writeProfile = (schema: unknown): void => {
  fixture.existing();
  fixture.node("/fixture/state/go-core/profile.json").content =
    JSON.stringify({ schema, profileId: "p", computerId: "computer" }) + "\n";
};

it.each([
  "farol-native-profile/3",
  "farol-native-profile/12345678901234567890",
])(
  "the early read-only probe refuses %s before anything is written",
  (schema) => {
    writeProfile(schema);
    const snapshot = (): string =>
      JSON.stringify([...fixture.nodes], (_key, value: unknown) =>
        typeof value === "bigint" ? String(value) : value,
      );
    const before = snapshot();
    expect(() => refuseProfileNewerThanBuild("/fixture/state")).toThrow(
      expect.objectContaining({
        state: "refused",
        code: "FAROL_PROFILE_NEWER_THAN_BUILD",
      }),
    );
    expect(fixture.writes).toEqual([]);
    expect(fixture.mkdirs).toEqual([]);
    expect(snapshot()).toBe(before);
    expect(fixture.closed).toEqual(fixture.opened);
  },
);

it.each(["farol-native-profile/1", "farol-native-profile/2", "other/9", 7])(
  "the early probe leaves schema %s to the full check",
  (schema) => {
    writeProfile(schema);
    expect(() => refuseProfileNewerThanBuild("/fixture/state")).not.toThrow();
  },
);

it("the early probe ignores an absent or unreadable profile", () => {
  expect(() => refuseProfileNewerThanBuild("/fixture/state")).not.toThrow();
  fixture.existing();
  fixture.node("/fixture/state/go-core/profile.json").content = "{not json";
  expect(() => refuseProfileNewerThanBuild("/fixture/state")).not.toThrow();
});

it("reads the Computer identity an earlier start recorded, or none", () => {
  expect(recordedComputerId("/fixture/state")).toBeNull();
  fixture.existing();
  const marker = fixture.node("/fixture/state/go-core/profile.json");
  expect(recordedComputerId("/fixture/state")).toBe("computer");
  for (const content of ["{not json", "null", '{"computerId":"a b"}']) {
    marker.content = content;
    expect(recordedComputerId("/fixture/state")).toBeNull();
  }
  expect(fixture.closed).toEqual(fixture.opened);
  expect(fixture.mkdirs).toEqual([]);
});

it.each(["farol-native-profile/0", "farol-native-profile/03", "other/3"])(
  "keeps the generic refusal for the unrecognised schema %s",
  (schema) => {
    fixture.existing();
    fixture.node("/fixture/state/go-core/profile.json").content =
      JSON.stringify({
        schema,
        profileId: "existing-profile",
        computerId: "computer",
      }) + "\n";
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow("native_profile_storage_invalid");
  },
);

it("opens an existing exact profile without provisioning children or changing its identity", () => {
  fixture.existing();
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual({
    profileId: "existing-profile",
    root: "/fixture/state/go-core",
    storeMode: "open",
    settingsMutations: false,
  });
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.writes).toEqual([]);
  expect(fixture.closed).toEqual(fixture.opened);
});

it("refuses an existing missing Task child without repair or marker mutation", () => {
  fixture.existing();
  fixture.nodes.delete("/fixture/state/go-core/task");
  expect(() =>
    openNativeProfileStorage("/fixture/state", "computer"),
  ).toThrow();
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.nodes.has("/fixture/state/go-core/task")).toBe(false);
  expect(fixture.writes).toEqual([]);
  expect(fixture.closed).toEqual(fixture.opened);
});

it.each(["permissions", "owner", "symlink"])(
  "refuses existing Task %s without child mutation",
  (kind) => {
    fixture.existing();
    const node = fixture.node("/fixture/state/go-core/task");
    if (kind === "permissions") node.mode = 0o40750n;
    else if (kind === "owner") node.uid = 502n;
    else node.kind = "symlink";
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow("native_profile_storage_invalid");
    expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
    expect(fixture.writes).toEqual([]);
    expect(fixture.closed).toEqual(fixture.opened);
  },
);

it("finishes a first provisioning that was cut short, and asks to create", () => {
  const taskPath = "/fixture/state/go-core/task";
  fixture.faults.set(taskPath, "ENOSPC");
  expect(() =>
    openNativeProfileStorage("/fixture/state", "computer"),
  ).toThrow();
  expect(fixture.writes).toEqual([]);
  fixture.faults.clear();
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual({
    profileId: "new-profile",
    root: "/fixture/state/go-core",
    storeMode: "create",
    settingsMutations: true,
  });
  expect(fixture.nodes.has(taskPath)).toBe(true);
  expect(fixture.writes).toHaveLength(1);
  expect(fixture.closed).toEqual(fixture.opened);
});

it.each(["", '{"schema":"farol-native-profile/2","prof'])(
  "writes the marker a first run cut short again (%j)",
  (content) => {
    openNativeProfileStorage("/fixture/state", "computer");
    fixture.node("/fixture/state/go-core/profile.json").content = content;
    fixture.writes.length = 0;
    expect(
      openNativeProfileStorage("/fixture/state", "computer").storeMode,
    ).toBe("create");
    expect(fixture.writes).toHaveLength(1);
  },
);

it("syncs the marker again that an earlier run wrote", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.synced.length = 0;
  openNativeProfileStorage("/fixture/state", "computer");
  expect(fixture.synced).toContain(
    fixture.node("/fixture/state/go-core/profile.json"),
  );
});

it("reads the identity another provisioner published first", () => {
  fixture.faults.set("/fixture/state/go-core/profile.json", "RACE");
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual({
    profileId: "other-profile",
    root: "/fixture/state/go-core",
    storeMode: "create",
    settingsMutations: true,
  });
  expect(
    [...fixture.nodes.keys()].filter((name) => name.endsWith(".tmp")),
  ).toEqual([]);
  expect(fixture.closed).toEqual(fixture.opened);
});

it("clears a marker a killed run had not yet named", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.nodes.delete("/fixture/state/go-core/profile.json");
  fixture.file("/fixture/state/go-core/.profile-left.tmp", "{");
  expect(openNativeProfileStorage("/fixture/state", "computer").storeMode).toBe(
    "create",
  );
  expect(fixture.nodes.has("/fixture/state/go-core/.profile-left.tmp")).toBe(
    false,
  );
});

it.each([
  ["profile.json", "symlink"],
  ["profile.json", "mode"],
  ["profile.json", "owner"],
  ["computer/computer-access.lock", "symlink"],
  ["computer/computer-access.lock", "mode"],
  ["computer/.computer-access-first.tmp", "owner"],
  ["computer/mutations", "symlink"],
  ["chat", "mode"],
])(
  "refuses a never-served profile with a foreign %s (%s), untouched",
  (name, kind) => {
    openNativeProfileStorage("/fixture/state", "computer");
    const target = "/fixture/state/go-core/" + name;
    if (!fixture.nodes.has(target)) fixture.file(target);
    const node = fixture.node(target);
    if (kind === "symlink") node.kind = "symlink";
    else if (kind === "owner") node.uid = 502n;
    else node.mode = node.kind === "directory" ? 0o40750n : 0o100640n;
    fixture.mkdirs.length = 0;
    fixture.writes.length = 0;
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow("native_profile_storage_invalid");
    expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
    expect(fixture.writes).toEqual([]);
    expect(fixture.node(target)).toBe(node);
  },
);

it("neither creates over nor writes to a profile whose lock tells of a former life", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.file("/fixture/state/go-core/computer/computer-access.lock", "J");
  fixture.mkdirs.length = 0;
  fixture.writes.length = 0;
  expect(() => openNativeProfileStorage("/fixture/state", "computer")).toThrow(
    "native_profile_storage_invalid",
  );
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.writes).toEqual([]);
});

it("keeps a marker that another provisioner made whole after it was judged cut", () => {
  const marker = "/fixture/state/go-core/profile.json";
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.node(marker).content = "";
  // The other one replaces the cut marker once it was judged: the second read,
  // after the one that asks for a newer build.
  const read = fixture.fs.readSync;
  let reads = 0;
  vi.spyOn(fixture.fs, "readSync").mockImplementation((...args) => {
    const count = read(...args);
    if (++reads === 2)
      fixture.file(
        marker,
        JSON.stringify({
          schema: "farol-native-profile/2",
          profileId: "other-profile",
          computerId: "computer",
        }) + "\n",
      );
    return count;
  });
  expect(openNativeProfileStorage("/fixture/state", "computer").profileId).toBe(
    "other-profile",
  );
});

it("reads the named profile when its own file went as a leftover", () => {
  const marker = "/fixture/state/go-core/profile.json";
  vi.spyOn(fixture.fs, "linkSync").mockImplementationOnce((from) => {
    fixture.file(
      marker,
      JSON.stringify({
        schema: "farol-native-profile/2",
        profileId: "other-profile",
        computerId: "computer",
      }) + "\n",
    );
    fixture.nodes.delete(from);
    throw Object.assign(new Error("synthetic"), { code: "ENOENT" });
  });
  expect(openNativeProfileStorage("/fixture/state", "computer").profileId).toBe(
    "other-profile",
  );
  expect(fixture.closed).toEqual(fixture.opened);
});

it("asks to create again over what an interrupted first start leaves", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  const computer = "/fixture/state/go-core/computer";
  fixture.file(computer + "/computer-access.lock");
  fixture.file(computer + "/.computer-access-first.tmp", "{");
  // Both are older than the first start, so neither speaks of a served core.
  fixture.file("/fixture/state/running.json", "{}");
  fixture.file("/fixture/state/config.json", "{}");
  expect(openNativeProfileStorage("/fixture/state", "computer").storeMode).toBe(
    "create",
  );
});

it.each([
  "chat/fresh-session.claim",
  "chat-retired-1",
  "task/kept",
  "computer/mutations/record",
  "computer/computer-access.transition",
  "computer/.mutation-writer.lock",
  "unknown",
])(
  "never asks to create over a former life without its store (%s)",
  (evidence) => {
    openNativeProfileStorage("/fixture/state", "computer");
    fixture.file("/fixture/state/go-core/" + evidence);
    fixture.writes.length = 0;
    fixture.mkdirs.length = 0;
    expect(
      openNativeProfileStorage("/fixture/state", "computer").storeMode,
    ).toBe("open");
    expect(fixture.writes).toEqual([]);
    expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  },
);

it("neither repairs nor creates over a former life that lost more", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.file("/fixture/state/go-core/chat/fresh-session.claim");
  fixture.nodes.delete("/fixture/state/go-core/task");
  fixture.mkdirs.length = 0;
  fixture.writes.length = 0;
  expect(() =>
    openNativeProfileStorage("/fixture/state", "computer"),
  ).toThrow();
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.writes).toEqual([]);
});

it("makes nothing in a never-served profile of a newer build", () => {
  openNativeProfileStorage("/fixture/state", "computer");
  fixture.node("/fixture/state/go-core/profile.json").content =
    JSON.stringify({ schema: "farol-native-profile/3" }) + "\n";
  fixture.nodes.delete("/fixture/state/go-core/task");
  fixture.writes.length = 0;
  expect(() => openNativeProfileStorage("/fixture/state", "computer")).toThrow(
    expect.objectContaining({ code: "FAROL_PROFILE_NEWER_THAN_BUILD" }),
  );
  expect(fixture.writes).toEqual([]);
  expect(fixture.nodes.has("/fixture/state/go-core/task")).toBe(false);
});

it("opens the exact version 2 layout without reprovisioning the journal", () => {
  const first = openNativeProfileStorage("/fixture/state", "computer");
  fixture.file("/fixture/state/go-core/computer/computer-access.json", "{}");
  fixture.mkdirs.length = 0;
  fixture.writes.length = 0;
  expect(openNativeProfileStorage("/fixture/state", "computer")).toEqual({
    ...first,
    storeMode: "open",
  });
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.writes).toEqual([]);
});

it.each(["missing", "permissions", "owner", "symlink"])(
  "refuses version 2 mutation storage %s without repair or downgrade",
  (kind) => {
    openNativeProfileStorage("/fixture/state", "computer");
    fixture.file("/fixture/state/go-core/computer/computer-access.json", "{}");
    const target = "/fixture/state/go-core/computer/mutations";
    if (kind === "missing") fixture.nodes.delete(target);
    else if (kind === "permissions") fixture.node(target).mode = 0o40750n;
    else if (kind === "owner") fixture.node(target).uid = 502n;
    else fixture.node(target).kind = "symlink";
    fixture.mkdirs.length = 0;
    fixture.writes.length = 0;
    expect(() =>
      openNativeProfileStorage("/fixture/state", "computer"),
    ).toThrow();
    expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
    expect(fixture.writes).toEqual([]);
  },
);

it("does not infer a version 1 mutation route from an ambient directory", () => {
  fixture.existing();
  fixture.fs.mkdirSync("/fixture/state/go-core/computer/mutations", {
    mode: 0o700,
  });
  fixture.mkdirs.length = 0;
  expect(
    openNativeProfileStorage("/fixture/state", "computer").settingsMutations,
  ).toBe(false);
  expect(fixture.mkdirs).toEqual(["/fixture/state/go-core"]);
  expect(fixture.writes).toEqual([]);
});

it("selects existing recovery identity without any provisioning attempt", () => {
  fixture.existing();
  expect(
    openExistingNativeProfileStorage("/fixture/state", "computer"),
  ).toMatchObject({
    storeMode: "open",
    settingsMutations: false,
  });
  expect(fixture.mkdirs).toEqual([]);
  expect(fixture.writes).toEqual([]);
  expect(fixture.closed).toEqual(fixture.opened);
});
it("refuses missing recovery storage without creating or retrying", () => {
  expect(() =>
    openExistingNativeProfileStorage("/fixture/state", "computer"),
  ).toThrow();
  expect(fixture.mkdirs).toEqual([]);
  expect(fixture.writes).toEqual([]);
  expect([...fixture.nodes.keys()]).toEqual(["/fixture/state"]);
});
