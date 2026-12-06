package api

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"keryx-server/internal/ai"
)

// Knowledge search: when an agent's knowledge files exceed the prompt
// injection budget, the overflow stays reachable through a search tool
// instead of being silently dropped. Files are chunked and ranked with a
// lexical score (term overlap weighted by rarity) in pure Go — no vector
// store required. This is step one of retrieval; embeddings can replace
// the ranking later without changing the tool surface.

const (
	knowledgeChunkChars = 2000
	knowledgeSearchTopK = 5
)

var knowledgeTokenRe = regexp.MustCompile(`[a-z0-9À-ÿ]+`)

func knowledgeTokens(text string) []string {
	return knowledgeTokenRe.FindAllString(strings.ToLower(text), -1)
}

// chunkKnowledgeFiles splits each file into ~chunk-sized pieces at
// paragraph/line boundaries where possible.
func chunkKnowledgeFiles(files []knowledgeFile) []knowledgeFile {
	var out []knowledgeFile
	for _, f := range files {
		text := f.Text
		for len(text) > 0 {
			if utf8.RuneCountInString(text) <= knowledgeChunkChars {
				out = append(out, knowledgeFile{Filename: f.Filename, MediaType: f.MediaType, Text: text})
				break
			}
			cut := knowledgeChunkChars
			// Prefer a paragraph or line break in the second half.
			if idx := strings.LastIndex(text[:cut], "\n\n"); idx > cut/2 {
				cut = idx
			} else if idx := strings.LastIndexByte(text[:cut], '\n'); idx > cut/2 {
				cut = idx + 1
			}
			out = append(out, knowledgeFile{Filename: f.Filename, MediaType: f.MediaType, Text: strings.TrimSpace(text[:cut])})
			text = strings.TrimSpace(text[cut:])
		}
	}
	return out
}

type scoredChunk struct {
	file  knowledgeFile
	score float64
}

// searchKnowledgeChunks ranks chunks against query terms: each distinct
// query term scores by frequency in the chunk, rare terms (across the
// corpus) weigh more. Returns the best chunks with their source file.
func searchKnowledgeChunks(files []knowledgeFile, query string, topK int) []knowledgeFile {
	chunks := chunkKnowledgeFiles(files)
	terms := map[string]bool{}
	for _, t := range knowledgeTokens(query) {
		if len(t) >= 3 {
			terms[t] = true
		}
	}
	if len(terms) == 0 || len(chunks) == 0 {
		return nil
	}
	// Document frequency per term across chunks.
	df := map[string]int{}
	chunkTerms := make([]map[string]int, len(chunks))
	for i, ch := range chunks {
		counts := map[string]int{}
		for _, t := range knowledgeTokens(ch.Text) {
			if terms[t] {
				counts[t]++
			}
		}
		chunkTerms[i] = counts
		for t := range counts {
			df[t]++
		}
	}
	scored := make([]scoredChunk, 0, len(chunks))
	for i, ch := range chunks {
		var score float64
		for t, n := range chunkTerms[i] {
			rarity := 1.0 + 1.0/(1.0+float64(df[t]))
			score += float64(n) * rarity
		}
		if score > 0 {
			scored = append(scored, scoredChunk{file: ch, score: score})
		}
	}
	sort.SliceStable(scored, func(a, b int) bool { return scored[a].score > scored[b].score })
	if topK <= 0 {
		topK = knowledgeSearchTopK
	}
	out := make([]knowledgeFile, 0, min(topK, len(scored)))
	for _, sc := range scored[:min(topK, len(scored))] {
		out = append(out, sc.file)
	}
	return out
}

const searchKnowledgeToolInputSchema = `{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "Search terms matching the information needed from the agent's knowledge files"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["query"]
}`

func buildSearchKnowledgeToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "search_knowledge",
		Description: "Search the agent's knowledge files for passages relevant to a query. Use it when the answer may be in the reference documents attached to this agent but not in the excerpt already in context.",
		InputSchema: searchKnowledgeToolInputSchema,
	}
}

// execSearchKnowledgeTool searches the run's knowledge corpus.
func execSearchKnowledgeTool(files []knowledgeFile, input json.RawMessage) (string, error) {
	var params struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid search_knowledge params: %w", err)
	}
	if len(files) == 0 {
		return "No knowledge files are attached to this agent.", nil
	}
	hits := searchKnowledgeChunks(files, params.Query, knowledgeSearchTopK)
	if len(hits) == 0 {
		return "No knowledge passages match that query.", nil
	}
	var b strings.Builder
	for _, h := range hits {
		b.WriteString("\n" + formatFileBlock(h.Filename, h.MediaType, h.Text) + "\n")
	}
	return strings.TrimSpace(b.String()), nil
}
