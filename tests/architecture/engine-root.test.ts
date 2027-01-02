import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const engine = "apps/engine";
const modules = ["chat", "computer", "release", "task"];

type Result = {
  productionFiles: number;
  testFiles: number;
  violations: { code: string; file: string }[];
};
function run(directory: string): Result {
  const result = spawnSync(
    process.execPath,
    [
      path.join(root, "tooling/check-go-architecture.mjs"),
      "--root",
      directory,
      "--json",
    ],
    { cwd: root, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 },
  );
  expect(result.stderr).toBe("");
  return JSON.parse(result.stdout) as Result;
}
// The violations of a tree that holds only these files.
function check(...files: string[]) {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-root-"));
  try {
    const write = (name: string, text: string) => {
      const file = path.join(directory, name);
      fs.mkdirSync(path.dirname(file), { recursive: true });
      fs.writeFileSync(file, text);
    };
    write("go.mod", "module github.com/legrch/farol\n\ngo 1.27.3\n");
    for (const name of files)
      write(name, `package ${path.basename(path.dirname(name))}\n`);
    return run(directory).violations.map(({ code, file }) => `${code} ${file}`);
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
}

describe("the one root of the engine", () => {
  it.each([
    `${engine}/boot/app.go`,
    `${engine}/kernel/domain/fence/fence.go`,
    ...modules.map((name) => `${engine}/modules/${name}/domain/turn/turn.go`),
    "pkg/limit/limit.go",
    "pkg/pipe/pipe.go",
    // Finder leaves it where somebody looked.
    `${engine}/.DS_Store`,
  ])("admits %s", (file) => {
    expect(check(file)).toEqual([]);
  });

  it.each([
    // A second root of modules, whatever it holds and wherever it is.
    "modules/chat/domain/turn/turn.go",
    "modules/chat/domain/turn/turn_test.go",
    "modules/chat/domain/turn/testdata/turn.json",
    "apps/backend/modules/chat/domain/turn/turn.go",
    "pkg/modules/chat/turn.go",
    // The other places the engine had.
    "boot/app.go",
    "boot/container/chat_test.go",
    "cmd/farol/main.go",
    "kernel/domain/fence/fence.go",
    "pkg/kernel/domain/fence/fence.go",
    // Nothing else moves into the engine, and no transport in any depth.
    `${engine}/transport/desktop/server.go`,
    `${engine}/transport/desktop/server_test.go`,
    `${engine}/modules/chat/infra/transport/transport.go`,
    `${engine}/pkg/limit/limit.go`,
    `${engine}/gen/desktop/v1/desktop.go`,
  ])("refuses %s", (file) => {
    expect(check(file)).toContain(`GO_ENGINE_ROOT ${file}`);
  });

  it("reads every module, boot, the command and the kernel of this tree", () => {
    const { violations, productionFiles, testFiles } = run(root);
    expect(violations).toEqual([]);
    const listed = spawnSync("git", ["ls-files", "-z", "--", "*.go"], {
      cwd: root,
      encoding: "utf8",
      maxBuffer: 16 * 1024 * 1024,
    });
    expect(listed.status).toBe(0);
    const files = listed.stdout
      .split("\0")
      .filter(
        (file) => file && !/^(?:tests|resources\/native\/go)\//u.test(file),
      );
    for (const folder of [
      "boot",
      "cmd/farol",
      "kernel",
      ...modules.map((name) => `modules/${name}`),
    ])
      expect(
        files.filter((file) => file.startsWith(`${engine}/${folder}/`)).length,
        folder,
      ).toBeGreaterThan(0);
    // One more file than these, or one less, is a folder the checker does not
    // read as Git does.
    expect(productionFiles + testFiles).toBe(files.length);
  });

  // An import that the domain may not have, in each of the four modules.
  it.each(modules)("blocks a wrong import in %s", (name) => {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-root-"));
    try {
      const file = `${engine}/modules/${name}/domain/turn/turn.go`;
      fs.mkdirSync(path.dirname(path.join(directory, file)), {
        recursive: true,
      });
      fs.writeFileSync(
        path.join(directory, "go.mod"),
        "module github.com/legrch/farol\n\ngo 1.27.3\n",
      );
      fs.writeFileSync(
        path.join(directory, file),
        'package turn\n\nimport _ "net/http"\n',
      );
      expect(run(directory).violations).toEqual([
        expect.objectContaining({ code: "GO_PURE_IMPORT", file }),
      ]);
    } finally {
      fs.rmSync(directory, { recursive: true, force: true });
    }
  });
});
