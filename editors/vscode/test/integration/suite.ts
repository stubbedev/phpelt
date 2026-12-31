import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import {
  commands,
  ConfigurationTarget,
  languages,
  MarkdownString,
  Range,
  Uri,
  window,
  workspace,
  type CodeLens,
  type Hover,
  type InlayHint,
  type Location,
  type Position,
  type TextDocument,
} from "vscode";
import { clientCommands, serverCommands } from "../../src/ids.ts";
import { section } from "../../src/settings.ts";

const timeoutMs = 60_000;

async function waitFor<T>(what: string, probe: () => T | PromiseLike<T>, done: (value: T) => boolean): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = await probe();
    if (done(value)) {
      return value;
    }
    if (Date.now() > deadline) {
      throw new Error(`timed out after ${String(timeoutMs)} ms waiting for ${what}; last saw ${JSON.stringify(value)}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

async function open(path: string): Promise<TextDocument> {
  const [folder] = workspace.workspaceFolders ?? [];
  assert.ok(folder, "no workspace folder is open");
  const document = await workspace.openTextDocument(Uri.joinPath(folder.uri, path));
  await window.showTextDocument(document);
  return document;
}

function within(document: TextDocument, text: string): Position {
  const offset = document.getText().indexOf(text);
  assert.ok(offset >= 0, `${document.fileName} has no ${text}`);
  return document.positionAt(offset + 1);
}

async function showsHover(document: TextDocument, on: string, expected: string): Promise<void> {
  await waitFor(
    `a hover on ${on} with ${expected}`,
    async () => {
      const hovers = await commands.executeCommand<Hover[]>("vscode.executeHoverProvider", document.uri, within(document, on));
      return hovers
        .flatMap((hover) => hover.contents)
        .filter((content) => content instanceof MarkdownString)
        .map((content) => content.value)
        .join("\n");
    },
    (text) => text.includes(expected),
  );
}

async function showsDiagnostics(document: TextDocument): Promise<void> {
  await waitFor(
    "the report of the missing method",
    () => languages.getDiagnostics(document.uri),
    (found) => found.some(({ message }) => message.includes("missing")),
  );
}

async function showsCoverage(document: TextDocument): Promise<void> {
  await waitFor(
    "the line that no test ran",
    () => languages.getDiagnostics(document.uri),
    (found) => found.some(({ message, range }) => message === "uncovered line" && range.start.line === 14),
  );
}

async function appliesSettings(document: TextDocument): Promise<void> {
  const hints = async (): Promise<number> => {
    const all = new Range(0, 0, document.lineCount, 0);
    return (await commands.executeCommand<InlayHint[]>("vscode.executeInlayHintProvider", document.uri, all)).length;
  };
  await waitFor("hints that nobody turned off", hints, (count) => count > 0);
  await workspace.getConfiguration(section).update("hints.parameterNames", false, ConfigurationTarget.Global);
  await waitFor("no hints once they are turned off", hints, (count) => count === 0);
}

async function peeksReferences(document: TextDocument): Promise<void> {
  const lenses = await commands.executeCommand<CodeLens[]>("vscode.executeCodeLensProvider", document.uri, 100);
  const lens = lenses.find(({ command }) => command?.command === serverCommands.showLocations && command.title === "1 reference");
  assert.ok(lens?.command, `no lens with a reference in ${JSON.stringify(lenses)}`);
  const args: readonly unknown[] = lens.command.arguments ?? [];
  await commands.executeCommand(lens.command.command, ...args);
}

async function opensDeclarationsOfPhp(document: TextDocument): Promise<void> {
  const [found] = await commands.executeCommand<Location[]>("vscode.executeDefinitionProvider", document.uri, within(document, "strtoupper"));
  assert.ok(found, "strtoupper has no declaration");
  assert.equal(found.uri.scheme, "php");
  const declarations = await workspace.openTextDocument(found.uri);
  assert.match(declarations.getText(found.range), /strtoupper/);
}

export async function run(): Promise<void> {
  const book = await open("src/Book.php");
  await showsDiagnostics(book);
  await showsCoverage(book);
  await showsHover(book, "price(3)", "function price(int $count): int");
  await appliesSettings(book);
  await peeksReferences(book);

  const template = await open("resources/views/show.blade.php");
  await showsHover(template, "strtoupper", "function strtoupper");
  await opensDeclarationsOfPhp(template);
  assert.equal((await open("resources/views/show.twig")).languageId, "twig");

  await commands.executeCommand(clientCommands.restart);
  await showsHover(book, "price(3)", "function price(int $count): int");

  const finished = process.env["PHPELT_SUITE_FINISHED"];
  assert.ok(finished, "PHPELT_SUITE_FINISHED is not set");
  await writeFile(finished, "");
}
