// The test of the ChatGPT app, run from its page.
import type {
  ProductConfigurationCommand,
  SeparateAppVerificationScope,
} from "../../../../../src/pkg/product-settings/contract";
import { separateAppVerificationScopeCurrent } from "../../../../../src/pkg/product-settings/verification";
import { computerSetup } from "../connection/ready";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { intention } from "../../command/intents";
import type { Actions } from "../../command/actions";

/**
 * The separate test as the page offers it: its scope where the settings allow
 * one, the key of that scope, and whether it was not asked for yet.
 */
export type Separate = Readonly<{
  expected: SeparateAppVerificationScope | null;
  binding: string | null;
  available: boolean;
}>;

export type RunPort = Readonly<{
  /** Held for the whole of a test: one runs at a time. */
  busy: { current: boolean };
  snapshot(): WindowSnapshot;
  run: Actions["run"];
  navigate: RendererFacade["navigate"];
  checking(value: boolean): void;
  /** The separate tests this window has asked for. */
  asked: Readonly<{
    mark(binding: string): void;
    withdraw(binding: string): void;
  }>;
  /** Tells the pages that what was asked for has changed. */
  changed(): void;
}>;

export async function runTest(
  port: RunPort,
  shown: Readonly<{
    appName: string;
    nameValid: boolean;
    nameChanged: boolean;
    /** Whether Setup was finished. */
    dismissed: boolean;
    separate: Separate;
  }>,
): Promise<void> {
  const { appName, nameValid, separate } = shown;
  const dismissedSetup = shown.dismissed && !shown.nameChanged;
  if (
    port.busy.current ||
    !nameValid ||
    (!dismissedSetup &&
      !(
        computerSetup(port.snapshot()).canVerifyEmbeddedApp ||
        (separate.available &&
          separate.expected &&
          computerSetup(port.snapshot()).canVerifySeparateEmbeddedApp)
      ))
  )
    return;
  port.busy.current = true;
  if (separate.available && separate.binding) {
    port.asked.mark(separate.binding);
    port.changed();
  }
  port.checking(true);
  try {
    const current = port.snapshot();
    if (current.configuration?.status !== "ready") return;
    const saved = current.configuration.settings.connectors.secureMcp;
    if (!saved.tunnelId) return;
    if (
      saved.chatgptApp?.name !== appName ||
      saved.chatgptApp.tunnelId !== saved.tunnelId ||
      saved.chatgptApp.connectorGeneration !== saved.generation
    ) {
      if (
        (
          await port.run({
            kind: "connector.select-chatgpt-app",
            name: appName,
            tunnelId: saved.tunnelId,
            connectorGeneration: saved.generation,
          })
        )?.state !== "applied"
      )
        return;
    }
    const latest = port.snapshot();
    if (
      latest.destination !== current.destination ||
      latest.buildId !== current.buildId ||
      latest.configuration?.status !== "ready" ||
      latest.configuration.settings.connectors.secureMcp.generation !==
        saved.generation ||
      latest.configuration.settings.connectors.secureMcp.tunnelId !==
        saved.tunnelId
    )
      return;
    const command: ProductConfigurationCommand =
      separate.available && separate.expected
        ? {
            kind: "connector.verify-separate-app",
            expected: separate.expected,
          }
        : { kind: "connector.verify-app" };
    const pending = port.run(command, (current) =>
      command.kind === "connector.verify-separate-app"
        ? current.configuration?.status === "ready" &&
          computerSetup(current).canVerifySeparateEmbeddedApp &&
          separateAppVerificationScopeCurrent(
            current.configuration.settings,
            command.expected,
            current.buildId ?? "",
          )
        : shown.dismissed || computerSetup(current).canVerifyEmbeddedApp,
    );
    // Stamp the return before the host navigation microtask. The person
    // lands on ChatGPT and can come back to this step.
    if (port.snapshot().intents[intention(command.kind)]?.state === "pending")
      port.navigate({
        area: "chatgpt",
        taskId: "",
        connectionCheckReturn: true,
      });
    // A cancelled confirmation sent nothing, so the test may be asked again.
    if ((await pending)?.cancelled && separate.binding) {
      port.asked.withdraw(separate.binding);
      // The page that asked may be gone: the pages hear of it here.
      port.changed();
    }
  } finally {
    port.busy.current = false;
    port.checking(false);
  }
}
