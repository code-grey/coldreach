package drafter

import (
	"context"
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
