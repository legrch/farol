// One real `farol serve` over a state directory: the settings document as the
// desktop's core serves it, with a disposable native profile of its own.
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { qualifyProfileLaunch } from "../../apps/desktop/bridge/profile";
import { SettingsDocuments } from "../../apps/desktop/bridge/settings";
import type { SettingsDocumentState } from "../../apps/desktop/bridge/wire";

export type SettingsCore = Readonly<{
  client: Client;
  documents: SettingsDocuments;
  /** Every newer state, as the desktop's authority sees it. */
  served: SettingsDocumentState[];
  /** The disposable native profile the core was started over. */
  profileRoot: string;
  /** Ends the core and removes its profile. */
  close: () => Promise<void>;
}>;

// The user's temporary directory on macOS. On Linux that is the shared sticky
// /tmp, which no profile may have as an ancestor, so it is below the checkout.
export function profileParent(): string {
  if (process.platform !== "linux") return os.tmpdir();
  const parent = path.resolve(import.meta.dirname, "../../_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  return parent;
}

export async function openSettingsCore(
  input: Readonly<{
    executable: string;
    stateDirectory: string;
    buildId?: string;
    computerId?: string;
    home?: string;
    /** Serves guarded edits, as a profile with mutation storage does. */
    mutations?: boolean;
    /** Leaves the core as it starts, for a desktop that pushes what it knows. */
    untold?: boolean;
  }>,
): Promise<SettingsCore> {
  fs.mkdirSync(input.stateDirectory, { recursive: true, mode: 0o700 });
  const root = fs.realpathSync(
    fs.mkdtempSync(path.join(profileParent(), "farol-profile-")),
  );
  for (const child of ["computer", "chat", "task"])
    fs.mkdirSync(path.join(root, child), { mode: 0o700 });
  if (input.mutations)
    fs.mkdirSync(path.join(root, "computer", "mutations"), { mode: 0o700 });
  const profileId = randomUUID();
  const qualified = qualifyProfileLaunch({
    profileId,
    root,
    home: fs.realpathSync(input.home ?? os.homedir()),
  });
  if (qualified.state !== "qualified") throw new Error(qualified.code);
  const client = await spawnCore(
    input.executable,
    profileId,
    input.buildId ?? "development",
    15_000,
    {
      profile: qualified.profile,
      ownerId: "owner-desktop",
      computerId: input.computerId ?? randomUUID(),
      storeMode: "create",
      stateDirectory: fs.realpathSync(input.stateDirectory),
      // Mutation storage is bound to one host and one child of it.
      ...(input.mutations
        ? {
            settingsMutations: true,
            hostLifetimeId: randomUUID(),
            childLaunchId: randomUUID(),
          }
        : {}),
    },
  );
  if (!input.untold) await tellCore(client, 1);
  const served: SettingsDocumentState[] = [];
  const documents = new SettingsDocuments(client, (state) =>
    served.push(state),
  );
  return {
    client,
    profileRoot: root,
    served,
    documents,
    close: async () => {
      // Closing ends the wait; a stop alone would sit out its deadline.
      const stopped = documents.stop().catch(() => undefined);
      await client.close().catch(() => undefined);
      await stopped;
      fs.rmSync(root, { recursive: true, force: true });
    },
  };
}

/**
 * What the desktop knows, for a core that no desktop pushes to: nothing is under
 * way, or Quit began. Until it is told, a core admits no change of the key or the
 * folders. A push counts only over an older counter.
 */
export async function tellCore(
  client: Client,
  counter: number,
  quit = false,
): Promise<void> {
  const told = await client.request(
    "computer.desktop.facts",
    {
      counter: String(counter),
      quit,
      update: false,
      agent: false,
      configuring: false,
      fresh: false,
    },
    { id: randomUUID(), operationId: randomUUID() },
  );
  if (told.status !== "ok") throw new Error("desktop facts not taken");
}

/** The document as Go leaves it, put there while no core holds it. */
export function writeSettings(stateDirectory: string, document: unknown): void {
  fs.mkdirSync(stateDirectory, { recursive: true, mode: 0o700 });
  // Replaced as Go replaces it: a new private file renamed over the old one.
  const temporary = path.join(stateDirectory, `.config.${randomUUID()}.tmp`);
  fs.writeFileSync(temporary, JSON.stringify(document), { mode: 0o600 });
  fs.renameSync(temporary, path.join(stateDirectory, "config.json"));
}
