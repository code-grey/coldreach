package drafter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"coldreach/internal/matcher"
	"coldreach/internal/profile"
)

func TestLintFlagsBuzzwordsAndLongBodies(t *testing.T) {
	longBody := strings.Repeat("word ", 125)
	res := Lint("Applying for intern role", longBody+" passionate synergy", []string{"Go", "SigNoz"})

	if res.OK {
		t.Fatalf("expected lint failure")
	}
	if res.WordCount <= MaxDraftWords {
		t.Fatalf("expected word_count > %d, got %d", MaxDraftWords, res.WordCount)
	}
	if len(res.BannedHits) != 2 {
		t.Fatalf("expected 2 banned hits (passionate, synergy), got %v", res.BannedHits)
	}
	if len(res.Warnings) < 3 {
		t.Fatalf("expected word count, buzzword, and grounding warnings, got %v", res.Warnings)
	}

	// Single-letter stack term "c" must not falsely match "chat" or "contact".
	cLint := Lint("Hello", "Happy to chat about a software role soon.", []string{"C"})
	if cLint.OK {
		t.Fatalf("expected missing grounding warning when only 'c' inside 'chat' appears")
	}

	// Inflections like leveraging / delving must also be caught.
	infLint := Lint("Hello", "Leveraging Go while delving into SigNoz.", []string{"Go", "SigNoz"})
	if infLint.OK || len(infLint.BannedHits) != 2 {
		t.Fatalf("expected leveraging and delving flagged, got ok=%v hits=%v", infLint.OK, infLint.BannedHits)
	}
}

func TestGroundedFallbackDoesNotHallucinateUnmatchedStack(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:   "Demo User",
			Skills: []string{"Python", "FastAPI"},
		},
		Founder: matcher.Founder{
			ID:    "f_accuknox_rahul",
			Name:  "Rahul Jadhav",
			Hooks: []string{"Created KubeArmor using eBPF and Linux Security Modules"},
		},
		Startup: matcher.Startup{
			ID:     "st_accuknox",
			Name:   "AccuKnox",
			Sector: "Cybersecurity",
			Stack:  []string{"Go", "eBPF", "Kubernetes"},
		},
	}

	out, err := GroundedFallbackProvider{}.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if strings.Contains(out.Body, "Kubernetes") || strings.Contains(out.Body, "working directly with Go") {
		t.Fatalf("fallback body hallucinated unmatched startup stack: %s", out.Body)
	}
	if !strings.Contains(out.Body, "Python") {
		t.Fatalf("expected candidate's own skill Python in body: %s", out.Body)
	}
}

func TestSelectsBestProjectForFounderAndRegenerateProducesVariation(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Arjun Mehta",
			Education:   []string{"NIT Surathkal"},
			Skills:      []string{"React", "TypeScript", "Go", "eBPF", "Kubernetes"},
			TargetRoles: []string{"Security Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "campus-notes-ui",
					Summary: "React and Tailwind note sharing web app for college students",
					Tech:    []string{"React", "TypeScript"},
				},
				{
					Name:    "kubeguard-ebpf",
					Summary: "Runtime container syscall policy enforcer built with Go, eBPF, and Kubernetes",
					Tech:    nil, // test matching even when Tech tags are empty
				},
			},
		},
		Founder: matcher.Founder{
			ID:   "f_accuknox_rahul",
			Name: "Rahul Jadhav",
			Hooks: []string{
				"Created KubeArmor using eBPF and Linux Security Modules for inline container enforcement",
				"Bridges kernel-level syscall telemetry with Kubernetes zero-trust runtime policy automation",
			},
		},
		Startup: matcher.Startup{
			ID:      "st_accuknox",
			Name:    "AccuKnox",
			Sector:  "Cybersecurity",
			Summary: "Zero Trust CNAPP and runtime Kubernetes security platform powered by KubeArmor and eBPF.",
			Stack:   []string{"Go", "eBPF", "Linux", "Kubernetes"},
		},
		Tone: ToneDirectTechnical,
	}

	p := GroundedFallbackProvider{}
	v0, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("variant 0 failed: %v", err)
	}
	if !strings.Contains(v0.Body, "kubeguard-ebpf") {
		t.Fatalf("expected AccuKnox draft to pick kubeguard-ebpf over topmost campus-notes-ui, got:\n%s", v0.Body)
	}

	req.Variant = 1
	v1, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("variant 1 failed: %v", err)
	}
	if v1.Body == v0.Body || v1.Subject == v0.Subject {
		t.Fatalf("expected Regenerate variant=1 to produce a distinct draft:\nv0=%s\nv1=%s", v0.Body, v1.Body)
	}
}

