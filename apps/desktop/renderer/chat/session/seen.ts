import type { ProductConfigurationEvidence } from "../../../../../src/pkg/product-settings/contract";

/** Transient content-free read; never an effect receipt or saved readiness. */
export type SignInObservation = Readonly<{
  observationId: string;
  buildId: string;
  counter: number;
  pending: boolean;
  state: "authenticated" | "signed_out" | "unknown";
  binding: Extract<
    ProductConfigurationEvidence,
    { kind: "chatgpt.sign-in-status" }
  >["binding"];
}>;
