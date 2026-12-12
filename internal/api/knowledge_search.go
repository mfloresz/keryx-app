package api

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strings"
	"sync"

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
// paragraph/line boundaries where possible. All offsets are in runes:
// slicing by bytes at a rune count would corrupt multi-byte text.
func chunkKnowledgeFiles(files []knowledgeFile) []knowledgeFile {
	var out []knowledgeFile
	for _, f := range files {
		runes := []rune(f.Text)
		for len(runes) > 0 {
			if len(runes) <= knowledgeChunkChars {
				out = append(out, knowledgeFile{Filename: f.Filename, MediaType: f.MediaType, Text: string(runes)})
				break
			}
			cut := knowledgeChunkChars
			// Prefer a paragraph or line break in the second half.
			if idx := lastRunePairIndex(runes[:cut], '\n', '\n'); idx > cut/2 {
				cut = idx
			} else if idx := lastRuneIndex(runes[:cut], '\n'); idx > cut/2 {
				cut = idx + 1
			}
			out = append(out, knowledgeFile{Filename: f.Filename, MediaType: f.MediaType, Text: strings.TrimSpace(string(runes[:cut]))})
			runes = []rune(strings.TrimSpace(string(runes[cut:])))
		}
	}
	return out
}

func lastRuneIndex(runes []rune, target rune) int {
	for i := len(runes) - 1; i >= 0; i-- {
		if runes[i] == target {
			return i
		}
	}
	return -1
}

func lastRunePairIndex(runes []rune, first, second rune) int {
	for i := len(runes) - 2; i >= 0; i-- {
		if runes[i] == first && runes[i+1] == second {
			return i
		}
	}
	return -1
}

type scoredChunk struct {
	file  knowledgeFile
	score float64
}

// knowledgeIndex is a chunked+tokenized corpus. Chunking and tokenizing
// on every search re-does the same work per tool call, so indexes are
// cached by corpus hash (small LRU; ponytail: fixed cap of 4 corpora,
// upgrade to a proper LRU if many agents search concurrently).
type knowledgeIndex struct {
	chunks     []knowledgeFile
	chunkTerms []map[string]int // per-chunk term counts (all terms)
	df         map[string]int   // document frequency per term
}

var knowledgeIndexes = struct {
	sync.Mutex
	byHash map[uint64]*knowledgeIndex
	order  []uint64 // insertion order, oldest first
}{byHash: make(map[uint64]*knowledgeIndex)}

const maxKnowledgeIndexes = 4

func knowledgeIndexFor(files []knowledgeFile) *knowledgeIndex {
	h := fnv.New64a()
	for _, f := range files {
		h.Write([]byte(f.Filename))
		h.Write([]byte{0})
		h.Write([]byte(f.Text))
		h.Write([]byte{0})
	}
	key := h.Sum64()
	knowledgeIndexes.Lock()
	if idx, ok := knowledgeIndexes.byHash[key]; ok {
		knowledgeIndexes.Unlock()
		return idx
	}
	knowledgeIndexes.Unlock()

	chunks := chunkKnowledgeFiles(files)
	idx := &knowledgeIndex{chunks: chunks, df: map[string]int{}}
	idx.chunkTerms = make([]map[string]int, len(chunks))
	for i, ch := range chunks {
		counts := map[string]int{}
		for _, t := range knowledgeTokens(ch.Text) {
			counts[t]++
		}
		idx.chunkTerms[i] = counts
		for t := range counts {
			idx.df[t]++
		}
	}

	knowledgeIndexes.Lock()
	defer knowledgeIndexes.Unlock()
	if existing, ok := knowledgeIndexes.byHash[key]; ok {
		return existing
	}
	knowledgeIndexes.byHash[key] = idx
	knowledgeIndexes.order = append(knowledgeIndexes.order, key)
	for len(knowledgeIndexes.order) > maxKnowledgeIndexes {
		oldest := knowledgeIndexes.order[0]
		knowledgeIndexes.order = knowledgeIndexes.order[1:]
		delete(knowledgeIndexes.byHash, oldest)
	}
	return idx
}

// searchKnowledgeChunks ranks chunks against query terms: each distinct
// query term scores by frequency in the chunk, rare terms (across the
// corpus) weigh more. Returns the best chunks with their source file.
func searchKnowledgeChunks(files []knowledgeFile, query string, topK int) []knowledgeFile {
	terms := map[string]bool{}
	for _, t := range knowledgeTokens(query) {
		if len(t) >= 3 {
			terms[t] = true
		}
	}
	if len(terms) == 0 || len(files) == 0 {
		return nil
	}
	idx := knowledgeIndexFor(files)
	chunks := idx.chunks
	if len(chunks) == 0 {
		return nil
	}
	scored := make([]scoredChunk, 0, len(chunks))
	for i, ch := range chunks {
		var score float64
		for t, n := range idx.chunkTerms[i] {
			if !terms[t] {
				continue
			}
			rarity := 1.0 + 1.0/(1.0+float64(idx.df[t]))
			score += float64(n) * rarity
		}
		if score > 0 {
			scored = append(scored, scoredChunk{file: ch, score: score})
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredChunk) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		default:
			return 0
		}
	})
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
