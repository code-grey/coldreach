package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const ollamaParseSystemPrompt = `You are a strict resume parser. Extract ONLY facts explicitly stated in the provided text. Return raw JSON matching {"name":string,"education":string[],"companies":string[],"skills":string[],"projects":[{"name":string,"summary":string,"tech":string[]}],"interests":string[]}. Never invent facts. Output raw JSON only.`

// Project represents a candidate project with associated technologies.
type Project struct {
	Name    string   `json:"name"`
	Summary string   `json:"summary"`
	Tech    []string `json:"tech"`
}

// Profile captures structured candidate facts used for matching and drafting.
type Profile struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Email       string    `json:"email"`
	Headline    string    `json:"headline"`
	Education   []string  `json:"education"`
	Companies   []string  `json:"companies"`
	Skills      []string  `json:"skills"`
	Projects    []Project `json:"projects"`
	Interests   []string  `json:"interests"`
	TargetRoles []string  `json:"target_roles"`
	RawText     string    `json:"raw_text"`
	UpdatedAt   string    `json:"updated_at,omitempty"`
}

// ParseOverrides holds optional user-supplied fields from the onboarding form.
type ParseOverrides struct {
	Name            string
	Email           string
	TargetRoles     []string
	ProudestProject string
}

type ollamaParsedPayload struct {
	Name      string    `json:"name"`
	Education []string  `json:"education"`
	Companies []string  `json:"companies"`
	Skills    []string  `json:"skills"`
	Projects  []Project `json:"projects"`
	Interests []string  `json:"interests"`
}

var (
	emailRegex       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	phoneRegex       = regexp.MustCompile(`(?:\+?\d[\d\s\-()]{7,}\d)`)
	bulletLeadRegex  = regexp.MustCompile(`^\s*(?:\d+[.)]|[•●▪◦‣⁃\-*+>])\s+`)
	numberedPrefix   = regexp.MustCompile(`^\s*(?:\d+[.)]|[•●▪◦‣⁃\-*+>])\s*`)
	courseworkPrefix = regexp.MustCompile(`(?i)^(?:relevant\s+)?(?:coursework|courses|core\s+courses|electives|cgpa|cpi|gpa|grade|percentage|honors|honours|awards|activities|thesis)\s*[:\-–—]?`)
	splitTokensRegex = regexp.MustCompile(`[,|•·/]|\s{2,}`)
	dateSuffixRegex  = regexp.MustCompile(`(?i)\s{2,}(?:(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{4}|\d{4})\s*(?:[-–—to]+\s*(?:(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{4}|\d{4}|present|current))?\s*$`)
	wideGapRegex     = regexp.MustCompile(`\s{3,}.*$`)
	skillAliasRegex  = buildSkillAliasRegexes()
	goWordRegex      = regexp.MustCompile(`(?:^|[^a-z0-9+#])(?:go|golang)(?:$|[^a-z0-9+#])`)
	aiWordRegex      = regexp.MustCompile(`(?:^|[^a-z0-9])(?:ai|llm|llms|rag|ml)(?:$|[^a-z0-9])`)
	ollamaHTTPClient = &http.Client{Timeout: 15 * time.Second}
)

func buildSkillAliasRegexes() map[string]*regexp.Regexp {
	m := make(map[string]*regexp.Regexp, len(knownSkills)*2)
	for _, entry := range knownSkills {
		for _, alias := range entry.Aliases {
			m[alias] = regexp.MustCompile(`(?:^|[^a-z0-9+#])` + regexp.QuoteMeta(alias) + `(?:$|[^a-z0-9+#])`)
		}
	}
	return m
}

