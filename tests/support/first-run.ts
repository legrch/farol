import { readFileSync } from "node:fs";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../apps/desktop/ipc/configuration/contract";

const file = new URL("../fixtures/settings-first-run.json", import.meta.url);

/**
 * The settings the engine makes at a first run, under the given Computer. The
 * engine's own test writes the file and holds it to `document.Default`.
 */
export function firstSettings(computerId: string): ProductSettings {
  const settings = ProductSettingsSchema.parse(
    JSON.parse(readFileSync(file, "utf8")),
  );
  settings.computer.computerId = computerId;
  return settings;
}
