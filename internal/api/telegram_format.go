package api

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// Telegram formatting conversion, adapted from PicoClaw's channel
// implementation (MIT License, Copyright (c) 2026 PicoClaw contributors):
// the model emits GitHub-flavored Markdown, Telegram only accepts HTML or
// MarkdownV2 entities, so plain-text segments are escaped and recognized
// formatting spans are converted/preserved. See
// picoclaw/pkg/channels/telegram/parse_markdown_to_md_v2.go and
// parser_markdown_to_html.go upstream.

var (
	tgReHeading     = regexp.MustCompile(`(?m)^#{1,6}\s+([^\n]+)`)
	tgReBlockquote  = regexp.MustCompile(`^>\s*(.*)$`)
	tgReLink        = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	tgReBoldStar    = regexp.MustCompile(`\*\*(.+?)\*\*`)
	tgReBoldUnder   = regexp.MustCompile(`__(.+?)__`)
	tgReItalic      = regexp.MustCompile(`_([^_]+)_`)
	tgReStrike      = regexp.MustCompile(`~~(.+?)~~`)
	tgReListItem    = regexp.MustCompile(`(?m)^[-*]\s+`)
	tgReCodeBlock   = regexp.MustCompile("```[\\w]*\\n?([\\s\\S]*?)```")
	tgReInlineCode  = regexp.MustCompile("`([^`]+)`")
	tgReRawURL      = regexp.MustCompile(`https?://[^\s<]+`)
	tgReOrderedList = regexp.MustCompile(`(?m)^(\d+)\.\s+`)
)

// telegramParseModeFor converts model Markdown into a Telegram-safe
// string for the chosen parse mode.
func telegramParseModeFor(useMarkdownV2 bool) string {
	if useMarkdownV2 {
		return "MarkdownV2"
	}
	return "HTML"
}

func convertForTelegram(text string, useMarkdownV2 bool) string {
	if useMarkdownV2 {
		return markdownToTelegramMarkdownV2(text)
	}
	return markdownToTelegramHTML(text)
}

