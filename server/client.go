package server

import (
	"slices"

	"github.com/stubbedev/phpelt/protocol"
)

// client is what the other side can do, with everything there that it left out.
type client struct {
	name         string
	encoding     protocol.PositionEncodingKind
	workspace    protocol.WorkspaceClientCapabilities
	textDocument protocol.TextDocumentClientCapabilities
	window       protocol.WindowClientCapabilities
	// marks tells that the client shows what the tests ran in the margin.
	marks bool
}

func clientOf(p protocol.InitializeParams) client {
	c := client{encoding: protocol.PositionEncodingKindUTF16, workspace: of(p.Capabilities.Workspace), textDocument: of(p.Capabilities.TextDocument), window: of(p.Capabilities.Window)}
	if p.ClientInfo != nil {
		c.name = p.ClientInfo.Name
	}
	var beyond protocol.CoverageExperimental
	// What other servers know of may be anything, which is then not for this one.
	c.marks = protocol.Unmarshal(p.Capabilities.Experimental, &beyond) == nil && beyond.Coverage
	offered := of(p.Capabilities.General).PositionEncodings
	if slices.Contains(offered, protocol.PositionEncodingKindUTF8) {
		c.encoding = protocol.PositionEncodingKindUTF8
	}
	return c
}

// of gives what a pointer leads to, and nothing for none.
func of[T any](p *T) T {
	if p == nil {
		var none T
		return none
	}
	return *p
}

// pulls tells whether the client asks for the reports of a document by itself.
func (c client) pulls() bool { return c.textDocument.Diagnostic != nil }

// relates tells whether the client shows the related places of a report.
func (c client) relates() bool {
	if c.pulls() {
		return c.textDocument.Diagnostic.RelatedInformation
	}
	return of(c.textDocument.PublishDiagnostics).RelatedInformation
}
