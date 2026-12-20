// Package toolsearch finds an agent's tools by words, with BM25.
package toolsearch

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
)

const (
	k1         = 1.2
	b          = 0.75
	nameWeight = 3
	cacheSize  = 200
)

// Doc is one tool as the search sees it.
//
// Fields:
//
//	Name: Name for the model.
//	Group: Its server or driver.
//	Title: Its own name at the server.
//	Parameters: JSON Schema of its arguments.
type Doc struct {
	Name        string
	Group       string
	Title       string
	Description string
	Parameters  string
}

// Hit is one matching tool.
type Hit struct {
	Name  string
	Score float64
}

// Index is the word counts of a fixed set of tools, safe for concurrent use.
//
// Fields:
//
//	counts: Word counts per tool.
//	lengths: Word total per tool.
//	having: Tools per word.
//	groups: Groups by their stemmed name.
type Index struct {
	docs    []Doc
	counts  []map[string]int
	lengths []int
	average float64
	having  map[string]int
	groups  map[string]string
}

// Build indexes docs.
func Build(docs []Doc) *Index {
	x := &Index{docs: docs, counts: make([]map[string]int, len(docs)), lengths: make([]int, len(docs)),
		having: map[string]int{}, groups: map[string]string{}}
	total := 0
	for i, d := range docs {
		if d.Group != "" {
			x.groups[Stem(strings.ToLower(d.Group))] = d.Group
		}
		counts := map[string]int{}
		add := func(text string, times int) {
			for _, w := range Words(text) {
				counts[w] += times
			}
		}
		add(d.Title, nameWeight)
		add(d.Group, 1)
		add(d.Description, 1)
		add(strings.Join(parameterNames(d.Parameters), " "), 1)
		n := 0
		for w, c := range counts {
			n += c
			x.having[w]++
		}
		x.counts[i], x.lengths[i] = counts, n
		total += n
	}
	if len(docs) > 0 {
		x.average = float64(total) / float64(len(docs))
	}
	return x
}

// Search returns up to limit allowed tools that match query, best first; naming a group keeps to it.
func (x *Index) Search(query string, limit int, allow func(name string) bool) []Hit {
	if x == nil || len(x.docs) == 0 || limit <= 0 {
		return nil
	}
	n := float64(len(x.docs))
	var words []string
	named := map[string]bool{}
	for _, w := range Words(query) {
		if group, ok := x.groups[w]; ok {
			named[group] = true
		}
		if slices.Contains(words, w) {
			continue
		}
		if df := x.having[w]; df > 0 && (len(x.docs) < 10 || float64(df) <= 0.6*n) {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return nil
	}
	var hits []Hit
	for i, d := range x.docs {
		if (allow != nil && !allow(d.Name)) || (len(named) > 0 && !named[d.Group]) {
			continue
		}
		score := 0.0
		for _, w := range words {
			tf := float64(x.counts[i][w])
			if tf == 0 {
				continue
			}
			df := float64(x.having[w])
			idf := math.Log(1 + (n-df+0.5)/(df+0.5))
			score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*float64(x.lengths[i])/x.average))
		}
		if score > 0 {
			hits = append(hits, Hit{Name: d.Name, Score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Topics returns the n most common subject words in a group's tool names.
func (x *Index) Topics(group string, n int) []string {
	stems, written := x.topics(group)
	if len(stems) > n {
		stems = stems[:n]
	}
	out := make([]string, 0, len(stems))
	for _, w := range stems {
		best := ""
		for raw, c := range written[w] {
			if best == "" || c > written[w][best] || (c == written[w][best] && raw < best) {
				best = raw
			}
		}
		out = append(out, best)
	}
	return out
}

// Examples returns up to n of a group's plainest reading tools, each about a different thing.
func (x *Index) Examples(group string, n int) []string {
	if x == nil {
		return nil
	}
	type pick struct {
		name, subject        string
		central, words, rank int
	}
	stems, _ := x.topics(group)
	var picks []pick
	for _, d := range x.docs {
		words := plainWords(d.Title)
		if d.Group != group || len(words) < 2 {
			continue
		}
		rank := slices.Index(readingWords, words[0])
		if rank < 0 {
			continue
		}
		subject := Stem(words[1])
		central := slices.Index(stems, subject)
		if central < 0 {
			central = len(stems)
		}
		picks = append(picks, pick{name: d.Name, subject: subject, central: central, words: len(words), rank: rank})
	}
	sort.Slice(picks, func(i, j int) bool {
		a, b := picks[i], picks[j]
		if a.central != b.central {
			return a.central < b.central
		}
		if a.words != b.words {
			return a.words < b.words
		}
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		return a.name < b.name
	})
	var out []string
	subjects := map[string]bool{}
	for _, p := range picks {
		if len(out) == n {
			break
		}
		if !subjects[p.subject] {
			subjects[p.subject] = true
			out = append(out, p.name)
		}
	}
	return out
}

// topics returns a group's subject stems, most common first, and how each was written.
func (x *Index) topics(group string) ([]string, map[string]map[string]int) {
	if x == nil {
		return nil, nil
	}
	counts := map[string]int{}
	written := map[string]map[string]int{}
	own := Stem(strings.ToLower(group))
	for _, d := range x.docs {
		if d.Group != group {
			continue
		}
		seen := map[string]bool{}
		for _, raw := range plainWords(d.Title) {
			w := Stem(raw)
			if seen[w] || actionWords[w] || w == own || len(w) < 2 {
				continue
			}
			seen[w] = true
			counts[w]++
			if written[w] == nil {
				written[w] = map[string]int{}
			}
			written[w][raw]++
		}
	}
	stems := make([]string, 0, len(counts))
	for w := range counts {
		stems = append(stems, w)
	}
	sort.Slice(stems, func(i, j int) bool {
		if counts[stems[i]] != counts[stems[j]] {
			return counts[stems[i]] > counts[stems[j]]
		}
		return stems[i] < stems[j]
	})
	return stems, written
}

// Words returns the stemmed search words of text.
func Words(text string) []string {
	words := plainWords(text)
	for i, w := range words {
		words[i] = Stem(w)
	}
	return words
}

// plainWords returns the lower-case search words of text, unstemmed.
func plainWords(text string) []string {
	var out []string
	var word []rune
	flush := func() {
		if len(word) == 0 {
			return
		}
		w := strings.ToLower(string(word))
		word = word[:0]
		if !stopWords[w] {
			out = append(out, w)
		}
	}
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1]):
			flush()
			word = append(word, r)
		default:
			word = append(word, r)
		}
	}
	flush()
	return out
}