// knownSkills maps lowercase detection aliases to canonical display names.
var knownSkills = []struct {
	Canonical string
	Aliases   []string
}{
	{"Go", []string{"golang", "go"}},
	{"Rust", []string{"rust"}},
	{"C", []string{"c"}},
	{"C++", []string{"c++", "cpp"}},
	{"Python", []string{"python"}},
	{"TypeScript", []string{"typescript", "ts"}},
	{"JavaScript", []string{"javascript", "js"}},
	{"Java", []string{"java"}},
	{"Ruby on Rails", []string{"ruby on rails", "rails"}},
	{"Haskell", []string{"haskell"}},
	{"React", []string{"react", "reactjs"}},
	{"SvelteKit", []string{"sveltekit", "svelte"}},
	{"Vue", []string{"vue", "vuejs"}},
	{"Next.js", []string{"nextjs", "next.js"}},
	{"Node.js", []string{"nodejs", "node.js"}},
	{"NestJS", []string{"nestjs"}},
	{"FastAPI", []string{"fastapi"}},
	{"Spring Boot", []string{"spring boot"}},
	{"PostgreSQL", []string{"postgresql", "postgres", "pgvector"}},
	{"SQLite", []string{"sqlite", "sqlite wal"}},
	{"ClickHouse", []string{"clickhouse"}},
	{"Redis", []string{"redis"}},
	{"MongoDB", []string{"mongodb"}},
	{"Elasticsearch", []string{"elasticsearch"}},
	{"Kafka", []string{"kafka", "apache kafka"}},
	{"Docker", []string{"docker"}},
	{"Kubernetes", []string{"kubernetes", "k8s"}},
	{"Helm", []string{"helm"}},
	{"Linux", []string{"linux", "cgroups", "namespaces"}},
	{"eBPF", []string{"ebpf"}},
	{"MQTT", []string{"mqtt"}},
	{"OpenTelemetry", []string{"opentelemetry", "otel"}},
	{"Prometheus", []string{"prometheus"}},
	{"GraphQL", []string{"graphql"}},
	{"REST", []string{"rest", "rest api"}},
	{"WebRTC", []string{"webrtc"}},
	{"PyTorch", []string{"pytorch"}},
	{"CUDA", []string{"cuda"}},
	{"RAG", []string{"rag", "retrieval-augmented"}},
	{"LLM Agents", []string{"llm agents", "ai agents", "langgraph", "crewai"}},
	{"LLMs", []string{"llm", "llms"}},
	{"Security", []string{"security", "cybersecurity", "appsec", "dast", "lsm"}},
	{"Embedded", []string{"embedded", "rtos", "ros2"}},
	{"AWS", []string{"aws"}},
	{"Flutter", []string{"flutter"}},
	{"Libsodium", []string{"libsodium"}},
	{"Tauri", []string{"tauri"}},
}

// ParseProfile extracts structured candidate facts via Ollama if reachable,
// falling back deterministically to the local zero-key parser.
func ParseProfile(ctx context.Context, rawText string, overrides ParseOverrides, ollamaURL, ollamaModel string) (Profile, string) {
	if strings.TrimSpace(ollamaURL) != "" {
		if prof, err := parseWithOllama(ctx, rawText, overrides, ollamaURL, ollamaModel); err == nil {
			return prof, "ollama"
		}
	}
	return DeterministicParse(rawText, overrides), "fallback"
}

