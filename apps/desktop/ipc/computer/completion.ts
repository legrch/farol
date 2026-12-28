type SignInBinding = Readonly<{
  documentGeneration: number;
  sequence: number;
}>;
export type SetupCompletionContext = Readonly<{
  buildId: string;
  current: boolean;
  signInObservation: Readonly<{
    buildId: string;
    state: "authenticated" | "signed_out" | "unknown";
    pending: boolean;
    binding: SignInBinding | null;
  }> | null;
  signInCheck: Readonly<{
    buildId: string;
    binding: SignInBinding;
  }> | null;
}>;
