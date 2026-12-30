package server

import (
	"context"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpls/document"
	"github.com/stubbedev/phpls/jsonrpc"
	"github.com/stubbedev/phpls/protocol"
	"github.com/stubbedev/phpls/workspace"
)

const (
	watchID         = name + "-files"
	configurationID = name + "-settings"
)

// watched are the files whose change on disk may change what is found.
var watched = []protocol.Pattern{
	"**/*.php", "**/" + composer.ManifestName, "**/composer.lock", "**/vendor/composer/installed.json",
	"**/*.neon", "**/*.neon.dist", "**/psalm*.xml", "**/psalm.xml.dist",
}

func initialize(s *Server, p protocol.InitializeParams) (protocol.InitializeResult, error) {
	set, err := readSettings(p.InitializationOptions)
	if err != nil {
		return protocol.InitializeResult{}, invalid(protocol.InitializeRequest, err)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	s.phase, s.client, s.settings = initialized, clientOf(p), set
	if p.Trace != "" {
		s.trace = p.Trace
	}
	s.work = workspace.New(s.ctx, s.host, set.Options, s)
	s.work.Change(foldersOf(p), nil)
	return protocol.InitializeResult{
		Capabilities: capabilities(s.client),
		ServerInfo:   &protocol.ServerInfo{Name: name, Version: s.version},
	}, nil
}

func foldersOf(p protocol.InitializeParams) []string {
	var dirs []string
	switch {
	case len(p.WorkspaceFolders) > 0:
		for _, f := range p.WorkspaceFolders {
			dirs = append(dirs, document.Path(protocol.DocumentURI(f.URI)))
		}
	case p.RootURI != nil:
		dirs = []string{document.Path(*p.RootURI)}
	case p.RootPath != nil && *p.RootPath != "":
		dirs = []string{*p.RootPath}
	}
	return dirs
}

func ready(s *Server, _ protocol.InitializedParams) error {
	var wanted []protocol.Registration
	add := func(id string, m protocol.Message, options any) error {
		raw, err := protocol.Marshal(options)
		wanted = append(wanted, protocol.Registration{ID: id, Method: m.Method(), RegisterOptions: raw})
		return err
	}
	if of(s.client.workspace.DidChangeWatchedFiles).DynamicRegistration {
		var files protocol.DidChangeWatchedFilesRegistrationOptions
		for _, pattern := range watched {
			files.Watchers = append(files.Watchers, protocol.FileSystemWatcher{GlobPattern: pattern})
		}
		if err := add(watchID, protocol.DidChangeWatchedFilesNotification, files); err != nil {
			return err
		}
	}
	if of(s.client.workspace.DidChangeConfiguration).DynamicRegistration {
		if err := add(configurationID, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationRegistrationOptions{Section: protocol.String(name)}); err != nil {
			return err
		}
	}
	s.aside(func(ctx context.Context) {
		if len(wanted) > 0 {
			if _, err := ask(ctx, s, protocol.RegistrationRequest, protocol.RegistrationParams{Registrations: wanted}); err != nil {
				s.log(protocol.MessageTypeWarning, err.Error())
			}
		}
		s.fetchSettings(ctx)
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