func TestGroundedFallbackProducesCleanShortDraftsAcrossTones(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Arjun Mehta",
			Education:   []string{"NIT Surathkal"},
			Skills:      []string{"Go", "eBPF", "ClickHouse", "OpenTelemetry"},
			TargetRoles: []string{"Systems Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "walwatch-ebpf",
					Summary: "Low-overhead syscall and MQTT packet tracer in eBPF and Go",
					Tech:    []string{"Go", "eBPF", "OpenTelemetry"},
				},
			},
		},
		Founder: matcher.Founder{
			ID:   "f_signoz_pranay",
			Name: "Pranay Prateek",
			Role: "Co-Founder & CEO",
			Hooks: []string{
				"Built SigNoz open-source observability in Go and ClickHouse as a lightweight OpenTelemetry-native Datadog alternative",
			},
		},
		Startup: matcher.Startup{
			ID:     "st_signoz",
			Name:   "SigNoz",
			Sector: "DevTools & Infra",
			Stack:  []string{"Go", "ClickHouse", "OpenTelemetry"},
		},
	}

	provider := GroundedFallbackProvider{}
	terms := ExpectedGroundingTerms(req)

	for _, tone := range []string{ToneDirectTechnical, ToneWarmPeer, ToneShort3Liner} {
		req.Tone = tone
		out, err := provider.Generate(context.Background(), req)
		if err != nil {
			t.Fatalf("Generate(%s) failed: %v", tone, err)
		}
		lint := Lint(out.Subject, out.Body, terms)
		if !lint.OK {
			t.Fatalf("draft for tone %s failed lint: warnings=%v banned=%v body=%q",
				tone, lint.Warnings, lint.BannedHits, out.Body)
		}
		if lint.WordCount > 110 {
			t.Fatalf("draft for tone %s exceeded 110 words: %d", tone, lint.WordCount)
		}
	}
}

func TestGroundedFallbackSanitizesBrokenProjectSummaryAndDashes(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Devanshi Nair",
			Skills:      []string{"Go", "eBPF", "Linux"},
			TargetRoles: []string{"Systems Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "cbox-oci –",
					Summary: "– Minimal OCI runtime (Linux namespaces, cgroups v2, AppArmor) built for isolated sandboxes with automated benchmarking and custom seccomp rules for the",
					Tech:    []string{"Go", "Linux"},
				},
			},
		},
		Founder: matcher.Founder{
			ID:    "f_accuknox_rahul",
			Name:  "Rahul Jadhav",
			Hooks: []string{"Created KubeArmor using eBPF and Linux Security Modules"},
		},
		Startup: matcher.Startup{
			ID:     "st_accuknox",
			Name:   "AccuKnox",
			Sector: "Cybersecurity",
			Stack:  []string{"Go", "eBPF", "Linux"},
		},
	}

	out, err := GroundedFallbackProvider{}.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if strings.Contains(out.Body, "–)") || strings.Contains(out.Body, "for the)") || strings.Contains(out.Body, "cbox-oci –") {
		t.Fatalf("draft contains malformed punctuation/fragment:\n%s", out.Body)
	}
	if strings.Count(out.Body, "(") != strings.Count(out.Body, ")") {
		t.Fatalf("draft has unbalanced parentheses:\n%s", out.Body)
	}
}

