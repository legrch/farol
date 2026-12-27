// The engine's own Computer MCP server, held to the golden files of the
// JavaScript one: the same scenarios against `farol computer-mcp` as built from
// this tree, with its composition, its stdio and its exit codes.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll } from "vitest";

const directory = fs.realpathSync(
  fs.mkdtempSync(path.join(os.tmpdir(), "farol-mcp-engine-")),
);
afterAll(() => fs.rmSync(directory, { recursive: true, force: true }));

const binary = path.join(directory, "farol");
execFileSync("go", ["build", "-o", binary, "./apps/engine/cmd/farol"], {
  cwd: path.resolve(import.meta.dirname, "../../.."),
});
process.env.FAROL_MCP_GOLDEN_SERVER = JSON.stringify([binary, "computer-mcp"]);
await import("./mcp-golden.test");
