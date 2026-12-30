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

// A launch diagnostic describes availability only. It never grants access.
export function commandsUnavailable(reason: NativeRefusalReason): string {
  const why = () => {
    switch (reason) {
      case "executable_integrity":
        return "Farol could not verify the system or the files it needs to run commands";
      case "directory_policy":
      case "filesystem_policy":
        return "Farol could not verify the folder where it is installed";
      case "runtime_integrity":
        return "Farol could not verify the tools it needs to run commands";
      case "admission_policy":
        return "this profile does not support running commands";
      case "confinement_policy":
        return "Farol could not confirm that commands would stay within the approved limits";
      default:
        return "Farol could not complete its safety checks";
    }
  };
  return `Commands are on but unavailable right now because ${why()}.`;
}
