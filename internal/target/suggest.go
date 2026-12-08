package target

import (
	"fmt"
	"sort"
	"strings"
)

// Suggest returns every valid candidate that closely matches query, ranked best-first.
// Candidates are filtered by match relevance with no arbitrary count cap.
func Suggest(query string, candidates []Target) []Target {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	qBase := stripPaneSuffix(q)

	type scored struct {
		target Target
		score  int
	}
	var matches []scored
	for _, c := range candidates {
		if !c.Valid {
			continue
		}
		best := 0
		for _, key := range candidateKeys(c) {
			if s := matchScore(q, qBase, key); s > best {
				best = s
			}
		}
		if best > 0 {
			matches = append(matches, scored{target: c, score: best})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].target.Address < matches[j].target.Address
	})

	out := make([]Target, len(matches))
	for i, m := range matches {
		out[i] = m.target
	}
	return out
}

// FormatSuggestion renders one candidate line for a "Did you mean:" message.
func FormatSuggestion(t Target) string {
	state := t.Pane
	if t.Kind == KindSession || state == "-" {
		state = t.Session
	}
	if t.Kind == KindSession && t.Name != "" {
		return fmt.Sprintf("%s  (%s, %s)  %q", t.Address, t.TUI, state, t.Name)
	}
	return fmt.Sprintf("%s  (%s, %s)", t.Address, t.TUI, state)
}

func candidateKeys(t Target) []string {
	var keys []string
	addr := strings.ToLower(t.Address)
	keys = append(keys, addr)
	if base := stripPaneSuffix(addr); base != addr {
		keys = append(keys, base)
	}
	if t.Name != "" {
		keys = append(keys, strings.ToLower(t.Name))
	}
	return keys
}

func stripPaneSuffix(s string) string {
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		return s[:idx]
	}
	return s
}

func matchScore(q, qBase, key string) int {
	if key == "" {
		return 0
	}
	if q == key || qBase == key {
		return 1000
	}

	best := 0

	// Substring match against the query or its session prefix.
	for _, needle := range uniqueNonEmpty(q, qBase) {
		if len(needle) >= 3 && strings.Contains(key, needle) {
			score := 800 - abs(len(key)-len(needle))
			if score < 650 {
				score = 650
			}
			if score > best {
				best = score
			}
		}
		if len(key) >= 3 && strings.Contains(needle, key) {
			score := 760 - abs(len(needle)-len(key))
			if score < 620 {
				score = 620
			}
			if score > best {
				best = score
			}
		}
	}

	// Token overlap catches reordered, truncated, or slightly misspelled multi-word names
	// (such as "custom-roles-navigation" vs "mc-custom-role-navigation").
	for _, needle := range uniqueNonEmpty(q, qBase) {
		if s := tokenOverlapScore(needle, key); s > best {
			best = s
		}
	}

	// Edit distance catches single-token typos (such as "orchestraiton" -> "orchestration").
	for _, needle := range uniqueNonEmpty(q, qBase) {
		dist := levenshtein(needle, key)
		maxDist := maxEditDistance(needle, key)
		if dist <= maxDist {
			score := 400 - dist*40
			if score < 100 {
				score = 100
			}
			if score > best {
				best = score
			}
		}
	}

	return best
}

func tokenOverlapScore(query, key string) int {
	qTokens := splitTokens(query)
	kTokens := splitTokens(key)
	if len(qTokens) == 0 || len(kTokens) == 0 {
		return 0
	}

	var matched float64
	hits := 0
	for _, qt := range qTokens {
		bestTok := 0.0
		for _, kt := range kTokens {
			if qt == kt {
				bestTok = 1.0
				break
			}
			if len(qt) >= 3 && len(kt) >= 3 {
				if strings.HasPrefix(kt, qt) || strings.HasPrefix(qt, kt) || levenshtein(qt, kt) <= 1 {
					if 0.85 > bestTok {
						bestTok = 0.85
					}
				}
			}
		}
		if bestTok > 0 {
			matched += bestTok
			hits++
		}
	}

	if hits == 0 {
		return 0
	}
	coverage := matched / float64(len(qTokens))
	if coverage < 0.5 {
		return 0
	}
	return 500 + int(250*coverage)
}

func splitTokens(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == ':' || r == '.' || r == ' ' || r == '\t'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) >= 2 {
			out = append(out, p)
		}
	}
	return out
}

func maxEditDistance(a, b string) int {
	shorter := len(a)
	if len(b) < shorter {
		shorter = len(b)
	}
	if shorter <= 2 {
		return 1
	}
	d := shorter / 3
	if d < 2 {
		return 2
	}
	return d
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(
				prev[j]+1,
				min(curr[j-1]+1, prev[j-1]+cost),
			)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

func uniqueNonEmpty(a, b string) []string {
	if a == "" && b == "" {
		return nil
	}
	if b == "" || a == b {
		return []string{a}
	}
	if a == "" {
		return []string{b}
	}
	return []string{a, b}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
