// Golden rows for Git metadata discovery. This test builds each case on disk,
// asks the TypeScript owner and compares with tests/fixtures/git-metadata-cases.json;
// modules/computer/infra/filesystem/metadata_test.go builds the same trees from
// that file. The fixture is written from here, never by hand:
// FAROL_WRITE_GOLDEN=1 npx vitest run tests/integration/git-metadata-cases.test.ts
import { execFile } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { afterEach, describe, expect, it } from "vitest";

import { discoverWorkspaceGitMetadata } from "../../src/modules/computer/infra/native/verification";

const FIXTURE = path.join(
  import.meta.dirname,
  "../fixtures/git-metadata-cases.json",
);
const executeFile = promisify(execFile);

// Paths are relative to a fresh private directory, the workspace root is
// `work`, and `{base}` in a text or a link target stands for that directory.
type Entry = Readonly<{
  path: string;
  kind: "directory" | "file" | "link" | "pipe";
  text?: string;
  target?: string;
  mode?: string;
}>;
type Case = Readonly<{
  name: string;
  historyApproved: boolean;
  entries: readonly Entry[];
}>;

const directory = (name: string, mode?: string): Entry => ({
  path: name,
  kind: "directory",
  ...(mode === undefined ? {} : { mode }),
});
const file = (name: string, text: string): Entry => ({
  path: name,
  kind: "file",
  text,
});
const link = (name: string, target: string): Entry => ({
  path: name,
  kind: "link",
  target,
});

// A linked worktree `work` of the repository `main`, with each of its three
// pointer files open to change.
function linked(
  change: Readonly<{
    main?: string;
    name?: string;
    dot?: string;
    common?: string;
    back?: string;
  }> = {},
): Entry[] {
  const main = change.main ?? "main";
  const admin = `${main}/.git/worktrees/${change.name ?? "work"}`;
  return [
    directory(admin),
    file("work/.git", change.dot ?? `gitdir: {base}/${admin}\n`),
    file(`${admin}/commondir`, change.common ?? "../..\n"),
    file(`${admin}/gitdir`, change.back ?? "{base}/work/.git\n"),
  ];
}

// `../..` behind as many `./` as make the file exactly this long.
const paddedCommon = (bytes: number): string => {
  const tail = bytes % 2 === 0 ? "../..\n" : ".././..";
  return `${"./".repeat((bytes - tail.length) / 2)}${tail}`;
};

