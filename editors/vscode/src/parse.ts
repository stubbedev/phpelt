export type Parse<In, Out> = (value: In) => Out | undefined;

export function parseArgs<T>(command: string, expected: string, parse: Parse<readonly unknown[], T>, args: readonly unknown[]): T {
  const parsed = parse(args);
  if (parsed === undefined) {
    throw new Error(`${command} takes ${expected}, got ${JSON.stringify(args)}`);
  }
  return parsed;
}
