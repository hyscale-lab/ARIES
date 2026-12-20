// Preloaded into every Node process of the snapshot-safe image
// (NODE_OPTIONS=--require). OpenSSL reseeds after a restore, but
// crypto.randomUUID() and crypto.randomInt() answer from blocks of random
// bytes that Node drew earlier, so clones would repeat them until those ran
// out. This makes both draw fresh bytes on every call.
// Math.random() is V8's own generator and still repeats in clones.
"use strict";
const crypto = require("node:crypto");

for (const name of ["randomUUID", "randomUUIDv7"]) {
  const original = crypto[name];
  if (typeof original !== "function") continue;
  crypto[name] = {[name]: (options) => original({...options, disableEntropyCache: true})}[name];
}
// globalThis.crypto.randomUUID() takes no options and uses the same cache.
Object.defineProperty(Object.getPrototypeOf(globalThis.crypto), "randomUUID", {
  configurable: true, enumerable: true, writable: true, value: function randomUUID() { return crypto.randomUUID(); }});

const originalInt = crypto.randomInt;
crypto.randomInt = function randomInt(min, max, callback) {
  if (max === undefined || typeof max === "function") [min, max, callback] = [0, min, max];
  const range = max - min;
  if (!Number.isSafeInteger(min) || !Number.isSafeInteger(max) || range <= 0 || range > 2 ** 48 - 1 ||
      (callback !== undefined && typeof callback !== "function")) {
    return originalInt(min, max, callback); // throws Node's own error
  }
  const limit = 2 ** 48 - (2 ** 48 % range); // reject values that would bias the result
  let value;
  do value = crypto.randomBytes(6).readUIntBE(0, 6); while (value >= limit);
  const result = min + (value % range);
  if (!callback) return result;
  process.nextTick(callback, undefined, result);
};
require("node:module").syncBuiltinESMExports();
