import fs from "node:fs";
import path from "node:path";
import { expect, it } from "vitest";
import { DEV_CORE_EXECUTABLE_SUFFIX } from "../../tooling/dev-runtime.mjs";
import { devImage } from "../support/dev-image.mjs";

const scenarios = path.join(import.meta.dirname, "../e2e");

it("names the image that task dev starts", () => {
  const { buildRoot, executable } = devImage("/checkout");
  expect(executable).toBe(`/checkout${DEV_CORE_EXECUTABLE_SUFFIX}`);
  expect(buildRoot).toMatch(/\/_output\/dev-core\/Contents\/Resources\/app$/u);
});

// The build folder is no package: an application started from it refuses, and
// these lanes run on a Mac by hand, where nobody sees it for days.
it("lets no scenario name the bare build folder", () => {
  const named = fs
    .readdirSync(scenarios, { recursive: true })
    .filter((file) => /\.(?:mjs|mts|ts)$/u.test(file))
    .filter((file) =>
      /_output\/build\b|["']_output["'],\s*["']build["']/u.test(
        fs.readFileSync(path.join(scenarios, file), "utf8"),
      ),
    );
  expect(named).toEqual([]);
});
