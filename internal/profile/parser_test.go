package profile

import (
	"strings"
	"testing"
)

func TestSkillsAfterProjectsDoNotBleedMongoDBOrCategoriesIntoProjects(t *testing.T) {
	raw := `ROHAN SHARMA
rohan@example.dev

PROJECTS
• Silo | Go, Linux, AppArmor
  Built a rootless Linux container sandbox isolating workloads with seccomp and overlay rootfs.

• LogPulse | TypeScript, React, ClickHouse
  Developed real-time log tailing dashboard with WebSocket ingestion and regex query filtering.

TECHNICAL SKILLS
Databases: MongoDB, PostgreSQL
MongoDB
Languages: Go, TypeScript, Python
Tools: Docker, Kubernetes, Git

CERTIFICATIONS
AWS Certified Developer`

	prof := DeterministicParse(raw, ParseOverrides{})

	if len(prof.Projects) != 2 {
		t.Fatalf("expected exactly 2 real projects (no MongoDB/Databases leak), got %d: %+v", len(prof.Projects), prof.Projects)
	}
	for _, p := range prof.Projects {
		low := strings.ToLower(p.Name)
		if low == "mongodb" || low == "databases" || low == "languages" || low == "tools" {
			t.Fatalf("standalone skill/category leaked into Projects: %+v", p)
		}
	}
	if prof.Projects[0].Name != "Silo" || prof.Projects[1].Name != "LogPulse" {
		t.Fatalf("expected Silo and LogPulse intact, got %+v", prof.Projects)
	}

	// Verify standalone tech/category filter guard directly even without section headers.
	filtered := normalizeProjects([]Project{
		{Name: "MongoDB", Summary: "MongoDB"},
		{Name: "Databases", Summary: "MongoDB, PostgreSQL, Redis"},
		{Name: "Redis", Summary: "short"},
		{Name: "RealProj", Summary: "Built high-throughput stream router in Go."},
	})
	if len(filtered) != 1 || filtered[0].Name != "RealProj" {
		t.Fatalf("non-project filter guard failed: %+v", filtered)
	}
}
