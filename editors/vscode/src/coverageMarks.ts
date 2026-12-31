import { OverviewRulerLane, Range, ThemeColor, Uri, window, workspace, type Disposable, type TextEditor, type TextEditorDecorationType } from "vscode";
import type { LanguageClient, StaticFeature } from "vscode-languageclient/node";
import { coverageCapability, coverageMethod, lineStates, rangesOf, readCoverage, type Coverage, type LineState } from "./coverageLines.ts";
import { isFields } from "./fields.ts";
import { marksKey, marksSetting, section } from "./settings.ts";

const colors: Readonly<Record<LineState, { readonly gutter: string; readonly ruler?: string }>> = {
  ran: { gutter: "#2ea043" },
  partly: { gutter: "#d29922", ruler: "editorOverviewRuler.warningForeground" },
  unrun: { gutter: "#f85149", ruler: "editorOverviewRuler.errorForeground" },
  impossible: { gutter: "#8b949e" },
};

const asksForCoverage: StaticFeature = {
  fillClientCapabilities(capabilities) {
    const others: unknown = capabilities.experimental;
    capabilities.experimental = { ...(isFields(others) ? others : {}), [coverageCapability]: true };
  },
  initialize: () => undefined,
  getState: () => ({ kind: "static" }),
  clear: () => undefined,
};

export class CoverageMarks implements Disposable {
  private readonly shown = new Map<string, Coverage>();
  private readonly types: Readonly<Record<LineState, TextEditorDecorationType>>;
  private readonly disposables: readonly Disposable[];

  constructor(client: LanguageClient) {
    this.types = {
      ran: decoration("ran"),
      partly: decoration("partly"),
      unrun: decoration("unrun"),
      impossible: decoration("impossible"),
    };
    client.registerFeature(asksForCoverage);
    this.disposables = [
      ...lineStates.map((state) => this.types[state]),
      client.onNotification(coverageMethod, (params: unknown) => {
        this.take(readCoverage(params));
      }),
      window.onDidChangeVisibleTextEditors((editors) => {
        editors.forEach((editor) => {
          this.draw(editor);
        });
      }),
      workspace.onDidCloseTextDocument((document) => {
        this.shown.delete(document.uri.toString());
      }),
      workspace.onDidChangeConfiguration((change) => {
        if (change.affectsConfiguration(marksSetting)) {
          this.drawAll();
        }
      }),
    ];
  }

  dispose(): void {
    this.disposables.forEach((disposable) => {
      disposable.dispose();
    });
  }

  private take(coverage: Coverage): void {
    this.shown.set(Uri.parse(coverage.uri).toString(), coverage);
    this.drawAll();
  }

  private drawAll(): void {
    window.visibleTextEditors.forEach((editor) => {
      this.draw(editor);
    });
  }

  private draw(editor: TextEditor): void {
    const coverage = this.shown.get(editor.document.uri.toString());
    if (coverage === undefined) {
      return;
    }
    const wanted = workspace.getConfiguration(section).get(marksKey) === true;
    if (wanted && coverage.version !== editor.document.version) {
      return;
    }
    for (const state of lineStates) {
      const ranges = wanted ? rangesOf(coverage, state) : [];
      editor.setDecorations(
        this.types[state],
        ranges.map(({ start, end }) => new Range(start.line, start.character, end.line, end.character)),
      );
    }
  }
}

function decoration(state: LineState): TextEditorDecorationType {
  const { gutter, ruler } = colors[state];
  const bar = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="11" width="3" height="16" fill="${gutter}"/></svg>`;
  return window.createTextEditorDecorationType({
    isWholeLine: true,
    gutterIconPath: Uri.parse(`data:image/svg+xml;utf8,${encodeURIComponent(bar)}`),
    gutterIconSize: "contain",
    ...(ruler === undefined ? {} : { overviewRulerColor: new ThemeColor(ruler), overviewRulerLane: OverviewRulerLane.Left }),
  });
}