func TestContainerProjectBeatsIoTForAccuKnoxAndCleanSignOffNoCliche(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Adrish Bora",
			Education:   []string{"B.Tech CS"},
			Skills:      []string{"Go", "Linux", "AppArmor", "MQTT"},
			TargetRoles: []string{"Systems Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "Xomoi-Core (Docs)",
					Summary: "Single-binary MQTT telemetry hub for ESP32 IoT edge fleets (with SQLite).",
					Tech:    []string{"Go", "MQTT"},
				},
				{
					Name:    "Silo",
					Summary: "Rootless Linux container sandbox mitigating container breakout PoCs with AppArmor and cgroups v2.",
					Tech:    []string{"Go", "Linux", "AppArmor"},
				},
			},
		},
		Founder: matcher.Founder{
			ID:   "f_accuknox_rahul",
			Name: "Rahul Jadhav",
			Hooks: []string{
				"Created KubeArmor using eBPF and Linux Security Modules (AppArmor/SELinux/BPFLSM) for inline container enforcement",
			},
		},
		Startup: matcher.Startup{
			ID:     "st_accuknox",
			Name:   "AccuKnox",
			Sector: "Cybersecurity",
			Stack:  []string{"Go", "eBPF", "Linux", "Kubernetes", "Security"},
		},
	}

	p := GroundedFallbackProvider{}
	for _, tone := range []string{ToneDirectTechnical, ToneWarmPeer, ToneShort3Liner} {
		for _, v := range []int{0, 1, 2} {
			req.Tone = tone
			req.Variant = v
			out, err := p.Generate(context.Background(), req)
			if err != nil {
				t.Fatalf("Generate(tone=%s, v=%d): %v", tone, v, err)
			}
			if v == 0 && !strings.Contains(out.Body, "Silo") {
				t.Fatalf("expected Silo (container/AppArmor) to beat Xomoi-Core for AccuKnox, got:\n%s", out.Body)
			}
			if strings.Contains(out.Body, "I've been following") || strings.Contains(out.Body, "Following ") {
				t.Fatalf("draft contained cliché intro (%s v=%d):\n%s", tone, v, out.Body)
			}
			if strings.Contains(out.Subject, "(Docs)") || strings.Contains(out.Body, "(Docs)") || strings.Contains(out.Body, "))") {
				t.Fatalf("draft leaked UI badge or double parens (%s v=%d): subj=%q body=%q", tone, v, out.Subject, out.Body)
			}
			if !strings.HasSuffix(out.Body, "Best,\nAdrish Bora") {
				t.Fatalf("expected 'Best,\\nAdrish Bora' sign-off (%s v=%d), got:\n%s", tone, v, out.Body)
			}
		}
	}
}

