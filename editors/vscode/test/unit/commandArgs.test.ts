import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { shownLocations } from "../../src/commandArgs.ts";
import { serverCommands } from "../../src/ids.ts";

const command = serverCommands.showLocations;
const uri = "file:///w/Book.php";
const position = { line: 3, character: 7 };
const range = { start: { line: 1, character: 0 }, end: { line: 1, character: 5 } };

describe("shownLocations", () => {
  test("reads the argument of a lens, with and without locations", () => {
    for (const locations of [[], [{ uri, range }, { uri: "file:///w/Shop.php", range }]]) {
      assert.deepEqual(shownLocations(command, [{ uri, position, locations }]), { uri, position, locations });
    }
  });

  test("rejects anything else, naming the command", () => {
    for (const args of [
      [],
      [{ uri, position }],
      [{ uri: 1, position, locations: [] }],
      [{ uri, position: { line: 1.5, character: 0 }, locations: [] }],
      [{ uri, position, locations: [{ uri }] }],
      [{ uri, position, locations: [{ uri, range: { start: position } }] }],
      [{ uri, position, locations: [] }, "extra"],
      [uri],
    ]) {
      assert.throws(() => shownLocations(command, args), /^Error: phpelt\.showLocations takes one \{uri, position, locations\} argument/);
    }
  });
});
