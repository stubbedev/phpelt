package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"

	"github.com/stubbedev/phpkit/lexer"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	// commandShow shows places. A client that has a list for them runs it by itself.
	commandShow    = "phpelt.showLocations"
	commandRunTest = "phpelt.runTest"
	commandReopen  = "phpelt.reopen"
)

var (
	errNoCommand = errors.New("no such command")
	errNoTests   = errors.New("neither PHPUnit nor Pest is in the vendor directory")
)

// commands are what the client can have the server do.
func commands() map[string]func(context.Context, *call, []protocol.LSPAny) (any, error) {
	return map[string]func(context.Context, *call, []protocol.LSPAny) (any, error){
		commandShow: showPlaces, commandRunTest: runTest, commandReopen: reopenAll,
		commandUses: findUses, commandGraph: drawChange, commandImpact: selectTests,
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
	run, ok := commands()[params.Command]
	if !ok {
		return nil, fmt.Errorf("%w: %s", errNoCommand, params.Command)
	}
	show := progress{c.Server, params.WorkDoneToken, nil}
	show.begin(params.Command)
	defer show.end()
	result, err := run(ctx, c, params.Arguments)
	if err != nil || result == nil {
		return protocol.LSPAny("null"), err
	}
	return protocol.Marshal(result)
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

type testRun struct {
	Path   string `json:"path"`
	Class  string `json:"class"`
	Method string `json:"method,omitzero"`
}

// runTest runs the tests of a class or one of them with what the project has installed for that.
func runTest(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	test, err := argument[testRun](given)
	if err != nil {
		return nil, err
	}
	v, err := c.view(ctx, c.projectOf(test.Path))
	if err != nil {
		return nil, err
	}
	filter := regexp.QuoteMeta(lexer.LastSegment(test.Class))
	if test.Method != "" {
		filter = "::" + regexp.QuoteMeta(test.Method) + "( |$)"
	}
	for _, tool := range []string{"pest", "phpunit"} {
		bin := filepath.Join(v.Autoload.VendorDir(), "bin", tool)
		if _, err := exec.LookPath(bin); err != nil {
			continue
		}
		cmd := exec.CommandContext(ctx, bin, "--colors=never", "--filter", filter, test.Path) //nolint:gosec // the client asks to run the tests of its project
		cmd.Dir = v.project.Dir
		return nil, c.follow(cmd)
	}
	return nil, errNoTests
}

// follow runs a command, whose output goes to the log of the client.
func (c *call) follow(cmd *exec.Cmd) error {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	last := ""
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if lines.Text() != "" {
			last = lines.Text()
		}
		c.log(protocol.MessageTypeLog, lines.Text())
	}
	err = errors.Join(lines.Err(), cmd.Wait())
	if exit := (&exec.ExitError{}); errors.As(err, &exit) {
		c.show(protocol.MessageTypeError, "The tests failed: "+last)
		return nil
	}
	if err == nil {
		c.show(protocol.MessageTypeInfo, "The tests passed: "+last)
	}
	return err
}

// reopenAll reads all projects again.
func reopenAll(_ context.Context, c *call, _ []protocol.LSPAny) (any, error) {
	for _, p := range c.work.Projects() {
		c.reopen(p)
	}
	return nil, nil
}