func parseWithOllama(ctx context.Context, rawText string, overrides ParseOverrides, ollamaURL, ollamaModel string) (Profile, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	bodyMap := map[string]any{
		"model":  ollamaModel,
		"stream": false,
		"format": "json",
		"messages": []map[string]string{
			{"role": "system", "content": ollamaParseSystemPrompt},
			{"role": "user", "content": rawText},
		},
	}
	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return Profile{}, err
	}

	url := strings.TrimRight(ollamaURL, "/") + "/api/chat"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := ollamaHTTPClient.Do(req)
	if err != nil {
		return Profile{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Profile{}, fmt.Errorf("ollama returned status %d", resp.StatusCode)
	}

	var chatResp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&chatResp); err != nil {
		return Profile{}, err
	}

	content := stripJSONFences(chatResp.Message.Content)
	var parsed ollamaParsedPayload
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return Profile{}, err
	}

	// Merge deterministic baseline for fields Ollama may leave sparse.
	base := DeterministicParse(rawText, overrides)
	if strings.TrimSpace(parsed.Name) != "" && strings.TrimSpace(overrides.Name) == "" {
		base.Name = strings.TrimSpace(parsed.Name)
	}
	if len(parsed.Education) > 0 {
		base.Education = cleanList(parsed.Education)
	}
	if len(parsed.Companies) > 0 {
		base.Companies = cleanList(parsed.Companies)
	}
	if len(parsed.Skills) > 0 {
		canonSkills := make([]string, 0, len(parsed.Skills))
		for _, s := range cleanList(parsed.Skills) {
			if canon := canonicalizeSkill(s); canon != "" {
				canonSkills = appendUnique(canonSkills, canon)
			} else {
				canonSkills = appendUnique(canonSkills, s)
			}
		}
		base.Skills = canonSkills
	}
	if len(parsed.Projects) > 0 {
		base.Projects = normalizeProjects(parsed.Projects)
		if strings.TrimSpace(overrides.ProudestProject) != "" {
			base.Projects = appendProudestProject(base.Projects, overrides.ProudestProject)
		}
	}
	if len(parsed.Interests) > 0 {
		base.Interests = cleanList(parsed.Interests)
	}
	base.Headline = buildHeadline(base)
	return base, nil
}

// DeterministicParse performs fast, zero-key extraction of resume facts.
func DeterministicParse(rawText string, overrides ParseOverrides) Profile {
	lines := strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n")
	prof := Profile{
		RawText:     strings.TrimSpace(rawText),
		Education:   []string{},
		Companies:   []string{},
		Skills:      []string{},
		Projects:    []Project{},
		Interests:   []string{},
		TargetRoles: cleanList(overrides.TargetRoles),
	}

	if match := emailRegex.FindString(rawText); match != "" {
		prof.Email = match
	}
	if strings.TrimSpace(overrides.Email) != "" {
		prof.Email = strings.TrimSpace(overrides.Email)
	}

	if strings.TrimSpace(overrides.Name) != "" {
		prof.Name = strings.TrimSpace(overrides.Name)
	} else {
		prof.Name = extractName(lines)
	}
	if prof.Name == "" {
		prof.Name = "Engineering Candidate"
	}

	section := ""
	inEduSkip := false
	inExpBullet := false
	skillSet := make(map[string]bool)
	for _, s := range extractSkillsFromText(rawText) {
		skillSet[s] = true
	}

	for _, rawLine := range lines {
		rawLine = stripPUAGlyphs(rawLine)
		line := strings.TrimSpace(rawLine)
		if line == "" {
			inEduSkip = false
			continue
		}
		lower := strings.ToLower(line)

		if handled, newSec := detectSection(lower, line, &prof, skillSet); handled {
			section = newSec
			inEduSkip = false
			inExpBullet = false
			continue
		}

		isBullet := bulletLeadRegex.MatchString(rawLine)
		cleaned := cleanBullet(line)

		switch section {
		case "education":
			if isBullet || looksLikeCourseworkOrMetric(cleaned) {
				inEduSkip = true
				continue
			}
			if inEduSkip && !looksLikeEducation(lower) {
				continue
			}
			inEduSkip = false
			if concise := stripRightColumn(cleaned); concise != "" && !looksLikePureDate(concise) && !looksLikeCourseworkOrMetric(concise) {
				prof.Education = appendUnique(prof.Education, concise)
			}
		case "experience":
			if isBullet || looksLikeBulletSentence(cleaned) {
				inExpBullet = true
				continue
			}
			concise := stripRightColumn(cleaned)
			if concise == "" || looksLikePureDate(concise) {
				continue
			}
			if inExpBullet && !looksLikeExperienceHeader(concise, rawLine) {
				continue
			}
			if !looksLikeExperienceHeader(concise, rawLine) && len(strings.Fields(concise)) > 7 {
				inExpBullet = true
				continue
			}
			inExpBullet = false
			prof.Companies = appendUnique(prof.Companies, concise)
		case "skills":
			addSkillTokens(cleaned, skillSet)
		case "projects":
			addOrAppendProjectLine(&prof.Projects, cleaned, isBullet)
		case "interests":
			for _, tok := range splitTokens(cleaned) {
				prof.Interests = appendUnique(prof.Interests, tok)
			}
		case "other":
			// Non-mapped sections (Achievements, Awards, etc.) intentionally do not spill into prior sections.
		default:
			if !isBullet && looksLikeEducation(lower) && !looksLikeCourseworkOrMetric(cleaned) {
				if concise := stripRightColumn(cleaned); concise != "" {
					prof.Education = appendUnique(prof.Education, concise)
				}
			} else if !isBullet && looksLikeExperience(lower) && !looksLikeBulletSentence(cleaned) {
				if concise := stripRightColumn(cleaned); concise != "" && len(strings.Fields(concise)) <= 8 {
					prof.Companies = appendUnique(prof.Companies, concise)
				}
			}
		}
	}

	for s := range skillSet {
		prof.Skills = append(prof.Skills, s)
	}
	sortSkillsCanonicalFirst(prof.Skills)

	if strings.TrimSpace(overrides.ProudestProject) != "" {
		prof.Projects = appendProudestProject(prof.Projects, overrides.ProudestProject)
	}
	prof.Projects = normalizeProjects(prof.Projects)

	if len(prof.Interests) == 0 {
		prof.Interests = inferInterests(prof.Skills, rawText)
	}
	if len(prof.TargetRoles) == 0 {
		prof.TargetRoles = inferTargetRoles(prof.Skills, rawText)
	}
	prof.Headline = buildHeadline(prof)

	return prof
}

