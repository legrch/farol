import { maxFrameBytes, validUnicode, type Json } from "../../bridge/wire.ts";

// Detached, bounded JSON only. Never call an accessor or retain mutable peer data.
export function snapshot(value: unknown): Json {
  let bytes = maxFrameBytes;
  let nodes = 8192;
  const seen = new Set<object>();
  const charge = (count: number) => {
    if ((bytes -= count) < 0) throw Error();
  };
  const visit = (item: unknown, depth: number): Json => {
    if (--nodes < 0 || depth > 32) throw Error();
    if (item === null || typeof item === "boolean") {
      charge(5);
      return item;
    }
    if (typeof item === "string") {
      if (item.length > maxFrameBytes || !validUnicode(item)) throw Error();
      charge(Buffer.byteLength(JSON.stringify(item), "utf8"));
      return item;
    }
    if (typeof item === "number" && Number.isSafeInteger(item)) {
      charge(24);
      return item;
    }
    if (typeof item !== "object" || item === null || seen.has(item))
      throw Error();
    const array = Array.isArray(item);
    const proto: unknown = Object.getPrototypeOf(item);
    if (
      proto !== (array ? Array.prototype : Object.prototype) &&
      !(proto === null && !array)
    )
      throw Error();
    const keys = Reflect.ownKeys(item);
    if (keys.length > nodes || keys.some((key) => typeof key !== "string"))
      throw Error();
    const length = array
      ? (Object.getOwnPropertyDescriptor(item, "length")?.value as unknown)
      : undefined;
    if (array && (typeof length !== "number" || keys.length !== length + 1))
      throw Error();
    seen.add(item);
    charge(2);
    const copy: Json[] | Record<string, Json> = array
      ? []
      : (Object.create(null) as Record<string, Json>);
    for (const key of keys) {
      if (typeof key !== "string" || (array && key === "length")) continue;
      const descriptor = Object.getOwnPropertyDescriptor(item, key);
      if (
        !descriptor?.enumerable ||
        !Object.hasOwn(descriptor, "value") ||
        !validUnicode(key)
      )
        throw Error();
      charge(Buffer.byteLength(JSON.stringify(key), "utf8") + 2);
      const child = visit(descriptor.value as unknown, depth + 1);
      if (Array.isArray(copy)) {
        if (key !== String(copy.length)) throw Error();
        copy.push(child);
      } else copy[key] = child;
    }
    seen.delete(item);
    return Object.freeze(copy);
  };
  return visit(value, 0);
}
export function same(expected: object, actual: object): boolean {
  return Object.entries(expected).every(
    ([key, value]) => (actual as Record<string, unknown>)[key] === value,
  );
}
