package server

import (
	"context"

	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

func initialize(s *Server, p protocol.InitializeParams) (protocol.InitializeResult, error) {
	set, err := readSettings(p.InitializationOptions)
	if err != nil {
		return protocol.InitializeResult{}, invalid(protocol.InitializeRequest, err)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	s.phase, s.client, s.settings = initialized, clientOf(p), set
	s.reports.wanted, s.marks.wanted = !s.client.pulls(), s.client.marks
	if s.client.workspace.TextDocumentContent != nil {
		s.mirror = mirror{}
	}
	if p.Trace != "" {
		s.trace = p.Trace
	}
	s.work = workspace.New(s.ctx, s.host, s.keeper, set.Options, s)
	folders := s.foldersOf(p)
	if s.mirror.is() {
		if s.mirror, err = s.mirror.of(folders, set.Options); err != nil {
			return protocol.InitializeResult{}, err
		}
	}
	s.homeless = len(folders) == 0
	s.work.Change(folders, nil)
	return protocol.InitializeResult{
		Capabilities: capabilities(s.client),
		ServerInfo:   &protocol.ServerInfo{Name: name, Version: s.version},
	}, nil
}

func (s *Server) foldersOf(p protocol.InitializeParams) []string {
	switch {
	case len(p.WorkspaceFolders) > 0:
		return s.dirs(p.WorkspaceFolders)
	case p.RootURI != nil:
		return []string{s.pathOf(*p.RootURI)}
	case p.RootPath != nil && *p.RootPath != "":
		return []string{*p.RootPath}
	}
	return nil
}

func (s *Server) dirs(folders []protocol.WorkspaceFolder) []string {
	out := make([]string, len(folders))
	for i, f := range folders {
		out[i] = s.pathOf(protocol.DocumentURI(f.URI))
	}
	return out
}

func ready(s *Server, _ protocol.InitializedParams) error {
	wanted, err := s.registrations()
	if err != nil {
		return err
	}
	s.aside(func(ctx context.Context) {
		if err := s.register(ctx, wanted...); err != nil {
			s.log(protocol.MessageTypeWarning, err.Error())
		}
		s.watch(ctx)
		if s.homeless && s.client.workspace.WorkspaceFolders {
			if folders, err := ask(ctx, s, protocol.WorkspaceFoldersRequest, protocol.Null{}); err == nil {
				s.work.Change(s.dirs(folders), nil)
			}
		}
		s.fetchSettings(ctx)
		s.offerStyle(ctx)
	})
	return nil
}

func shutdown(s *Server, _ protocol.Null) (protocol.Null, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.phase = shutDown
	return protocol.Null{}, nil
}

func setTrace(s *Server, p protocol.SetTraceParams) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.trace = p.Value
	return nil
}

func cancel(s *Server, p protocol.CancelParams) error {
	id, err := protocol.Marshal(p.ID)
	if err != nil {
		return err
	}
	s.conn.Cancel(jsonrpc.ID(id))
	return nil
}