func detectSection(lower, line string, prof *Profile, skillSet map[string]bool) (bool, string) {
	prefixes := []struct {
		prefix  string
		section string
	}{
		{"education:", "education"},
		{"education & qualifications", "education"},
		{"academic background", "education"},
		{"academics", "education"},
		{"education", "education"},
		{"work experience:", "experience"},
		{"professional experience:", "experience"},
		{"internships:", "experience"},
		{"experience:", "experience"},
		{"work experience", "experience"},
		{"professional experience", "experience"},
		{"internships", "experience"},
		{"work history", "experience"},
		{"experience", "experience"},
		{"technical skills:", "skills"},
		{"skills & technologies:", "skills"},
		{"programming languages:", "skills"},
		{"tech stack:", "skills"},
		{"core skills:", "skills"},
		{"skills:", "skills"},
		{"technical skills", "skills"},
		{"skills & technologies", "skills"},
		{"programming languages", "skills"},
		{"tech stack", "skills"},
		{"core skills", "skills"},
		{"skills", "skills"},
		{"personal projects:", "projects"},
		{"selected projects:", "projects"},
		{"key projects:", "projects"},
		{"academic projects:", "projects"},
		{"projects:", "projects"},
		{"personal projects", "projects"},
		{"selected projects", "projects"},
		{"key projects", "projects"},
		{"academic projects", "projects"},
		{"projects", "projects"},
		{"areas of interest:", "interests"},
		{"interests:", "interests"},
		{"areas of interest", "interests"},
		{"interests", "interests"},
		{"achievements:", "other"},
		{"achievements", "other"},
		{"awards:", "other"},
		{"awards", "other"},
		{"certifications:", "other"},
		{"certifications", "other"},
		{"publications:", "other"},
		{"publications", "other"},
		{"summary:", "other"},
		{"summary", "other"},
		{"about:", "other"},
		{"about", "other"},
		{"objective:", "other"},
		{"objective", "other"},
		{"links:", "other"},
		{"links", "other"},
		{"coursework:", "other"},
		{"coursework", "other"},
		{"references:", "other"},
		{"references", "other"},
		{"extracurricular:", "other"},
		{"extracurricular", "other"},
		{"extra-curricular:", "other"},
		{"extra-curricular", "other"},
		{"extracurricular activities", "other"},
		{"positions of responsibility:", "other"},
		{"positions of responsibility", "other"},
		{"position of responsibility", "other"},
		{"co-curricular", "other"},
		{"hobbies", "other"},
		{"declaration", "other"},
		{"leadership:", "other"},
		{"leadership", "other"},
	}

	normLower := strings.Join(strings.Fields(lower), " ")
	for _, p := range prefixes {
		if normLower == p.prefix {
			return true, p.section
		}
		if strings.HasSuffix(p.prefix, ":") && strings.HasPrefix(lower, p.prefix) {
			rest := ""
			if len(line) >= len(p.prefix) {
				rest = strings.TrimSpace(line[len(p.prefix):])
			}
			if rest != "" {
				switch p.section {
				case "education":
					c := stripRightColumn(cleanBullet(rest))
					if c != "" && !looksLikeCourseworkOrMetric(c) {
						prof.Education = appendUnique(prof.Education, c)
					}
				case "experience":
					c := stripRightColumn(cleanBullet(rest))
					if c != "" && !looksLikeBulletSentence(c) && len(strings.Fields(c)) <= 8 {
						prof.Companies = appendUnique(prof.Companies, c)
					}
				case "skills":
					addSkillTokens(rest, skillSet)
				case "projects":
					addOrAppendProjectLine(&prof.Projects, cleanBullet(rest), false)
				case "interests":
					for _, tok := range splitTokens(rest) {
						prof.Interests = appendUnique(prof.Interests, tok)
					}
				}
			}
			return true, p.section
		}
	}
	return false, ""
}

