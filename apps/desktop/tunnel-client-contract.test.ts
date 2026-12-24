import { describe, expect, it } from "vitest";
import {
  TUNNEL_CLIENT,
  TUNNEL_CLIENT_ENTRIES,
  TUNNEL_CLIENT_NOTICES,
} from "./tunnel-client-contract";

describe("tunnel client contract", () => {
  it("downloads and links the archive of the one pinned version", () => {
    const tag = `v${TUNNEL_CLIENT.version}`;
    expect(TUNNEL_CLIENT.upstream.endsWith(`/releases/tag/${tag}`)).toBe(true);
    expect(TUNNEL_CLIENT.archiveURL).toBe(
      `https://persistent.oaistatic.com/tunnel-client/${tag}/tunnel-client-${tag}-${TUNNEL_CLIENT.platform}-${TUNNEL_CLIENT.arch}.zip`,
    );
  });

  it("pins every shipped entry by a whole digest", () => {
    for (const digest of [
      TUNNEL_CLIENT.sha256,
      TUNNEL_CLIENT.archiveSHA256,
      ...TUNNEL_CLIENT_NOTICES.map((notice) => notice.sha256),
    ])
      expect(digest).toMatch(/^[a-f0-9]{64}$/u);
    expect(TUNNEL_CLIENT_ENTRIES).toEqual([
      "tunnel-client",
      "tunnel-client-LICENSE.txt",
      "tunnel-client-NOTICE.txt",
    ]);
    expect(Object.isFrozen(TUNNEL_CLIENT_ENTRIES)).toBe(true);
  });
});
