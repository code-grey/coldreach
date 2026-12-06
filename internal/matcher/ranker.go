package matcher

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"coldreach/internal/profile"
)

// Startup mirrors a row from the startups table.
type Startup struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Domain     string   `json:"domain"`
	WebsiteURL string   `json:"website_url"`
	Stage      string   `json:"stage"`
	City       string   `json:"city"`
	Sector     string   `json:"sector"`
	Stack      []string `json:"stack"`
	Summary    string   `json:"summary"`
	SourceURL  string   `json:"source_url"`
}

// Founder mirrors a row from the founders table.
type Founder struct {
	ID              string   `json:"id"`
	StartupID       string   `json:"startup_id"`
	Name            string   `json:"name"`
	Role            string   `json:"role"`
	LinkedInURL     string   `json:"linkedin_url"`
	GitHubHandle    string   `json:"github_handle"`
	Education       string   `json:"education"`
	PastCompanies   []string `json:"past_companies"`
	Hooks           []string `json:"hooks"`
	EmailPattern    string   `json:"email_pattern"`
	EmailConfidence string   `json:"email_confidence"`
	MXProvider      string   `json:"mx_provider"`
	SPFPresent       bool     `json:"spf_present"`
	DMARCPresent     bool     `json:"dmarc_present"`
	DiscoveredEmail  string   `json:"discovered_email,omitempty"`
	DiscoveredSource string   `json:"discovered_source,omitempty"`
	ConfirmedFormat  string   `json:"confirmed_format,omitempty"`
	VerifiedAt       string   `json:"verified_at,omitempty"`
}

// Candidate pairs a founder with their startup.
type Candidate struct {
	Founder Founder
	Startup Startup
}

// MatchReason explains one contributing signal behind a match score.
type MatchReason struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Weight   int    `json:"weight"`
}

// MatchResult represents a ranked founder match for a candidate profile.
type MatchResult struct {
	Founder Founder       `json:"founder"`
	Startup Startup       `json:"startup"`
	Score   int           `json:"score"`
	Reasons []MatchReason `json:"reasons"`
}

var (
	tokenRegex  = regexp.MustCompile(`[a-z0-9][a-z0-9.+#]*|[+#]+`)
	aiRoleRegex = regexp.MustCompile(`(?:^|[^a-z0-9])ai(?:$|[^a-z0-9])`)
	stopWords  = map[string]bool{
		"and": true, "the": true, "for": true, "with": true, "into": true,
		"from": true, "that": true, "this": true, "built": true, "using": true,
		"over": true, "across": true, "india": true, "indian": true, "platform": true,
		"system": true, "systems": true, "data": true, "engineering": true,
	}
	aliasMap = map[string]string{
		"golang":          "go",
		"cpp":             "c++",
		"postgres":        "postgresql",
		"pgvector":        "postgresql",
		"k8s":             "kubernetes",
		"otel":            "opentelemetry",
		"ts":              "typescript",
		"js":              "javascript",
		"nodejs":          "node.js",
		"node":            "node.js",
		"reactjs":         "react",
		"react.js":        "react",
		"vuejs":           "vue",
		"vue.js":          "vue",
		"nextjs":          "next.js",
		"svelte":          "sveltekit",
		"llm":             "llms",
		"llm agents":      "llm agents",
		"ai agents":       "llm agents",
		"sqlite wal":      "sqlite",
		"linux kernel":    "linux",
		"embedded linux":  "embedded",
		"rtos":            "embedded",
		"ros2":            "embedded",
		"cybersecurity":   "security",
		"appsec":          "security",
		"threat":          "security",
		"voice ai":        "speech ai",
		"computer vision": "pytorch",
	}
)

