package server

import (
	"encoding"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/plugins"
	"github.com/stubbedev/phpkit/plugins/all"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const (
	editors    = "../editors"
	jsonTag    = "json"
	jsonInline = ",inline"
	jsonNull   = "null"
)

// clientSettings are those that the extension of VS Code has for itself.
var clientSettings = []string{name + ".path", name + ".coverage.marks", name + ".trace.server"}

type contributed struct {
	Type    any      `json:"type"`
	Default any      `json:"default"`
	Enum    []string `json:"enum"`
	Minimum *float64 `json:"minimum"`
	Maximum *float64 `json:"maximum"`
}

func readEditorFile[T any](t *testing.T, path string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(editors, path))
	if err != nil {
		t.Fatal(err)
	}
	var into T
	if err := json.Unmarshal(raw, &into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return into
}

func settingType(t *testing.T, of reflect.Type) any {
	t.Helper()
	if of.Implements(reflect.TypeFor[encoding.TextMarshaler]()) {
		return "string"
	}
	switch of.Kind() {
	case reflect.Pointer:
		return []any{settingType(t, of.Elem()), jsonNull}
	case reflect.Bool:
		return "boolean"
	case reflect.String:
		return "string"
	case reflect.Uint8:
		return "integer"
	}
	t.Fatalf("no type of a setting for %s", of)
	return nil
}

// settingsBelow gives the settings that a structure has, by their full names.
func settingsBelow(t *testing.T, prefix string, of reflect.Value) map[string]contributed {
	t.Helper()
	found := map[string]contributed{}
	for field, value := range of.Fields() {
		tag := field.Tag.Get(jsonTag)
		switch {
		case tag == jsonInline:
			maps.Copy(found, settingsBelow(t, prefix, value))
		case field.Type.Kind() == reflect.Struct:
			maps.Copy(found, settingsBelow(t, prefix+"."+tag, value))
		default:
			raw, err := json.Marshal(value.Interface())
			if err != nil {
				t.Fatal(err)
			}
			one := contributed{Type: settingType(t, field.Type)}
			if err := json.Unmarshal(raw, &one.Default); err != nil {
				t.Fatal(err)
			}
			found[prefix+"."+tag] = one
		}
	}
	return found
}

func TestSettingsOfVSCode(t *testing.T) {
	manifest := readEditorFile[struct {
		Contributes struct {
			Configuration []struct {
				Properties map[string]contributed `json:"properties"`
			} `json:"configuration"`
		} `json:"contributes"`
	}](t, "vscode/package.json")
	got := map[string]contributed{}
	for _, category := range manifest.Contributes.Configuration {
		maps.Copy(got, category.Properties)
	}
	for _, own := range clientSettings {
		if _, ok := got[own]; !ok {
			t.Errorf("%s is missing", own)
		}
		delete(got, own)
	}

	level := got[name+".level"]
	if level.Minimum == nil || *level.Minimum != 0 || level.Maximum == nil || *level.Maximum != float64(analyzer.MaxLevel) {
		t.Errorf("the levels are not 0 to %d", analyzer.MaxLevel)
	}
	for _, formatter := range got[name+".formatter"].Enum {
		if err := new(style.Formatter).UnmarshalText([]byte(formatter)); err != nil {
			t.Error(err)
		}
	}

	want := settingsBelow(t, name, reflect.ValueOf(defaults()))
	for key, one := range got {
		if w, ok := want[key]; !ok {
			t.Errorf("the server has no setting %s", key)
		} else if !reflect.DeepEqual(one.Type, w.Type) || !reflect.DeepEqual(one.Default, w.Default) {
			t.Errorf("%s is %v with the default %v, want %v with %v", key, one.Type, one.Default, w.Type, w.Default)
		}
	}
	for key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("the extension lacks %s", key)
		}
	}
}

func TestLanguagesOfTheEditors(t *testing.T) {
	served := readEditorFile[struct {
		Languages []struct {
			LanguageID protocol.LanguageKind `json:"languageId"`
			Extensions []string              `json:"extensions"`
		} `json:"languages"`
		Schemes []string `json:"schemes"`
	}](t, "languages.json")
	if !slices.Equal(served.Schemes, document.Schemes) {
		t.Errorf("the schemes are %v, want %v", served.Schemes, document.Schemes)
	}
	extensions := map[protocol.LanguageKind][]string{}
	for _, language := range served.Languages {
		extensions[language.LanguageID] = language.Extensions
	}
	for _, language := range append(all.Plugins().Languages(), plugins.Language{Name: string(protocol.LanguageKindPHP), Extension: phpExtension}) {
		if had := extensions[protocol.LanguageKind(language.Name)]; !slices.Contains(had, language.Extension) {
			t.Errorf("%s has the extensions %v, without %s", language.Name, had, language.Extension)
		}
	}
}

func TestCommandsOfVSCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(editors, "vscode/src/ids.ts"))
	if err != nil {
		t.Fatal(err)
	}
	_, listed, _ := strings.Cut(string(raw), "serverCommands = {")
	listed, _, _ = strings.Cut(listed, "}")
	for command := range commands() {
		if !strings.Contains(listed, `"`+command+`"`) {
			t.Errorf("the extension does not know %s", command)
		}
	}
	if got := strings.Count(listed, name+"."); got != len(commands()) {
		t.Errorf("the extension knows %d commands of the server, want %d", got, len(commands()))
	}
}
