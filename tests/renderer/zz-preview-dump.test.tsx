import { vi } from "vitest";

vi.mock("node:fs", async (original) => {
  const actual = await original<typeof import("node:fs")>();
  const { brotliCompressSync } = await import("node:zlib");
  const written = new Map<string, string>();
  const writeFileSync = (path: string, data: string) => {
    written.set(path, data);
    process.stdout.write(
      `\nPREVIEWFILE ${path.split("/").pop()} ${brotliCompressSync(data).toString("base64")}\n`,
    );
  };
  const readFileSync = (path: string, encoding: "utf8") =>
    written.get(path) ?? actual.readFileSync(path, encoding);
  const mocked = { ...actual, writeFileSync, readFileSync };
  return { ...mocked, default: mocked };
});

await import("./handoff-preview.test");
