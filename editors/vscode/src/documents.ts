import served from "../../languages.json" with { type: "json" };

export const servedLanguages = served.languages;
export const languageIds: readonly string[] = servedLanguages.map((language) => language.languageId);
const schemes = ["file", "untitled", "vscode-notebook-cell", ...served.schemes];

export const documentSelector = languageIds.flatMap((language) => schemes.map((scheme) => ({ language, scheme })));
