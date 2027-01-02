import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import cases from "../../../../tests/fixtures/claude-grant.json";
import { ProductSettingsSchema } from "./settings.ts";
import { ClaudeGrantSchema } from "./claude.ts";

const bytes = readFileSync(
  new URL(
    "../../../../tests/fixtures/settings-first-run.json",
    import.meta.url,
  ),
  "utf8",
);
const first = JSON.parse(bytes);

it("preserves the desktop's saved bytes without a Claude connector", () => {
  // The desktop has always emitted confirmed before runtime. Go emits runtime first.
  const { runtime, ...connector } = first.connectors.secureMcp;
  const saved =
    JSON.stringify(
      { ...first, connectors: { secureMcp: { ...connector, runtime } } },
      null,
      2,
    ) + "\n";
  expect(
    JSON.stringify(ProductSettingsSchema.parse(JSON.parse(saved)), null, 2) +
      "\n",
  ).toBe(saved);
});

it.each(cases)("reads the saved document with $name", (example) => {
  const saved =
    "claude" in example
      ? {
          ...first,
          connectors: { ...first.connectors, claude: example.claude },
        }
      : first;
  const parsed = ProductSettingsSchema.safeParse(saved);
  expect(parsed.success).toBe(example.valid);
  if (parsed.success) expect(parsed.data).toStrictEqual(saved);
});

it("accepts up to 64 distinct folders", () => {
  const folders = Array.from({ length: 65 }, (_, index) => ({
    workspaceId: `00000000-0000-4000-8000-${String(index).padStart(12, "0")}`,
    access: "read",
  }));
  const grant = { generation: 1, enabled: false, folders, commands: "none" };
  expect(ClaudeGrantSchema.safeParse(grant).success).toBe(false);
  expect(
    ClaudeGrantSchema.safeParse({ ...grant, folders: folders.slice(1) })
      .success,
  ).toBe(true);
});
