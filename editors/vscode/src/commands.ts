import { commands, workspace } from "vscode";
import type { ExecuteCommandSignature, LanguageClient, Middleware } from "vscode-languageclient/node";
import { shownLocations } from "./commandArgs.ts";
import { serverCommands } from "./ids.ts";

export function executeCommandMiddleware(client: () => LanguageClient): NonNullable<Middleware["executeCommand"]> {
  return async (command: string, args: unknown[], next: ExecuteCommandSignature): Promise<unknown> => {
    switch (command) {
      case serverCommands.showLocations:
        return showLocations(client(), args);
      case serverCommands.runCovering:
      case serverCommands.runImpacted:
      case serverCommands.runTest:
        if (!workspace.isTrusted) {
          throw new Error("Running tests is disabled in Restricted Mode; trust the workspace to run them.");
        }
        return next(command, args);
      default:
        return next(command, args);
    }
  };
}

async function showLocations(client: LanguageClient, args: unknown[]): Promise<void> {
  const { uri, position, locations } = shownLocations(serverCommands.showLocations, args);
  const convert = client.protocol2CodeConverter;
  await commands.executeCommand(
    "editor.action.showReferences",
    convert.asUri(uri),
    convert.asPosition(position),
    locations.map((location) => convert.asLocation(location)),
  );
}
