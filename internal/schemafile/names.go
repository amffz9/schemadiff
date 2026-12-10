package schemafile

import (
	"regexp"
	"strings"
)

// plainName is a name a line can hold as it is.
var plainName = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_$#@]*$`)

// lineWords are the words of index lines, which a column name must not be mistaken for.
var lineWords = map[string]bool{"asc": true, "desc": true, "unique": true, "clustered": true, "include": true, "where": true}

// quoteName writes a name for a line: as it is when it is a plain word, otherwise in brackets,
// with a ] inside doubled, as SQL Server writes names.
func quoteName(n string) string {
	if plainName.MatchString(n) && !lineWords[strings.ToLower(n)] {
		return n
	}
	return "[" + strings.ReplaceAll(n, "]", "]]") + "]"
}

// splitNames splits s at sep, except inside brackets, and reads each part as a name.
func splitNames(s string, sep byte) []string {
	parts := splitOutside(s, sep)
	for i, p := range parts {
		parts[i] = unbracket(p)
	}
	return parts
}

// unbracket reads one name, taking off its brackets if it has them.
func unbracket(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		return strings.ReplaceAll(s[1:len(s)-1], "]]", "]")
	}
	return s
}

// indexOutside finds c in s outside brackets, or -1. Inside brackets, ]] is a ].
func indexOutside(s string, c byte) int {
	bracketed := false
	for i := 0; i < len(s); i++ {
		switch {
		case bracketed && s[i] == ']':
			if i+1 < len(s) && s[i+1] == ']' {
				i++
			} else {
				bracketed = false
			}
		case !bracketed && s[i] == '[':
			bracketed = true
		case !bracketed && s[i] == c:
			return i
		}
	}
	return -1
}

// splitOutside splits s at sep, except inside brackets, keeping each part as written.
func splitOutside(s string, sep byte) []string {
	var parts []string
	for {
		i := indexOutside(s, sep)
		if i < 0 {
			return append(parts, s)
		}
		parts, s = append(parts, s[:i]), s[i+1:]
	}
}
