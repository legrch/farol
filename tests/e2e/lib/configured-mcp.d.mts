export function configuredLine(argv: readonly string[]): string | undefined;
export function mcpWords(line: string): string[];
export function configuredMcp(
  line: string,
  engine: string,
): Promise<{ command: string; args: string[]; launchFile: string }>;
