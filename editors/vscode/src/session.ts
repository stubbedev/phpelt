import { commands, window, workspace, type ExtensionContext, type LogOutputChannel } from "vscode";
import { State, type LanguageClient } from "vscode-languageclient/node";
import { createClient } from "./client.ts";
import { CoverageMarks } from "./coverageMarks.ts";
import { describeError } from "./errors.ts";
import { displayName, runningContext } from "./ids.ts";
import { serverSettingKeys } from "./manifest.ts";
import { bundledServer, findServer, isExecutableFile, serverName } from "./serverBinary.ts";
import { pathKey, pathSetting, section } from "./settings.ts";

const openSettingsLabel = "Open Settings";

export class Session {
  private readonly output: LogOutputChannel;
  private readonly bundled: string;
  private readonly settingKeys: readonly string[];
  private client: LanguageClient | undefined;
  private marks: CoverageMarks | undefined;
  private queue: Promise<void> = Promise.resolve();

  constructor(context: ExtensionContext, output: LogOutputChannel) {
    this.output = output;
    this.bundled = bundledServer(context.extensionPath, process.platform);
    this.settingKeys = serverSettingKeys(context.extension.packageJSON);
  }

  start(): Promise<void> {
    return this.enqueue(() => this.launch());
  }

  restart(): Promise<void> {
    return this.enqueue(async () => {
      await this.shutdown();
      await this.launch();
    });
  }

  stop(): Promise<void> {
    return this.enqueue(() => this.shutdown());
  }

  private enqueue(task: () => Promise<void>): Promise<void> {
    const run = this.queue.then(task).catch((error: unknown) => {
      this.report(error);
    });
    this.queue = run;
    return run;
  }

  private async launch(): Promise<void> {
    const binary = await findServer(
      {
        platform: process.platform,
        configuredPath: configuredPath(),
        pathEnv: process.env["PATH"],
        bundled: this.bundled,
      },
      isExecutableFile,
    );
    if (binary === undefined) {
      this.offerManualInstall().catch((error: unknown) => {
        this.report(error);
      });
      return;
    }
    this.output.info(`Starting ${binary.path}, found via ${binary.source}`);
    const client = createClient(binary.path, this.output, this.settingKeys);
    client.onDidChangeState((change) => {
      void commands.executeCommand("setContext", runningContext, change.newState === State.Running);
    });
    this.client = client;
    this.marks = new CoverageMarks(client);
    await client.start();
  }

  private async shutdown(): Promise<void> {
    const client = this.client;
    if (client === undefined) {
      return;
    }
    this.client = undefined;
    this.marks?.dispose();
    this.marks = undefined;
    await commands.executeCommand("setContext", runningContext, false);
    await client.dispose();
  }

  private async offerManualInstall(): Promise<void> {
    const choice = await window.showErrorMessage(
      `This package of the extension has no ${serverName} for ${process.platform}-${process.arch}. Install ${serverName} manually and set ${pathSetting}.`,
      openSettingsLabel,
    );
    if (choice === openSettingsLabel) {
      await this.openSettings();
    }
  }

  private async openSettings(): Promise<void> {
    await commands.executeCommand("workbench.action.openSettings", pathSetting);
  }

  private report(error: unknown): void {
    const message = describeError(error);
    this.output.error(message);
    const show = "Show Output";
    void window.showErrorMessage(`${displayName}: ${message}`, show).then((choice) => {
      if (choice === show) {
        this.output.show();
      }
    });
  }
}

function configuredPath(): string {
  const value: unknown = workspace.getConfiguration(section).get(pathKey);
  if (typeof value !== "string") {
    throw new Error(`${pathSetting} must be a string, got ${JSON.stringify(value)}`);
  }
  return value;
}