// Rank computes hybrid match scores (65% deterministic weighted overlap + 35% TF-IDF cosine)
// and returns candidates sorted descending by score.
func Rank(prof profile.Profile, candidates []Candidate) []MatchResult {
	if len(candidates) == 0 {
		return []MatchResult{}
	}

	candSkills := collectCandidateSkills(prof)
	candInterests := normalizeSlice(prof.Interests)
	candRoles := strings.ToLower(strings.Join(prof.TargetRoles, " "))

	profDoc := tokenize(buildProfileDoc(prof))
	candDocs := make([][]string, len(candidates))
	allDocs := make([][]string, 0, len(candidates)+1)
	allDocs = append(allDocs, profDoc)
	for i, c := range candidates {
		doc := tokenize(buildCandidateDoc(c))
		candDocs[i] = doc
		allDocs = append(allDocs, doc)
	}
	idf := computeIDF(allDocs)
	profVec := tfidfVector(profDoc, idf)

	results := make([]MatchResult, 0, len(candidates))
	for i, c := range candidates {
		reasons := make([]MatchReason, 0, 5)
		detPts := 0

		// 1. Skill / stack overlap (up to 42 pts of the 65 deterministic budget).
		matchedStack := findStackOverlap(candSkills, c.Startup.Stack)
		if len(matchedStack) > 0 {
			stackPts := int(math.Round(math.Min(42.0, float64(len(matchedStack))*10.5)))
			if stackPts > 0 {
				detPts += stackPts
				label := strings.Join(matchedStack, " + ") + " overlap"
				reasons = append(reasons, MatchReason{
					Category: "stack",
					Label:    label,
					Weight:   stackPts,
				})
			}
		}

		// 2. Sector / interest alignment (up to 11 pts).
		if sectorMatched, sectorLabel := matchSector(candInterests, c.Startup); sectorMatched {
			detPts += 11
			reasons = append(reasons, MatchReason{
				Category: "sector",
				Label:    sectorLabel,
				Weight:   11,
			})
		}

		// 3. Target-role alignment (up to 7 pts).
		if roleMatched, roleLabel := matchTargetRole(candRoles, c.Startup); roleMatched {
			detPts += 7
			reasons = append(reasons, MatchReason{
				Category: "role",
				Label:    roleLabel,
				Weight:   7,
			})
		}

		// 4. Builder / open-source signal (up to 5 pts).
		if ossMatched, ossLabel := matchBuilderSignal(prof, c); ossMatched {
			detPts += 5
			reasons = append(reasons, MatchReason{
				Category: "oss",
				Label:    ossLabel,
				Weight:   5,
			})
		}

		// 5. Pure-Go TF-IDF cosine similarity (35% weight).
		candVec := tfidfVector(candDocs[i], idf)
		cos := cosineSimilarity(profVec, candVec)
		semanticPts := int(math.Round(math.Min(35.0, cos*75.0)))
		if detPts+semanticPts > 100 {
			semanticPts = 100 - detPts
		}
		if semanticPts > 0 {
			reasons = append(reasons, MatchReason{
				Category: "semantic",
				Label:    "Project & product narrative fit",
				Weight:   semanticPts,
			})
		}

		total := 0
		for _, r := range reasons {
			total += r.Weight
		}
		if total > 100 {
			total = 100
		}
		if total < 0 {
			total = 0
		}

		sort.SliceStable(reasons, func(a, b int) bool {
			return reasons[a].Weight > reasons[b].Weight
		})

		results = append(results, MatchResult{
			Founder: c.Founder,
			Startup: c.Startup,
			Score:   total,
			Reasons: reasons,
		})
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Startup.Name != results[j].Startup.Name {
			return results[i].Startup.Name < results[j].Startup.Name
		}
		return results[i].Founder.ID < results[j].Founder.ID
	})

	return results
}

func collectCandidateSkills(prof profile.Profile) map[string]string {
	out := make(map[string]string)
	add := func(raw string) {
		norm := normalizeToken(raw)
		if norm != "" {
			out[norm] = strings.TrimSpace(raw)
		}
	}
	for _, s := range prof.Skills {
		add(s)
	}
	for _, p := range prof.Projects {
		for _, t := range p.Tech {
			add(t)
		}
	}
	return out
}

func findStackOverlap(candSkills map[string]string, startupStack []string) []string {
	matched := make([]string, 0)
	seen := make(map[string]bool)
	for _, tag := range startupStack {
		norm := normalizeToken(tag)
		if norm == "" {
			continue
		}
		if _, ok := candSkills[norm]; ok && !seen[norm] {
			seen[norm] = true
			matched = append(matched, tag)
		}
	}
	return matched
}

func matchSector(candInterests []string, st Startup) (bool, string) {
	stSector := strings.ToLower(st.Sector)
	for _, interest := range candInterests {
		if interest == stSector || strings.Contains(stSector, interest) || strings.Contains(interest, stSector) {
			return true, st.Sector + " sector interest"
		}
		if strings.Contains(interest, "security") && strings.Contains(stSector, "cybersecurity") {
			return true, "Cybersecurity alignment"
		}
		if strings.Contains(interest, "infra") && strings.Contains(stSector, "devtools") {
			return true, "DevTools & Infra alignment"
		}
		if (aiRoleRegex.MatchString(interest) || strings.Contains(interest, "llm") || strings.Contains(interest, "machine learning")) && strings.Contains(stSector, "ai systems") {
			return true, "AI Systems alignment"
		}
		if (strings.Contains(interest, "deeptech") || strings.Contains(interest, "data") || strings.Contains(interest, "robotics")) && strings.Contains(stSector, "deeptech") {
			return true, "DeepTech/Data alignment"
		}
	}
	return false, ""
}

func hasStackToken(stack []string, targets ...string) bool {
	set := make(map[string]bool, len(stack))
	for _, s := range stack {
		set[normalizeToken(s)] = true
		for _, part := range tokenize(s) {
			set[part] = true
		}
	}
	for _, t := range targets {
		if set[normalizeToken(t)] {
			return true
		}
	}
	return false
}

