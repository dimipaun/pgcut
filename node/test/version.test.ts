import assert from "node:assert/strict";
import { test } from "node:test";
import { compare, format, markerTable, parse } from "../src/version.ts";

test("a missing component counts as 0", () => {
  assert.equal(compare(parse("1.2"), parse("1.2.0")), 0);
});

test("components compare as numbers", () => {
  assert.ok(compare(parse("0.0.9"), parse("0.0.10")) < 0);
  assert.ok(compare(parse("2.0"), parse("1.9.9")) > 0);
});

test("underscores separate too, and the text keeps its number of components", () => {
  assert.equal(format(parse("1_2")), "1.2");
  assert.equal(markerTable(parse("1.2.3")), "SCHEMA_VERSION__1_2_3");
});

test("anything else is rejected", () => {
  for (const s of ["1", "1.2.3.4", "1.x", "", "1.2\n"]) assert.throws(() => parse(s), /invalid version/);
});