const CASES: readonly Case[] = [
  {
    name: "no repository",
    historyApproved: true,
    entries: [file("work/note.md", "hello\n")],
  },
  {
    name: "bare repository",
    historyApproved: true,
    entries: [
      file("work/HEAD", "ref: refs/heads/main\n"),
      directory("work/objects"),
      directory("work/refs"),
    ],
  },
  {
    name: "primary checkout with history approval",
    historyApproved: true,
    entries: [directory("work/.git")],
  },
  {
    name: "primary checkout without history approval",
    historyApproved: false,
    entries: [directory("work/.git")],
  },
  {
    name: "primary metadata spelled in another case",
    historyApproved: true,
    entries: [directory("work/.GIT")],
  },
  {
    name: "linked worktree without history approval",
    historyApproved: false,
    entries: linked(),
  },
  {
    name: "linked worktree with history approval",
    historyApproved: true,
    entries: linked(),
  },
  {
    name: "linked worktree with relative pointers and no final newline",
    historyApproved: false,
    entries: linked({
      dot: "gitdir: ../main/.git/worktrees/work",
      common: "../..",
      back: "../../../../work/.git",
    }),
  },
  {
    name: "pointer behind a byte order mark",
    historyApproved: false,
    entries: linked({ dot: "\ufeffgitdir: ../main/.git/worktrees/work\n" }),
  },
  {
    name: "worktree name ending in U+0085",
    historyApproved: false,
    entries: linked({ name: "work\u0085" }),
  },
  {
    name: "worktree name ending in a no-break space",
    historyApproved: false,
    entries: linked({ name: "work\u00a0" }),
  },
  {
    name: "commondir of exactly 4096 bytes",
    historyApproved: false,
    entries: linked({ common: paddedCommon(4096) }),
  },
  {
    name: "commondir of 4097 bytes",
    historyApproved: false,
    entries: linked({ common: paddedCommon(4097) }),
  },
  {
    name: "submodule",
    historyApproved: true,
    entries: [
      directory("super/.git/modules/work"),
      file("work/.git", "gitdir: ../super/.git/modules/work\n"),
    ],
  },
  {
    name: "broken git file",
    historyApproved: true,
    entries: [file("work/.git", "not a git pointer\n")],
  },
  {
    name: "empty git file",
    historyApproved: true,
    entries: [file("work/.git", "")],
  },
  {
    name: "pointer ending in CR LF",
    historyApproved: true,
    entries: linked({ dot: "gitdir: ../main/.git/worktrees/work\r\n" }),
  },
  {
    name: "pointer with a second line",
    historyApproved: true,
    entries: linked({ dot: "gitdir: ../main/.git/worktrees/work\n\n" }),
  },
  {
    name: "pointer with a trailing space",
    historyApproved: true,
    entries: linked({ dot: "gitdir: ../main/.git/worktrees/work \n" }),
  },
  {
    name: "pointer to a missing directory",
    historyApproved: true,
    entries: [file("work/.git", "gitdir: ../gone/.git/worktrees/work\n")],
  },
  {
    name: "pointer spelled in another case",
    historyApproved: true,
    entries: linked({ dot: "gitdir: ../Main/.git/worktrees/work\n" }),
  },
  {
    name: "pointer through a path with a quote",
    historyApproved: true,
    entries: linked({ main: 'ma"in' }),
  },
  {
    name: "backlink to another checkout",
    historyApproved: true,
    entries: linked({ back: "{base}/other/.git\n" }),
  },
  {
    name: "backlink with two lines",
    historyApproved: true,
    entries: linked({ back: "{base}/work/.git\nmore\n" }),
  },
  {
    name: "commondir that is not the parent of worktrees",
    historyApproved: true,
    entries: [
      ...linked({ common: "{base}/elsewhere\n" }),
      directory("elsewhere"),
    ],
  },
  {
    name: "git directory outside worktrees",
    historyApproved: true,
    entries: [
      directory("main/.git/other/work"),
      file("work/.git", "gitdir: ../main/.git/other/work\n"),
      file("main/.git/other/work/commondir", "../..\n"),
      file("main/.git/other/work/gitdir", "{base}/work/.git\n"),
    ],
  },
  {
    name: "git entry that is a link to a directory",
    historyApproved: true,
    entries: [directory("outside"), link("work/.git", "{base}/outside")],
  },
  {
    name: "pointer through a link",
    historyApproved: true,
    entries: [
      ...linked({ dot: "gitdir: ../alias/worktrees/work\n" }),
      link("alias", "{base}/main/.git"),
    ],
  },
  {
    name: "git entry that is a pipe",
    historyApproved: true,
    entries: [{ path: "work/.git", kind: "pipe" }],
  },
  {
    name: "root that the group can write",
    historyApproved: true,
    entries: [directory("work/.git"), directory("work", "770")],
  },
  {
    name: "git file that cannot be read",
    historyApproved: true,
    entries: linked().map((entry) =>
      entry.path === "work/.git" ? { ...entry, mode: "000" } : entry,
    ),
  },
  {
    name: "pointer file that cannot be read",
    historyApproved: true,
    entries: linked().map((entry) =>
      entry.path.endsWith("/commondir") ? { ...entry, mode: "000" } : entry,
    ),
  },
  {
    name: "git directory that cannot be opened",
    historyApproved: true,
    entries: [directory("work/.git", "000")],
  },
  {
    name: "git directory that others can write",
    historyApproved: true,
    entries: [directory("work/.git", "702")],
  },
  {
    name: "shared directory that the group can write",
    historyApproved: true,
    entries: [...linked(), directory("main/.git", "770")],
  },
];

const created: string[] = [];
afterEach(async () => {
  await Promise.all(
    created
      .splice(0)
      .map((base) => fs.rm(base, { recursive: true, force: true })),
  );
});

async function build(entries: readonly Entry[]): Promise<string> {
  const base = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-git-metadata-")),
  );
  created.push(base);
  await fs.mkdir(path.join(base, "work"), { mode: 0o700 });
  const text = (value: string): string => value.replaceAll("{base}", base);
  for (const entry of entries) {
    const target = path.join(base, entry.path);
    await fs.mkdir(path.dirname(target), { recursive: true, mode: 0o700 });
    if (entry.kind === "directory") {
      await fs.mkdir(target, { recursive: true, mode: 0o700 });
    } else if (entry.kind === "file") {
      await fs.writeFile(target, text(entry.text ?? ""), { mode: 0o600 });
    } else if (entry.kind === "link") {
      await fs.symlink(text(entry.target ?? ""), target);
    } else {
      await executeFile("mkfifo", [target]);
    }
    if (entry.mode !== undefined) {
      await fs.chmod(target, Number.parseInt(entry.mode, 8));
    }
  }
  return base;
}

async function answer(row: Case) {
  const base = await build(row.entries);
  const found = await discoverWorkspaceGitMetadata(
    path.join(base, "work"),
    row.historyApproved,
  );
  const relative = (value: string): string => value.replace(base, "{base}");
  return {
    ...row,
    metadata:
      found === null
        ? null
        : {
            gitDirectory: relative(found.gitDirectory),
            commonDirectory: relative(found.commonDirectory),
          },
  };
}

describe("Git metadata discovery golden rows", () => {
  it("answers every case as the fixture records it", async () => {
    const cases = [];
    for (const row of CASES) cases.push(await answer(row));
    if (process.env.FAROL_WRITE_GOLDEN === "1") {
      await fs.writeFile(FIXTURE, `${JSON.stringify({ cases }, null, 2)}\n`);
    }
    expect(JSON.parse(await fs.readFile(FIXTURE, "utf8"))).toEqual({ cases });
  });
});
