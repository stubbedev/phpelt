package server

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"

	"github.com/stubbedev/phpkit/format/style"

	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// Settings are those of the user, as the client has them in its section phpelt.
type Settings struct {
	workspace.Options `json:",inline"`
	// Formatter names the tool whose style is used. It is that whose configuration the project
	// has when it is empty.
	Formatter style.Formatter `json:"formatter"`
	// Telemetry lets the server tell the client how long opening a project took, which is all.
	Telemetry bool     `json:"telemetry"`
	Hints     Hints    `json:"hints"`
	OnSave    OnSave   `json:"onSave"`
	Coverage  Coverage `json:"coverage"`
	Simplify  Simplify `json:"simplify"`
}

// defaults are the settings of a client that has none.
func defaults() Settings {
	return Settings{
		Hints:    Hints{ParameterNames: true, ReturnTypes: true, ParameterTypes: true},
		Coverage: Coverage{Report: defaultReport, Diagnostics: true},
	}
}

// readSettings takes null for no settings, as clients answer that have none.
func readSettings(raw protocol.LSPAny) (Settings, error) {
	set := defaults()
	if len(raw) == 0 || raw.Kind() == jsontext.KindNull {
		return set, nil
	}
	if err := json.Unmarshal(raw, &set, json.RejectUnknownMembers(true)); err != nil {
		return Settings{}, fmt.Errorf("the settings: %w", err)
	}
	return set, set.Check()
}

// configure takes other settings, and has the projects read again when they are analysed otherwise.
func (s *Server) configure(set Settings) {
	s.lock.Lock()
	again := !reflect.DeepEqual(s.settings.Options, set.Options)
	covers := s.settings.Coverage != set.Coverage
	simplifies := s.settings.Simplify != set.Simplify
	s.settings = set
	open := s.open
	s.lock.Unlock()
	if covers {
		s.coverAgain()
	} else if simplifies {
		s.showAgain()
	}
	if !again {
		return
	}
	s.work.Options(set.Options)
	for _, p := range s.work.Projects() {
		p.Reopen(set.Options, sourcesOf(open, s.work, p))
	}
}

// coverAgain shows the coverage as other settings have it.
func (s *Server) coverAgain() {
	s.covers.turned()
	s.readReports()
	s.showAgain()
	s.aside(s.watch)
}

// showAgain has the open documents of all projects shown again.
func (s *Server) showAgain() {
	for _, p := range s.work.Projects() {
		s.aside(func(ctx context.Context) { s.covers.refreshed(ctx, s, p) })
	}
}

// fetchSettings asks the client for the settings, if it can be asked.
func (s *Server) fetchSettings(ctx context.Context) {
	if !s.client.workspace.Configuration {
		return
	}
	s.fetching.Lock()
	defer s.fetching.Unlock()
	found, err := ask(ctx, s, protocol.ConfigurationRequest, protocol.ConfigurationParams{Items: []protocol.ConfigurationItem{{Section: name}}})
	if err != nil || len(found) != 1 {
		s.log(protocol.MessageTypeWarning, fmt.Sprintf("no settings from the client: %v", err))
		return
	}
	s.takeSettings(found[0])
}

func (s *Server) takeSettings(raw protocol.LSPAny) {
	set, err := readSettings(raw)
	if err != nil {
		s.show(protocol.MessageTypeError, name+": "+err.Error())
		return
	}
	s.configure(set)
	s.aside(s.offerStyle)
}

func changedSettings(s *Server, p protocol.DidChangeConfigurationParams) error {
	if s.client.workspace.Configuration {
		s.aside(s.fetchSettings)
		return nil
	}
	var sections map[string]protocol.LSPAny
	if err := protocol.Unmarshal(p.Settings, &sections); err != nil {
		return err
	}
	s.takeSettings(sections[name])
	return nil
}