// telegramTextLen measures text the way Telegram's 4096 limit does:
// UTF-16 code units (astral runes count double), not runes.
func telegramTextLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// splitForTelegram splits source markdown into chunks whose CONVERTED
// form fits maxRunes (Telegram's 4096 limit applies to the sent text).
// Conversion happens per chunk so formatting entities never straddle a
// chunk boundary; an entity cut mid-span degrades to escaped literal
// text in that chunk rather than a parse failure.
func splitForTelegram(text string, useMarkdownV2 bool, maxRunes int) []string {
	if text == "" {
		return nil
	}
	convert := func(s string) string { return convertForTelegram(s, useMarkdownV2) }
	if telegramTextLen(convert(text)) <= maxRunes {
		return []string{text}
	}
	var out []string
	rest := text
	for telegramTextLen(convert(rest)) > maxRunes {
		runes := []rune(rest)
		// Largest prefix whose converted form fits (binary search;
		// converted length is near-monotonic in prefix length).
		lo, hi, best := 1, len(runes), 1
		for lo <= hi {
			mid := (lo + hi) / 2
			if telegramTextLen(convert(string(runes[:mid]))) <= maxRunes {
				best = mid
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		// Shrink until the candidate really fits (entities can make
		// converted length non-monotonic around closing markers).
		for best > 1 && telegramTextLen(convert(string(runes[:best]))) > maxRunes {
			best = best*9/10 + 1
		}
		// Prefer a natural break (newline/space) in the latter half.
		cut := best
		prefix := runes[:best]
		if idx := lastRuneIndexAny(prefix, "\n "); idx >= best/2 && idx > 0 {
			cut = idx + 1
		}
		if cut <= 0 {
			cut = 1
		}
		out = append(out, string(runes[:cut]))
		rest = string(runes[cut:])
		if rest == "" {
			break
		}
	}
	if rest != "" {
		out = append(out, rest)
	}
	return out
}

func lastRuneIndexAny(runes []rune, targets string) int {
	for i := len(runes) - 1; i >= 0; i-- {
		if strings.ContainsRune(targets, runes[i]) {
			return i
		}
	}
	return -1
}

// ---- Markdown -> Telegram HTML ----

func markdownToTelegramHTML(text string) string {
	if text == "" {
		return ""
	}
	codeBlocks := extractTGCodeBlocks(text)
	text = codeBlocks.text
	inlineCodes := extractTGInlineCodes(text)
	text = inlineCodes.text
	links := extractTGLinks(text)
	text = links.text
	rawURLs := extractTGRawURLs(text)
	text = rawURLs.text

	text = tgReHeading.ReplaceAllString(text, "$1")
	text = tgReBlockquote.ReplaceAllString(text, "$1")
	text = tgReOrderedList.ReplaceAllString(text, "$1. ")
	text = escapeTelegramHTML(text)

	text = tgReBoldStar.ReplaceAllString(text, "<b>$1</b>")
	text = tgReBoldUnder.ReplaceAllString(text, "<b>$1</b>")
	text = tgReItalic.ReplaceAllStringFunc(text, func(s string) string {
		match := tgReItalic.FindStringSubmatch(s)
		if len(match) < 2 {
			return s
		}
		return "<i>" + match[1] + "</i>"
	})
	text = tgReStrike.ReplaceAllString(text, "<s>$1</s>")
	text = tgReListItem.ReplaceAllString(text, "• ")

	for i, lnk := range links.links {
		label := escapeTelegramHTML(lnk[0])
		url := html.EscapeString(lnk[1])
		text = strings.ReplaceAll(text, fmt.Sprintf("\x00LK%d\x00", i), fmt.Sprintf(`<a href="%s">%s</a>`, url, label))
	}
	for i, rawURL := range rawURLs.urls {
		escaped := escapeTelegramHTML(rawURL)
		text = strings.ReplaceAll(text, fmt.Sprintf("\x00RU%d\x00", i),
			fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(rawURL), escaped))
	}
	for i, code := range inlineCodes.codes {
		text = strings.ReplaceAll(text, fmt.Sprintf("\x00IC%d\x00", i),
			"<code>"+escapeTelegramHTML(code)+"</code>")
	}
	for i, code := range codeBlocks.codes {
		text = strings.ReplaceAll(text, fmt.Sprintf("\x00CB%d\x00", i),
			"<pre><code>"+escapeTelegramHTML(code)+"</code></pre>")
	}
	return text
}

func escapeTelegramHTML(text string) string {
	text = strings.ReplaceAll(text, "&", "&amp;")
	text = strings.ReplaceAll(text, "<", "&lt;")
	text = strings.ReplaceAll(text, ">", "&gt;")
	return text
}

type tgLinkMatch struct {
	text  string
	links [][2]string
}

func extractTGLinks(text string) tgLinkMatch {
	matches := tgReLink.FindAllStringSubmatch(text, -1)
	extracted := make([][2]string, 0, len(matches))
	for _, match := range matches {
		extracted = append(extracted, [2]string{match[1], match[2]})
	}
	i := 0
	text = tgReLink.ReplaceAllStringFunc(text, func(m string) string {
		placeholder := fmt.Sprintf("\x00LK%d\x00", i)
		i++
		return placeholder
	})
	return tgLinkMatch{text: text, links: extracted}
}

type tgCodeMatch struct {
	text  string
	codes []string
}

func extractTGCodeBlocks(text string) tgCodeMatch {
	matches := tgReCodeBlock.FindAllStringSubmatch(text, -1)
	methods := make([]string, 0, len(matches))
	for _, match := range matches {
		methods = append(methods, match[1])
	}
	i := 0
	text = tgReCodeBlock.ReplaceAllStringFunc(text, func(m string) string {
		placeholder := fmt.Sprintf("\x00CB%d\x00", i)
		i++
		return placeholder
	})
	return tgCodeMatch{text: text, codes: methods}
}

type tgURLMatch struct {
	text string
	urls []string
}

func extractTGRawURLs(text string) tgURLMatch {
	matches := tgReRawURL.FindAllString(text, -1)
	urls := make([]string, 0, len(matches))
	urls = append(urls, matches...)
	i := 0
	text = tgReRawURL.ReplaceAllStringFunc(text, func(string) string {
		placeholder := fmt.Sprintf("\x00RU%d\x00", i)
		i++
		return placeholder
	})
	return tgURLMatch{text: text, urls: urls}
}

func extractTGInlineCodes(text string) tgCodeMatch {
	matches := tgReInlineCode.FindAllStringSubmatch(text, -1)
	codes := make([]string, 0, len(matches))
	for _, match := range matches {
		codes = append(codes, match[1])
	}
	i := 0
	text = tgReInlineCode.ReplaceAllStringFunc(text, func(m string) string {
		placeholder := fmt.Sprintf("\x00IC%d\x00", i)
		i++
		return placeholder
	})
	return tgCodeMatch{text: text, codes: codes}
}

// ---- Markdown -> Telegram MarkdownV2 ----

// tgMDV2SpecialChars are all characters that must be escaped in Telegram
// MarkdownV2 plain text.
var tgMDV2SpecialChars = map[rune]bool{
	'*': true, '_': true, '[': true, ']': true, '(': true, ')': true,
	'~': true, '`': true, '>': true, '<': true, '#': true, '+': true,
	'-': true, '=': true, '|': true, '{': true, '}': true, '.': true,
	'!': true, '\\': true,
}

type tgEntityPattern struct {
	re    *regexp.Regexp
	open  string
	close string
}

var tgAllEntityPatterns = []tgEntityPattern{
	{re: regexp.MustCompile("(?s)```(?:[\\w]*\\n)?[\\s\\S]*?```"), open: "```", close: "```"},
	{re: regexp.MustCompile("`(?:[^`\\\n]|\\\\.)*`"), open: "`", close: "`"},
	{re: regexp.MustCompile(`(?m)\*\*>(?:[^\n]*)`), open: "**>", close: ""},
	{re: regexp.MustCompile(`(?m)^>(?:[^\n]*)`), open: ">", close: ""},
	{re: regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`), open: "!", close: ""},
	{re: regexp.MustCompile(`\[[^\]]*\]\([^)]*\)`), open: "[", close: ""},
	{re: regexp.MustCompile(`\|\|(?:[^|\\\n]|\\.)*\|\|`), open: "||", close: "||"},
	{re: regexp.MustCompile(`__(?:[^_\\\n]|\\.)*__`), open: "__", close: "__"},
	{re: regexp.MustCompile(`\*(?:[^*\\\n]|\\.)*\*`), open: "*", close: "*"},
	{re: regexp.MustCompile(`_(?:[^_\\\n]|\\.)*_`), open: "_", close: "_"},
	{re: regexp.MustCompile(`~(?:[^~\\\n]|\\.)*~`), open: "~", close: "~"},
}

var tgVerbatimEntities = map[string]bool{
	"```": true, "`": true, "**>": true, ">": true, "!": true, "[": true,
}

// markdownToTelegramMarkdownV2 converts Markdown into a string safe for
// Telegram's MarkdownV2 parse mode: headings become bold, **bold**
// becomes *bold*, recognized entities are preserved (inner content
// processed recursively), and all plain-text segments are escaped.
func markdownToTelegramMarkdownV2(text string) string {
	text = tgReHeading.ReplaceAllStringFunc(text, func(match string) string {
		sub := tgReHeading.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		return "*" + escapeMarkdownV2Text(sub[1]) + "*"
	})
	text = tgReBoldStar.ReplaceAllString(text, "*$1*")
	return processMDV2Text(text)
}

func processMDV2Text(text string) string {
	if text == "" {
		return ""
	}
	bestStart, bestEnd := -1, -1
	var bestPat *tgEntityPattern
	for i := range tgAllEntityPatterns {
		p := &tgAllEntityPatterns[i]
		loc := p.re.FindStringIndex(text)
		if loc == nil {
			continue
		}
		if bestStart == -1 || loc[0] < bestStart ||
			(loc[0] == bestStart && (loc[1]-loc[0]) > (bestEnd-bestStart)) {
			bestStart, bestEnd, bestPat = loc[0], loc[1], p
		}
	}
	if bestPat == nil {
		return escapeMarkdownV2Text(text)
	}
	var b strings.Builder
	if bestStart > 0 {
		b.WriteString(escapeMarkdownV2Text(text[:bestStart]))
	}
	matched := text[bestStart:bestEnd]
	if tgVerbatimEntities[bestPat.open] {
		b.WriteString(matched)
	} else {
		inner := matched[len(bestPat.open) : len(matched)-len(bestPat.close)]
		b.WriteString(bestPat.open)
		b.WriteString(processMDV2Text(inner))
		b.WriteString(bestPat.close)
	}
	b.WriteString(processMDV2Text(text[bestEnd:]))
	return b.String()
}

// escapeMarkdownV2Text escapes every MarkdownV2 special character in a
// plain-text segment. Already-escaped sequences pass through verbatim
// to avoid double-escaping.
func escapeMarkdownV2Text(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if ch == '\\' && i+1 < len(runes) {
			b.WriteRune(ch)
			b.WriteRune(runes[i+1])
			i++
			continue
		}
		if tgMDV2SpecialChars[ch] {
			b.WriteByte('\\')
		}
		b.WriteRune(ch)
	}
	return b.String()
}
