package server

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// TestLensesSearchOnce asks for the lenses of a document at once, again, and after the project changed.
func TestLensesSearchOnce(t *testing.T) {
	const document = protocol.DocumentURI("file:///shop.php")
	symbols := []session.Symbol{{Name: "Shop"}, {Name: "Cart"}, {Name: "Item"}}
	var kept lensed
	project := new(workspace.Project)
	var lock sync.Mutex
	var searches [][]session.Symbol
	search := func(_ context.Context, of []session.Symbol) ([]usedAt, error) {
		lock.Lock()
		searches = append(searches, of)
		lock.Unlock()
		each := make([]usedAt, len(of))
		for i, symbol := range of {
			each[i].places = protocol.Locations{{URI: protocol.DocumentURI(symbol.Name)}}
		}
		return each, nil
	}
	resolve := func(applied uint64) {
		var all sync.WaitGroup
		for _, of := range symbols {
			all.Go(func() {
				found, err := kept.with(of, document, project, applied).at(t.Context(), of, search)
				if err != nil || len(found) != 1 || found[0].URI != protocol.DocumentURI(of.Name) {
					t.Error(of, found, err)
				}
			})
		}
		all.Wait()
	}
	failing := errors.New("stopped")
	kept.show(document, project, 1, symbols)
	if _, err := kept.with(symbols[0], document, project, 1).at(t.Context(), symbols[0], func(context.Context, []session.Symbol) ([]usedAt, error) { return nil, failing }); !errors.Is(err, failing) {
		t.Error(err)
	}
	resolve(1)
	kept.show(document, project, 1, symbols)
	resolve(1)
	resolve(2)
	if len(searches) != 2 || len(searches[0]) != len(symbols) || len(searches[1]) != len(symbols) {
		t.Error(searches)
	}
	kept.drop(document)
	resolve(2)
	if len(kept.of) != 1 {
		t.Error(kept.of)
	}
}
