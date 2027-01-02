import { unlessAbandoned } from "./bridge/process/abandon.ts";
import { BridgeError } from "./bridge/errors.ts";
import type { BuildIdentity } from "../ipc/shell/identity";
import { desktopCoreExpectation } from "../resources/artifact.ts";
import {
  CORE_QUALIFICATION_BUDGET_MS,
  verifyCoreResources,
} from "../resources/core.ts";
import type { QualificationObserver } from "../resources/metrics.ts";
import { attestShellRuntime } from "../resources/runtime.ts";
import { bindShellSupportDeclaration } from "../resources/support.ts";
import { refuseMissingShellResources, shellAppRoot } from "./admission.ts";

type Selection = Readonly<{
  artifactRoot: string;
  compiledResources?: unknown;
  compiledShell?: Readonly<{ support: unknown }> | undefined;
  onQualificationObservation?: QualificationObserver;
  abandon?: AbortSignal | undefined;
}>;

/**
 * Checks the packaged files against what this build was made with: the
 * resources beside the engine, and the whole Electron runtime. It writes
 * nothing. Startup asks it before it touches the profile, and every start of
 * the engine asks it again.
 */
export async function qualifyPackage(
  selection: Selection,
  expected: ReturnType<typeof desktopCoreExpectation>,
) {
  // Capture trusted inputs before yielding to resource IO. The support parser
  // freezes its copy, which the caller cannot change later.
  const selected = selection.compiledShell;
  const shell = selected
    ? bindShellSupportDeclaration(selected.support, selected.support, expected)
    : undefined;
  refuseMissingShellResources(shell !== undefined, selection.compiledResources);
  const deadline = performance.now() + CORE_QUALIFICATION_BUDGET_MS;
  // New builds carry this independent closure. Older fixture/host selections
  // remain compatible; Shell activation must require the completed closure.
  if (
    selection.compiledResources !== undefined &&
    selection.compiledResources !== null
  )
    await unlessAbandoned(
      verifyCoreResources(
        selection.artifactRoot,
        selection.compiledResources,
        expected,
        deadline,
        selection.onQualificationObservation,
      ),
      selection.abandon,
    );
  if (!shell) return undefined;
  const appRoot = shellAppRoot(selection.artifactRoot);
  const bundle = await unlessAbandoned(
    attestShellRuntime(
      appRoot,
      shell,
      deadline,
      selection.onQualificationObservation,
    ),
    selection.abandon,
  );
  if (bundle.path !== appRoot)
    throw new BridgeError("refused", "shell_host_layout_mismatch");
  return { declaration: shell, bundle };
}

/** Refuses packaged files that are not the ones this build was made with. */
export async function verifyPackage(
  packaged: Readonly<{
    compiledArtifact: unknown;
    compiledResources: unknown;
    compiledShell: Selection["compiledShell"];
    build: BuildIdentity;
    artifactRoot: () => string;
  }>,
): Promise<void> {
  // A build without declared resources is no package: it has nothing to hold.
  if (
    packaged.compiledResources === undefined ||
    packaged.compiledResources === null
  )
    return;
  await qualifyPackage(
    { ...packaged, artifactRoot: packaged.artifactRoot() },
    desktopCoreExpectation(packaged),
  );
}
