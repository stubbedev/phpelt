import assert from "node:assert/strict";
import { chmod, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { after, before, describe, test } from "node:test";
import { findServer, isExecutableFile, type Lookup } from "../../src/serverBinary.ts";

function probeOf(executables: readonly string[]): { probe: (path: string) => Promise<boolean>; probed: string[] } {
  const probed: string[] = [];
  return {
    probed,
    probe: (path) => {
      probed.push(path);
      return Promise.resolve(executables.includes(path));
    },
  };
}

const none: Lookup = { platform: "linux", configuredPath: "", pathEnv: undefined, bundled: "/ext/server/phpelt" };

describe("findServer", () => {
  test("uses the configured path without searching PATH", async () => {
    const { probe, probed } = probeOf(["/opt/phpelt", "/usr/bin/phpelt"]);
    const found = await findServer({ ...none, configuredPath: "/opt/phpelt", pathEnv: "/usr/bin" }, probe);
    assert.deepEqual(found, { path: "/opt/phpelt", source: "setting" });
    assert.deepEqual(probed, ["/opt/phpelt"]);
  });

  test("fails instead of falling back when the configured path is not executable", async () => {
    const { probe } = probeOf(["/usr/bin/phpelt"]);
    await assert.rejects(
      findServer({ ...none, configuredPath: "/opt/missing", pathEnv: "/usr/bin" }, probe),
      /phpelt\.path is \/opt\/missing, which is not an executable file/,
    );
  });

  test("rejects a relative configured path", async () => {
    const { probe, probed } = probeOf(["bin/phpelt"]);
    await assert.rejects(findServer({ ...none, configuredPath: "bin/phpelt" }, probe), /must be an absolute path/);
    assert.deepEqual(probed, []);
  });

  test("takes the first PATH entry that holds an executable phpelt", async () => {
    const { probe, probed } = probeOf(["/b/phpelt", "/c/phpelt"]);
    const found = await findServer({ ...none, pathEnv: ["/a", "/b", "/c"].join(delimiter) }, probe);
    assert.deepEqual(found, { path: "/b/phpelt", source: "PATH" });
    assert.deepEqual(probed, ["/a/phpelt", "/b/phpelt"]);
  });

  test("ignores empty and relative PATH entries", async () => {
    const { probe, probed } = probeOf(["phpelt", "bin/phpelt"]);
    const found = await findServer({ ...none, pathEnv: ["", ".", "bin", "/z"].join(delimiter) }, probe);
    assert.equal(found, undefined);
    assert.deepEqual(probed, ["/z/phpelt", "/ext/server/phpelt"]);
  });

  test("prefers PATH over the bundled binary", async () => {
    const { probe } = probeOf(["/usr/bin/phpelt", "/ext/server/phpelt"]);
    const found = await findServer({ ...none, pathEnv: "/usr/bin" }, probe);
    assert.deepEqual(found, { path: "/usr/bin/phpelt", source: "PATH" });
  });

  test("falls back to the bundled binary when PATH has none", async () => {
    const { probe } = probeOf(["/ext/server/phpelt"]);
    const found = await findServer({ ...none, pathEnv: "/usr/bin" }, probe);
    assert.deepEqual(found, { path: "/ext/server/phpelt", source: "bundle" });
  });

  test("looks for phpelt.exe in Windows PATH entries", async () => {
    const { probe, probed } = probeOf(["C:\\tools\\phpelt.exe"]);
    const found = await findServer({ ...none, platform: "win32", pathEnv: "relative;C:\\bin;C:\\tools" }, probe);
    assert.deepEqual(found, { path: "C:\\tools\\phpelt.exe", source: "PATH" });
    assert.deepEqual(probed, ["C:\\bin\\phpelt.exe", "C:\\tools\\phpelt.exe"]);
  });

  test("accepts an absolute Windows path in the setting", async () => {
    const { probe } = probeOf(["D:\\phpelt.exe"]);
    const found = await findServer({ ...none, platform: "win32", configuredPath: "D:\\phpelt.exe" }, probe);
    assert.deepEqual(found, { path: "D:\\phpelt.exe", source: "setting" });
  });

  test("finds nothing when no candidate is executable", async () => {
    const { probe } = probeOf([]);
    assert.equal(await findServer({ ...none, pathEnv: "/usr/bin" }, probe), undefined);
  });
});

describe("isExecutableFile", () => {
  let dir = "";

  before(async () => {
    dir = await mkdtemp(join(tmpdir(), "phpelt-probe-"));
    await writeFile(join(dir, "exec"), "#!/bin/sh\n", { mode: 0o755 });
    await writeFile(join(dir, "plain"), "data", { mode: 0o644 });
    await mkdir(join(dir, "dir"));
    await chmod(join(dir, "dir"), 0o755);
  });

  after(async () => {
    await rm(dir, { recursive: true, force: true });
  });

  test("accepts an executable regular file", async () => {
    assert.equal(await isExecutableFile(join(dir, "exec")), true);
  });

  test("rejects files without the execute bit, directories and missing paths", async () => {
    assert.equal(await isExecutableFile(join(dir, "plain")), false);
    assert.equal(await isExecutableFile(join(dir, "dir")), false);
    assert.equal(await isExecutableFile(join(dir, "missing")), false);
    assert.equal(await isExecutableFile(join(dir, "plain", "below")), false);
  });
});
