export const displayName = "phpelt";
export const repository = "https://github.com/stubbedev/phpelt";

export const clientCommands = {
  restart: "phpelt.restart",
  showOutput: "phpelt.showOutput",
} as const;

export const serverCommands = {
  graph: "phpelt.graph",
  impact: "phpelt.impact",
  reopen: "phpelt.reopen",
  runCovering: "phpelt.runCovering",
  runImpacted: "phpelt.runImpacted",
  runTest: "phpelt.runTest",
  showLocations: "phpelt.showLocations",
  uses: "phpelt.uses",
} as const;

export const runningContext = "phpelt.running";