func TestAll96CuratedTemplatesPassLinterWordBoundsAndUniqueness(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Adrish Bora",
			Education:   []string{"B.Tech CS, IIT Guwahati"},
			Companies:   []string{"Innect Technologies — Backend Intern"},
			Skills:      []string{"Go", "Linux", "AppArmor", "Kubernetes", "eBPF"},
			TargetRoles: []string{"Systems Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "Silo",
					Summary: "Rootless Linux container sandbox isolating workloads with AppArmor and cgroups v2.",
					Tech:    []string{"Go", "Linux", "AppArmor"},
				},
			},
		},
		Founder: matcher.Founder{
			ID:   "f_accuknox_rahul",
			Name: "Rahul Jadhav",
			Hooks: []string{
				"Created KubeArmor using eBPF and Linux Security Modules for inline container enforcement",
				"Bridges kernel-level syscall telemetry with Kubernetes zero-trust runtime policy automation",
			},
		},
		Startup: matcher.Startup{
			ID:     "st_accuknox",
			Name:   "AccuKnox",
			Sector: "Cybersecurity",
			Stack:  []string{"Go", "eBPF", "Linux", "Kubernetes", "Security"},
		},
	}

	p := GroundedFallbackProvider{}
	terms := ExpectedGroundingTerms(req)
	tones := []string{ToneDirectTechnical, ToneWarmPeer, ToneShort3Liner}
	lengths := []string{LengthCompact, LengthStandard}

	totalChecked := 0
	for _, tone := range tones {
		for _, length := range lengths {
			seenBodies := make(map[string]bool)
			for v := 0; v < TemplatesPerMode; v++ {
				req.Tone = tone
				req.Length = length
				req.Variant = v

				out, err := p.Generate(context.Background(), req)
				if err != nil {
					t.Fatalf("Generate(%s, %s, %d): %v", tone, length, v, err)
				}
				if out.TemplateIndex != v+1 || out.TemplateCount != TemplatesPerMode {
					t.Fatalf("expected TemplateIndex=%d/16, got %d/%d", v+1, out.TemplateIndex, out.TemplateCount)
				}

				lint := Lint(out.Subject, out.Body, terms)
				if !lint.OK || len(lint.BannedHits) > 0 {
					t.Fatalf("Template (%s, %s, #%d) failed linter: warnings=%v banned=%v body=%q",
						tone, length, v+1, lint.Warnings, lint.BannedHits, out.Body)
				}
				if length == LengthCompact && lint.WordCount > 70 {
					t.Fatalf("Compact template (%s, #%d) exceeded 70 words (%d): %q", tone, v+1, lint.WordCount, out.Body)
				}
				if length == LengthStandard && lint.WordCount > 115 {
					t.Fatalf("Standard template (%s, #%d) exceeded 115 words (%d): %q", tone, v+1, lint.WordCount, out.Body)
				}
				if strings.Count(out.Body, "(") != strings.Count(out.Body, ")") {
					t.Fatalf("Unmatched parens in (%s, %s, #%d): %q", tone, length, v+1, out.Body)
				}
				if !strings.HasSuffix(out.Body, "Best,\nAdrish Bora") {
					t.Fatalf("Missing clean sign-off in (%s, %s, #%d): %q", tone, length, v+1, out.Body)
				}
				if seenBodies[out.Body] {
					t.Fatalf("Duplicate template body in (%s, %s, #%d)", tone, length, v+1)
				}
				seenBodies[out.Body] = true
				totalChecked++
			}
		}
	}
	if totalChecked != 96 {
		t.Fatalf("expected 96 templates tested, got %d", totalChecked)
	}
}

func TestZeroStackOverlapNeverFabricatesStartupStackOrClaimsOverlap(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Ananya Verma",
			Skills:      []string{}, // Empty candidate skills!
			TargetRoles: []string{"Backend Engineering Intern"},
			Projects: []profile.Project{
				{Name: "LedgerSync", Summary: "Built deterministic transaction reconciliation workers in Python and PostgreSQL."},
			},
		},
		Founder: matcher.Founder{
			ID:    "f_accuknox_rahul",
			Name:  "Rahul Jadhav",
			Hooks: []string{"Created KubeArmor using eBPF and Linux Security Modules"},
		},
		Startup: matcher.Startup{
			ID:     "st_accuknox",
			Name:   "AccuKnox",
			Sector: "Cybersecurity",
			Stack:  []string{"Go", "eBPF", "Kubernetes"},
		},
		Tone: ToneDirectTechnical,
	}

	for v := 0; v < TemplatesPerMode; v++ {
		req.Variant = v
		out, err := GroundedFallbackProvider{}.Generate(context.Background(), req)
		if err != nil {
			t.Fatalf("Generate v=%d: %v", v, err)
		}
		low := strings.ToLower(out.Body)
		if strings.Contains(low, "stack overlap") || strings.Contains(low, "direct overlap") || strings.Contains(low, "overlap with") ||
			strings.Contains(low, "production code in go") || strings.Contains(low, "daily with go") || strings.Contains(low, "code in go, ebpf") {
			t.Fatalf("template #%d fabricated startup stack or false overlap:\n%s", v+1, out.Body)
		}
		if strings.Contains(out.Body, "  ") {
			t.Fatalf("template #%d contains double spaces from empty credSuffix:\n%s", v+1, out.Body)
		}
	}
}

