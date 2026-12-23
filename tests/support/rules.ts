// Go's settings and connector record rules as the product asks for them: the
// real `farol serve`, built from this tree, over the real frames. It runs on
// Linux too: a serve without a native launch needs no profile.
import { execFileSync } from "node:child_process";
import { mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll } from "vitest";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { SettingsPolicyBridge } from "../../apps/desktop/bridge/settings";
import type { SettingsRules } from "../../apps/desktop/configuration/policy";
import {
  ProductConfigurationService,
  type ProductConfigurationDependencies,
  type ProductSettingsStore,
} from "../../apps/desktop/configuration/product";

let core: Promise<Client> | undefined;
let directory: string | undefined;

async function start(): Promise<Client> {
  directory = realpathSync(mkdtempSync(path.join(tmpdir(), "farol-rules-")));
  const executable = path.join(directory, "farol");
  execFileSync("go", ["build", "-o", executable, "./cmd/farol"], {
    cwd: path.resolve(import.meta.dirname, "../.."),
  });
  return spawnCore(executable, "settings-rules", "development", 15_000);
}

afterAll(async () => {
  await (await core?.catch(() => undefined))?.close();
  core = undefined;
  if (directory) rmSync(directory, { recursive: true, force: true });
}, 30_000);

export const goSettingsRules: SettingsRules = async (
  revision,
  facts,
  command,
) =>
  new SettingsPolicyBridge(await (core ??= start())).decide(
    revision,
    facts,
    command,
  );

/** The Settings service with Go's rules, as the desktop composes it. */
export class RuledConfigurationService extends ProductConfigurationService {
  constructor(
    store: ProductSettingsStore,
    dependencies: ProductConfigurationDependencies = {},
  ) {
    super(store, { settingsRules: goSettingsRules, ...dependencies });
  }
}
