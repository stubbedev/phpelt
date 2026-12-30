import { isFields } from "./fields.ts";
import { clientKeys, section } from "./settings.ts";

export function serverSettingKeys(manifest: unknown): readonly string[] {
  if (!isFields(manifest)) {
    throw new Error(`the extension manifest is ${JSON.stringify(manifest)}, not an object`);
  }
  const contributes = manifest["contributes"];
  const configuration = isFields(contributes) ? contributes["configuration"] : undefined;
  if (!Array.isArray(configuration)) {
    throw new Error("the extension manifest has no contributes.configuration list");
  }
  const prefix = `${section}.`;
  return configuration.flatMap((category: unknown) => {
    const properties = isFields(category) ? category["properties"] : undefined;
    if (!isFields(properties)) {
      throw new Error(`contributes.configuration entry ${JSON.stringify(category)} has no properties`);
    }
    return Object.keys(properties)
      .filter((key) => key.startsWith(prefix))
      .map((key) => key.slice(prefix.length))
      .filter((key) => !clientKeys.includes(key));
  });
}