func extractName(lines []string) string {
	checked := 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		checked++
		if checked > 5 {
			break
		}
		lower := strings.ToLower(line)
		if lower == "resume" || lower == "curriculum vitae" || lower == "cv" ||
			looksLikeEducation(lower) || isSectionKeyword(lower) {
			continue
		}
		// Handle "Arjun Sharma | arjun@iitb.ac.in | +91..." or wide-spaced contact headers.
		candidate := line
		if idx := strings.IndexAny(candidate, "|•·"); idx > 0 {
			candidate = strings.TrimSpace(candidate[:idx])
		}
		candidate = strings.TrimSpace(emailRegex.ReplaceAllString(candidate, ""))
		candidate = strings.TrimSpace(phoneRegex.ReplaceAllString(candidate, ""))
		candidate = strings.TrimSpace(wideGapRegex.ReplaceAllString(candidate, ""))
		candLower := strings.ToLower(candidate)
		if candidate == "" || strings.Contains(candLower, "http") || strings.Contains(candidate, ":") || looksLikeEducation(candLower) {
			continue
		}
		words := strings.Fields(candidate)
		if len(words) >= 2 && len(words) <= 4 && len(candidate) <= 48 {
			return candidate
		}
	}
	return ""
}

func isSectionKeyword(lower string) bool {
	switch strings.TrimSuffix(strings.TrimSpace(lower), ":") {
	case "education", "experience", "work experience", "skills", "technical skills", "projects", "interests", "summary", "objective":
		return true
	}
	return false
}

func extractSkillsFromText(text string) []string {
	lower := " " + strings.ToLower(text) + " "
	var out []string
	seen := make(map[string]bool)
	for _, entry := range knownSkills {
		for _, alias := range entry.Aliases {
			if matchAlias(lower, alias) && !seen[entry.Canonical] {
				seen[entry.Canonical] = true
				out = append(out, entry.Canonical)
			}
		}
	}
	return out
}

func matchAlias(paddedLower, alias string) bool {
	if re, ok := skillAliasRegex[alias]; ok {
		return re.MatchString(paddedLower)
	}
	return strings.Contains(paddedLower, alias)
}

