package server

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"reflect"

	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// Settings are those of the user, as the client has them in its section phpelt.
type Settings struct {
	workspace.Options `json:",inline"`
	// Formatter names the tool whose style is used. It is that whose configuration the project
	// has when it is empty.
	Formatter Formatter `json:"formatter"`
	// Telemetry lets the server tell the client how long opening a project took, which is all.
	Telemetry bool   `json:"telemetry"`
	Hints     Hints  `json:"hints"`
	OnSave    OnSave `json:"onSave"`
}

// defaults are the settings of a client that has none.
func defaults() Settings {
	return Settings{Hints: Hints{ParameterNames: true, ReturnTypes: true, ParameterTypes: true}}
}

// Formatter is a tool that has a style.
type Formatter string

const (
	FormatterAuto Formatter = ""
	FormatterPint Formatter = "pint"
	FormatterMago Formatter = "mago"
	FormatterNone Formatter = "none"
)

func (f Formatter) check() error {
	switch f {
	case FormatterAuto, FormatterPint, FormatterMago, FormatterNone:
		return nil
	}
	return fmt.Errorf("no such formatter: %q", f)
}

func readSettings(raw protocol.LSPAny) (Settings, error) {
	set := defaults()
	if len(raw) == 0 {
		return set, nil
	}
	if err := json.Unmarshal(raw, &set, json.RejectUnknownMembers(true)); err != nil {
		return Settings{}, fmt.Errorf("the settings: %w", err)
	}
	if err := set.Formatter.check(); err != nil {
		return Settings{}, err
	}
	return set, set.Check()
}

// configure takes other settings, and has the projects read again when they are analysed otherwise.
func (s *Server) configure(set Settings) {
	s.lock.Lock()
	again := !reflect.DeepEqual(s.settings.Options, set.Options)
	s.settings = set
	open := s.open
	s.lock.Unlock()
	if !again {
		return
	}
	s.work.Options(set.Options)
	for _, p := range s.work.Projects() {
		p.Reopen(set.Options, sourcesOf(open, s.work, p))
	}
}

// fetchSettings asks the client for the settings, if it can be asked.
func (s *Server) fetchSettings(ctx context.Context) {
	if !s.client.workspace.Configuration {
		return
	}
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
