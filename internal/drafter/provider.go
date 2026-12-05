package drafter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"coldreach/internal/matcher"
	"coldreach/internal/profile"
)

var ollamaHTTPClient = &http.Client{Timeout: 15 * time.Second}

const ollamaDraftSystemPrompt = `Write a concise, peer-level cold email from an engineering candidate to an Indian startup founder. Use ONLY facts present in the provided user_facts, founder_facts, and matched_hooks JSON. Max 110 words. Open directly with ONE concrete technical/product hook about their startup (no 'I hope this finds you well' or 'My name is...'). Connect 1-2 concrete things the candidate built directly to their stack. End with a single low-friction ask (10-15 min chat or sharing a repo). Banned words: passionate, innovative, synergy, delve, thrilled, excited to apply, cutting-edge, game-changing, rockstar, leverage. Support tones: direct_technical, warm_peer, short_3liner. Return raw JSON only: {"subject":string,"body":string}.`

// Tone constants supported by both LLM and fallback drafters.
const (
	ToneDirectTechnical = "direct_technical"
	ToneWarmPeer        = "warm_peer"
	ToneShort3Liner     = "short_3liner"
)

// DraftRequest carries grounded candidate, founder, and match facts.
type DraftRequest struct {
	Profile     profile.Profile
	Founder     matcher.Founder
	Startup     matcher.Startup
	MatchResult matcher.MatchResult
	Tone        string
	Variant     int
}

// DraftOutput holds the generated email and metadata.
type DraftOutput struct {
	Subject        string   `json:"subject"`
	Body           string   `json:"body"`
	GenerationMode string   `json:"generation_mode"`
	SharedFacts    []string `json:"shared_facts"`
}

// LLMProvider abstracts local LLM drafting and deterministic zero-key synthesis.
type LLMProvider interface {
	Mode() string
	Generate(ctx context.Context, req DraftRequest) (DraftOutput, error)
}

// OllamaProvider calls a local Ollama instance with a strict 15-second timeout.
type OllamaProvider struct {
	URL   string
	Model string
}

// Mode returns "ollama".
func (p OllamaProvider) Mode() string { return "ollama" }

