import fs from "node:fs";
import { expect, it } from "vitest";
import { NATIVE_ARCHIVE_SHA256 } from "../../tooling/native-archive-build.mjs";

// The engine starts only the extractor of its own pin, which its test compares
// with this table. A package built with another extractor could never update.
it("packages the extractor that the engine accepts", () => {
  const table = JSON.parse(
    fs.readFileSync(
      new URL("../fixtures/release-extraction-cases.json", import.meta.url),
      "utf8",
    ),
  );
  expect(NATIVE_ARCHIVE_SHA256).toBe(table.extractor);
});
