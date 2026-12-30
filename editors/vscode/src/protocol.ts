import type { Location, Position, Range } from "vscode-languageclient";
import { isFields } from "./fields.ts";

export function isPosition(value: unknown): value is Position {
  return isFields(value) && Number.isInteger(value["line"]) && Number.isInteger(value["character"]);
}

function isRange(value: unknown): value is Range {
  return isFields(value) && isPosition(value["start"]) && isPosition(value["end"]);
}

export function isLocation(value: unknown): value is Location {
  return isFields(value) && typeof value["uri"] === "string" && isRange(value["range"]);
}
