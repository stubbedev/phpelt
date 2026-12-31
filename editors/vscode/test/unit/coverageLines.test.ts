import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { rangesOf, readCoverage } from "../../src/coverageLines.ts";

const uri = "file:///w/Cart.php";
const lines = [
  { first: 6, last: 6, state: "partly" },
  { first: 7, last: 9, state: "unrun" },
  { first: 12, last: 12, state: "unrun" },
];

describe("coverage of a document", () => {
  test("gives the lines of a state", () => {
    const coverage = readCoverage({ uri, version: 2, lines });
    assert.deepEqual(rangesOf(coverage, "unrun"), [
      { start: { line: 7, character: 0 }, end: { line: 9, character: 0 } },
      { start: { line: 12, character: 0 }, end: { line: 12, character: 0 } },
    ]);
    assert.deepEqual(rangesOf(coverage, "ran"), []);
  });

  test("rejects anything else", () => {
    for (const value of [undefined, {}, { uri, version: "2", lines }, { uri, version: 2, lines: [{ first: 1, last: 1, state: "other" }] }]) {
      assert.throws(() => readCoverage(value), /^Error: phpelt\/coverage has \{uri, version, lines\}/);
    }
  });
});