// Generate requests a grounded cold email from local Ollama.
func (p OllamaProvider) Generate(ctx context.Context, req DraftRequest) (DraftOutput, error) {
	if strings.TrimSpace(p.URL) == "" {
		return DraftOutput{}, fmt.Errorf("ollama url is empty")
	}
	tone := NormalizeTone(req.Tone)
	sharedFacts := CollectSharedFacts(req)
	matchedHooks := selectMatchedHooks(req.Founder.Hooks)

	userPayload := map[string]any{
		"tone": tone,
		"user_facts": map[string]any{
			"name":         req.Profile.Name,
			"education":    req.Profile.Education,
			"companies":    req.Profile.Companies,
			"skills":       req.Profile.Skills,
			"projects":     req.Profile.Projects,
			"target_roles": req.Profile.TargetRoles,
		},
		"founder_facts": map[string]any{
			"name":    req.Founder.Name,
			"role":    req.Founder.Role,
			"startup": req.Startup.Name,
			"sector":  req.Startup.Sector,
			"stack":   req.Startup.Stack,
		},
		"matched_hooks": matchedHooks,
	}
	userJSON, err := json.Marshal(userPayload)
	if err != nil {
		return DraftOutput{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	bodyMap := map[string]any{
		"model":  p.Model,
		"stream": false,
		"format": "json",
		"messages": []map[string]string{
			{"role": "system", "content": ollamaDraftSystemPrompt},
			{"role": "user", "content": string(userJSON)},
		},
	}
	rawReq, err := json.Marshal(bodyMap)
	if err != nil {
		return DraftOutput{}, err
	}

	endpoint := strings.TrimRight(p.URL, "/") + "/api/chat"
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return DraftOutput{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := ollamaHTTPClient.Do(httpReq)
	if err != nil {
		return DraftOutput{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DraftOutput{}, fmt.Errorf("ollama returned status %d", resp.StatusCode)
	}

	var chatResp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&chatResp); err != nil {
		return DraftOutput{}, err
	}

	content := stripJSONFences(chatResp.Message.Content)
	var parsed struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return DraftOutput{}, err
	}
	if strings.TrimSpace(parsed.Subject) == "" || strings.TrimSpace(parsed.Body) == "" {
		return DraftOutput{}, fmt.Errorf("ollama returned empty subject or body")
	}

	return DraftOutput{
		Subject:        strings.TrimSpace(parsed.Subject),
		Body:           strings.TrimSpace(parsed.Body),
		GenerationMode: p.Mode(),
		SharedFacts:    sharedFacts,
	}, nil
}

// GroundedFallbackProvider deterministically composes concise, zero-buzzword cold emails
// strictly grounded in candidate projects, matched stack, and founder hooks.
type GroundedFallbackProvider struct{}

// Mode returns "fallback".
func (p GroundedFallbackProvider) Mode() string { return "fallback" }

// Generate synthesizes a grounded draft without external API calls.
func (p GroundedFallbackProvider) Generate(_ context.Context, req DraftRequest) (DraftOutput, error) {
	tone := NormalizeTone(req.Tone)
	sharedFacts := CollectSharedFacts(req)

	firstName := firstWord(req.Founder.Name)
	if firstName == "" {
		firstName = "there"
	}

	variant := req.Variant
	if variant < 0 {
		variant = 0
	}

	hook := shortenWords(trimPeriod(pickHook(req.Founder, req.Startup, variant)), 24)
	rankedProjs := rankProjectsForStartup(req.Profile.Projects, req.Startup, req.Founder)
	topProj := pickProjectVariant(rankedProjs, variant)
	matchedStack := extractMatchedStack(req.Profile, req.Startup)
	candStackPhrase := joinMax(matchedStack, 3)
	if candStackPhrase == "" {
		// Never claim experience in startup stack tags the candidate does not possess.
		candStackPhrase = joinMax(req.Profile.Skills, 3)
	}
	subjectStack := joinMax(matchedStack, 3)
	if subjectStack == "" && len(req.Startup.Stack) > 0 {
		subjectStack = joinMax(req.Startup.Stack, 2)
	}

	rolePhrase := "engineering intern"
	if len(req.Profile.TargetRoles) > 0 {
		rolePhrase = shortenWords(req.Profile.TargetRoles[0], 5)
	}

	projClause := buildProjectClause(topProj, candStackPhrase)
	eduClause := ""
	if len(req.Profile.Education) > 0 {
		eduClause = strings.TrimRight(shortenWords(trimPeriod(req.Profile.Education[0]), 10), ".,;:- ")
	}

	var subject, body string
	switch tone {
	case ToneWarmPeer:
		switch variant % 2 {
		case 1:
			subject = fmt.Sprintf("Quick note on %s + %s", req.Startup.Name, topProjectLabel(topProj, subjectStack))
			intro := fmt.Sprintf("Hi %s,\n\nReally liked how %s %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			mid := projClause
			if eduClause != "" {
				mid = fmt.Sprintf("%s (studying at %s).", trimPeriod(projClause), eduClause)
			}
			ask := fmt.Sprintf("Happy to share the repo or hop on a brief 10-min call if you're hiring a %s.\n\nBest,\n%s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", intro, mid, ask)
		default:
			subject = fmt.Sprintf("%s + %s (%s)", topProjectLabel(topProj, subjectStack), req.Startup.Name, req.Profile.Name)
			intro := fmt.Sprintf("Hi %s,\n\nI've been following %s closely—specifically how you %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			mid := projClause
			if eduClause != "" {
				mid = fmt.Sprintf("I'm currently at %s, and %s", eduClause, lowercaseFirst(projClause))
			}
			ask := fmt.Sprintf("Would love to share the repo or grab a quick 10-minute chat if you're looking for a %s.\n\nBest,\n%s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", intro, mid, ask)
		}

	case ToneShort3Liner:
		switch variant % 2 {
		case 1:
			subject = fmt.Sprintf("%s — %s (%s)", req.Startup.Name, topProjectLabel(topProj, subjectStack), req.Profile.Name)
			line1 := fmt.Sprintf("Hi %s, saw %s %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			line2 := projClause
			line3 := fmt.Sprintf("Could I share the repo or grab 10 mins for a %s role?\n\n— %s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", line1, line2, line3)
		default:
			subject = fmt.Sprintf("%s: %s", req.Startup.Name, topProjectLabel(topProj, subjectStack))
			line1 := fmt.Sprintf("Hi %s — noticed %s %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			line2 := projClause
			line3 := fmt.Sprintf("Open to a 10-min chat or sharing my repo for a %s role?\n\n— %s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", line1, line2, line3)
		}

	default: // ToneDirectTechnical
		switch variant % 3 {
		case 1:
			subject = fmt.Sprintf("%s x %s (%s)", topProjectLabel(topProj, "Engineering"), req.Startup.Name, subjectStack)
			if subjectStack == "" {
				subject = fmt.Sprintf("%s x %s", topProjectLabel(topProj, "Engineering"), req.Startup.Name)
			}
			line1 := fmt.Sprintf("Hi %s,\n\nNoticed %s %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			line2 := projClause
			if eduClause != "" {
				line2 = fmt.Sprintf("%s Studying at %s.", projClause, trimPeriod(eduClause))
			}
			line3 := fmt.Sprintf("Would you be open to a 10-min chat or checking out my repo for a %s role?\n\n— %s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", line1, line2, line3)
		case 2:
			subject = fmt.Sprintf("%s: %s (%s)", req.Startup.Name, rolePhrase, topProjectLabel(topProj, subjectStack))
			line1 := fmt.Sprintf("Hi %s,\n\nFollowing %s's work—especially how %s %s.", firstName, req.Startup.Name, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			line2 := projClause
			if eduClause != "" {
				line2 = fmt.Sprintf("From %s — %s", trimPeriod(eduClause), lowercaseFirst(projClause))
			}
			line3 := fmt.Sprintf("Can I send over a quick repo link or grab 10-15 mins this week?\n\n— %s", req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", line1, line2, line3)
		default:
			subject = fmt.Sprintf("%s / %s — %s", req.Startup.Name, subjectStack, topProjectLabel(topProj, "Engineering"))
			if subjectStack == "" {
				subject = fmt.Sprintf("%s — %s", req.Startup.Name, topProjectLabel(topProj, "Engineering"))
			}
			line1 := fmt.Sprintf("Hi %s,\n\nSaw how %s %s.", firstName, req.Startup.Name, lowercaseFirst(trimPeriod(hook)))
			line2 := projClause
			if eduClause != "" {
				line2 = fmt.Sprintf("%s Currently at %s.", projClause, trimPeriod(eduClause))
			}
			line3 := fmt.Sprintf("Happy to send over the repo or do a quick 10-15 min technical chat if you have room for a %s.\n\n— %s", rolePhrase, req.Profile.Name)
			body = fmt.Sprintf("%s\n\n%s\n\n%s", line1, line2, line3)
		}
	}

	return DraftOutput{
		Subject:        strings.TrimSpace(subject),
		Body:           strings.TrimSpace(body),
		GenerationMode: p.Mode(),
		SharedFacts:    sharedFacts,
	}, nil
}

// GenerateWithAutoFallback tries Ollama when configured and reachable, otherwise uses GroundedFallbackProvider.
func GenerateWithAutoFallback(ctx context.Context, req DraftRequest, ollamaURL, ollamaModel string, ollamaReady bool) DraftOutput {
	if ollamaReady && strings.TrimSpace(ollamaURL) != "" {
		provider := OllamaProvider{URL: ollamaURL, Model: ollamaModel}
		if out, err := provider.Generate(ctx, req); err == nil {
			return out
		}
	}
	fallback := GroundedFallbackProvider{}
	out, _ := fallback.Generate(ctx, req)
	return out
}

// CollectSharedFacts builds human-readable grounding chips for UI display and linter checks.
func CollectSharedFacts(req DraftRequest) []string {
	facts := make([]string, 0)
	if hook := pickHook(req.Founder, req.Startup, req.Variant); hook != "" {
		facts = append(facts, "Hook: "+hook)
	}
	matched := extractMatchedStack(req.Profile, req.Startup)
	if len(matched) > 0 {
		facts = append(facts, "Matched stack: "+strings.Join(matched, ", "))
	}
	rankedProjs := rankProjectsForStartup(req.Profile.Projects, req.Startup, req.Founder)
	if top := pickProjectVariant(rankedProjs, req.Variant); top.Name != "" {
		facts = append(facts, fmt.Sprintf("Project: %s — %s", top.Name, trimPeriod(top.Summary)))
	}
	for _, r := range req.MatchResult.Reasons {
		if r.Label != "" {
			facts = append(facts, "Signal: "+r.Label)
		}
	}
	return dedupeStrings(facts)
}

// ExpectedGroundingTerms extracts concrete stack/hook tokens that should appear in the draft body.
func ExpectedGroundingTerms(req DraftRequest) []string {
	terms := make([]string, 0)
	for _, s := range extractMatchedStack(req.Profile, req.Startup) {
		terms = append(terms, s)
	}
	for _, s := range req.Startup.Stack {
		terms = append(terms, s)
	}
	if req.Startup.Name != "" {
		terms = append(terms, req.Startup.Name)
	}
	for _, p := range req.Profile.Projects {
		if p.Name != "" {
			terms = append(terms, p.Name)
		}
	}
	return dedupeStrings(terms)
}

// NormalizeTone coerces unknown tone inputs to direct_technical.
func NormalizeTone(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case ToneWarmPeer:
		return ToneWarmPeer
	case ToneShort3Liner:
		return ToneShort3Liner
	default:
		return ToneDirectTechnical
	}
}

func selectMatchedHooks(hooks []string) []string {
	if len(hooks) <= 2 {
		return hooks
	}
	return hooks[:2]
}

func pickHook(f matcher.Founder, st matcher.Startup, variant int) string {
	var valid []string
	for _, h := range f.Hooks {
		if strings.TrimSpace(h) != "" {
			valid = append(valid, h)
		}
	}
	if len(valid) > 0 {
		idx := 0
		if variant > 0 {
			idx = variant % len(valid)
		}
		return valid[idx]
	}
	if strings.TrimSpace(st.Summary) != "" {
		return st.Summary
	}
	return "is shipping core infrastructure in " + st.Sector
}

type scoredProject struct {
	project profile.Project
	score   int
	index   int
}

func rankProjectsForStartup(projects []profile.Project, st matcher.Startup, f matcher.Founder) []scoredProject {
	if len(projects) == 0 {
		return nil
	}

	stackNorm := make(map[string]bool, len(st.Stack))
	for _, s := range st.Stack {
		if norm := normalizeStackTag(s); norm != "" {
			stackNorm[norm] = true
		}
	}

	contextWords := extractDomainWords(st.Name + " " + st.Sector + " " + st.Summary + " " + strings.Join(f.Hooks, " "))

	ranked := make([]scoredProject, 0, len(projects))
	for i, p := range projects {
		score := 0
		matchedTags := make(map[string]bool)

		for _, t := range p.Tech {
			norm := normalizeStackTag(t)
			if stackNorm[norm] && !matchedTags[norm] {
				matchedTags[norm] = true
				score += 12
			}
		}

		// Also inspect project title + summary so manually-added projects (Tech: []) still match stack!
		projTextLower := " " + strings.ToLower(p.Name+" "+p.Summary) + " "
		for _, s := range st.Stack {
			norm := normalizeStackTag(s)
			if norm == "" || matchedTags[norm] {
				continue
			}
			if containsTokenOrPhrase(projTextLower, norm) || containsTokenOrPhrase(projTextLower, strings.ToLower(s)) {
				matchedTags[norm] = true
				score += 10
			}
		}

		projWords := extractDomainWords(p.Name + " " + p.Summary)
		for w := range projWords {
			if contextWords[w] {
				score += 3
			}
		}

		ranked = append(ranked, scoredProject{project: p, score: score, index: i})
	}

	// Sort descending by score; preserve original order on ties.
	for i := 1; i < len(ranked); i++ {
		j := i
		for j > 0 && ranked[j].score > ranked[j-1].score {
			ranked[j], ranked[j-1] = ranked[j-1], ranked[j]
			j--
		}
	}
	return ranked
}

func pickProjectVariant(ranked []scoredProject, variant int) profile.Project {
	if len(ranked) == 0 {
		return profile.Project{}
	}
	if variant <= 0 || len(ranked) == 1 {
		return ranked[0].project
	}
	// Collect projects with positive relevance (or top 2 if candidate has multiple).
	pool := 1
	if len(ranked) > 1 && (ranked[1].score > 0 || ranked[0].score == 0) {
		pool = 2
	}
	if len(ranked) > 2 && ranked[2].score > 0 {
		pool = 3
	}
	return ranked[variant%pool].project
}

func extractDomainWords(text string) map[string]bool {
	stop := map[string]bool{
		"built": true, "using": true, "with": true, "from": true, "into": true,
		"that": true, "this": true, "system": true, "systems": true, "platform": true,
		"tool": true, "tools": true, "application": true, "project": true, "data": true,
	}
	out := make(map[string]bool)
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '+' && r != '#'
	})
	for _, f := range fields {
		if len(f) >= 4 && !stop[f] {
			out[f] = true
		}
	}
	return out
}

func containsTokenOrPhrase(paddedLower, term string) bool {
	if term == "" {
		return false
	}
	if len(term) > 2 {
		return strings.Contains(paddedLower, term)
	}
	return strings.Contains(paddedLower, " "+term+" ") ||
		strings.Contains(paddedLower, " "+term+",") ||
		strings.Contains(paddedLower, " "+term+".") ||
		strings.Contains(paddedLower, "/"+term) ||
		strings.Contains(paddedLower, term+"/")
}

func normalizeStackTag(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	switch low {
	case "golang":
		return "go"
	case "cpp":
		return "c++"
	case "postgres", "pgvector":
		return "postgresql"
	case "k8s":
		return "kubernetes"
	case "otel":
		return "opentelemetry"
	case "ts":
		return "typescript"
	case "js":
		return "javascript"
	case "nodejs", "node":
		return "node.js"
	case "reactjs", "react.js":
		return "react"
	case "vuejs", "vue.js":
		return "vue"
	case "nextjs":
		return "next.js"
	case "svelte":
		return "sveltekit"
	case "sqlite wal":
		return "sqlite"
	case "linux kernel":
		return "linux"
	default:
		return low
	}
}

func extractMatchedStack(prof profile.Profile, st matcher.Startup) []string {
	candSet := make(map[string]bool)
	for _, s := range prof.Skills {
		if norm := normalizeStackTag(s); norm != "" {
			candSet[norm] = true
		}
	}
	for _, p := range prof.Projects {
		for _, t := range p.Tech {
			if norm := normalizeStackTag(t); norm != "" {
				candSet[norm] = true
			}
		}
	}
	out := make([]string, 0)
	for _, tag := range st.Stack {
		if candSet[normalizeStackTag(tag)] {
			out = append(out, tag)
		}
	}
	return out
}

func buildProjectClause(proj profile.Project, stackPhrase string) string {
	if proj.Name != "" && proj.Summary != "" {
		summary := strings.TrimRight(shortenWords(trimPeriod(proj.Summary), 22), ".,;:- ")
		if stackPhrase != "" {
			return fmt.Sprintf("I recently built %s (%s), working directly with %s.", proj.Name, lowercaseFirst(summary), stackPhrase)
		}
		return fmt.Sprintf("I recently built %s (%s).", proj.Name, lowercaseFirst(summary))
	}
	if proj.Name != "" {
		if stackPhrase != "" {
			return fmt.Sprintf("I recently built %s using %s.", proj.Name, stackPhrase)
		}
		return fmt.Sprintf("I recently built %s.", proj.Name)
	}
	if stackPhrase != "" {
		return fmt.Sprintf("I have hands-on experience shipping projects in %s.", stackPhrase)
	}
	return "I have hands-on experience building production systems and developer tooling."
}

func topProjectLabel(proj profile.Project, fallback string) string {
	if proj.Name != "" {
		return proj.Name
	}
	return fallback
}

func joinMax(items []string, limit int) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return strings.Join(items, ", ")
}

func firstWord(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func trimPeriod(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), ". ")
}

func lowercaseFirst(s string) string {
	if s == "" {
		return ""
	}
	// Preserve acronyms like SQLite, API, Go, LLM, OCI, Rust.
	fields := strings.Fields(s)
	if len(fields) > 0 && len(fields[0]) > 1 && strings.ToUpper(fields[0]) == fields[0] {
		return s
	}
	if strings.HasPrefix(s, "Built ") || strings.HasPrefix(s, "Created ") || strings.HasPrefix(s, "Led ") ||
		strings.HasPrefix(s, "Left ") || strings.HasPrefix(s, "Co-created ") || strings.HasPrefix(s, "Co-founded ") ||
		strings.HasPrefix(s, "Engineered ") || strings.HasPrefix(s, "Open-sourced ") || strings.HasPrefix(s, "Scaled ") ||
		strings.HasPrefix(s, "Ships ") || strings.HasPrefix(s, "Combines ") || strings.HasPrefix(s, "Automates ") ||
		strings.HasPrefix(s, "Architected ") || strings.HasPrefix(s, "Focuses ") || strings.HasPrefix(s, "Maintains ") ||
		strings.HasPrefix(s, "Deployed ") || strings.HasPrefix(s, "Runs ") || strings.HasPrefix(s, "Develops ") ||
		strings.HasPrefix(s, "Evolved ") || strings.HasPrefix(s, "Replaced ") || strings.HasPrefix(s, "Incubated ") ||
		strings.HasPrefix(s, "Delivers ") || strings.HasPrefix(s, "Connects ") || strings.HasPrefix(s, "Processes ") ||
		strings.HasPrefix(s, "Optimizes ") || strings.HasPrefix(s, "Turns ") || strings.HasPrefix(s, "Bridges ") ||
		strings.HasPrefix(s, "Aggregates ") || strings.HasPrefix(s, "Minimal ") || strings.HasPrefix(s, "Developer ") ||
		strings.HasPrefix(s, "Visual ") || strings.HasPrefix(s, "Low-overhead ") {
		r, size := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError {
			return string(unicode.ToLower(r)) + s[size:]
		}
	}
	return s
}

func shortenWords(s string, maxWords int) string {
	words := strings.Fields(s)
	if len(words) <= maxWords {
		return s
	}
	return strings.Join(words[:maxWords], " ")
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func stripJSONFences(s string) string {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	return strings.TrimSpace(t)
}
