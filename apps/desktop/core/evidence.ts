import type { BuildIdentity } from "../ipc/shell/identity";
import {
  desktopCoreExpectation,
  readDesktopCoreDeclaration,
} from "../resources/artifact";
import { verifyCoreBinary } from "../resources/attested";
import {
  CORE_QUALIFICATION_BUDGET_MS,
  verifyCoreResources,
} from "../resources/core";
import { writeSupport } from "../bridge/computer/evidence";
import type {
  SupportExportRequest,
  SupportExportResponse,
} from "../bridge/wire";

// The support report without a core: the executable a launch would start,
// rechecked as a launch rechecks it, and run once. It opens no profile.

type PackagePorts = Readonly<{
  compiledArtifact: unknown;
  compiledResources: unknown;
  build: BuildIdentity;
  artifactRoot: () => string;
}>;

/** Refuses packaged files that are not the ones this build was made with. */
export async function verifyPackage(ports: PackagePorts): Promise<void> {
  if (ports.compiledResources === undefined || ports.compiledResources === null)
    return;
  await verifyCoreResources(
    ports.artifactRoot(),
    ports.compiledResources,
    desktopCoreExpectation(ports),
    performance.now() + CORE_QUALIFICATION_BUDGET_MS,
  );
}

async function executable(ports: PackagePorts): Promise<string> {
  const expected = desktopCoreExpectation(ports);
  const artifactRoot = ports.artifactRoot();
  const artifact = readDesktopCoreDeclaration(artifactRoot, expected);
  await verifyPackage(ports);
  return verifyCoreBinary(artifact, {
    artifactRoot,
    build: expected.build,
    binary: expected.binary,
  });
}

export function createSupportWithoutCore(ports: PackagePorts) {
  return async (body: SupportExportRequest): Promise<SupportExportResponse> => {
    let verified: string;
    try {
      verified = await executable(ports);
    } catch {
      // A recheck that fails starts nothing.
      throw new Error("SUPPORT_EXPORT_FAILED");
    }
    return writeSupport(verified, body);
  };
}
