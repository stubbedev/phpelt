import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { explicitSettings, type ScopedValues } from "../../src/settings.ts";

describe("explicitSettings", () => {
  const inspector =
    (values: Readonly<Record<string, ScopedValues>>) =>
    (key: string): ScopedValues | undefined =>
      values[key];

  test("sends only values the user set, so the project decides the rest", () => {
    const settings = explicitSettings(
      ["level", "strict", "hints.variableTypes"],
      inspector({ level: {}, "hints.variableTypes": { globalValue: true } }),
    );
    assert.deepEqual(settings, { hints: { variableTypes: true } });
  });

  test("prefers the folder over the workspace over the user value", () => {
    const settings = explicitSettings(
      ["phpVersion", "level", "proof"],
      inspector({
        phpVersion: { globalValue: "8.2", workspaceValue: "8.3", workspaceFolderValue: "8.4" },
        level: { globalValue: 4, workspaceValue: 2 },
        proof: { globalValue: false },
      }),
    );
    assert.deepEqual(settings, { phpVersion: "8.4", level: 2, proof: false });
  });

  test("keeps an explicit null that overrides a broader scope", () => {
    const settings = explicitSettings(["level"], inspector({ level: { globalValue: 9, workspaceValue: null } }));
    assert.deepEqual(settings, { level: null });
  });

  test("groups nested keys under one object", () => {
    const settings = explicitSettings(
      ["onSave.format", "onSave.organizeImports", "hints.returnTypes"],
      inspector({
        "onSave.format": { globalValue: true },
        "onSave.organizeImports": { globalValue: false },
        "hints.returnTypes": { workspaceValue: false },
      }),
    );
    assert.deepEqual(settings, { onSave: { format: true, organizeImports: false }, hints: { returnTypes: false } });
  });
});
