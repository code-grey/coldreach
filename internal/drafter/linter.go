package drafter

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxDraftWords = 120

// BannedBuzzwords are anti-slop phrases rejected by the draft quality linter.
var BannedBuzzwords = []string{
	"passionate",
	"innovative",
	"synergy",
	"synergies",
	"delve",
	"delving",
	"delved",
	"thrilled",
	"excited to apply",
	"cutting-edge",
	"game-changing",
	"rockstar",
	"leverage",
	"leveraging",
	"leveraged",
}

// LintResult captures quality diagnostics for a cold email draft.
type LintResult struct {
	WordCount  int      `json:"word_count"`
	OK         bool     `json:"ok"`
	Warnings   []string `json:"warnings"`
	BannedHits []string `json:"banned_hits"`
}

// Lint validates word count (<=120), absence of banned buzzwords,
// and presence of at least one expected stack/hook/project grounding term.
func Lint(subject, body string, expectedTerms []string) LintResult {
	words := strings.Fields(body)
	wordCount := len(words)

	warnings := make([]string, 0)
	bannedHits := make([]string, 0)

	if wordCount == 0 {
		warnings = append(warnings, "Draft body is empty")
	} else if wordCount > MaxDraftWords {
		warnings = append(warnings, fmt.Sprintf("Body is %d words (recommended <= %d words)", wordCount, MaxDraftWords))
	}

	combinedLower := strings.ToLower(subject + "\n" + body)
	for _, phrase := range BannedBuzzwords {
		if strings.Contains(combinedLower, phrase) {
			bannedHits = append(bannedHits, phrase)
		}
	}
	if len(bannedHits) > 0 {
		warnings = append(warnings, "Contains banned buzzwords: "+strings.Join(bannedHits, ", "))
	}

	if len(expectedTerms) > 0 {
		bodyLower := strings.ToLower(body)
		matchedAny := false
		for _, term := range expectedTerms {
			t := strings.ToLower(strings.TrimSpace(term))
			if t == "" {
				continue
			}
			if containsGroundingTerm(bodyLower, t) {
				matchedAny = true
				break
			}
		}
		if !matchedAny {
			warnings = append(warnings, "Body does not reference any matched stack, startup, or project term")
		}
	}

	return LintResult{
		WordCount:  wordCount,
		OK:         len(warnings) == 0 && len(bannedHits) == 0,
		Warnings:   warnings,
		BannedHits: bannedHits,
	}
}

func containsGroundingTerm(bodyLower, term string) bool {
	if len(term) > 2 {
		return strings.Contains(bodyLower, term)
	}
	// Short stack tokens like "c" or "go" must appear as standalone tokens.
	start := 0
	for {
		idx := strings.Index(bodyLower[start:], term)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := true
		if abs > 0 {
			r, _ := utf8.DecodeLastRuneInString(bodyLower[:abs])
			leftOK = !isIdentChar(r)
		}
		rightPos := abs + len(term)
		rightOK := true
		if rightPos < len(bodyLower) {
			r, _ := utf8.DecodeRuneInString(bodyLower[rightPos:])
			rightOK = !isIdentChar(r)
		}
		if leftOK && rightOK {
			return true
		}
		start = abs + len(term)
	}
}

func isIdentChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#'
}
