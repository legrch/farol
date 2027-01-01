import { expect, it, vi } from "vitest";
import { BrowserLeases } from "./lease";
import { BrowserSender } from "./send";

it("refuses malformed send input before consulting a lease", async () => {
  const lookup = vi.fn(() => undefined);
  const leases = new BrowserLeases({ lookup, translations: [] });
  const input = JSON.parse('{"binding":null}');
  await expect(new BrowserSender(leases).send(input)).rejects.toMatchObject({
    state: "refused",
    code: "chat_browser_invalid_boundary",
  });
  expect(lookup).not.toHaveBeenCalled();
});
