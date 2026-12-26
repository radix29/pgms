package sqltext

import (
	"slices"
	"strings"
)

// IsCreateIndex reports whether text is a CREATE INDEX or CREATE UNIQUE
// INDEX.
func IsCreateIndex(text string) bool {
	_, _, ok := createIndexHead([]rune(text))
	return ok
}

// SetConcurrently is text, a CREATE INDEX, with the word CONCURRENTLY after
// its INDEX when on, and without it otherwise. Any other text comes back as
// it is.
func SetConcurrently(text string, on bool) string {
	buf := []rune(text)
	index, next, ok := createIndexHead(buf)
	if !ok {
		return text
	}
	has := next.Kind == KindWord && WordIs(buf[next.Start:next.End], "CONCURRENTLY")
	switch {
	case has == on:
		return text
	case on:
		return string(buf[:index.End]) + " CONCURRENTLY" + string(buf[index.End:])
	}
	return string(buf[:index.End]) + string(buf[next.End:])
}

// IndexTarget is what text, a CREATE INDEX, indexes: all after its ON
// ("orders USING hash (a) WHERE b"); text itself when it has none.
func IndexTarget(text string) string {
	buf := []rune(text)
	for t := range codeTokens(buf) {
		if t.Kind == KindWord && WordIs(buf[t.Start:t.End], "ON") {
			return strings.TrimSpace(string(buf[t.End:]))
		}
	}
	return text
}

// createIndexHead is the INDEX of buf, a CREATE INDEX, and the token after
// it.
func createIndexHead(buf []rune) (index, next Token, ok bool) {
	toks := slices.Collect(codeTokens(buf))
	verb, typ, n := ObjectType(func(i int) string {
		if i < len(toks) && toks[i].Kind == KindWord {
			return UpperASCII(string(buf[toks[i].Start:toks[i].End]))
		}
		return ""
	})
	if verb != "CREATE" || typ != "INDEX" {
		return Token{}, Token{}, false
	}
	if n < len(toks) {
		next = toks[n]
	}
	return toks[n-1], next, true
}
