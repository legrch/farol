import { z } from "zod";

// Diagnostic classes only. Never retain native messages, paths or argv/env.
export const nativeRefusalReasons = [
  "admission_policy",
  "confinement_policy",
  "executable_integrity",
  "workspace_root_identity",
  "cwd_fence",
  "directory_policy",
  "filesystem_policy",
  "runtime_integrity",
  "helper_preflight",
  "unclassified",
] as const;
export const NativeRefusalReasonSchema = z.enum(nativeRefusalReasons);
export type NativeRefusalReason = z.infer<typeof NativeRefusalReasonSchema>;
