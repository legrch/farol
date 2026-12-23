// What the recorders of the desktop's own code need of the settings beside the
// real core. It stands where the bridge stands: the core has no hook for a
// write that fails or an answer lost after a write.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";

import type { SettingsReply } from "../../apps/desktop/bridge/settings";
import type { ComputerStopSettingsIntent } from "../../apps/desktop/bridge/wire";
import {
  settingsCommand,
  settingsFacts,
} from "../../apps/desktop/configuration/policy";
import { ownerComputerConsentDigest } from "../../src/modules/computer/infra/repo/consent";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import { goSettingsRules, type RuledConfigurationService } from "./rules";

/** One fault of the next write, put around every write the desktop asks for. */
export class SettingsFaults {
  /** The next write is not made. */
  save = false;
  /** The next write that is made is not heard of. */
  readback = false;

  constructor(readonly file: string) {}

  clear(): void {
    this.save = this.readback = false;
  }

  readonly around = async (
    send: () => Promise<SettingsReply>,
  ): Promise<SettingsReply> => {
    if (this.save) {
      this.save = false;
      return { status: "refused", code: "SETTINGS_WRITE_FAILED" };
    }
    if (!this.readback) return send();
    const before = await fs.readFile(this.file, "utf8");
    const reply = await send();
    // A change that wrote nothing has no readback to lose.
    if (before === (await fs.readFile(this.file, "utf8"))) return reply;
    this.readback = false;
    return { status: "unknown" };
  };
}

// The parts of an answer that a stop's record holds.
const STOP = ["revision", "step", "dropRuntime", "connector", "connect"];

/** A stop's record, as Go's rules answer it, over a document held in memory. */
export function withStopRecord(
  settings: ProductSettings,
  patch: string,
): ProductSettings {
  const answer = JSON.parse(patch) as Record<string, any>;
  const other = Object.keys(answer).find((name) => !STOP.includes(name));
  if (other) throw new Error(`the answer holds ${other}`);
  const next = structuredClone(settings);
  if (answer.revision !== undefined) next.revision = answer.revision;
  Object.assign(next.setup.computer, answer.step);
  const connector = next.connectors.secureMcp as Record<string, unknown>;
  for (const [name, value] of Object.entries(answer.connector ?? {}))
    // The file leaves these out instead of holding null.
    if (
      value === null &&
      (name === "chatgptApp" || name === "appVerificationPending")
    )
      delete connector[name];
    else connector[name] = value;
  if (answer.dropRuntime) connector.runtime = null;
  if (answer.connect !== undefined) next.setup.connect = answer.connect;
  return next;
}

const digest = (settings: ProductSettings) =>
  createHash("sha256").update(JSON.stringify(settings)).digest("hex");

/**
 * The write of a stop's record, for a recorder whose stop journal is its own.
 * The core admits such a write only against its own journal, so this stands
 * where the bridge stands: Go's rule decides the document, the intent is
 * recorded before the write, and the write is one the core then reads. The
 * drain's rows also hold where its writer asked whether it is still current:
 * once before the intent and twice around the replacement.
 */
export function recordStops(
  service: RuledConfigurationService,
  faults: SettingsFaults,
  intent: (
    parentOperationId: string,
    plan: ComputerStopSettingsIntent,
  ) => Promise<void>,
): void {
  let current = () => true;
  const commit = service.commitOriginalStoppedSettings.bind(service);
  service.commitOriginalStoppedSettings = (parent, selection, asked) => {
    current = asked;
    return commit(parent, selection, asked);
  };
  service.stop = async (input) => {
    const refused: SettingsReply = { status: "refused" };
    const unknown: SettingsReply = { status: "unknown" };
    const held = ProductSettingsSchema.parse(
      JSON.parse(await fs.readFile(faults.file, "utf8")),
    );
    if (
      String(held.revision) !== input.expectedRevision ||
      digest(held) !== input.expectedDigest
    )
      return refused;
    const ruling = await goSettingsRules(
      held.revision,
      settingsFacts(held),
      settingsCommand({
        kind: "publishStop",
        now: input.now,
        input: { purpose: "stop", revision: held.revision },
      }),
    );
    if (ruling.status !== "answered" || ruling.patch === "{}") return refused;
    const next = ProductSettingsSchema.parse(
      withStopRecord(held, ruling.patch),
    );
    if (ownerComputerConsentDigest(next) !== input.consentDigest)
      return refused;
    const plan: ComputerStopSettingsIntent = {
      effectId: input.effectId,
      expectedRevision: input.expectedRevision,
      expectedDigest: input.expectedDigest,
      nextRevision: String(next.revision),
      nextDigest: digest(next),
      computerGeneration: input.computerGeneration,
      connectorGeneration: input.connectorGeneration,
      consentDigest: input.consentDigest,
    };
    if (!current()) return refused;
    try {
      await intent(input.parentOperationId, plan);
    } catch {
      return unknown;
    }
    if (faults.save) {
      faults.save = false;
      return refused;
    }
    if (!current() || !current()) return refused;
    await service.replace(`${JSON.stringify(next, null, 2)}\n`);
    if (faults.readback) {
      faults.readback = false;
      return unknown;
    }
    return {
      status: "done",
      receipt: {
        effectId: plan.effectId,
        revision: plan.nextRevision,
        documentDigest: plan.nextDigest,
        computerGeneration: plan.computerGeneration,
        connectorGeneration: plan.connectorGeneration,
        consentDigest: plan.consentDigest,
      },
    };
  };
}
