package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	// commandShow shows places. A client that has a list for them runs it by itself.
	commandShow    = "phpelt.showLocations"
	commandRunTest = "phpelt.runTest"
	commandReopen  = "phpelt.reopen"
	// commandRunCovering runs the tests that ran a function, and commandRunImpacted those that what changed can reach.
	commandRunCovering = "phpelt.runCovering"
	commandRunImpacted = "phpelt.runImpacted"
)

var errNoCommand = errors.New("no such command")

// command is something that the client can have the server do. One that takes long has a title, and is shown to be
// at work also where the client did not ask for that.
type command struct {
	run   func(context.Context, *call, []protocol.LSPAny) (any, error)
	title string
}

func commands() map[string]command {
	return map[string]command{
		commandShow: {run: showPlaces}, commandReopen: {run: reopenAll},
		commandUses: {run: findUses}, commandGraph: {run: drawChange}, commandImpact: {run: selectTests},
		commandRunTest: {runTest, "Running the test"}, commandRunCovering: {runCovering, "Running the tests of the function"},
		commandRunImpacted: {runImpacted, "Running the tests that what changed can reach"},
	}
}

func arguments(value any) []protocol.LSPAny {
	raw, err := protocol.Marshal(value)
	if err != nil {
		return nil
	}
	return []protocol.LSPAny{raw}
}

func execute(ctx context.Context, c *call, params protocol.ExecuteCommandParams) (protocol.LSPAny, error) {
	command, ok := commands()[params.Command]
	if !ok {
		return nil, fmt.Errorf("%w: %s", errNoCommand, params.Command)
	}
	token := params.WorkDoneToken
	if token == nil && command.title != "" {
		token = c.token(ctx)
	}
	ctx, done := c.working(ctx, token, cmp.Or(command.title, params.Command))
	defer done()
	result, err := command.run(ctx, c, params.Arguments)
	answer := protocol.LSPAny("null")
	if err == nil && result != nil {
		answer, err = protocol.Marshal(result)
	}
	return answer, c.close(err)
}

func argument[T any](given []protocol.LSPAny) (T, error) {
	var value T
	if len(given) != 1 {
		return value, fmt.Errorf("%d arguments instead of one", len(given))
	}
	return value, protocol.Unmarshal(given[0], &value)
}

type shown struct {
	URI       protocol.DocumentURI `json:"uri"`
	Position  protocol.Position    `json:"position"`
	Locations protocol.Locations   `json:"locations"`
}

// showPlaces opens the only place there is, or lists all.
func showPlaces(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	places, err := argument[shown](given)
	if err != nil {
		return nil, err
	}
	if len(places.Locations) == 1 && of(c.client.window.ShowDocument).Support {
		at := places.Locations[0]
		_, err := ask(ctx, c.Server, protocol.ShowDocumentRequest, protocol.ShowDocumentParams{URI: protocol.URI(at.URI), TakeFocus: true, Selection: &at.Range})
		return places.Locations, err
	}
	for _, at := range places.Locations {
		c.log(protocol.MessageTypeInfo, fmt.Sprintf("%s:%d:%d", at.URI, at.Range.Start.Line+1, at.Range.Start.Character+1))
	}
	return places.Locations, nil
}

// reopenAll reads all projects again.
func reopenAll(_ context.Context, c *call, _ []protocol.LSPAny) (any, error) {
	for _, p := range c.work.Projects() {
		c.reopen(p)
	}
	return nil, nil
}