// Stem reduces a word so its forms match, e.g. deployments and deployed to deploy.
func Stem(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		w = w[:len(w)-3] + "y"
	case len(w) > 4 && (strings.HasSuffix(w, "sses") || strings.HasSuffix(w, "xes") || strings.HasSuffix(w, "ches") || strings.HasSuffix(w, "shes")):
		w = w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us"):
		w = w[:len(w)-1]
	}
	switch {
	case len(w) > 8 && strings.HasSuffix(w, "ment"):
		w = w[:len(w)-4]
	case len(w) > 5 && strings.HasSuffix(w, "ing"):
		w = w[:len(w)-3]
	case len(w) > 4 && strings.HasSuffix(w, "ed"):
		w = w[:len(w)-2]
	}
	if len(w) > 4 && strings.HasSuffix(w, "e") {
		w = w[:len(w)-1]
	}
	return w
}

// parameterNames returns a JSON Schema's top-level property names.
func parameterNames(schema string) []string {
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal([]byte(schema), &s) != nil {
		return nil
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// cache shares indexes by fingerprint, dropping the least recently used.
//
// Fields:
//
//	order: Most recently used first.
type cache struct {
	mu    sync.Mutex
	order *list.List
	byKey map[string]*list.Element
}

// entry is one cached index.
type entry struct {
	key   string
	index *Index
}

var shared = &cache{order: list.New(), byKey: map[string]*list.Element{}}

// For returns the shared index of docs, building it once.
func For(docs []Doc) *Index {
	key := Fingerprint(docs)
	shared.mu.Lock()
	if e, ok := shared.byKey[key]; ok {
		shared.order.MoveToFront(e)
		shared.mu.Unlock()
		return e.Value.(entry).index
	}
	shared.mu.Unlock()
	index := Build(docs)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if e, ok := shared.byKey[key]; ok {
		shared.order.MoveToFront(e)
		return e.Value.(entry).index
	}
	shared.byKey[key] = shared.order.PushFront(entry{key: key, index: index})
	for shared.order.Len() > cacheSize {
		last := shared.order.Back()
		shared.order.Remove(last)
		delete(shared.byKey, last.Value.(entry).key)
	}
	return index
}

// Fingerprint returns a SHA-256 of docs.
func Fingerprint(docs []Doc) string {
	h := sha256.New()
	for _, d := range docs {
		for _, f := range []string{d.Name, d.Group, d.Title, d.Description, d.Parameters} {
			h.Write([]byte(f))
			h.Write([]byte{0})
		}
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

var actionWords = map[string]bool{}

var stopWords = map[string]bool{}

// init fills actionWords and stopWords.
var readingWords = []string{"list", "search", "get"}

func init() {
	for _, w := range strings.Fields(`get list create update delete add remove set read search find fetch
		by id ids all new v1 v2 v3 v4 run start stop change edit upsert check`) {
		actionWords[Stem(w)] = true
	}
	for _, w := range strings.Fields(`a an the and or but of to in on at for from with by as is are was
		were be been being it its this that these those there here what which who whom whose why how
		when where do does did done doing can could would should will shall may might must i me my mine
		we us our you your yours he she they them their please help thanks thank hi hello hey ok okay
		yes no not just also so then than too very some any each every again now`) {
		stopWords[w] = true
	}
}
