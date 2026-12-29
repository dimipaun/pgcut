import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { split } from "../src/splitter.ts";

// The cases shared with the other runtimes (testdata/split/README.md).
const dir = new URL("../../testdata/split/", import.meta.url);
const inputs = readdirSync(dir).filter((f) => f.endsWith(".sql"));
assert.ok(inputs.length > 0, "no fixtures");

for (const input of inputs) {
  test(input, () => {
    const want = readFileSync(new URL(input.replace(/\.sql$/, ".out"), dir), "utf8")
      .split("\n-- pgcut:next\n")
      .map((s) => s.trim())
      .filter((s) => s !== "");
    assert.deepEqual(split(readFileSync(new URL(input, dir), "utf8")), want);
  });
}
