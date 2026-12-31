package server

import (
	"context"
	"path/filepath"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/gherkin"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	watchID         = name + "-files"
	configurationID = name + "-settings"
	styleID         = name + "-style"
	scenariosID     = name + "-scenarios"
)

// watched are the files whose change on disk may change what is found.
// The projects that are open know of more.
var watched = []protocol.Pattern{"**/*.php", "**/" + composer.ManifestName, "**/vendor/composer/installed.json"}

// watching are the patterns that a client was asked to watch.
type watching struct {
	lock     sync.Mutex
	patterns []protocol.Pattern
}

// watch has the client tell of the files that the projects are made of now, if there are others than before.
func (s *Server) watch(ctx context.Context) {
	if !of(s.client.workspace.DidChangeWatchedFiles).DynamicRegistration {
		return
	}
	s.watching.lock.Lock()
	defer s.watching.lock.Unlock()
	wanted := slices.Clone(watched)
	for _, p := range s.work.Projects() {
		if report := s.reportOf(p); report != "" {
			wanted = append(wanted, protocol.Pattern("**/"+filepath.Base(report)))
		}
		for _, pattern := range p.Patterns() {
			wanted = append(wanted, protocol.Pattern(pattern))
		}
	}
	slices.Sort(wanted)
	wanted = slices.Compact(wanted)
	if slices.Equal(wanted, s.watching.patterns) {
		return
	}
	var files protocol.DidChangeWatchedFilesRegistrationOptions
	for _, pattern := range wanted {
		files.Watchers = append(files.Watchers, protocol.FileSystemWatcher{GlobPattern: pattern})
	}
	method := protocol.DidChangeWatchedFilesNotification
	r, err := registration(watchID, method, files)
	if err == nil && s.watching.patterns != nil {
		_, err = ask(ctx, s, protocol.UnregistrationRequest, protocol.UnregistrationParams{Unregisterations: []protocol.Unregistration{{ID: watchID, Method: method.Method()}}})
	}
	if err == nil {
		err = s.register(ctx, r)
	}
	if err != nil {
		s.log(protocol.MessageTypeWarning, err.Error())
		return
	}
	s.watching.patterns = wanted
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

// registrations are of what the client tells of its settings, and of the lenses of tests that are not written in PHP.
func (s *Server) registrations() (wanted []protocol.Registration, err error) {
	if of(s.client.workspace.DidChangeConfiguration).DynamicRegistration {
		r, err := registration(configurationID, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationRegistrationOptions{Section: protocol.String(name)})
		if err != nil {
			return nil, err
		}
		wanted = append(wanted, r)
	}
	if of(s.client.textDocument.CodeLens).DynamicRegistration {
		r, err := registration(scenariosID, protocol.CodeLensRequest, protocol.CodeLensRegistrationOptions{
			DocumentSelector: protocol.DocumentSelector{&protocol.TextDocumentFilterPattern{Pattern: protocol.Pattern("**/*" + gherkin.Extension)}},
		})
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
