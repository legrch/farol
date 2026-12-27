export function configuredMcp(
  line: string,
  engine: string,
): Promise<{ command: string; args: string[]; launchFile: string }>;