func addSkillTokens(line string, skillSet map[string]bool) {
	for _, tok := range splitTokens(line) {
		if idx := strings.Index(tok, ":"); idx > 0 && idx < len(tok)-1 {
			tok = strings.TrimSpace(tok[idx+1:])
		}
		if tok == "" {
			continue
		}
		if canon := canonicalizeSkill(tok); canon != "" {
			skillSet[canon] = true
			continue
		}
		if len(tok) >= 2 && len(tok) <= 32 && len(strings.Fields(tok)) <= 3 && !strings.Contains(tok, ":") {
			skillSet[tok] = true
		}
	}
}

func canonicalizeSkill(tok string) string {
	low := strings.ToLower(strings.TrimSpace(tok))
	for _, entry := range knownSkills {
		for _, alias := range entry.Aliases {
			if low == alias {
				return entry.Canonical
			}
		}
	}
	return ""
}

func addOrAppendProjectLine(projects *[]Project, line string, isBullet bool) {
	line = stripRightColumn(line)
	if line == "" || looksLikePureDate(line) {
		return
	}

	name, summary, hasHeaderSep := splitProjectHeader(line)
	startsNew := len(*projects) == 0 || hasHeaderSep || (isBullet && !looksLikeBulletSentence(line))

	if !startsNew {
		last := &(*projects)[len(*projects)-1]
		if last.Summary == "" || looksLikeTechTagList(last.Summary) {
			last.Summary = line
		} else {
			last.Summary = strings.TrimSpace(last.Summary + " " + line)
		}
		for _, t := range extractSkillsFromText(line) {
			last.Tech = appendUnique(last.Tech, t)
		}
		return
	}

	if name == "" {
		words := strings.Fields(summary)
		if len(words) > 3 {
			name = strings.Join(words[:3], " ")
		} else {
			name = summary
		}
	}
	*projects = append(*projects, Project{
		Name:    name,
		Summary: summary,
		Tech:    extractSkillsFromText(line),
	})
}

func addProjectLine(projects *[]Project, line string) {
	addOrAppendProjectLine(projects, line, true)
}

func splitProjectHeader(line string) (string, string, bool) {
	for _, sep := range []string{" — ", " – ", " - ", " | "} {
		if idx := strings.Index(line, sep); idx > 0 && idx < 48 {
			return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+len(sep):]), true
		}
	}
	if idx := strings.Index(line, ":"); idx > 0 && idx < 48 {
		prefix := line[:idx]
		if !strings.EqualFold(prefix, "http") && !strings.EqualFold(prefix, "https") {
			return strings.TrimSpace(prefix), strings.TrimSpace(line[idx+1:]), true
		}
	}
	return "", line, false
}

func stripRightColumn(line string) string {
	s := strings.TrimSpace(dateSuffixRegex.ReplaceAllString(line, ""))
	s = strings.TrimSpace(wideGapRegex.ReplaceAllString(s, ""))
	return s
}

func looksLikePureDate(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return true
	}
	if len(strings.Fields(low)) <= 5 && (strings.Contains(low, "202") || strings.Contains(low, "201") || strings.Contains(low, "present")) {
		for _, tok := range strings.Fields(low) {
			if len(tok) > 9 {
				return false
			}
		}
		return strings.ContainsAny(low, "0123456789")
	}
	return false
}

func looksLikeBulletSentence(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	// Wrapped continuation lines often start lowercase or end with a sentence period.
	if trimmed[0] >= 'a' && trimmed[0] <= 'z' {
		return true
	}
	words := strings.Fields(trimmed)
	if strings.HasSuffix(trimmed, ".") && len(words) >= 5 {
		return true
	}
	if len(words) < 4 {
		return false
	}
	first := strings.ToLower(strings.Trim(words[0], ".,:;"))
	actionVerbs := map[string]bool{
		"built": true, "developed": true, "engineered": true, "designed": true,
		"implemented": true, "created": true, "led": true, "reduced": true,
		"migrated": true, "optimized": true, "added": true, "containerized": true,
		"deployed": true, "architected": true, "automated": true, "integrated": true,
		"wrote": true, "maintained": true, "scaled": true, "worked": true,
		"managed": true, "improved": true, "increased": true, "decreased": true,
		"collaborated": true, "spearheaded": true, "mentored": true, "launched": true,
		"streamlined": true, "refactored": true, "tested": true, "using": true,
	}
	return actionVerbs[first]
}

