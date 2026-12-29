import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, expect, it } from "vitest";
import { refuseProfileNewerThanBuild } from "./storage.ts";

// The desktop's looks at a profile an engine made, over real private files.
// tests/integration/core-profile-storage.test.ts has the rest of the cases.
const roots: string[] = [];
afterEach(() => {
  for (const root of roots.splice(0)) fs.rmSync(root, { recursive: true });
});

function profile(schema: number): string {
  const state = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "farol-storage-")),
  );
  roots.push(state);
  for (const folder of ["computer", "chat", "task"])
    fs.mkdirSync(path.join(state, "go-core", folder), {
      recursive: true,
      mode: 0o700,
    });
  fs.writeFileSync(
    path.join(state, "go-core", "profile.json"),
    JSON.stringify({
      schema: `farol-native-profile/${schema}`,
      profileId: "profile",
      computerId: "computer",
    }),
    { mode: 0o600 },
  );
  return state;
}

it.each([1, 2])("reads a version %i profile", (schema) => {
  const state = profile(schema);

  expect(() => refuseProfileNewerThanBuild(state)).not.toThrow();
});

it("says nothing where no profile is, and refuses a newer one", () => {
  const state = profile(3);
  expect(() => refuseProfileNewerThanBuild(state)).toThrow(
    "FAROL_PROFILE_NEWER_THAN_BUILD",
  );

  const absent = path.join(state, "absent");
  expect(() => refuseProfileNewerThanBuild(absent)).not.toThrow();
});
