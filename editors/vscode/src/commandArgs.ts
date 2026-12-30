import type { Location, Position } from "vscode-languageclient";
import { isFields, isList } from "./fields.ts";
import { parseArgs } from "./parse.ts";
import { isLocation, isPosition } from "./protocol.ts";

export interface ShownLocations {
  readonly uri: string;
  readonly position: Position;
  readonly locations: readonly Location[];
}

export function shownLocations(command: string, args: readonly unknown[]): ShownLocations {
  return parseArgs(
    command,
    "one {uri, position, locations} argument",
    ([target, ...rest]) => {
      if (rest.length > 0 || !isFields(target)) {
        return undefined;
      }
      const { uri, position, locations } = target;
      return typeof uri === "string" && isPosition(position) && isList(locations, isLocation) ? { uri, position, locations } : undefined;
    },
    args,
  );
}