func looksLikeCourseworkOrMetric(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	if courseworkPrefix.MatchString(trimmed) {
		return true
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "relevant coursework") || strings.Contains(low, "coursework:") {
		return true
	}
	if strings.HasPrefix(low, "gpa") || strings.HasPrefix(low, "cgpa") || strings.HasPrefix(low, "cpi") {
		return true
	}
	return false
}

func looksLikeExperienceHeader(concise, rawLine string) bool {
	if looksLikeBulletSentence(concise) {
		return false
	}
	words := strings.Fields(concise)
	if len(words) == 0 || len(words) > 8 {
		return false
	}
	if strings.HasSuffix(concise, ".") || strings.HasSuffix(concise, ";") {
		return false
	}
	low := strings.ToLower(concise)
	roleSignals := []string{"intern", "engineer", "developer", "architect", "researcher", "fellow", "analyst", "associate", "lead", "founder", "trainee", "sde", "swe", "consultant", "mentor"}
	for _, sig := range roleSignals {
		if strings.Contains(low, sig) {
			return true
		}
	}
	if dateSuffixRegex.MatchString(rawLine) || wideGapRegex.MatchString(strings.TrimSpace(rawLine)) {
		return true
	}
	if strings.Contains(concise, "|") || strings.Contains(concise, " — ") || strings.Contains(concise, " – ") || strings.Contains(concise, " - ") {
		return true
	}
	return len(words) <= 4 && !strings.Contains(concise, ",")
}

