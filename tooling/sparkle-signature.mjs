import { sign, verify } from "node:crypto";

export function signArchive(bytes, key) {
  if (key?.asymmetricKeyType !== "ed25519" || key.type !== "private")
    throw new Error("SPARKLE_PRIVATE_KEY_INVALID");
  return sign(null, bytes, key).toString("base64");
}

const prefix = "<!-- sparkle-signatures:\n";

export function signFeed(text, key) {
  if (text.includes(prefix)) throw new Error("SPARKLE_ALREADY_SIGNED");
  const bytes = Buffer.from(text);
  return (
    text +
    `${prefix}edSignature: ${signArchive(bytes, key)}\nlength: ${bytes.length}\n-->\n`
  );
}

export function verifyFeed(text, publicKey) {
  if (publicKey?.asymmetricKeyType !== "ed25519" || publicKey.type !== "public")
    return false;
  const start = text.indexOf(prefix);
  if (start < 0) return false;
  const bytes = Buffer.from(text.slice(0, start));
  const block =
    /^edSignature: ([A-Za-z0-9+/]{86}==)\nlength: ([0-9]+)\n-->\n$/u.exec(
      text.slice(start + prefix.length),
    );
  if (!block || block[2] !== String(bytes.length)) return false;
  const signature = Buffer.from(block[1], "base64");
  return (
    signature.toString("base64") === block[1] &&
    verify(null, bytes, publicKey, signature)
  );
}
