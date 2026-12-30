package server_test

import (
	"encoding/json/jsontext"
	"errors"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
)

func TestEveryMessageOfTheClientIsHandled(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	last := map[string]bool{protocol.ShutdownRequest.Method(): true, protocol.ExitNotification.Method(): true}
	for _, m := range protocol.Messages {
		if m.Direction() == protocol.ToClient || last[m.Method()] {
			continue
		}
		if !m.Answered() {
			if err := e.conn.Notify(m.Method(), jsontext.Value("{}")); err != nil {
				t.Fatal(err)
			}
			continue
		}
		_, err := e.conn.Call(t.Context(), m.Method(), jsontext.Value("{}"))
		if known := (&jsonrpc.Error{}); errors.As(err, &known) && (known.Code == jsonrpc.Code(protocol.ErrorCodesMethodNotFound) || known.Code == jsonrpc.Code(protocol.ErrorCodesInternalError)) {
			t.Errorf("%s: %v", m.Method(), err)
		}
	}
	request(e, protocol.ShutdownRequest, protocol.Null{})
	e.lock.Lock()
	defer e.lock.Unlock()
	for _, raw := range e.heard[protocol.LogMessageNotification.Method()] {
		if strings.Contains(string(raw), "not known: ") {
			t.Error(string(raw))
		}
	}
}
