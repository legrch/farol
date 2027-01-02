import { join } from "node:path";

export function copyClaudeSetup(
  environment: "dev" | "preview" | "owner-preview",
  directory: string,
  clipboard: { writeText(text: string): void },
): boolean {
  if (environment !== "preview") return false;
  try {
    clipboard.writeText(claudeSetupCommand(join(directory, "farol-backend")));
    return true;
  } catch {
    return false;
  }
}

export function claudeSetupCommand(backendPath: string): string {
  if (!backendPath.startsWith("/") || /\p{Cc}/u.test(backendPath))
    throw new Error("Invalid Claude backend path");

  // Leave single quotes only long enough to write a literal apostrophe.
  const quoted = backendPath.replaceAll("'", "'\\''");
  return `claude mcp add --transport stdio --scope user farol -- '${quoted}' computer-mcp --local claude`;
}
