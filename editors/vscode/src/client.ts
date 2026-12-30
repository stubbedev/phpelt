import { workspace, type LogOutputChannel } from "vscode";
import { LanguageClient, ResponseError, RevealOutputChannelOn, type LanguageClientOptions } from "vscode-languageclient/node";
import { executeCommandMiddleware } from "./commands.ts";
import { documentSelector } from "./documents.ts";
import { displayName } from "./ids.ts";
import { serverArguments } from "./serverBinary.ts";
import { explicitSettings, section } from "./settings.ts";

export function createClient(command: string, output: LogOutputChannel, settingKeys: readonly string[]): LanguageClient {
  const settings = (): Record<string, unknown> => {
    const configuration = workspace.getConfiguration(section);
    return explicitSettings(settingKeys, (key) => configuration.inspect(key));
  };
  const options: LanguageClientOptions = {
    documentSelector,
    outputChannel: output,
    revealOutputChannelOn: RevealOutputChannelOn.Never,
    initializationOptions: settings,
    middleware: {
      executeCommand: executeCommandMiddleware(() => client),
      workspace: {
        didChangeConfiguration: (_sections, next) => next(undefined),
        configuration: async (params, token, next) => {
          const result = await next(params, token);
          if (result instanceof ResponseError) {
            return result;
          }
          const values: readonly unknown[] = result;
          return values.map((value, index) => (params.items[index]?.section === section ? settings() : value));
        },
      },
    },
  };
  const client = new LanguageClient(section, displayName, { command, args: [...serverArguments] }, options);
  return client;
}
