package server

import "github.com/stubbedev/phpls/protocol"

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

		answers(protocol.DocumentDiagnosticRequest, diagnose),
		answers(protocol.WorkspaceDiagnosticRequest, diagnoseWorkspace),
	}
}

func capabilities(c client) protocol.ServerCapabilities {
	offered := protocol.ServerCapabilities{
		PositionEncoding: c.encoding,
		TextDocumentSync: &protocol.TextDocumentSyncOptions{OpenClose: true, Change: protocol.TextDocumentSyncKindIncremental, Save: &protocol.SaveOptions{}},
		Workspace: &protocol.WorkspaceOptions{
			WorkspaceFolders: &protocol.WorkspaceFoldersServerCapabilities{Supported: true, ChangeNotifications: protocol.Boolean(true)},
		},
	}
	if c.pulls() {
		offered.DiagnosticProvider = &protocol.DiagnosticOptions{Identifier: name, InterFileDependencies: true, WorkspaceDiagnostics: true, WorkDoneProgress: true}
	}
	return offered
}
