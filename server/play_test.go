package server_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
)

// playedProject names a project on this machine whose files are typed in as well.
const playedProject = "PHPELT_PLAY"

const played = `<?php

declare(strict_types=1);

namespace App;

use Shop\Book;
use Shop\Priced;

/**
 * @template T of Priced
 * @implements \IteratorAggregate<int, T>
 */
final class Basket implements \IteratorAggregate, \Countable
{
    /** @var list<T> */
    private array $items = [];

    public function __construct(private readonly ?string $owner = null)
    {
    }

    /** @param T $item */
    public function add(Priced $item, int ...$counts): static
    {
        foreach ($counts ?: [1] as $i => $count) {
            while ($count-- > 0) {
                $this->items[] = $item;
            }
        }
        return $this;
    }

    public function getIterator(): \Generator
    {
        yield from $this->items;
    }

    public function count(): int
    {
        return \count($this->items);
    }

    public function label(int $n): string
    {
        $text = match (true) {
            $n === 0 => 'none',
            default => <<<TEXT
                {$n} of "{$this->owner}": ${n}
                TEXT,
        };
        return array_sum(array_map(fn (Book $b): int => $b->price(1), [new Book()])) . $text;
    }
}
?>
<div class="x"><?= (new Basket('me'))->add(new Book())->label(3) ?></div>
`

// askAll sends all that is asked about a place, and fails for what the server does not cope with.
func (e *editor) askAll(name string, at protocol.Position) {
	e.t.Helper()
	id, whole := e.id(name), e.texts[name].All()
	here := protocol.Range{Start: at, End: at}
	for _, one := range []struct {
		m      protocol.Message
		params any
	}{
		{protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: id}},
		{protocol.CompletionRequest, protocol.CompletionParams{TextDocument: id, Position: at}},
		{protocol.InlineCompletionRequest, protocol.InlineCompletionParams{TextDocument: id, Position: at}},
		{protocol.SignatureHelpRequest, protocol.SignatureHelpParams{TextDocument: id, Position: at}},
		{protocol.HoverRequest, protocol.HoverParams{TextDocument: id, Position: at}},
		{protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: id, Position: at}},
		{protocol.TypeDefinitionRequest, protocol.TypeDefinitionParams{TextDocument: id, Position: at}},
		{protocol.DocumentHighlightRequest, protocol.DocumentHighlightParams{TextDocument: id, Position: at}},
		{protocol.PrepareRenameRequest, protocol.PrepareRenameParams{TextDocument: id, Position: at}},
		{protocol.LinkedEditingRangeRequest, protocol.LinkedEditingRangeParams{TextDocument: id, Position: at}},
		{protocol.SelectionRangeRequest, protocol.SelectionRangeParams{TextDocument: id, Positions: []protocol.Position{at}}},
		{protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: id, Range: here}},
		{protocol.DocumentSymbolRequest, protocol.DocumentSymbolParams{TextDocument: id}},
		{protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: id}},
		{protocol.InlayHintRequest, protocol.InlayHintParams{TextDocument: id, Range: whole}},
		{protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: id}},
		{protocol.FoldingRangeRequest, protocol.FoldingRangeParams{TextDocument: id}},
		{protocol.DocumentLinkRequest, protocol.DocumentLinkParams{TextDocument: id}},
		{protocol.DocumentColorRequest, protocol.DocumentColorParams{TextDocument: id}},
		{protocol.InlineValueRequest, protocol.InlineValueParams{TextDocument: id, Range: whole, Context: protocol.InlineValueContext{StoppedLocation: here}}},
		{protocol.DocumentOnTypeFormattingRequest, protocol.DocumentOnTypeFormattingParams{TextDocument: id, Position: at, Ch: ";"}},
	} {
		_, err := e.conn.Call(e.t.Context(), one.m.Method(), one.params)
		if wrong := (&jsonrpc.Error{}); errors.As(err, &wrong) && wrong.Code != jsonrpc.Code(protocol.LSPErrorCodesRequestFailed) || err != nil && !errors.As(err, &wrong) {
			e.t.Fatalf("%s at %v of\n%s\n%v", one.m.Method(), at, e.texts[name].Src, err)
		}
	}
}

// typeIn writes a source as somebody types it, and asks about the cursor each time that some
// characters are there.
func (e *editor) typeIn(name, src string, between int) {
	e.t.Helper()
	e.open(name, "")
	version := int32(1)
	runes := []rune(src)
	for from := 0; from < len(runes); from += between {
		at := e.texts[name].All().End
		more := string(runes[from:min(from+between, len(runes))])
		change := &protocol.TextDocumentContentChangePartial{Range: protocol.Range{Start: at, End: at}, Text: more}
		version++
		say(e, protocol.DidChangeTextDocumentNotification, protocol.DidChangeTextDocumentParams{
			TextDocument:   protocol.VersionedTextDocumentIdentifier{URI: e.uri(name), Version: version},
			ContentChanges: []protocol.TextDocumentContentChangeEvent{change},
		})
		text, err := e.texts[name].Change([]protocol.TextDocumentContentChangeEvent{change})
		if err != nil {
			e.t.Fatal(err)
		}
		e.texts[name] = text
		e.askAll(name, text.All().End)
	}
}

