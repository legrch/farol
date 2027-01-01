import type { ProductConfigurationSnapshot } from "./contract";

// A missing or unreadable publication has no connector evidence.
export function connectorAssessment(
  snapshot: ProductConfigurationSnapshot | null | undefined,
) {
  return snapshot?.status === "ready" ? snapshot.assessment : undefined;
}
