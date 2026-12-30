import { parse } from "@babel/parser";
import { buildSync } from "esbuild";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { it, expect } from "vitest";

const root = path.resolve(import.meta.dirname, "../..");
const scripts = readdirSync(path.join(root, "tests/e2e"), { recursive: true })
  .filter(
    (name) => /\.(?:[cm]?js|tsx?)$/.test(name) && !name.endsWith(".d.mts"),
  )
  .map((name) => "tests/e2e/" + name);

const options = {
  absWorkingDir: root,
  bundle: true,
  platform: "node",
  packages: "external",
  format: "esm",
  write: false,
  logLevel: "silent",
};

it("bundles E2E scripts and resolves their repository inputs without launching them", () => {
  buildSync({ ...options, entryPoints: scripts, outdir: "out" });

  for (const file of scripts) {
    const source = readFileSync(path.join(root, file), "utf8");
    const tree = parse(source, {
      sourceType: "module",
      plugins: ["typescript", "jsx"],
    });
    visit(tree.program);

    function visit(node, parent) {
      if (!node?.type) return;
      if (
        node.type === "StringLiteral" &&
        /^(?:apps\/(?:desktop|engine)|tests\/(?:fixtures|e2e|support))\/[\w./-]+\.(?:[cm]?js|tsx?|go|html)$/.test(
          node.value,
        )
      ) {
        expect(
          existsSync(path.join(root, node.value)),
          file + ": " + node.value,
        ).toBe(true);
      }
      // The fixture imports are inside esbuild stdin. Replace runtime data
      // and serialized functions with inert expressions for the linker.
      if (
        node.type === "ObjectProperty" &&
        node.key.name === "contents" &&
        parent.properties.some((field) => field.key?.name === "resolveDir") &&
        node.value.type === "TemplateLiteral"
      ) {
        const contents = node.value.quasis
          .map((part) => part.value.cooked)
          .join("null");
        buildSync({
          ...options,
          stdin: { contents, resolveDir: root, sourcefile: file },
        });
      }
      for (const child of Object.values(node)) {
        if (Array.isArray(child)) child.forEach((item) => visit(item, node));
        else if (typeof child === "object") visit(child, node);
      }
    }
  }
});
