import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";

// IPC reply retention, not a credential/result journal or authority owner.
// Only a content digest and the original promise survive; unknowns never evict.
export class ConnectorSetupReplies {
  private readonly replies = new Map<
    string,
    {
      fingerprint: string;
      promise: Promise<ProductConfigurationResult>;
    }
  >();

  run(
    operationId: string,
    fingerprint: string,
    dispatch: () => Promise<ProductConfigurationResult>,
    refuse: (
      code: "CONNECTOR_SETUP_BINDING_CHANGED" | "CONNECTOR_START_FAILED",
    ) => Promise<ProductConfigurationResult>,
  ): Promise<ProductConfigurationResult> {
    const retained = this.replies.get(operationId);
    if (retained)
      return retained.fingerprint === fingerprint
        ? retained.promise.then((result) => structuredClone(result))
        : refuse("CONNECTOR_SETUP_BINDING_CHANGED");
    if (this.replies.size >= 1024) return refuse("CONNECTOR_START_FAILED");
    const promise = Promise.resolve()
      .then(dispatch)
      .then((result) => structuredClone(result));
    this.replies.set(operationId, { fingerprint, promise });
    return promise.then((result) => structuredClone(result));
  }
}