func matchTargetRole(candRoles string, st Startup) (bool, string) {
	if candRoles == "" {
		return false, ""
	}
	sectorStr := strings.ToLower(st.Sector)

	isSystemsRole := strings.Contains(candRoles, "system") || strings.Contains(candRoles, "backend") || strings.Contains(candRoles, "infra") || strings.Contains(candRoles, "security") || strings.Contains(candRoles, "embedded")
	isSystemsStartup := strings.Contains(sectorStr, "devtools") || strings.Contains(sectorStr, "cybersecurity") || strings.Contains(sectorStr, "deeptech") ||
		hasStackToken(st.Stack, "ebpf", "kubernetes", "c++", "rust")

	if isSystemsRole && isSystemsStartup && hasStackToken(st.Stack, "go", "ebpf", "c++", "kubernetes", "security", "rust") {
		return true, "Systems / Backend role fit"
	}

	isFullstackRole := strings.Contains(candRoles, "full-stack") || strings.Contains(candRoles, "fullstack") || strings.Contains(candRoles, "frontend") || strings.Contains(candRoles, "product") || aiRoleRegex.MatchString(candRoles)
	isFullstackStartup := strings.Contains(sectorStr, "ai systems") || hasStackToken(st.Stack, "typescript", "react", "fastapi", "llms")

	if isFullstackRole && isFullstackStartup {
		return true, "Full-Stack / AI product fit"
	}
	return false, ""
}

func matchBuilderSignal(prof profile.Profile, c Candidate) (bool, string) {
	if len(prof.Projects) == 0 {
		return false, ""
	}
	isOSS := strings.Contains(strings.ToLower(c.Startup.SourceURL), "github.com")
	if isOSS {
		return true, "Open-source builder profile + GitHub org"
	}
	return false, ""
}

func normalizeToken(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	if mapped, ok := aliasMap[low]; ok {
		return mapped
	}
	return low
}

func normalizeSlice(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.ToLower(strings.TrimSpace(s)); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func buildProfileDoc(p profile.Profile) string {
	var b strings.Builder
	b.WriteString(p.Headline)
	b.WriteByte(' ')
	b.WriteString(strings.Join(p.Skills, " "))
	b.WriteByte(' ')
	b.WriteString(strings.Join(p.Interests, " "))
	b.WriteByte(' ')
	b.WriteString(strings.Join(p.TargetRoles, " "))
	b.WriteByte(' ')
	for _, proj := range p.Projects {
		b.WriteString(proj.Name)
		b.WriteByte(' ')
		b.WriteString(proj.Summary)
		b.WriteByte(' ')
		b.WriteString(strings.Join(proj.Tech, " "))
		b.WriteByte(' ')
	}
	if len(p.Skills) == 0 && len(p.Projects) == 0 {
		b.WriteString(p.RawText)
	}
	return b.String()
}

func buildCandidateDoc(c Candidate) string {
	var b strings.Builder
	b.WriteString(c.Startup.Name)
	b.WriteByte(' ')
	b.WriteString(c.Startup.Sector)
	b.WriteByte(' ')
	b.WriteString(c.Startup.Summary)
	b.WriteByte(' ')
	b.WriteString(strings.Join(c.Startup.Stack, " "))
	b.WriteByte(' ')
	b.WriteString(c.Founder.Role)
	b.WriteByte(' ')
	b.WriteString(strings.Join(c.Founder.Hooks, " "))
	return b.String()
}

func tokenize(text string) []string {
	raw := tokenRegex.FindAllString(strings.ToLower(text), -1)
	out := make([]string, 0, len(raw))
	var filteredRaw []string
	for _, tok := range raw {
		tok = strings.Trim(tok, ".")
		if len(tok) < 2 && tok != "c" {
			continue
		}
		if stopWords[tok] {
			continue
		}
		filteredRaw = append(filteredRaw, tok)
		out = append(out, normalizeToken(tok))
	}
	for i := 0; i+1 < len(filteredRaw); i++ {
		bigram := filteredRaw[i] + " " + filteredRaw[i+1]
		if mapped, ok := aliasMap[bigram]; ok {
			out = append(out, mapped)
		}
	}
	return out
}

func computeIDF(docs [][]string) map[string]float64 {
	df := make(map[string]int)
	for _, doc := range docs {
		seen := make(map[string]bool)
		for _, tok := range doc {
			if !seen[tok] {
				seen[tok] = true
				df[tok]++
			}
		}
	}
	n := float64(len(docs))
	idf := make(map[string]float64, len(df))
	for tok, count := range df {
		idf[tok] = math.Log((n+1.0)/(float64(count)+1.0)) + 1.0
	}
	return idf
}

func tfidfVector(tokens []string, idf map[string]float64) map[string]float64 {
	if len(tokens) == 0 {
		return nil
	}
	tf := make(map[string]float64)
	for _, tok := range tokens {
		tf[tok]++
	}
	total := float64(len(tokens))
	vec := make(map[string]float64, len(tf))
	for tok, count := range tf {
		vec[tok] = (count / total) * idf[tok]
	}
	return vec
}

func cosineSimilarity(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	var dot, normA, normB float64
	for k, va := range a {
		normA += va * va
		if vb, ok := b[k]; ok {
			dot += va * vb
		}
	}
	for _, vb := range b {
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}