func TestTypingAFile(t *testing.T) {
	t.Parallel()
	e := edit(t, changing(), shopFiles())
	e.typeIn("src/Basket.php", played, 7)
	if found, _ := diagnosticsOf(e, "src/Basket.php", ""); strings.Contains(found, "undefined") {
		t.Error(found)
	}
}

// TestCuttingAFile leaves out parts of a file, as when code is moved.
func TestCuttingAFile(t *testing.T) {
	t.Parallel()
	e := edit(t, changing(), shopFiles())
	lines := strings.SplitAfter(played, "\n")
	for from := range lines {
		name := fmt.Sprintf("src/Cut%d.php", from)
		until := min(from+3, len(lines))
		rest := strings.Join(lines[:from], "")
		e.open(name, rest+strings.Join(lines[until:], ""))
		e.askAll(name, document.NewText(rest, protocol.PositionEncodingKindUTF16).All().End)
		say(e, protocol.DidCloseTextDocumentNotification, protocol.DidCloseTextDocumentParams{TextDocument: e.id(name)})
	}
}

func TestTypingInAProject(t *testing.T) {
	dir := os.Getenv(playedProject)
	if dir == "" {
		t.Skip(playedProject + " names no project")
	}
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".php" || len(files) >= 60 {
			return err
		}
		src, err := os.ReadFile(path)
		if below, relErr := filepath.Rel(dir, path); err == nil && relErr == nil && len(src) < 1<<14 && !strings.HasPrefix(below, "vendor") {
			files[below] = string(src)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e := edit(t, changing(), files)
	for name, src := range files {
		e.typeIn(name, src, 1+len(src)/5)
	}
}

// limits of what a keystroke with the requests that follow it may take in a project of many files.
const (
	mostAllocated = 1 << 20
	mostSent      = 12 << 10
	mostHeap      = 32 << 20
	filesHeld     = 400
)

func TestLimitsOfAKeystroke(t *testing.T) {
	if raced {
		t.Skip("the race detector allocates as well")
	}
	for name, settings := range map[string]string{"as it comes": "{}", "with hints on simpler code": hintsOnSimpler} {
		t.Run(name, func(t *testing.T) { limitKeystroke(t, settings) })
	}
}

func limitKeystroke(t *testing.T, settings string) {
	files := shopFiles()
	for i := range filesHeld {
		files[fmt.Sprintf("src/Basket%d.php", i)] = strings.ReplaceAll(played, "Basket", fmt.Sprintf("Basket%d", i))
	}
	e := edit(t, changing(), files)
	const name = "src/Basket1.php"
	src := files[name] + "<?php\n$twice = function (int $n): int { return $n * 2; };\n"
	e.open(name, src)
	e.hinting(e.id(name), settings)
	ask := func() (sent int) {
		id := e.id(name)
		for _, one := range []struct {
			m      protocol.Message
			params any
		}{
			{protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: id}},
			{protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: id}},
			{protocol.InlayHintRequest, protocol.InlayHintParams{TextDocument: id, Range: e.texts[name].All()}},
			{protocol.FoldingRangeRequest, protocol.FoldingRangeParams{TextDocument: id}},
			{protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: id}},
		} {
			raw, err := e.conn.Call(t.Context(), one.m.Method(), one.params)
			if err != nil {
				t.Fatal(err)
			}
			sent += len(raw)
		}
		return sent
	}
	ask()
	var before, after runtime.MemStats
	const rounds, keys = 3, 20
	sent, allocated := 0, uint64(math.MaxUint64)
	// The collector empties pools as it likes, so the least of some rounds is what the keystrokes need.
	for range rounds {
		runtime.GC()
		runtime.ReadMemStats(&before)
		for i := range keys {
			e.replace(name, "'none'", fmt.Sprintf("'none%d'", i))
			sent = max(sent, ask())
			e.replace(name, fmt.Sprintf("'none%d'", i), "'none'")
		}
		runtime.ReadMemStats(&after)
		allocated = min(allocated, (after.TotalAlloc-before.TotalAlloc)/keys)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("a keystroke allocates %d bytes and has %d sent; %d files take %d bytes of the heap", allocated, sent, len(files), after.HeapAlloc)
	if allocated > mostAllocated || sent > mostSent || after.HeapAlloc > mostHeap {
		t.Errorf("more than %d, %d and %d", mostAllocated, mostSent, mostHeap)
	}
}