func TestNoSplitParenInCompanyOrDanglingAdjectiveInSigNozCompact(t *testing.T) {
	req := DraftRequest{
		Profile: profile.Profile{
			Name:        "Arjun Mehta",
			Companies:   []string{"FOSSEE Systems Lab (Summer Research Intern)"},
			Skills:      []string{"Go", "Linux", "Docker"},
			TargetRoles: []string{"Systems Engineering Intern"},
			Projects: []profile.Project{
				{
					Name:    "cbox-runtime",
					Summary: "Minimal OCI-compatible container runtime written in Go and C using Linux namespaces, cgroups v2, and pivot_root isolation",
					Tech:    []string{"Go", "C", "Linux"},
				},
			},
		},
		Founder: matcher.Founder{
			ID:   "f_signoz_pranay",
			Name: "Pranay Prateek",
			Hooks: []string{
				"Built SigNoz open-source observability in Go and ClickHouse as a lightweight OpenTelemetry-native Datadog alternative",
			},
		},
		Startup: matcher.Startup{
			ID:     "st_signoz",
			Name:   "SigNoz",
			Sector: "DevTools & Infra",
			Stack:  []string{"Go", "ClickHouse", "OpenTelemetry", "Docker"},
		},
	}

	for _, length := range []string{LengthStandard, LengthCompact} {
		for _, tone := range []string{ToneDirectTechnical, ToneWarmPeer, ToneShort3Liner} {
			req.Length = length
			req.Tone = tone
			out, err := GroundedFallbackProvider{}.Generate(context.Background(), req)
			if err != nil {
				t.Fatalf("Generate(%s, %s): %v", tone, length, err)
			}
			if strings.Contains(out.Body, "(Summer.") || strings.Contains(out.Body, "(Summer ") {
				t.Fatalf("broken paren in company chip (%s/%s):\n%s", tone, length, out.Body)
			}
			if strings.Contains(out.Body, "as a lightweight.") || strings.Contains(out.Body, "for a.") || strings.Contains(out.Body, "in the.") {
				t.Fatalf("dangling trailing word (%s/%s):\n%s", tone, length, out.Body)
			}
			if strings.Count(out.Body, "(") != strings.Count(out.Body, ")") {
				t.Fatalf("unbalanced parens (%s/%s):\n%s", tone, length, out.Body)
			}
			lint := Lint(out.Subject, out.Body, ExpectedGroundingTerms(req))
			if !lint.OK {
				t.Fatalf("lint failed (%s/%s): %+v\n%s", tone, length, lint, out.Body)
			}
		}
	}
}

