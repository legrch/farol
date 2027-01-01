import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const here = path.dirname(fileURLToPath(import.meta.url));
const nextRoot = path.resolve(here, "../..");
const checker = path.join(nextRoot, "tooling/check-architecture.mjs");
const fixtures = path.join(here, "fixtures");

function check(root: string) {
  return spawnSync(process.execPath, [checker, "--root", root, "--json"], {
    cwd: nextRoot,
    encoding: "utf8",
  });
}

describe("the executable architecture boundary", () => {
  it("accepts shared infrastructure consumed through two ports", () => {
    const result = check(path.join(fixtures, "positive-shared-infra"));
    expect(result.status, result.stderr || result.stdout).toBe(0);
  });

  it("checks both desktop source trees as one application", () => {
    const result = check(path.join(fixtures, "desktop-cross-tree"));
    expect(result.status, result.stderr || result.stdout).toBe(0);
    expect(JSON.parse(result.stdout).files).toBe(3);
  });

  it("accepts React only in the new desktop renderer boundary", () => {
    const result = check(path.join(fixtures, "new-desktop-renderer"));
    expect(result.status, result.stderr || result.stdout).toBe(0);
  });

  const denied = [
    ["new-renderer-host-import", "ARCH_RENDERER_HOST_IMPORT"],
    ["new-desktop-react-host", "ARCH_REACT_OUTSIDE_RENDERER"],
    ["module-to-new-desktop", "ARCH_INNER_TO_APP"],
    ["new-desktop-to-runtime", "ARCH_APP_CROSS_ENTRY"],
    ["new-desktop-source-escape", "ARCH_SOURCE_ESCAPE"],
    ["new-desktop-dynamic", "ARCH_DYNAMIC_IMPORT"],
    ["domain-to-infra", "ARCH_LAYER_DIRECTION"],
    ["cross-module-backdoor", "ARCH_CROSS_MODULE"],
    ["contract-domain-leak", "ARCH_CONTRACT_LEAK"],
    ["alias-to-boot", "ARCH_MODULE_TO_BOOT"],
    ["boot-host-import", "ARCH_BOOT_HOST_IMPORT"],
    ["module-to-ui", "ARCH_MODULE_TO_UI"],
    ["module-to-app", "ARCH_INNER_TO_APP"],
    ["dynamic-import", "ARCH_DYNAMIC_IMPORT"],
    ["cycle", "ARCH_CYCLE"],
    ["host-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["host-global-in-pure-zone", "ARCH_PURE_HOST_GLOBAL"],
    ["hidden-extension-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["require-host-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["external-in-pure-zone", "ARCH_PURE_EXTERNAL_IMPORT"],
    ["production-testkit", "ARCH_PRODUCTION_TESTKIT"],
    ["unclassified", "ARCH_UNCLASSIFIED"],
    ["ui-to-module-infra", "ARCH_UI_TO_MODULE_INFRA"],
    ["domain-to-kernel-app", "ARCH_LAYER_DIRECTION"],
    // Every loader form the parser can produce, not only the common ones.
    ["optional-require-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["computed-module-require-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["import-equals-in-pure-zone", "ARCH_PURE_HOST_IMPORT"],
    ["type-import-to-infra", "ARCH_LAYER_DIRECTION"],
    ["create-require-loader", "ARCH_DYNAMIC_IMPORT"],
  ] as const;

  for (const [fixture, code] of denied) {
    it(`rejects ${fixture}`, () => {
      const result = check(path.join(fixtures, fixture));
      expect(result.status).toBe(1);
      expect(result.stdout).toContain(code);
    });
  }

  describe("an entity of the main process and its composition", () => {
    const entity = "chat/account/current.ts";
    function checked(file: string, source: string): string {
      const root = mkdtempSync(path.join(os.tmpdir(), "farol-architecture-"));
      try {
        for (const [name, text] of [
          [
            "engine/host.ts",
            "export class DesktopGoCore {}\nexport class Other {}\n",
          ],
          [file, source],
        ] as const) {
          const target = path.join(root, "apps/desktop", name);
          mkdirSync(path.dirname(target), { recursive: true });
          writeFileSync(target, text);
        }
        const result = check(root);
        expect(result.stdout, result.stderr).not.toBe("");
        return result.stdout;
      } finally {
        rmSync(root, { recursive: true, force: true });
      }
    }

    it("admits the one type that a listed entity names", () => {
      expect(
        checked(
          entity,
          'import type { DesktopGoCore } from "../../engine/host";\nexport type Held = DesktopGoCore;\n',
        ),
      ).not.toContain("ARCH_ENTITY_COMPOSITION");
    });

    it.each([
      [
        "a runtime import of a listed entity",
        entity,
        'import { DesktopGoCore } from "../../engine/host";\nexport const held = DesktopGoCore;\n',
      ],
      [
        "another type of a listed entity",
        entity,
        'import type { Other } from "../../engine/host";\nexport type Held = Other;\n',
      ],
      [
        "a second edge beside the listed type",
        entity,
        'import type { DesktopGoCore } from "../../engine/host";\nexport { Other } from "../../engine/host";\nexport type Held = DesktopGoCore;\n',
      ],
      [
        "an entity that is not listed",
        "chat/account/unlisted.ts",
        'import type { DesktopGoCore } from "../../engine/host";\nexport type Held = DesktopGoCore;\n',
      ],
    ])("rejects %s", (_name, file, source) => {
      expect(checked(file, source)).toContain("ARCH_ENTITY_COMPOSITION");
    });
  });
});
