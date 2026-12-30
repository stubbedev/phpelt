import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { describe, test } from "node:test";
import { languageIds, servedLanguages } from "../../src/documents.ts";
import { isFields, type Fields } from "../../src/fields.ts";
import { clientCommands, displayName, repository, runningContext, serverCommands } from "../../src/ids.ts";
import { serverSettingKeys } from "../../src/manifest.ts";
import { clientKeys } from "../../src/settings.ts";

const manifest: unknown = JSON.parse(await readFile(join(import.meta.dirname, "..", "..", "package.json"), "utf8"));

function field(value: unknown, path: readonly string[]): unknown {
  return path.reduce<unknown>((current, key) => {
    if (!isFields(current)) {
      assert.fail(`package.json has no object at ${path.join(".")}`);
    }
    return current[key];
  }, value);
}

function entries(path: readonly string[]): readonly Fields[] {
  const list = field(manifest, path);
  assert.ok(Array.isArray(list) && list.every(isFields), `package.json ${path.join(".")} is not a list of objects`);
  return list;
}

function stringOf(entry: Fields, key: string): string {
  const value = entry[key];
  assert.equal(typeof value, "string", `${JSON.stringify(entry)} has no string ${key}`);
  return String(value);
}

const contributed = entries(["contributes", "commands"]).map((entry) => stringOf(entry, "command"));
const palette = entries(["contributes", "menus", "commandPalette"]);

describe("identity", () => {
  test("names the extension and its repository as the code does", () => {
    assert.equal(field(manifest, ["displayName"]), displayName);
    assert.equal(field(manifest, ["repository", "url"]), `${repository}.git`);
    assert.equal(field(manifest, ["bugs", "url"]), `${repository}/issues`);
    assert.equal(field(manifest, ["homepage"]), `${repository}/tree/main/${String(field(manifest, ["repository", "directory"]))}`);
  });

  test("files every command and the first settings category under the display name", () => {
    for (const entry of entries(["contributes", "commands"])) {
      assert.equal(stringOf(entry, "category"), displayName, `${stringOf(entry, "command")} is not in the ${displayName} category`);
    }
    assert.equal(stringOf(entries(["contributes", "configuration"])[0] ?? {}, "title"), displayName);
  });
});

describe("activationEvents", () => {
  test("start the extension for every language the client attaches to", () => {
    assert.deepEqual(
      field(manifest, ["activationEvents"]),
      languageIds.map((id) => `onLanguage:${id}`),
    );
  });
});

describe("contributes.languages", () => {
  test("give a language only to files the server serves", () => {
    const served = servedLanguages.flatMap((language) => language.extensions);
    for (const entry of entries(["contributes", "languages"])) {
      const extensions = field(entry, ["extensions"]);
      assert.ok(Array.isArray(extensions), `${stringOf(entry, "id")} lists no extensions`);
      for (const extension of extensions) {
        assert.ok(served.includes(String(extension)), `${stringOf(entry, "id")} claims ${String(extension)}, which editors/languages.json does not list`);
      }
    }
  });
});

describe("contributes.commands", () => {
  test("lists every command the extension registers", () => {
    for (const command of Object.values(clientCommands)) {
      assert.ok(contributed.includes(command), `${command} is registered but not contributed`);
    }
  });

  test("lists only commands the extension or the server provides, once each", () => {
    const known: readonly string[] = [...Object.values(clientCommands), ...Object.values(serverCommands)];
    for (const command of contributed) {
      assert.ok(known.includes(command), `${command} is contributed but neither the extension nor the server provides it`);
    }
    assert.equal(new Set(contributed).size, contributed.length, `a command is contributed twice: ${contributed.join(", ")}`);
  });
});

describe("contributes.menus.commandPalette", () => {
  test("names contributed commands and hides them until the server runs", () => {
    for (const entry of palette) {
      const command = stringOf(entry, "command");
      assert.ok(contributed.includes(command), `the palette lists ${command}, which is not contributed`);
      assert.ok(
        stringOf(entry, "when").startsWith(runningContext),
        `${command} is offered before the server runs: ${stringOf(entry, "when")}`,
      );
    }
  });
});

describe("serverSettingKeys", () => {
  test("lists the contributed settings the server reads, without the extension's own", () => {
    const keys = serverSettingKeys(manifest);
    assert.ok(keys.includes("level"));
    assert.ok(keys.includes("hints.parameterNames"));
    for (const key of clientKeys) {
      assert.ok(!keys.includes(key), `${key} is sent to the server`);
    }
  });

  test("reads every configuration category and ignores other extensions' keys", () => {
    const parsed = serverSettingKeys({
      contributes: {
        configuration: [
          { title: "A", properties: { "phpelt.path": {}, "phpelt.level": {}, "editor.tabSize": {} } },
          { title: "B", properties: { "phpelt.trace.server": {}, "phpelt.onSave.format": {} } },
        ],
      },
    });
    assert.deepEqual(parsed, ["level", "onSave.format"]);
  });

  test("rejects a manifest without configuration categories", () => {
    assert.throws(() => serverSettingKeys({}), /no contributes\.configuration list/);
    assert.throws(() => serverSettingKeys({ contributes: { configuration: [{ title: "x" }] } }), /has no properties/);
  });

  test("rejects a manifest that is not an object", () => {
    assert.throws(() => serverSettingKeys(null), /the extension manifest is null, not an object/);
  });
});
