package protocol_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

const metaModel = "gen/metaModel.json"

func TestEveryMessageIsThere(t *testing.T) {
	data, err := os.ReadFile(metaModel)
	if err != nil {
		t.Fatal(err)
	}
	type message struct {
		Method string `json:"method"`
	}
	var model struct {
		Requests      []message `json:"requests"`
		Notifications []message `json:"notifications"`
	}
	if err := json.Unmarshal(data, &model); err != nil {
		t.Fatal(err)
	}
	answered := map[string]bool{}
	for _, m := range protocol.Messages {
		answered[m.Method()] = m.Answered()
	}
	want := map[string]bool{}
	for _, m := range model.Requests {
		want[m.Method] = true
	}
	for _, m := range model.Notifications {
		want[m.Method] = false
	}
	if !reflect.DeepEqual(answered, want) {
		t.Errorf("%v\nand not\n%v", answered, want)
	}
}

func check[T any](t *testing.T, in string, want T) {
	t.Helper()
	var got T
	if err := protocol.Unmarshal([]byte(in), &got); err != nil {
		t.Errorf("%s: %v", in, err)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s gives %#v and not %#v", in, got, want)
	}
	out, err := protocol.Marshal(got)
	if err != nil {
		t.Errorf("%s: %v", in, err)
		return
	}
	a, b := jsontext.Value(in), jsontext.Value(out)
	if err := errors.Join(a.Canonicalize(), b.Canonicalize()); err != nil || string(a) != string(b) {
		t.Errorf("%s is written as %s, %v", a, b, err)
	}
}

func TestUnions(t *testing.T) {
	at := protocol.Range{End: protocol.Position{Line: 1, Character: 2}}
	const span = `{"start":{"line":0,"character":0},"end":{"line":1,"character":2}}`
	check[protocol.HoverContents](t, `"text"`, protocol.String("text"))
	check[protocol.HoverContents](t, `{"kind":"markdown","value":"x"}`, &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "x"})
	check[protocol.HoverContents](t, `{"language":"php","value":"x"}`, &protocol.MarkedStringWithLanguage{Language: "php", Value: "x"})
	check(t, `{"contents":["a",{"language":"php","value":"x"}]}`, protocol.Hover{Contents: protocol.MarkedStrings{protocol.String("a"), &protocol.MarkedStringWithLanguage{Language: "php", Value: "x"}}})
	check[protocol.TextDocumentContentChangeEvent](t, `{"text":"a"}`, &protocol.TextDocumentContentChangeWholeDocument{Text: "a"})
	check[protocol.TextDocumentContentChangeEvent](t, `{"range":`+span+`,"text":"a"}`, &protocol.TextDocumentContentChangePartial{Range: at, Text: "a"})
	check[protocol.DefinitionResult](t, `[{"uri":"file:///a","range":`+span+`}]`, protocol.Locations{{URI: "file:///a", Range: at}})
	check[protocol.DefinitionResult](t, `{"uri":"file:///a","range":`+span+`}`, &protocol.Location{URI: "file:///a", Range: at})
	check[protocol.DefinitionResult](t, `[{"targetUri":"file:///a","targetRange":`+span+`,"targetSelectionRange":`+span+`}]`, protocol.LocationLinks{{TargetURI: "file:///a", TargetRange: at, TargetSelectionRange: at}})
	check[protocol.WorkspaceEditDocumentChange](t, `{"kind":"rename","oldUri":"a","newUri":"b"}`, &protocol.RenameFile{OldURI: "a", NewURI: "b"})
	check[protocol.WorkspaceEditDocumentChange](t, `{"kind":"create","uri":"a"}`, &protocol.CreateFile{URI: "a"})
	check(t, `{"processId":null,"rootUri":null,"capabilities":{"textDocument":{"semanticTokens":{"requests":{"full":{"delta":true}},"tokenTypes":[],"tokenModifiers":[],"formats":[]}}},"workspaceFolders":[{"uri":"file:///a","name":"a"}]}`,
		protocol.InitializeParams{
			Capabilities: protocol.ClientCapabilities{TextDocument: &protocol.TextDocumentClientCapabilities{SemanticTokens: &protocol.SemanticTokensClientCapabilities{
				Requests: protocol.ClientSemanticTokensRequestOptions{Full: &protocol.ClientSemanticTokensRequestFullDelta{Delta: true}}, TokenTypes: []string{}, TokenModifiers: []string{}, Formats: []protocol.TokenFormat{},
			}}},
			WorkspaceFolders: []protocol.WorkspaceFolder{{URI: "file:///a", Name: "a"}},
		})
	check[protocol.ProgressToken](t, `7`, protocol.Integer(7))
	check[protocol.ParameterInformationLabel](t, `[1,2]`, protocol.Offsets{1, 2})
	check[protocol.ServerCapabilitiesHoverProvider](t, `false`, protocol.Boolean(false))
}

func TestWhatIsNoneOfAUnionIsRefused(t *testing.T) {
	for _, in := range []string{`{"kind":"move","uri":"a"}`, `{}`, `7`, `{"kind":"create"`} {
		var got protocol.WorkspaceEditDocumentChange
		if err := protocol.Unmarshal([]byte(in), &got); err == nil {
			t.Errorf("%s gives %#v", in, got)
		}
	}
	var begin protocol.WorkDoneProgressBegin
	if err := protocol.Unmarshal([]byte(`{"kind":"end","title":"x"}`), &begin); !errors.Is(err, protocol.ErrLiteral) {
		t.Error(err)
	}
}
