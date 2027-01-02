package server

import (
	"maps"
	"slices"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

var actionKinds = []protocol.CodeActionKind{protocol.CodeActionKindQuickFix, protocol.CodeActionKindRefactor, protocol.CodeActionKindSourceOrganizeImports, protocol.CodeActionKindSourceFixAll, kindSimplify, protocol.CodeActionKindNotebook}

// styleTriggers end what is formatted while it is typed.
var styleTriggers = []string{"}", ";"}

// handled are the messages that a client sends, with what answers them.
func handled() []route {
	return []route{
		answersFirst(protocol.InitializeRequest, initialize),
		hears(protocol.InitializedNotification, ready),
		answersFirst(protocol.ShutdownRequest, shutdown),
		hears(protocol.ExitNotification, func(*Server, protocol.Null) error { return nil }),
		hears(protocol.CancelNotification, cancel),
		hears(protocol.ProgressNotification, func(*Server, protocol.ProgressParams) error { return nil }),
		hears(protocol.WorkDoneProgressCancelNotification, cancelProgress),
		hears(protocol.SetTraceNotification, setTrace),

		hears(protocol.DidOpenTextDocumentNotification, opened),
		hears(protocol.DidChangeTextDocumentNotification, changed),
		hears(protocol.DidSaveTextDocumentNotification, saved),
		hears(protocol.DidCloseTextDocumentNotification, closed),
		hears(protocol.DidChangeWatchedFilesNotification, changedOnDisk),
		hears(protocol.DidChangeWorkspaceFoldersNotification, changedFolders),
		hears(protocol.DidChangeConfigurationNotification, changedSettings),

		hears(protocol.DidOpenNotebookDocumentNotification, openedNotebook),
		hears(protocol.DidChangeNotebookDocumentNotification, changedNotebook),
		hears(protocol.DidSaveNotebookDocumentNotification, func(*Server, protocol.DidSaveNotebookDocumentParams) error { return nil }),
		hears(protocol.DidCloseNotebookDocumentNotification, closedNotebook),

		answers(protocol.DocumentDiagnosticRequest, diagnose),
		answers(protocol.WorkspaceDiagnosticRequest, diagnoseWorkspace),

		answers(protocol.DefinitionRequest, define),
		answers(protocol.DeclarationRequest, declare),
		answers(protocol.TypeDefinitionRequest, defineType),
		answers(protocol.ImplementationRequest, implement),
		answers(protocol.ReferencesRequest, refer),
		answers(protocol.DocumentHighlightRequest, highlightUses),
		answers(protocol.DocumentSymbolRequest, outline),
		answers(protocol.WorkspaceSymbolRequest, searchSymbols),
		answers(protocol.WorkspaceSymbolResolveRequest, resolveSymbol),
		answers(protocol.CallHierarchyPrepareRequest, prepareCalls),
		answers(protocol.CallHierarchyIncomingCallsRequest, incoming),
		answers(protocol.CallHierarchyOutgoingCallsRequest, outgoing),
		answers(protocol.TypeHierarchyPrepareRequest, prepareTypes),
		answers(protocol.TypeHierarchySupertypesRequest, supertypes),
		answers(protocol.TypeHierarchySubtypesRequest, subtypes),

		answers(protocol.DocumentLinkRequest, findLinks),
		answers(protocol.DocumentLinkResolveRequest, resolveLink),
		answers(protocol.MonikerRequest, monikers),

		answers(protocol.PrepareRenameRequest, prepareRename),
		answers(protocol.RenameRequest, rename),
		answers(protocol.DocumentFormattingRequest, formatAll),
		answers(protocol.DocumentRangeFormattingRequest, formatRange),
		answers(protocol.DocumentRangesFormattingRequest, formatRanges),
		answers(protocol.DocumentOnTypeFormattingRequest, formatTyped),
		answers(protocol.ExecuteCommandRequest, execute),
		answers(protocol.CodeActionRequest, codeActions),
		answers(protocol.CodeActionResolveRequest, resolveAction),

		hears(protocol.WillSaveTextDocumentNotification, willSave),
		answers(protocol.WillSaveTextDocumentWaitUntilRequest, beforeSave),
		answers(protocol.WillCreateFilesRequest, created),
		answers(protocol.WillRenameFilesRequest, willRename),
		answers(protocol.WillDeleteFilesRequest, willDelete),
		hears(protocol.DidCreateFilesNotification, didCreate),
		hears(protocol.DidRenameFilesNotification, didRename),
		hears(protocol.DidDeleteFilesNotification, didDelete),
		answers(protocol.TextDocumentContentRequest, content),

		answers(protocol.SemanticTokensRequest, paintAll),
		answers(protocol.SemanticTokensDeltaRequest, paintChanges),
		answers(protocol.SemanticTokensRangeRequest, paintRange),
		answers(protocol.InlayHintRequest, hints),
		answers(protocol.InlayHintResolveRequest, resolveHint),
		answers(protocol.CodeLensRequest, lenses),
		answers(protocol.CodeLensResolveRequest, resolveLens),
		answers(protocol.FoldingRangeRequest, fold),
		answers(protocol.SelectionRangeRequest, selectRanges),
		answers(protocol.DocumentColorRequest, colours),
		answers(protocol.ColorPresentationRequest, colourPresentations),
		answers(protocol.InlineValueRequest, inlineValues),
		answers(protocol.LinkedEditingRangeRequest, link),

		answers(protocol.HoverRequest, hover),
		answers(protocol.SignatureHelpRequest, help),
		answers(protocol.CompletionRequest, complete),
		answers(protocol.CompletionResolveRequest, resolveCompletion),
		answers(protocol.InlineCompletionRequest, completeInline),
	}
}

func capabilities(c client) protocol.ServerCapabilities {
	offered := protocol.ServerCapabilities{
		PositionEncoding: c.encoding,
		TextDocumentSync: &protocol.TextDocumentSyncOptions{OpenClose: true, Change: protocol.TextDocumentSyncKindIncremental, WillSave: true, WillSaveWaitUntil: true, Save: &protocol.SaveOptions{}},
		NotebookDocumentSync: &protocol.NotebookDocumentSyncOptions{NotebookSelector: []protocol.NotebookDocumentSyncOptionsNotebookSelectorItem{
			&protocol.NotebookDocumentFilterWithCells{Cells: []protocol.NotebookCellLanguage{{Language: string(protocol.LanguageKindPHP)}}},
		}},
		Workspace: &protocol.WorkspaceOptions{
			WorkspaceFolders: &protocol.WorkspaceFoldersServerCapabilities{Supported: true, ChangeNotifications: protocol.Boolean(true)},
			FileOperations: &protocol.FileOperationOptions{
				WillCreate: phpFiles(), DidCreate: phpFiles(), WillRename: phpFiles(), DidRename: phpFiles(), WillDelete: phpFiles(), DidDelete: phpFiles(),
			},
			TextDocumentContent: &protocol.TextDocumentContentOptions{Schemes: document.Schemes},
		},
	}
	yes := protocol.Boolean(true)
	offered.DefinitionProvider, offered.DeclarationProvider, offered.TypeDefinitionProvider = yes, yes, yes
	offered.ImplementationProvider, offered.ReferencesProvider, offered.DocumentHighlightProvider = yes, yes, yes
	offered.DocumentSymbolProvider, offered.CallHierarchyProvider, offered.TypeHierarchyProvider = yes, yes, yes
	offered.WorkspaceSymbolProvider = &protocol.WorkspaceSymbolOptions{ResolveProvider: true}
	offered.HoverProvider, offered.InlineCompletionProvider = yes, yes
	offered.CodeActionProvider = &protocol.CodeActionOptions{CodeActionKinds: actionKinds, ResolveProvider: true}
	offered.SignatureHelpProvider = &protocol.SignatureHelpOptions{TriggerCharacters: signatureTriggers}
	offered.CompletionProvider = &protocol.CompletionOptions{TriggerCharacters: completionTriggers, ResolveProvider: true}
	offered.DocumentLinkProvider = &protocol.DocumentLinkOptions{ResolveProvider: true}
	offered.MonikerProvider, offered.FoldingRangeProvider, offered.SelectionRangeProvider = yes, yes, yes
	offered.ColorProvider, offered.InlineValueProvider, offered.LinkedEditingRangeProvider = yes, yes, yes
	offered.RenameProvider = yes
	if of(c.textDocument.Rename).PrepareSupport {
		offered.RenameProvider = &protocol.RenameOptions{PrepareProvider: true, WorkDoneProgress: true}
	}
	if !c.takesStyleLater() {
		offered.DocumentFormattingProvider = yes
		offered.DocumentRangeFormattingProvider = &protocol.DocumentRangeFormattingOptions{RangesSupport: true}
		offered.DocumentOnTypeFormattingProvider = &protocol.DocumentOnTypeFormattingOptions{FirstTriggerCharacter: newline, MoreTriggerCharacter: styleTriggers}
	}
	offered.ExecuteCommandProvider = &protocol.ExecuteCommandOptions{Commands: slices.Sorted(maps.Keys(commands())), WorkDoneProgress: true}
	offered.SemanticTokensProvider = &protocol.SemanticTokensOptions{Legend: legend(), Range: yes, Full: &protocol.SemanticTokensFullDelta{Delta: true}}
	offered.InlayHintProvider = &protocol.InlayHintOptions{ResolveProvider: true}
	offered.CodeLensProvider = &protocol.CodeLensOptions{ResolveProvider: true}
	if c.pulls() {
		offered.DiagnosticProvider = &protocol.DiagnosticOptions{Identifier: name, InterFileDependencies: true, WorkspaceDiagnostics: true, WorkDoneProgress: true}
	}
	return offered
}
