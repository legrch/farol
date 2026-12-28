// In an entity's folder a `.ts` file is a hook, which imports React itself, or a
// plain module: an operation, a model or a read, which a test and any later view
// can load without React.
import { readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { build } from "esbuild";
import { expect, it } from "vitest";

const root = path.resolve(import.meta.dirname, "../..");
const renderer = "apps/desktop/renderer";
const own = /from "react(?:-dom)?(?:\/[a-z]+)?"/u;

const plain = readdirSync(path.join(root, renderer), { recursive: true })
  .map(String)
  .filter((file) => /^[a-z]+\/[a-z]+\/[a-z]+\.ts$/u.test(file))
  .map((file) => `${renderer}/${file}`)
  .filter((file) => !own.test(readFileSync(path.join(root, file), "utf8")));

it("loads every plain module of an entity without React", async () => {
  expect(plain).toContain(`${renderer}/computer/folder/model.ts`);
  const reaching: string[] = [];
  for (const file of plain) {
    const { metafile } = await build({
      entryPoints: [path.join(root, file)],
      absWorkingDir: root,
      bundle: true,
      write: false,
      metafile: true,
      platform: "node",
      logLevel: "silent",
    });
    const react = Object.keys(metafile.inputs).some((input) =>
      /node_modules\/react(?:-dom)?\//u.test(input),
    );
    if (react) reaching.push(file);
  }
  expect(reaching).toEqual([]);
});
