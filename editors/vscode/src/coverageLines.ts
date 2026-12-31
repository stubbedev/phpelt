import type { Position } from "vscode-languageclient";
import { isFields, isList, isMember } from "./fields.ts";

export const coverageMethod = "phpelt/coverage";
export const coverageCapability = "phpeltCoverage";
export const lineStates = ["ran", "partly", "unrun", "impossible"] as const;

export type LineState = (typeof lineStates)[number];

export interface CoverageLines {
  readonly first: number;
  readonly last: number;
  readonly state: LineState;
}

export interface Coverage {
  readonly uri: string;
  readonly version: number;
  readonly lines: readonly CoverageLines[];
}

type LineRange = Readonly<Record<"start" | "end", Position>>;

function isLines(value: unknown): value is CoverageLines {
  return isFields(value) && Number.isInteger(value["first"]) && Number.isInteger(value["last"]) && isMember(lineStates, value["state"]);
}

export function readCoverage(value: unknown): Coverage {
  if (isFields(value)) {
    const { uri, version, lines } = value;
    if (typeof uri === "string" && typeof version === "number" && isList(lines, isLines)) {
      return { uri, version, lines };
    }
  }
  throw new Error(`${coverageMethod} has {uri, version, lines}, got ${JSON.stringify(value)}`);
}

export function rangesOf(coverage: Coverage, state: LineState): readonly LineRange[] {
  return coverage.lines
    .filter((lines) => lines.state === state)
    .map(({ first, last }) => ({ start: { line: first, character: 0 }, end: { line: last, character: 0 } }));
}
