package store

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tagParts struct {
	language string
	script   string
	region   string
	variant  string
}

func ResolveLanguage(index *Index, requested string) (string, bool) {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(requested), "_", "-"))
	wanted := splitTag(normalized)
	preferredRegion := wanted.region
	switch wanted.script {
	case "hans":
		if preferredRegion == "" {
			preferredRegion = "cn"
		}
	case "hant":
		if preferredRegion == "" {
			preferredRegion = "tw"
		}
	}
	keys := make([]string, 0, len(index.Languages))
	for tag := range index.Languages {
		keys = append(keys, tag)
	}
	sort.Strings(keys)

	exact := ""
	best := ""
	var bestScore languageScore
	for _, candidate := range keys {
		lower := strings.ToLower(candidate)
		if lower == normalized {
			exact = candidate
		}
		parts := splitTag(lower)
		if parts.language != wanted.language || parts.variant != wanted.variant {
			continue
		}
		if wanted.script != "" && parts.script != "" && wanted.script != parts.script &&
			!((wanted.script == "hans" || wanted.script == "hant") && parts.script == "hani") {
			continue
		}
		score := languageScore{
			region: preferredRegion != "" && parts.region == preferredRegion,
			script: wanted.script != "" && parts.script == wanted.script,
			parts:  len(strings.Split(candidate, "-")),
			tag:    candidate,
		}
		if best == "" || score.atLeast(bestScore) {
			best, bestScore = candidate, score
		}
	}
	if exact != "" {
		return exact, true
	}
	return best, best != ""
}

type languageScore struct {
	region bool
	script bool
	parts  int
	tag    string
}

func (s languageScore) atLeast(other languageScore) bool {
	if s.region != other.region {
		return s.region
	}
	if s.script != other.script {
		return s.script
	}
	if s.parts != other.parts {
		return s.parts < other.parts
	}
	return s.tag >= other.tag
}

func splitTag(tag string) tagParts {
	normalized := strings.ToLower(strings.ReplaceAll(tag, "_", "-"))
	subtags := strings.Split(normalized, "-")
	private := len(subtags)
	for index, subtag := range subtags {
		if subtag == "x" {
			private = index
			break
		}
	}
	core := subtags[:private]
	result := tagParts{variant: strings.Join(subtags[private:], "-")}
	if len(core) == 0 {
		return result
	}
	result.language = core[0]
	for _, subtag := range core[1:] {
		count := utf8.RuneCountInString(subtag)
		if result.script == "" && count == 4 && allLetters(subtag) {
			result.script = subtag
		}
		if result.region == "" && ((count == 2 && allLetters(subtag)) ||
			(count == 3 && allDigits(subtag))) {
			result.region = subtag
		}
	}
	return result
}

func allLetters(text string) bool {
	for _, value := range text {
		if !unicode.IsLetter(value) {
			return false
		}
	}
	return true
}

func allDigits(text string) bool {
	for _, value := range text {
		if value < '0' || value > '9' {
			return false
		}
	}
	return true
}
