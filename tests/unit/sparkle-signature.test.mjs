import { generateKeyPairSync, sign, verify } from "node:crypto";
import { expect, it } from "vitest";
import {
  signArchive,
  signFeed,
  verifyFeed,
} from "../../tooling/sparkle-signature.mjs";

const { privateKey, publicKey } = generateKeyPairSync("ed25519");
const text = "<rss>é</rss>\n";

it("signs every archive byte with a raw Ed25519 signature encoded as base64", () => {
  const bytes = Buffer.from([0, 255, 1, 128]);
  const signature = signArchive(bytes, privateKey);
  expect(signature).toBe(sign(null, bytes, privateKey).toString("base64"));
  expect(verify(null, bytes, publicKey, Buffer.from(signature, "base64"))).toBe(
    true,
  );
});

it("appends Sparkle's signature block with the UTF-8 byte count", () => {
  const signature = sign(null, Buffer.from(text), privateKey).toString(
    "base64",
  );
  const signed = signFeed(text, privateKey);
  expect(signed).toBe(
    text +
      `<!-- sparkle-signatures:\nedSignature: ${signature}\nlength: 14\n-->\n`,
  );
  expect(verifyFeed(signed, publicKey)).toBe(true);
  expect(() => signFeed(signed, privateKey)).toThrow("SPARKLE_ALREADY_SIGNED");
});

it("refuses a second signature, missing or altered bytes and noncanonical lengths", () => {
  const signed = signFeed(text, privateKey);
  for (const changed of [
    text,
    signed + signed,
    signed + " ",
    signed.replace("é", "e"),
    signed.replace("length: 14", "length: 014"),
    signed.replace("length: 14", "length: 14\nlength: 14"),
    signed.replace("length: 14", "length: 13"),
    signed.trimEnd(),
  ]) {
    expect(verifyFeed(changed, publicKey)).toBe(false);
  }
  expect(verifyFeed(signed, generateKeyPairSync("ed25519").publicKey)).toBe(
    false,
  );
});

it("rejects other algorithms", () => {
  const other = generateKeyPairSync("ed448");
  expect(() => signArchive(Buffer.alloc(1), other.privateKey)).toThrow(
    "SPARKLE_PRIVATE_KEY_INVALID",
  );
  expect(verifyFeed(signFeed(text, privateKey), other.publicKey)).toBe(false);
});