func stripPUAGlyphs(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 0xE000 && r <= 0xF8FF) || r == '\u200b' || r == '\ufeff' {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func looksLikeTechTagList(s string) bool {
	if strings.Contains(s, ".") && len(strings.Fields(s)) > 6 {
		return false
	}
	return strings.Contains(s, ",") || len(strings.Fields(s)) <= 5
}

func appendProudestProject(projects []Project, proudest string) []Project {
	p := strings.TrimSpace(proudest)
	if p == "" {
		return projects
	}
	for _, existing := range projects {
		if strings.EqualFold(existing.Name, p) || strings.Contains(strings.ToLower(existing.Summary), strings.ToLower(p)) {
			return projects
		}
	}
	var updated []Project
	addProjectLine(&updated, p)
	return append(updated, projects...)
}

func normalizeProjects(projects []Project) []Project {
	out := make([]Project, 0, len(projects))
	for _, p := range projects {
		name := strings.TrimSpace(p.Name)
		summary := strings.TrimSpace(p.Summary)
		if name == "" && summary == "" {
			continue
		}
		if name == "" {
			name = "Project"
		}
		tech := cleanList(p.Tech)
		if len(tech) == 0 {
			tech = extractSkillsFromText(name + " " + summary)
		}
		out = append(out, Project{
			Name:    name,
			Summary: summary,
			Tech:    tech,
		})
	}
	return out
}

func looksLikeEducation(lower string) bool {
	keywords := []string{"b.tech", "b.e.", "m.tech", "b.sc", "iit ", "nit ", "bits ", "iiit ", "university", "institute of technology"}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func looksLikeExperience(lower string) bool {
	keywords := []string{"intern", "software engineer", "researcher", "developer at", "worked at"}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func inferInterests(skills []string, rawText string) []string {
	low := " " + strings.ToLower(strings.Join(skills, " ")+" "+rawText) + " "
	skillSet := make(map[string]bool, len(skills))
	for _, s := range skills {
		skillSet[strings.ToLower(s)] = true
	}
	var out []string
	if skillSet["ebpf"] || skillSet["security"] || strings.Contains(low, "cybersecurity") || strings.Contains(low, "appsec") {
		out = append(out, "Cybersecurity")
	}
	if skillSet["go"] || skillSet["kubernetes"] || skillSet["docker"] || skillSet["opentelemetry"] || goWordRegex.MatchString(low) {
		out = append(out, "DevTools & Infra")
	}
	if skillSet["llms"] || skillSet["llm agents"] || skillSet["rag"] || skillSet["pytorch"] || skillSet["fastapi"] || aiWordRegex.MatchString(low) {
		out = append(out, "AI Systems")
	}
	if skillSet["embedded"] || skillSet["c++"] || skillSet["kafka"] || strings.Contains(low, "ros2") {
		out = append(out, "DeepTech/Data")
	}
	if len(out) == 0 {
		out = []string{"DevTools & Infra", "AI Systems"}
	}
	return out
}

func inferTargetRoles(skills []string, rawText string) []string {
	low := " " + strings.ToLower(strings.Join(skills, " ")+" "+rawText) + " "
	skillSet := make(map[string]bool, len(skills))
	for _, s := range skills {
		skillSet[strings.ToLower(s)] = true
	}
	var out []string
	if skillSet["linux"] || skillSet["ebpf"] || skillSet["go"] || skillSet["c++"] || goWordRegex.MatchString(low) {
		out = append(out, "Systems / Backend Engineering Intern")
	}
	if skillSet["typescript"] || skillSet["react"] || skillSet["sveltekit"] || skillSet["fastapi"] || strings.Contains(low, "svelte") {
		out = append(out, "Full-Stack / AI Product Intern")
	}
	if len(out) == 0 {
		out = []string{"Software Engineering Intern"}
	}
	return out
}

func buildHeadline(p Profile) string {
	if len(p.TargetRoles) > 0 && len(p.Skills) > 0 {
		top := p.Skills
		if len(top) > 4 {
			top = top[:4]
		}
		return fmt.Sprintf("%s working with %s", p.TargetRoles[0], strings.Join(top, ", "))
	}
	if len(p.Skills) > 0 {
		top := p.Skills
		if len(top) > 4 {
			top = top[:4]
		}
		return "Builder working with " + strings.Join(top, ", ")
	}
	return "Engineering candidate targeting Indian tech startups"
}

func cleanBullet(s string) string {
	return strings.TrimSpace(numberedPrefix.ReplaceAllString(s, ""))
}

func splitTokens(s string) []string {
	parts := splitTokensRegex.Split(s, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func cleanList(in []string) []string {
	var out []string
	for _, item := range in {
		t := strings.TrimSpace(item)
		if t != "" {
			out = appendUnique(out, t)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func appendUnique(slice []string, val string) []string {
	if val == "" {
		return slice
	}
	for _, item := range slice {
		if strings.EqualFold(item, val) {
			return slice
		}
	}
	return append(slice, val)
}

func sortSkillsCanonicalFirst(skills []string) {
	order := make(map[string]int, len(knownSkills))
	for i, k := range knownSkills {
		order[k.Canonical] = i
	}
	// Simple insertion sort to keep deterministic canonical ordering.
	for i := 1; i < len(skills); i++ {
		j := i
		for j > 0 {
			oi, oki := order[skills[j]]
			oj, okj := order[skills[j-1]]
			swap := false
			if oki && !okj {
				swap = true
			} else if oki && okj && oi < oj {
				swap = true
			} else if !oki && !okj && skills[j] < skills[j-1] {
				swap = true
			}
			if !swap {
				break
			}
			skills[j], skills[j-1] = skills[j-1], skills[j]
			j--
		}
	}
}

func stripJSONFences(s string) string {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	return strings.TrimSpace(t)
}
