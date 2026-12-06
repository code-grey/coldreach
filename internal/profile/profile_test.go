package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidatePDFMagicBytes(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
		wantErr error
	}{
		{name: "empty", payload: nil, wantErr: ErrInvalidPDFMagic},
		{name: "plain text disguised as pdf", payload: []byte("This is actually a text file"), wantErr: ErrInvalidPDFMagic},
		{name: "zip or docx magic", payload: []byte("PK\x03\x04fake-pdf"), wantErr: ErrInvalidPDFMagic},
		{name: "too large", payload: append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("a"), MaxPDFBytes)...), wantErr: ErrPDFTooLarge},
		{name: "valid header", payload: []byte("%PDF-1.7\n%valid"), wantErr: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePDFBytes(tc.payload)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidatePDFBytes() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestExtractPDFTextRejectsNonPDF(t *testing.T) {
	_, err := ExtractPDFText(context.Background(), []byte("<html>not a pdf</html>"))
	if !errors.Is(err, ErrInvalidPDFMagic) {
		t.Fatalf("expected ErrInvalidPDFMagic, got %v", err)
	}
}

func TestDeterministicParseExtractsCoreFacts(t *testing.T) {
	raw := `Priya Sharma
priya.sharma@nitk.edu.in
Education: B.Tech Computer Science, NIT Surathkal
Experience: Systems Intern at FOSSEE
Skills: Go, eBPF, Docker, Kubernetes, SQLite WAL, Linux
Projects:
1. netprobe-ebpf: Packet latency monitor built with Go, eBPF, and SQLite WAL
Interests: DevTools & Infra, Cybersecurity`

	prof := DeterministicParse(raw, ParseOverrides{
		TargetRoles:     []string{"Backend Intern"},
		ProudestProject: "cbox-oci: Lightweight container runtime in Go and Linux cgroups",
	})

	if prof.Name != "Priya Sharma" {
		t.Fatalf("expected name Priya Sharma, got %q", prof.Name)
	}
	if prof.Email != "priya.sharma@nitk.edu.in" {
		t.Fatalf("expected email extracted, got %q", prof.Email)
	}
	if len(prof.Skills) < 4 {
		t.Fatalf("expected multiple skills extracted, got %v", prof.Skills)
	}
	if len(prof.Projects) < 2 {
		t.Fatalf("expected proudest + parsed projects, got %v", prof.Projects)
	}
	if !strings.Contains(strings.ToLower(prof.Projects[0].Name+prof.Projects[0].Summary), "cbox") {
		t.Fatalf("expected proudest project prioritized, got %+v", prof.Projects[0])
	}
}

func TestDeterministicParseNoSubstringFalsePositives(t *testing.T) {
	// "JavaScript" must not match "Java"; "Interests" must not match "REST";
	// "MongoDB" + "Django" must not match "Go"; "trusted storage" must not match "Rust" or "RAG";
	// "flaws" must not match "AWS".
	raw := `Resume
Rohan Kulkarni
Skills: Languages: JavaScript, Python, MongoDB, Django
Projects:
1. store-check: Trusted storage audit tool with zero flaws
Interests: Web Engineering`

	prof := DeterministicParse(raw, ParseOverrides{})
	if prof.Name != "Rohan Kulkarni" {
		t.Fatalf("expected name Rohan Kulkarni after Resume header, got %q", prof.Name)
	}
	forbidden := map[string]bool{"Java": true, "REST": true, "Go": true, "Rust": true, "RAG": true, "AWS": true}
	for _, s := range prof.Skills {
		if forbidden[s] {
			t.Fatalf("false positive skill %q extracted from %v", s, prof.Skills)
		}
	}
	for _, r := range prof.TargetRoles {
		if strings.Contains(r, "Systems") {
			t.Fatalf("false positive Systems target role inferred from MongoDB/Django: %v", prof.TargetRoles)
		}
	}
}

func TestDeterministicParseProjectsDashesURLsAndTrailingSections(t *testing.T) {
	raw := `Aarav Sen
Projects:
1. cbox-oci — Minimal OCI runtime in Go and Linux
2. https://github.com/aarav/netprobe — Packet tracer in eBPF
Achievements:
Finalist at National Systems Hackathon 2025`

	prof := DeterministicParse(raw, ParseOverrides{})
	if len(prof.Projects) != 2 {
		t.Fatalf("expected exactly 2 projects (Achievements must not leak into Projects), got %d: %+v", len(prof.Projects), prof.Projects)
	}
	if prof.Projects[0].Name != "cbox-oci" {
		t.Fatalf("expected em-dash project name cbox-oci, got %q", prof.Projects[0].Name)
	}
	if prof.Projects[1].Name == "https" {
		t.Fatalf("project name split on URL scheme https: %+v", prof.Projects[1])
	}
}

func TestDeterministicParseRealisticPDFLayoutResume(t *testing.T) {
	raw := `                     ARJUN SHARMA
    arjun.sharma@iitb.ac.in | github.com/arjunsharma | +91 98765 43210

EDUCATION
Indian Institute of Technology Bombay                      Mumbai, India
B.Tech. in Computer Science and Engineering (CPI: 9.1/10)  2023 - 2027

EXPERIENCE
Razorpay                                                   Bengaluru, India
Software Engineering Intern                                May 2025 - Jul 2025
• Built high-throughput webhook retry workers in Go and Kafka reducing p99 latency by 35%.
• Containerized microservice integration tests using Docker and PostgreSQL.

SELECTED PROJECTS
• cbox-runtime | Go, Linux Namespaces, cgroups v2          Jan 2025 - Mar 2025
  Implemented an OCI-compatible container runtime from scratch with rootfs isolation.
  Added seccomp syscall filtering and bridge networking.

• LogPulse | TypeScript, React, ClickHouse                 Oct 2024 - Dec 2024
  Built a real-time log tailing dashboard with WebSocket streaming and regex search.

TECHNICAL SKILLS
Languages: Go, C++, Python, TypeScript, SQL
Frameworks & Infra: Docker, Kubernetes, PostgreSQL, Kafka, React`

	prof := DeterministicParse(raw, ParseOverrides{})

	if prof.Name != "Arjun Sharma" {
		t.Fatalf("expected Title-Cased Arjun Sharma, got %q", prof.Name)
	}
	if prof.Email != "arjun.sharma@iitb.ac.in" {
		t.Fatalf("expected email extracted, got %q", prof.Email)
	}
	if len(prof.Education) != 2 || strings.Contains(prof.Education[0], "Mumbai") || strings.Contains(prof.Education[1], "2027") {
		t.Fatalf("expected clean education lines without right-column city/dates, got %v", prof.Education)
	}
	if len(prof.Companies) != 1 || prof.Companies[0] != "Razorpay — Software Engineering Intern" {
		t.Fatalf("expected paired Razorpay — Software Engineering Intern chip, got %d: %v", len(prof.Companies), prof.Companies)
	}
	if len(prof.Projects) != 2 {
		t.Fatalf("expected 2 grouped projects (not 5 fragmented lines), got %d: %+v", len(prof.Projects), prof.Projects)
	}
	if prof.Projects[0].Name != "cbox-runtime" || !strings.Contains(prof.Projects[0].Summary, "OCI-compatible") || !strings.Contains(prof.Projects[0].Summary, "seccomp") {
		t.Fatalf("expected cbox-runtime multi-line summary merged cleanly, got %+v", prof.Projects[0])
	}
	if prof.Projects[1].Name != "LogPulse" || !strings.Contains(prof.Projects[1].Summary, "WebSocket") {
		t.Fatalf("expected LogPulse summary merged cleanly, got %+v", prof.Projects[1])
	}
}

func TestParseBBoxLayoutDeinterleavesTwoColumnResume(t *testing.T) {
	// Simulates Poppler pdftotext -bbox-layout XHTML for a 2-column Canva/Deedy resume:
	// Full-width top header, Left column (Skills + Education), Right column (Experience + Projects).
	bboxXML := `<html><body><doc>
  <page width="600" height="800">
    <flow>
      <block>
        <line xMin="160" yMin="30" xMax="440" yMax="50"><word xMin="160" yMin="30" xMax="230" yMax="50">KAVYA</word><word xMin="240" yMin="30" xMax="310" yMax="50">MENON</word></line>
        <line xMin="150" yMin="56" xMax="460" yMax="70"><word xMin="150" yMin="56" xMax="310" yMax="70">kavya.menon@nitc.ac.in</word><word xMin="320" yMin="56" xMax="460" yMax="70">github.com/kavyamenon</word></line>
      </block>
      <block>
        <line xMin="30" yMin="110" xMax="120" yMax="124"><word xMin="30" yMin="110" xMax="120" yMax="124">EDUCATION</word></line>
        <line xMin="30" yMin="130" xMax="185" yMax="144"><word xMin="30" yMin="130" xMax="185" yMax="144">NIT Calicut, B.Tech CSE</word></line>
        <line xMin="30" yMin="170" xMax="160" yMax="184"><word xMin="30" yMin="170" xMax="160" yMax="184">TECHNICAL SKILLS</word></line>
        <line xMin="30" yMin="190" xMax="190" yMax="204"><word xMin="30" yMin="190" xMax="190" yMax="204">Go, eBPF, Docker, Linux</word></line>
        <line xMin="30" yMin="210" xMax="190" yMax="224"><word xMin="30" yMin="210" xMax="190" yMax="224">Kubernetes, SQLite, C</word></line>
      </block>
      <block>
        <line xMin="240" yMin="110" xMax="360" yMax="124"><word xMin="240" yMin="110" xMax="360" yMax="124">EXPERIENCE</word></line>
        <line xMin="240" yMin="130" xMax="420" yMax="144"><word xMin="240" yMin="130" xMax="420" yMax="144">SigNoz Open Source Fellow</word></line>
        <line xMin="240" yMin="170" xMax="380" yMax="184"><word xMin="240" yMin="170" xMax="380" yMax="184">SELECTED PROJECTS</word></line>
        <line xMin="240" yMin="190" xMax="480" yMax="204"><word xMin="240" yMin="190" xMax="480" yMax="204">• tracekit | Go, eBPF, Linux</word></line>
        <line xMin="240" yMin="210" xMax="560" yMax="224"><word xMin="240" yMin="210" xMax="560" yMax="224">Built zero-overhead syscall latency tracer for containers.</word></line>
      </block>
    </flow>
  </page>
</doc></body></html>`

	text, err := ParseBBoxLayout([]byte(bboxXML))
	if err != nil {
		t.Fatalf("ParseBBoxLayout failed: %v", err)
	}

	prof := DeterministicParse(text, ParseOverrides{})
	if prof.Name != "Kavya Menon" {
		t.Fatalf("expected Title-Cased Kavya Menon, got %q (text:\n%s)", prof.Name, text)
	}
	if prof.Email != "kavya.menon@nitc.ac.in" {
		t.Fatalf("expected email kavya.menon@nitc.ac.in, got %q", prof.Email)
	}
	if len(prof.Education) != 1 || !strings.Contains(prof.Education[0], "NIT Calicut") {
		t.Fatalf("expected clean education after column de-interleaving, got %v", prof.Education)
	}
	if len(prof.Companies) != 1 || !strings.Contains(prof.Companies[0], "SigNoz") {
		t.Fatalf("expected clean experience after column de-interleaving, got %v", prof.Companies)
	}
	if len(prof.Projects) != 1 || prof.Projects[0].Name != "tracekit" || !strings.Contains(prof.Projects[0].Summary, "syscall latency tracer") {
		t.Fatalf("expected grouped project tracekit, got %+v", prof.Projects)
	}
}

func TestDeterministicParseEducationCourseworkAndWrappedExperienceBullets(t *testing.T) {
	raw := `Aarav Mehta
aarav@iitg.ac.in

EDUCATION
IIT Guwahati — B.Tech in Computer Science and Engineering (2023 - 2027)
Relevant Coursework: Data Structures, Algorithms, Operating Systems,
DBMS, Computer Networks, Distributed Systems
CGPA: 8.85/10

EXPERIENCE
Razorpay                                              Bengaluru, India
Backend Engineering Intern                            May 2025 - Jul 2025
• Built high-throughput webhook retry queues in Go and Kafka that
  reduced p99 delivery latency across merchant endpoints by 34%
  during peak IPL traffic spikes.
• Migrated legacy PostgreSQL polling workers into event-driven
  consumers with idempotency keys and dead-letter queues.

FOSSEE Lab                                            Mumbai, India
Systems Research Intern                               Dec 2024 - Feb 2025
` + "\uf0b7" + ` Implemented Linux cgroup v2 resource limits in Go for
  automated student submission sandboxes.
` + "\uf0b7" + ` Added SQLite WAL telemetry logging and Prometheus metrics.`

	prof := DeterministicParse(raw, ParseOverrides{})

	if len(prof.Education) != 1 {
		t.Fatalf("expected exactly 1 clean education chip (no coursework/CGPA pills), got %d: %v", len(prof.Education), prof.Education)
	}
	if len(prof.Companies) > 4 || len(prof.Companies) < 2 {
		t.Fatalf("expected 2-4 clean experience header chips (not wrapped bullet lines), got %d: %v", len(prof.Companies), prof.Companies)
	}
	for _, c := range prof.Companies {
		if strings.Contains(c, "IPL") || strings.Contains(c, "idempotency") || strings.Contains(c, "sandboxes") {
			t.Fatalf("wrapped bullet line leaked into Companies: %q", c)
		}
	}
}

func TestSkillSanitizationCompanyPairingAndProjectCleanup(t *testing.T) {
	raw := `Devanshi Nair
devanshi@iiitd.ac.in

EXPERIENCE
AccuKnox                                                   Bengaluru, India
Systems Engineering Intern                                 May 2025 - Jul 2025
• Built runtime policy telemetry pipelines.

OPEN SOURCE CONTRIBUTIONS
• Contributed eBPF probe fixes to KubeArmor and OpenTelemetry Collector.

PROJECTS
• cbox-oci — Minimal OCI container runtime (Go, Linux namespaces, cgroups v2, AppArmor) built for reproducible builds with automated test sandboxes and CI checks —
• netwatch – – Built packet latency profiler with eBPF and ClickHouse.

SKILLS
Languages: Go (Golang), Go, Python, TypeScript, C++
Tools: GitHub Actions (CI/CD), Docker, Kubernetes, Linux (Namespaces/AppArmor), PostgreSQL, Redis, ClickHouse, eBPF`

	prof := DeterministicParse(raw, ParseOverrides{})

	hasCICD := false
	goCount := 0
	for _, s := range prof.Skills {
		if strings.EqualFold(s, "Go") || strings.EqualFold(s, "Golang") {
			goCount++
		}
		if s == "CI/CD" {
			hasCICD = true
		}
		if strings.Contains(s, "(CI") || strings.Contains(s, "CD)") || strings.Contains(s, "AppArmor)") || strings.Contains(s, "(Namespaces") {
			t.Fatalf("broken parenthetical skill fragment leaked: %q in %v", s, prof.Skills)
		}
		if strings.Count(s, "(") != strings.Count(s, ")") {
			t.Fatalf("unbalanced parentheses in skill chip: %q", s)
		}
	}
	if goCount != 1 {
		t.Fatalf("expected deduplicated Go skill once, got count=%d in %v", goCount, prof.Skills)
	}
	if !hasCICD {
		t.Fatalf("expected intact CI/CD skill, got %v", prof.Skills)
	}

	// Verify >20 skills get capped cleanly to top 20.
	manySkillsRaw := `Devanshi Nair
SKILLS
Go, Rust, C, C++, Python, TypeScript, JavaScript, Java, React, SvelteKit, Next.js, Node.js, FastAPI, PostgreSQL, SQLite, ClickHouse, Redis, MongoDB, Kafka, Docker, Kubernetes, Helm, Linux, eBPF, OpenTelemetry, Prometheus, GraphQL, AWS`
	capped := DeterministicParse(manySkillsRaw, ParseOverrides{})
	if len(capped.Skills) != 20 {
		t.Fatalf("expected auto-extracted skills capped at 20, got %d: %v", len(capped.Skills), capped.Skills)
	}

	if len(prof.Companies) != 1 || prof.Companies[0] != "AccuKnox — Systems Engineering Intern" {
		t.Fatalf("expected paired 'AccuKnox — Systems Engineering Intern' without Open Source heading leakage, got %v", prof.Companies)
	}

	if len(prof.Projects) != 2 {
		t.Fatalf("expected 2 clean projects, got %d: %+v", len(prof.Projects), prof.Projects)
	}
	for _, p := range prof.Projects {
		if strings.HasSuffix(p.Summary, "—") || strings.HasSuffix(p.Summary, "–") || strings.HasPrefix(p.Summary, "–") {
			t.Fatalf("project summary has stray dash: %+v", p)
		}
		if strings.Count(p.Summary, "(") != strings.Count(p.Summary, ")") {
			t.Fatalf("project summary has unbalanced parens: %+v", p)
		}
	}
}

func TestWrappedSiloPDFProjectBadgesDatesAndTwoLineCompanyPairing(t *testing.T) {
	raw := `Adrish Bora
adrish@example.dev

EXPERIENCE
Innect Technologies Pvt. Ltd.                             Bengaluru, India
Winter Intern (Backend Team Lead)                         Jan - Feb 2026
• Built distributed Go ingestion workers and PostgreSQL audit logs.

PROJECTS
• Xomoi-Core (Docs) | Go, MQTT, ESP32                     Jun 2026 – Nov 2026
  Single-binary telemetry hub connecting edge sensors over MQTT and SQLite WAL

• Silo (GitHub) | Go, Linux, AppArmor, cgroups v2         2025 - Present
• Rootless Linux container sandbox isolating workloads (mitigating container
  breakout PoCs), OverlayFS rootfs layering, cgroups v2, achieving sub-12ms cold starts Jun`

	prof := DeterministicParse(raw, ParseOverrides{})

	if len(prof.Companies) != 1 || prof.Companies[0] != "Innect Technologies — Winter Intern (Backend Team Lead)" {
		t.Fatalf("expected paired company+role 'Innect Technologies — Winter Intern (Backend Team Lead)', got %v", prof.Companies)
	}

	if len(prof.Projects) != 2 {
		t.Fatalf("expected exactly 2 projects (Xomoi-Core & Silo), got %d: %+v", len(prof.Projects), prof.Projects)
	}
	if prof.Projects[0].Name != "Xomoi-Core" {
		t.Fatalf("expected (Docs) link badge stripped from project title, got %q", prof.Projects[0].Name)
	}
	if prof.Projects[1].Name != "Silo" {
		t.Fatalf("expected (GitHub) stripped and Silo intact, got %q", prof.Projects[1].Name)
	}
	siloSum := prof.Projects[1].Summary
	if strings.HasPrefix(siloSum, "breakout") || strings.HasSuffix(siloSum, "Jun") || strings.Contains(siloSum, "2026") {
		t.Fatalf("Silo summary leaked wrapped fragment or trailing date: %q", siloSum)
	}
	if strings.Count(siloSum, "(") != strings.Count(siloSum, ")") {
		t.Fatalf("Silo summary has unbalanced parens: %q", siloSum)
	}
	if !strings.Contains(siloSum, "breakout PoCs") {
		t.Fatalf("expected wrapped line 'breakout PoCs' joined cleanly into Silo summary, got %q", siloSum)
	}
}

func TestNoFalseEnglishSkillsFromProseAndInlineLinksDoNotBreakProjects(t *testing.T) {
	raw := `Rohan Mehta
rohan@example.dev

EDUCATION
B.Tech (C.S.E.), IIIT Hyderabad 2026

PROJECTS
• PulseStream | Kafka, Docker
  Built streaming metrics aggregator for the rest of the team with sub-10ms latency; ready to go to market.
  Links: https://github.com/rohan/pulsestream

• TraceKV | Rust, SQLite
  Embedded KV store supporting USB-C hardware security keys.`

	prof := DeterministicParse(raw, ParseOverrides{})
	for _, bad := range []string{"C", "REST", "Go"} {
		for _, s := range prof.Skills {
			if s == bad {
				t.Fatalf("false skill %q extracted from English/academic prose in %v", bad, prof.Skills)
			}
		}
	}
	if len(prof.Projects) != 2 || prof.Projects[0].Name != "PulseStream" || prof.Projects[1].Name != "TraceKV" {
		t.Fatalf("expected both PulseStream and TraceKV extracted despite inline Links line, got %+v", prof.Projects)
	}
}

func TestVidhanResumeZeroExperienceBulletlessProjectsWrappedURLsAndSkills(t *testing.T) {
	raw := `VIDHAN KUMAR SINGH
vidhan.singh@nitp.ac.in | github.com/vidhankumarsingh | +91 91234 56789

ACADEMIC BACKGROUND
National Institute of Technology Patna
B.Tech in Computer Science and Engineering (CGPA: 8.72/10)      2023 - 2027

TECHNICAL SKILLS
Languages: C++, C, C#, Python, JavaScript, TypeScript, SQL, HTML5, CSS3, Bash
Engines & Frameworks: OpenGL, GLSL, Godot, GDScript, React, Svelte, Node.js, FastAPI, Django, Flutter
Systems & Tools: Linux, Git, GitHub, CMake, Docker, Kubernetes, PostgreSQL, SQLite, Redis, PyTorch

TECHNICAL PROJECTS
AetherEngine | C++, OpenGL, GLSL, CMake    https://github.com/vidhan/aether-
engine
Architected a physically based 3D renderer with deferred shading and cascaded shadow maps.
Engineered custom GLSL compute shaders for volumetric lighting and PBR reflections.

VoxelCraft | Godot, GDScript, Python | github.com/vidhan/voxelcraft
Developed infinite procedural terrain chunk streaming with greedy meshing at 60 FPS.
Optimized world serialization pipelines with SQLite and published modular scene tooling.

PulseAPI | TypeScript, Node.js, FastAPI, PostgreSQL
Built distributed job runner and WebSocket dashboard using React and Docker.
Implemented Redis rate limiting and bash deployment scripts.`

	prof := DeterministicParse(raw, ParseOverrides{})

	if prof.Name != "Vidhan Kumar Singh" {
		t.Fatalf("expected Title-Cased name 'Vidhan Kumar Singh', got %q", prof.Name)
	}
	if len(prof.Companies) != 0 {
		t.Fatalf("expected companies: [] for zero-experience student, got %v", prof.Companies)
	}
	if len(prof.Education) < 1 {
		t.Fatalf("expected Academic Background education extracted, got %v", prof.Education)
	}

	if len(prof.Projects) != 3 {
		t.Fatalf("expected 3 projects from bulletless headers, got %d: %+v", len(prof.Projects), prof.Projects)
	}
	wantTitles := []string{"AetherEngine", "VoxelCraft", "PulseAPI"}
	for i, want := range wantTitles {
		if prof.Projects[i].Name != want {
			t.Fatalf("project[%d] Name = %q, want %q", i, prof.Projects[i].Name, want)
		}
		combined := strings.ToLower(prof.Projects[i].Name + " " + prof.Projects[i].Summary)
		if strings.Contains(combined, "http") || strings.Contains(combined, "github.com") || strings.HasPrefix(combined, "engine ") {
			t.Fatalf("project[%d] leaked URL or wrapped URL slug fragment: %+v", i, prof.Projects[i])
		}
		if strings.TrimSpace(prof.Projects[i].Summary) == "" || looksLikeTechTagList(prof.Projects[i].Summary) {
			t.Fatalf("project[%d] failed to capture action-verb summary: %+v", i, prof.Projects[i])
		}
	}

	// Verify expanded skills + C++/C#/C boundary precision (using a smaller subset line as well because auto-extract caps at 20).
	graphicsSkills := extractSkillsFromTextScoped("C++, C, C#, OpenGL, GLSL, Godot, GDScript, CMake, Bash, Git, GitHub, HTML5, CSS3, Svelte, Django, SQL", true)
	gotMap := map[string]bool{}
	for _, s := range graphicsSkills {
		gotMap[s] = true
	}
	for _, reqSkill := range []string{"C++", "C", "C#", "OpenGL", "GLSL", "Godot", "GDScript", "CMake", "Bash", "Git", "GitHub", "HTML5", "CSS3", "Svelte", "Django", "SQL"} {
		if !gotMap[reqSkill] {
			t.Fatalf("expected skill %q in extracted list %v", reqSkill, graphicsSkills)
		}
	}
	// Ensure C++ alone does not falsely emit C.
	cppOnly := extractSkillsFromTextScoped("C++, C#", true)
	for _, s := range cppOnly {
		if s == "C" {
			t.Fatalf("C++ / C# falsely emitted standalone C: %v", cppOnly)
		}
	}
}

func TestOllamaResumeParserSuccessAndFallbacks(t *testing.T) {
	resume := "VIDHAN KUMAR SINGH\nTECHNICAL SKILLS\nC++, OpenGL, Godot\nTECHNICAL PROJECTS\nAetherEngine | C++, OpenGL\nBuilt a 3D PBR renderer in C++ and OpenGL."

	t.Run("ValidJSONSuccessCapsInputAt6000Chars", func(t *testing.T) {
		longResume := resume + "\n" + strings.Repeat("x", 7000)
		var captured struct {
			KeepAlive string         `json:"keep_alive"`
			Format    string         `json:"format"`
			Options   map[string]any `json:"options"`
			Messages  []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawBody, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(rawBody, &captured)
			_, _ = w.Write([]byte(`{"message":{"content":"{\"name\":\"VIDHAN KUMAR SINGH\",\"headline\":\"Graphics & Systems Builder\",\"education\":[\"NIT Patna\"],\"companies\":[],\"skills\":[\"C++\",\"OpenGL\",\"Godot\"],\"projects\":[{\"name\":\"AetherEngine (https://github.com/vidhan/aether)\",\"summary\":\"Built a 3D PBR renderer at https://github.com/vidhan/aether in C++ and OpenGL.\",\"tech\":[\"C++\",\"OpenGL\"]}],\"target_roles\":[\"Graphics Intern\"],\"interests\":[\"DevTools & Infra\"]}"}}`))
		}))
		defer srv.Close()

		prof, mode := ParseProfile(context.Background(), longResume, ParseOverrides{}, srv.URL, "qwen2.5-coder:7b")
		if mode != "ollama" {
			t.Fatalf("expected parse_mode=ollama, got %q", mode)
		}
		if captured.KeepAlive != "10m" || captured.Format != "json" {
			t.Fatalf("unexpected ollama request envelope: %+v", captured)
		}
		if numCtx, _ := captured.Options["num_ctx"].(float64); numCtx != 2048 {
			t.Fatalf("expected num_ctx=2048, got %v", captured.Options)
		}
		if temp, _ := captured.Options["temperature"].(float64); temp != 0.1 {
			t.Fatalf("expected temperature=0.1, got %v", captured.Options)
		}
		if len(captured.Messages) < 2 || len([]rune(captured.Messages[1].Content)) > 6000 {
			t.Fatalf("expected user message capped at 6000 chars, got %d", len([]rune(captured.Messages[1].Content)))
		}
		if prof.Name != "Vidhan Kumar Singh" {
			t.Fatalf("expected Title-Cased Vidhan Kumar Singh, got %q", prof.Name)
		}
		if len(prof.Companies) != 0 {
			t.Fatalf("expected empty companies preserved, got %v", prof.Companies)
		}
		if len(prof.Projects) != 1 || strings.Contains(prof.Projects[0].Name+prof.Projects[0].Summary, "https://") {
			t.Fatalf("expected URLs stripped from Ollama projects, got %+v", prof.Projects)
		}
	})

	t.Run("MalformedOrEmptyJSONFallsBackToHeuristic", func(t *testing.T) {
		for _, payload := range []string{
			`{"message":{"content":"not-json-at-all"}}`,
			`{"message":{"content":"{\"name\":\"Vidhan\",\"skills\":[],\"projects\":[]}"}}`,
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(payload))
			}))
			prof, mode := ParseProfile(context.Background(), resume, ParseOverrides{}, srv.URL, "qwen2.5-coder:7b")
			srv.Close()
			if mode != "heuristic" {
				t.Fatalf("expected fallback to heuristic on %s, got %q", payload, mode)
			}
			if len(prof.Projects) == 0 || len(prof.Skills) == 0 {
				t.Fatalf("expected heuristic parser to populate projects and skills, got %+v", prof)
			}
		}
	})

	t.Run("ContextTimeoutFallsBackToHeuristic", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(120 * time.Millisecond)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		prof, mode := ParseProfile(ctx, resume, ParseOverrides{}, srv.URL, "qwen2.5-coder:7b")
		if mode != "heuristic" {
			t.Fatalf("expected heuristic fallback on timeout, got %q", mode)
		}
		if len(prof.Projects) != 1 || prof.Projects[0].Name != "AetherEngine" {
			t.Fatalf("expected heuristic project AetherEngine, got %+v", prof.Projects)
		}
	})
}
