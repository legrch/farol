import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";
import { checkContracts } from "../../tooling/generate-rpc.mjs";

const repository = path.resolve(import.meta.dirname, "../..");
let root;
beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-rpc-check-"));
  for (const name of ["api/proto", "gen"])
    fs.cpSync(path.join(repository, name), path.join(root, name), {
      recursive: true,
    });
});
afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

it("holds the generated contracts of this checkout to their sources", () => {
  expect(() => checkContracts(repository)).not.toThrow();
});

it.each([
  "api/proto/computer/v1/workspace.proto",
  "gen/computer/v1/workspace.pb.go",
  "gen/computer/v1/computerv1connect/workspace.connect.go",
])("refuses a change of %s alone, and its loss", (name) => {
  const file = path.join(root, name);
  fs.appendFileSync(file, "\n");
  expect(() => checkContracts(root)).toThrow(`generated rpc drift: ${name}`);
  fs.rmSync(file);
  expect(() => checkContracts(root)).toThrow(`generated rpc drift: ${name}`);
});

it("refuses a file nobody generated", () => {
  fs.writeFileSync(path.join(root, "gen/computer/v1/extra.go"), "package x\n");
  expect(() => checkContracts(root)).toThrow("gen/computer/v1/extra.go");
});
