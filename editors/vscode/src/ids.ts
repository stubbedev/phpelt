export const displayName = "phpelt";
export const repository = "https://github.com/stubbedev/phpelt";

export const clientCommands = {
  restart: "phpelt.restart",
  showOutput: "phpelt.showOutput",
} as const;

export const serverCommands = {
  reopen: "phpelt.reopen",
  runTest: "phpelt.runTest",
  showLocations: "phpelt.showLocations",
} as const;

export const runningContext = "phpelt.running";
