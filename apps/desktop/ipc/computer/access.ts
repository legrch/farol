import type { ProductConfigurationSnapshot } from "../configuration/contract";

// The engine publishes the folder rows with the settings it assessed.
export function folderAssessment(
  configuration: ProductConfigurationSnapshot | null,
  workspaceId: string,
  buildId: string | null,
) {
  const assessment =
    configuration?.status === "ready" ? configuration.assessment : undefined;
  if (!assessment || assessment.buildId !== buildId) return undefined;
  return assessment.folders.find(
    (folder) => folder.workspaceId === workspaceId,
  );
}
