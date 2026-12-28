import type { BuildIdentity } from "../../../src/pkg/build-info/identity";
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

export type SupportWithoutCorePorts = Readonly<{
  compiledArtifact: unknown;
  compiledResources: unknown;
  build: BuildIdentity;
  artifactRoot: () => string;
}>;

async function executable(ports: SupportWithoutCorePorts): Promise<string> {
  const expected = desktopCoreExpectation(ports);
  const artifactRoot = ports.artifactRoot();
  const artifact = readDesktopCoreDeclaration(artifactRoot, expected);
  if (ports.compiledResources !== undefined && ports.compiledResources !== null)
    await verifyCoreResources(
      artifactRoot,
      ports.compiledResources,
      expected,
      performance.now() + CORE_QUALIFICATION_BUDGET_MS,
    );
  return verifyCoreBinary(artifact, {
    artifactRoot,
    build: expected.build,
    binary: expected.binary,
  });
}

export function createSupportWithoutCore(ports: SupportWithoutCorePorts) {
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
