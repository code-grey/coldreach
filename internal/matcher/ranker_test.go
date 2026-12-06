package matcher

import (
	"encoding/json"
	"testing"

	"coldreach/data"
	"coldreach/internal/profile"
)

type seedStartup struct {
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
	Founders   []struct {
		ID            string   `json:"id"`
		Name          string   `json:"name"`
		Role          string   `json:"role"`
		LinkedInURL   string   `json:"linkedin_url"`
		GitHubHandle  string   `json:"github_handle"`
		Education     string   `json:"education"`
		PastCompanies []string `json:"past_companies"`
		Hooks         []string `json:"hooks"`
		EmailPattern  string   `json:"email_pattern"`
	} `json:"founders"`
}

func loadSeedCandidates(t *testing.T) []Candidate {
	t.Helper()
	var seeds []seedStartup
	if err := json.Unmarshal(data.StartupsJSON, &seeds); err != nil {
		t.Fatalf("unmarshal startups seed: %v", err)
	}
	var candidates []Candidate
	for _, s := range seeds {
		st := Startup{
			ID:         s.ID,
			Name:       s.Name,
			Domain:     s.Domain,
			WebsiteURL: s.WebsiteURL,
			Stage:      s.Stage,
			City:       s.City,
			Sector:     s.Sector,
			Stack:      s.Stack,
			Summary:    s.Summary,
			SourceURL:  s.SourceURL,
		}
		for _, f := range s.Founders {
			candidates = append(candidates, Candidate{
				Startup: st,
				Founder: Founder{
					ID:            f.ID,
					StartupID:     s.ID,
					Name:          f.Name,
					Role:          f.Role,
					LinkedInURL:   f.LinkedInURL,
					GitHubHandle:  f.GitHubHandle,
					Education:     f.Education,
					PastCompanies: f.PastCompanies,
					Hooks:         f.Hooks,
					EmailPattern:  f.EmailPattern,
				},
			})
		}
	}
	return candidates
}

func TestHybridRankerReRanksSystemsVsFullstack(t *testing.T) {
	var samples map[string]profile.Profile
	if err := json.Unmarshal(data.SampleProfilesJSON, &samples); err != nil {
		t.Fatalf("unmarshal sample profiles: %v", err)
	}

	candidates := loadSeedCandidates(t)
	sysRanked := Rank(samples["systems"], candidates)
	fsRanked := Rank(samples["fullstack"], candidates)

	if len(sysRanked) == 0 || len(fsRanked) == 0 {
		t.Fatalf("expected non-empty ranked results")
	}

	// Verify descending scores, bounded 0-100, and non-empty reasons on positive scores.
	for i := 0; i < len(sysRanked); i++ {
		r := sysRanked[i]
		if r.Score < 0 || r.Score > 100 {
			t.Fatalf("score out of bounds: %d", r.Score)
		}
		if r.Score > 0 && len(r.Reasons) == 0 {
			t.Fatalf("expected reasons for non-zero match %s", r.Founder.ID)
		}
		reasonSum := 0
		for _, reason := range r.Reasons {
			reasonSum += reason.Weight
		}
		if reasonSum != r.Score {
			t.Fatalf("score/reason mismatch for %s: sum(reasons)=%d != score=%d (reasons=%+v)", r.Founder.ID, reasonSum, r.Score, r.Reasons)
		}
		if i > 0 && sysRanked[i-1].Score < r.Score {
			t.Fatalf("results not sorted descending at index %d", i)
		}
	}

	// Top-5 must differ materially between systems and fullstack personas.
	sysTop5 := make(map[string]bool)
	for i := 0; i < 5 && i < len(sysRanked); i++ {
		sysTop5[sysRanked[i].Startup.ID] = true
	}
	diffCount := 0
	for i := 0; i < 5 && i < len(fsRanked); i++ {
		if !sysTop5[fsRanked[i].Startup.ID] {
			diffCount++
		}
	}
	if diffCount < 2 {
		t.Fatalf("expected systems and fullstack top-5 to diverge cleanly; got only %d differences (sys[0]=%s, fs[0]=%s)",
			diffCount, sysRanked[0].Startup.Name, fsRanked[0].Startup.Name)
	}

	// Regression: "Container Security Intern" must NOT trigger AI role fit due to "ai" inside "container".
	if matched, _ := matchTargetRole("container security intern", Startup{Sector: "AI Systems", Stack: []string{"Python"}}); matched {
		t.Fatalf("unexpected matchTargetRole hit for 'container' containing 'ai'")
	}
	// Regression: "MongoDB" must NOT match "go" substring for Systems role fit; "Containers" interest must NOT match "ai" sector.
	if matched, _ := matchTargetRole("systems engineering intern", Startup{Sector: "DevTools & Infra", Stack: []string{"JavaScript", "MongoDB"}}); matched {
		t.Fatalf("unexpected matchTargetRole hit for 'MongoDB' containing 'go'")
	}
	if matched, _ := matchSector([]string{"containers", "blockchain"}, Startup{Sector: "AI Systems"}); matched {
		t.Fatalf("unexpected matchSector hit for 'containers'/'blockchain' containing 'ai'")
	}
	// Regression: Bigram alias "llm agents" should emit canonical multi-word match.
	toks := tokenize("Built autonomous AI Agents and Next.js dashboards")
	joined := " " + joinTokens(toks) + " "
	if !stringsContainsWord(joined, "llm agents") || !stringsContainsWord(joined, "next.js") {
		t.Fatalf("expected bigram 'llm agents' and 'next.js' in tokens: %v", toks)
	}
	// Zero-experience, projects-only candidate must rank cleanly without any penalty.
	zeroExpProf := profile.Profile{
		Name:        "Vidhan Kumar Singh",
		Companies:   []string{},
		Skills:      []string{"C++", "Linux", "Docker", "PostgreSQL"},
		TargetRoles: []string{"Systems Engineering Intern"},
		Interests:   []string{"DevTools & Infra"},
		Projects: []profile.Project{
			{
				Name:    "AetherEngine",
				Summary: "Architected real-time renderer in C++ and Linux with custom tooling.",
				Tech:    []string{"C++", "Linux", "Docker"},
			},
		},
	}
	zeroRanked := Rank(zeroExpProf, candidates)
	if len(zeroRanked) != len(candidates) || zeroRanked[0].Score <= 0 || len(zeroRanked[0].Reasons) == 0 {
		t.Fatalf("zero-experience project-only profile failed to rank cleanly: %+v", zeroRanked)
	}
}

func joinTokens(toks []string) string {
	out := ""
	for i, t := range toks {
		if i > 0 {
			out += "|"
		}
		out += t
	}
	return out
}

func stringsContainsWord(hay, needle string) bool {
	return hay == needle || len(hay) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(hay); i++ {
			if hay[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
