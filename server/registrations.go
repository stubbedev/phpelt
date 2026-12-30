package server

import (
	"context"
	"sync"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format/style"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	watchID         = name + "-files"
	configurationID = name + "-settings"
	styleID         = name + "-style"
)

// watched are the files whose change on disk may change what is found.
var watched = []protocol.Pattern{
	"**/*.php", "**/" + composer.ManifestName, "**/composer.lock", "**/vendor/composer/installed.json",
	"**/*.neon", "**/*.neon.dist", "**/psalm*.xml", "**/psalm.xml.dist",
}

func registration(id string, m protocol.Message, options any) (protocol.Registration, error) {
	raw, err := protocol.Marshal(options)
	return protocol.Registration{ID: id, Method: m.Method(), RegisterOptions: raw}, err
}

func (s *Server) register(ctx context.Context, wanted ...protocol.Registration) error {
	if len(wanted) == 0 {
		return nil
	}
	_, err := ask(ctx, s, protocol.RegistrationRequest, protocol.RegistrationParams{Registrations: wanted})
	return err
}

// registrations are of what the client is told of its files and settings.
func (s *Server) registrations() (wanted []protocol.Registration, err error) {
	if of(s.client.workspace.DidChangeWatchedFiles).DynamicRegistration {
		var files protocol.DidChangeWatchedFilesRegistrationOptions
		for _, pattern := range watched {
			files.Watchers = append(files.Watchers, protocol.FileSystemWatcher{GlobPattern: pattern})
		}
		r, err := registration(watchID, protocol.DidChangeWatchedFilesNotification, files)
		if err != nil {
			return nil, err
		}
		wanted = append(wanted, r)
	}
	if of(s.client.workspace.DidChangeConfiguration).DynamicRegistration {
		r, err := registration(configurationID, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationRegistrationOptions{Section: protocol.String(name)})
		if err != nil {
			return nil, err
		}
		wanted = append(wanted, r)
	}
	return wanted, nil
}

// style is the formatting that a client can be offered and denied while it runs, so that another
// server formats when the user wants none of this one.
type offeredStyle struct {
	lock    sync.Mutex
	offered bool
}

func (c client) takesStyleLater() bool {
	return of(c.textDocument.Formatting).DynamicRegistration && of(c.textDocument.RangeFormatting).DynamicRegistration && of(c.textDocument.OnTypeFormatting).DynamicRegistration
}

var phpDocuments = protocol.DocumentSelector{&protocol.TextDocumentFilterLanguage{Language: string(protocol.LanguageKindPHP)}}

func (s *Server) offerStyle(ctx context.Context) {
	if !s.client.takesStyleLater() {
		return
	}
	s.style.lock.Lock()
	defer s.style.lock.Unlock()
	s.lock.Lock()
	wanted := s.settings.Formatter != style.None
	s.lock.Unlock()
	if wanted == s.style.offered {
		return
	}
	var registrations []protocol.Registration
	var gone []protocol.Unregistration
	for _, one := range []struct {
		m       protocol.Message
		options any
	}{
		{protocol.DocumentFormattingRequest, protocol.DocumentFormattingRegistrationOptions{DocumentSelector: phpDocuments}},
		{protocol.DocumentRangeFormattingRequest, protocol.DocumentRangeFormattingRegistrationOptions{DocumentSelector: phpDocuments, RangesSupport: true}},
		{protocol.DocumentOnTypeFormattingRequest, protocol.DocumentOnTypeFormattingRegistrationOptions{DocumentSelector: phpDocuments, FirstTriggerCharacter: newline, MoreTriggerCharacter: styleTriggers}},
	} {
		id := styleID + "-" + one.m.Method()
		gone = append(gone, protocol.Unregistration{ID: id, Method: one.m.Method()})
		r, err := registration(id, one.m, one.options)
		if err != nil {
			s.log(protocol.MessageTypeError, err.Error())
			return
		}
		registrations = append(registrations, r)
	}
	var err error
	if wanted {
		err = s.register(ctx, registrations...)
	} else {
		_, err = ask(ctx, s, protocol.UnregistrationRequest, protocol.UnregistrationParams{Unregisterations: gone})
	}
	if err != nil {
		s.log(protocol.MessageTypeWarning, err.Error())
		return
	}
	s.style.offered = wanted
}