func TestZeroExperienceAll96TemplatesCleanAndOllamaVRAMCapLogging(t *testing.T) {
	baseCases := []struct {
		name      string
		education []string
	}{
		{name: "WithEducationZeroCompanies", education: []string{"B.Tech Computer Science, NIT Patna"}},
		{name: "NoEducationZeroCompanies", education: []string{}},
	}

	tones := []string{ToneDirectTechnical, ToneWarmPeer, ToneShort3Liner}
	lengths := []string{LengthCompact, LengthStandard}

	for _, bc := range baseCases {
		t.Run(bc.name, func(t *testing.T) {
			req := DraftRequest{
				Profile: profile.Profile{
					Name:        "Vidhan Kumar Singh",
					Education:   bc.education,
					Companies:   []string{},
					Skills:      []string{"C++", "OpenGL", "Python", "Docker"},
					TargetRoles: []string{"Systems Engineering Intern"},
					Projects: []profile.Project{
						{
							Name:    "AetherEngine",
							Summary: "Architected physically based 3D renderer in C++ and OpenGL with deferred shading.",
							Tech:    []string{"C++", "OpenGL"},
						},
					},
				},
				Founder: matcher.Founder{
					ID:   "f_last9_nishant",
					Name: "Nishant Modak",
					Hooks: []string{
						"Scaled high-cardinality telemetry ingestion in Go and ClickHouse for engineering teams",
						"Built low-latency observability collectors deployed across Kubernetes clusters",
					},
				},
				Startup: matcher.Startup{
					ID:     "st_last9",
					Name:   "Last9",
					Sector: "DevTools & Infra",
					Stack:  []string{"Go", "ClickHouse", "Docker", "Kubernetes"},
				},
			}

			terms := ExpectedGroundingTerms(req)
			p := GroundedFallbackProvider{}
			checked := 0
			for _, tone := range tones {
				for _, length := range lengths {
					seenBodies := make(map[string]bool)
					for v := 0; v < TemplatesPerMode; v++ {
						req.Tone = tone
						req.Length = length
						req.Variant = v
						out, err := p.Generate(context.Background(), req)
						if err != nil {
							t.Fatalf("Generate(%s, %s, %d): %v", tone, length, v, err)
						}
						lint := Lint(out.Subject, out.Body, terms)
						if !lint.OK || len(lint.BannedHits) > 0 {
							t.Fatalf("Lint failed (%s, %s, #%d): %+v\n%s", tone, length, v+1, lint, out.Body)
						}
						low := strings.ToLower(out.Body)
						if strings.Contains(low, "previously at") || strings.Contains(out.Body, "at ,") ||
							strings.Contains(out.Body, "  ") || strings.Contains(out.Body, "and currently") ||
							strings.Contains(out.Body, "and across") {
							t.Fatalf("zero-experience template artifact (%s, %s, #%d):\n%s", tone, length, v+1, out.Body)
						}
						if strings.Count(out.Body, "(") != strings.Count(out.Body, ")") {
							t.Fatalf("unmatched parens (%s, %s, #%d):\n%s", tone, length, v+1, out.Body)
						}
						if seenBodies[out.Body] {
							t.Fatalf("duplicate body (%s, %s, #%d)", tone, length, v+1)
						}
						seenBodies[out.Body] = true
						checked++
					}
				}
			}
			if checked != 96 {
				t.Fatalf("expected 96 templates checked, got %d", checked)
			}
		})
	}

	t.Run("OllamaPayloadOptionsAndErrorBodyLogging", func(t *testing.T) {
		var captured struct {
			KeepAlive string         `json:"keep_alive"`
			Options   map[string]any `json:"options"`
		}
		errMsg := "model runner stopped unexpectedly: CUDA out of memory allocating 4.8 GiB VRAM " + strings.Repeat("Z", 220)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &captured)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(errMsg))
		}))
		defer srv.Close()

		var logBuf bytes.Buffer
		prevOut := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(prevOut)

		req := DraftRequest{
			Profile: profile.Profile{
				Name:      "Vidhan Kumar Singh",
				Skills:    []string{"C++", "Docker"},
				Projects:  []profile.Project{{Name: "AetherEngine", Summary: "Built 3D PBR renderer in C++."}},
				Companies: []string{},
			},
			Founder: matcher.Founder{ID: "f1", Name: "Pranay Prateek", Hooks: []string{"Built SigNoz observability"}},
			Startup: matcher.Startup{ID: "s1", Name: "SigNoz", Sector: "DevTools & Infra", Stack: []string{"Go", "Docker"}},
		}
		out := GenerateWithAutoFallback(context.Background(), req, srv.URL, "qwen2.5-coder:7b", true)
		if out.GenerationMode != "fallback" {
			t.Fatalf("expected fallback mode on HTTP 500, got %q", out.GenerationMode)
		}
		if captured.KeepAlive != "10m" {
			t.Fatalf("expected keep_alive=10m, got %q", captured.KeepAlive)
		}
		if numCtx, _ := captured.Options["num_ctx"].(float64); numCtx != 2048 {
			t.Fatalf("expected options.num_ctx=2048, got %+v", captured.Options)
		}
		if temp, _ := captured.Options["temperature"].(float64); temp != 0.4 {
			t.Fatalf("expected options.temperature=0.4, got %+v", captured.Options)
		}
		logged := logBuf.String()
		if !strings.Contains(logged, "CUDA out of memory") {
			t.Fatalf("expected first 200 chars of Ollama HTTP 500 body in log output, got %q", logged)
		}
		if strings.Count(logged, "Z") > 200 {
			t.Fatalf("expected error snippet capped at 200 chars in log output, got %q", logged)
		}
	})
}
