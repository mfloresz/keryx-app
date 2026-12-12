package api

import (
	"strings"
	"testing"
)

// TestSplitForTelegramEscapeDense guards against the greedy cut
// collapsing to 1-rune chunks when escapes expand the converted form
// ("<" -> "&lt;"): 4096 '<' must fit in a handful of 4096-chunks.
func TestSplitForTelegramEscapeDense(t *testing.T) {
	text := strings.Repeat("<", 4096)
	chunks := splitForTelegram(text, false, 4096)
	if len(chunks) > 6 {
		t.Fatalf("too many chunks for 4096 '<': %d (want <=6)", len(chunks))
	}
	for i, c := range chunks {
		if n := telegramTextLen(convertForTelegram(c, false)); n > 4096 {
			t.Fatalf("chunk %d converted length %d > 4096", i, n)
		}
	}
}

func TestMarkdownToTelegramMarkdownV2(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"heading to bold", "## Costo", "*Costo*"},
		{"bold and price", "**Hasta $109.50** hoy!", "*Hasta $109\\.50* hoy\\!"},
		{"link preserved", "[fuente](https://example.com/x)", "[fuente](https://example.com/x)"},
		{"plain specials escaped", "a-b_c.d", "a\\-b\\_c\\.d"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := markdownToTelegramMarkdownV2(tc.in); got != tc.want {
				t.Fatalf("markdownToTelegramMarkdownV2(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMarkdownToTelegramHTML(t *testing.T) {
	got := markdownToTelegramHTML("### Costo\n**Hasta $109.50**\n- uno\n[link](https://x.test)")
	for _, want := range []string{"Costo", "<b>Hasta $109.50</b>", "• uno", `<a href="https://x.test">link</a>`} {
		if !strings.Contains(got, want) {
			t.Fatalf("HTML conversion missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "###") {
		t.Fatalf("heading markers leaked into HTML: %q", got)
	}
}

func TestSplitForTelegramFitsAfterConversion(t *testing.T) {
	src := strings.Repeat("palabra $109.50 con **negrita** y texto. ", 300)
	for _, mdv2 := range []bool{false, true} {
		chunks := splitForTelegram(src, mdv2, 4096)
		if len(chunks) < 2 {
			t.Fatalf("mdv2=%v: expected multiple chunks, got %d", mdv2, len(chunks))
		}
		if strings.Join(chunks, "") != src {
			t.Fatalf("mdv2=%v: chunks do not reconstruct source", mdv2)
		}
		for i, chunk := range chunks {
			if n := len([]rune(convertForTelegram(chunk, mdv2))); n > 4096 {
				t.Fatalf("mdv2=%v chunk %d converts to %d runes > 4096", mdv2, i, n)
			}
		}
	}
}

func TestSplitForTelegramCountsUTF16(t *testing.T) {
	if telegramTextLen("😀a") != 3 {
		t.Fatalf("telegramTextLen surrogate pair = %d, want 3", telegramTextLen("😀a"))
	}
	src := strings.Repeat("😀 palabra con texto ", 800)
	chunks := splitForTelegram(src, false, 4096)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks for emoji-dense text, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if n := telegramTextLen(convertForTelegram(chunk, false)); n > 4096 {
			t.Fatalf("chunk %d converts to %d UTF-16 units > 4096", i, n)
		}
	}
}

func TestFinalAnswerText(t *testing.T) {
	parts := []map[string]any{
		{"type": "text", "text": "Consulto el precio…"},
		{"type": "dynamic-tool", "toolName": "web_search"},
		{"type": "text", "text": "Sí, sigue en alza."},
	}
	if got := finalAnswerText(parts); got != "Sí, sigue en alza." {
		t.Errorf("finalAnswerText = %q, want %q", got, "Sí, sigue en alza.")
	}
	// Ends on a tool call: no final segment (never fall back to narration).
	parts = parts[:2]
	if got := finalAnswerText(parts); got != "" {
		t.Fatalf("finalAnswerText(tool-ending) = %q, want empty", got)
	}
	// Text only: the whole text is the answer.
	parts = []map[string]any{{"type": "text", "text": "hola"}}
	if got := finalAnswerText(parts); got != "hola" {
		t.Fatalf("finalAnswerText(text-only) = %q", got)
	}
	// Reasoning before the final text does not leak either.
	parts = []map[string]any{
		{"type": "reasoning", "text": "pensando"},
		{"type": "text", "text": "respuesta"},
	}
	if got := finalAnswerText(parts); got != "respuesta" {
		t.Fatalf("finalAnswerText(reasoning) = %q", got)
	}
}
