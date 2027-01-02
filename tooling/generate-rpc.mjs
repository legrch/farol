// The typed contracts of the modules: api/proto/<module>/v1 -> gen/<module>/v1.
//
//   node tooling/generate-rpc.mjs           writes the Go code, needs buf
//   node tooling/generate-rpc.mjs --check   needs no compiler
//
// The plugins are built from the versions go.mod pins. The digests of every
// source and output are kept beside the sources, so --check refuses a contract
// that was changed without its code, and code that was changed by hand.
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const SOURCES = "api/proto";
const OUTPUTS = "gen";
const LEDGER = `${SOURCES}/generated.json`;
const plugins = [
  "google.golang.org/protobuf/cmd/protoc-gen-go",
  "connectrpc.com/connect/v2/cmd/protoc-gen-connect-go",
];

function digests(root) {
  const files = {};
  const walk = (directory) => {
    for (const entry of fs
      .readdirSync(path.join(root, directory), { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : 1))) {
      const name = `${directory}/${entry.name}`;
      if (entry.isDirectory()) walk(name);
      else if (name !== LEDGER)
        files[name] = createHash("sha256")
          .update(fs.readFileSync(path.join(root, name)))
          .digest("hex");
    }
  };
  walk(SOURCES);
  // The desktop wire has its own generator and check.
  for (const name of fs.readdirSync(path.join(root, OUTPUTS)).sort())
    if (name !== "desktop") walk(`${OUTPUTS}/${name}`);
  return files;
}

export function checkContracts(root) {
  const kept = JSON.parse(fs.readFileSync(path.join(root, LEDGER), "utf8"));
  const found = digests(root);
  for (const name of new Set([...Object.keys(kept), ...Object.keys(found)]))
    if (kept[name] !== found[name]) throw Error(`generated rpc drift: ${name}`);
}

function generate(root) {
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "farol-rpc-"));
  try {
    const run = (command, args) =>
      execFileSync(command, args, { cwd: root, stdio: "inherit" });
    run("go", ["build", "-mod=readonly", "-o", scratch + path.sep, ...plugins]);
    const template = {
      version: "v2",
      plugins: plugins.map((plugin) => ({
        local: path.join(scratch, path.basename(plugin)),
        out: OUTPUTS,
        // The services lie in the package of their messages, not beside it.
        opt: plugin.endsWith("protoc-gen-connect-go")
          ? ["paths=source_relative", "package_suffix="]
          : "paths=source_relative",
      })),
    };
    run("buf", ["generate", SOURCES, "--template", JSON.stringify(template)]);
    fs.writeFileSync(
      path.join(root, LEDGER),
      `${JSON.stringify(digests(root), null, 2)}\n`,
    );
  } finally {
    fs.rmSync(scratch, { recursive: true, force: true });
  }
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
  if (process.argv.includes("--check")) checkContracts(root);
  else generate(root);
}
