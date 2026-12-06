package profile

import (
	"strings"
	"testing"
)

func TestPopularResumeFormats(t *testing.T) {
	t.Run("1_Jakes_Resume_Overleaf", func(t *testing.T) {
		raw := `                     Rohan Deshmukh
   rohan.deshmukh@iitb.ac.in | github.com/rohand | +91 98111 22334

EDUCATION
Indian Institute of Technology Bombay                      Mumbai, India
B.Tech in Computer Science and Engineering                 Aug 2023 - May 2027

EXPERIENCE
Last9                                                      Bengaluru, India
Backend Engineering Intern                                 May 2025 - Jul 2025
• Built high-cardinality OpenTelemetry metric ingestion workers in Go and ClickHouse.
• Cut p99 query latency by 28% across Prometheus remote-write pipelines.

PROJECTS
• kvraft-go | Go, Raft, gRPC, Docker                       Jan 2025 - Mar 2025
  Implemented linearizable Raft consensus KV store with WAL snapshotting.
• ebpf-netmon | C, eBPF, Linux, SQLite                     Oct 2024 - Dec 2024
  Traced TCP retransmits per cgroup and persisted aggregates in SQLite WAL.

TECHNICAL SKILLS
Languages: Go, C, C++, Python, SQL
Technologies: Docker, Kubernetes, OpenTelemetry, ClickHouse, Linux`

		p := DeterministicParse(raw, ParseOverrides{})
		assertCore(t, "Jakes", p, "Rohan Deshmukh", "rohan.deshmukh@iitb.ac.in", 1, 2, []string{"Go", "eBPF", "ClickHouse", "Docker"})
	})

	t.Run("2_Deedy_TwoColumn_BBox", func(t *testing.T) {
		bboxXML := `<html><body><doc><page width="612" height="792">
<line xMin="170" yMin="28" xMax="440" yMax="50"><word xMin="170" yMin="28" xMax="260" yMax="50">ANANYA</word><word xMin="270" yMin="28" xMax="360" yMax="50">VERMA</word></line>
<line xMin="150" yMin="55" xMax="460" yMax="70"><word xMin="150" yMin="55" xMax="320" yMax="70">ananya@iiit.ac.in</word><word xMin="335" yMin="55" xMax="460" yMax="70">github.com/ananyav</word></line>
<line xMin="28" yMin="100" xMax="140" yMax="114"><word xMin="28" yMin="100" xMax="140" yMax="114">EDUCATION</word></line>
<line xMin="28" yMin="120" xMax="200" yMax="134"><word xMin="28" yMin="120" xMax="200" yMax="134">IIIT Hyderabad, B.Tech CS</word></line>
<line xMin="28" yMin="155" xMax="140" yMax="169"><word xMin="28" yMin="155" xMax="140" yMax="169">SKILLS</word></line>
<line xMin="28" yMin="175" xMax="195" yMax="189"><word xMin="28" yMin="175" xMax="195" yMax="189">Python, TypeScript, React</word></line>
<line xMin="28" yMin="193" xMax="195" yMax="207"><word xMin="28" yMin="193" xMax="195" yMax="207">FastAPI, PostgreSQL, RAG</word></line>
<line xMin="240" yMin="100" xMax="360" yMax="114"><word xMin="240" yMin="100" xMax="360" yMax="114">EXPERIENCE</word></line>
<line xMin="240" yMin="120" xMax="460" yMax="134"><word xMin="240" yMin="120" xMax="460" yMax="134">Sarvam AI — Applied AI Intern</word></line>
<line xMin="240" yMin="140" xMax="560" yMax="154"><word xMin="240" yMin="140" xMax="560" yMax="154">• Built FastAPI speech evaluation harness for Indic voice models.</word></line>
<line xMin="240" yMin="175" xMax="360" yMax="189"><word xMin="240" yMin="175" xMax="360" yMax="189">PROJECTS</word></line>
<line xMin="240" yMin="195" xMax="470" yMax="209"><word xMin="240" yMin="195" xMax="470" yMax="209">• ragbox | Python, FastAPI, PostgreSQL</word></line>
<line xMin="240" yMin="214" xMax="570" yMax="228"><word xMin="240" yMin="214" xMax="570" yMax="228">Hybrid BM25 + pgvector code search engine with React UI.</word></line>
</page></doc></body></html>`
		txt, err := ParseBBoxLayout([]byte(bboxXML))
		if err != nil {
			t.Fatalf("ParseBBoxLayout: %v", err)
		}
		p := DeterministicParse(txt, ParseOverrides{})
		assertCore(t, "Deedy", p, "Ananya Verma", "ananya@iiit.ac.in", 1, 1, []string{"Python", "FastAPI", "PostgreSQL", "RAG", "React"})
	})

	t.Run("3_AwesomeCV_RenderCV", func(t *testing.T) {
		raw := `Siddharth Rao
siddharth.rao@bits-pilani.ac.in  •  +91-9876501234  •  github.com/siddharthrao
SUMMARY
Final year CS student focusing on Kubernetes runtime security and Go microservices.

WORK EXPERIENCE
AccuKnox
Security Engineering Intern
• Extended KubeArmor eBPF policy enforcement for container file integrity.

KEY PROJECTS
• cilium-guard — Go, eBPF, Kubernetes
  Built real-time pod egress visualizer using Linux eBPF kprobes.

SKILLS
Languages: Go, C, Python
Infra: Docker, Kubernetes, Linux, eBPF`

		p := DeterministicParse(raw, ParseOverrides{})
		assertCore(t, "AwesomeCV", p, "Siddharth Rao", "siddharth.rao@bits-pilani.ac.in", 0, 1, []string{"Go", "eBPF", "Kubernetes", "Docker"})
		if len(p.Companies) == 0 || !strings.Contains(p.Companies[0], "AccuKnox") {
			t.Fatalf("expected AccuKnox in Companies, got %v", p.Companies)
		}
	})

	t.Run("4_Harvard_OCS_SingleColumn", func(t *testing.T) {
		raw := `Neha Kulkarni
neha.kulkarni@nitk.edu.in

EDUCATION
National Institute of Technology Karnataka, Surathkal             May 2027
B.Tech. in Information Technology

EXPERIENCE
Postman                                                    Bengaluru, India
Software Engineer Intern                                   Summer 2025
- Developed TypeScript API schema validator for GraphQL and REST workspaces.

PROJECTS
- schema-diff: Automated OpenAPI and GraphQL breaking-change detector in TypeScript and Node.js.

SKILLS & TECHNOLOGIES
TypeScript, Node.js, React, GraphQL, REST, PostgreSQL, Docker`

		p := DeterministicParse(raw, ParseOverrides{})
		assertCore(t, "Harvard", p, "Neha Kulkarni", "neha.kulkarni@nitk.edu.in", 1, 1, []string{"TypeScript", "Node.js", "GraphQL", "PostgreSQL"})
	})

	t.Run("5_IIT_NIT_Placement_Cell_CV", func(t *testing.T) {
		raw := `KARTHIK NAIR
Email: karthik.nair@iitm.ac.in | Roll No: CS23B042
ACADEMIC QUALIFICATIONS
B.Tech Computer Science, IIT Madras (CGPA: 8.94)
INTERNSHIPS
1. Hasura - Backend Intern (May 2025 - Jul 2025)
ACADEMIC PROJECTS
1. pg-lineage: SQL AST parser and column-level lineage tracer in Go and PostgreSQL.
2. tiny-vllm: Token batching proxy for local LLM inference in Python and FastAPI.
PROGRAMMING LANGUAGES
Go, Python, TypeScript, SQL, PostgreSQL, Docker
POSITIONS OF RESPONSIBILITY
Coordinator, WebOps Club, IIT Madras`

		p := DeterministicParse(raw, ParseOverrides{})
		assertCore(t, "IIT/NIT Placement", p, "Karthik Nair", "karthik.nair@iitm.ac.in", 1, 2, []string{"Go", "Python", "PostgreSQL", "FastAPI"})
		for _, s := range p.Skills {
			if strings.Contains(s, "Coordinator") || strings.Contains(s, "WebOps") {
				t.Fatalf("POSITIONS OF RESPONSIBILITY leaked into Skills: %v", p.Skills)
			}
		}
	})

	t.Run("6_GoogleDocs_Notion_Simple", func(t *testing.T) {
		raw := `Vikram Patel
vikram@example.dev

Education:
B.E. Computer Science, RVCE Bengaluru (2023-2027)

Experience:
Composio – Product Engineering Intern

Projects:
AgentMesh – Built an OAuth tool-calling gateway in TypeScript, SvelteKit, and PostgreSQL for LLM agents.

Skills: TypeScript, SvelteKit, Node.js, Python, FastAPI, PostgreSQL, LLM Agents`

		p := DeterministicParse(raw, ParseOverrides{})
		assertCore(t, "GoogleDocs/Notion", p, "Vikram Patel", "vikram@example.dev", 1, 1, []string{"TypeScript", "SvelteKit", "PostgreSQL", "LLM Agents"})
	})

	t.Run("7_FlowCV_Canva_TwoColumn_BBox", func(t *testing.T) {
		bboxXML := `<html><body><doc><page width="595" height="842">
<line xMin="40" yMin="35" xMax="260" yMax="58"><word xMin="40" yMin="35" xMax="140" yMax="58">DIVYA</word><word xMin="150" yMin="35" xMax="260" yMax="58">SHETTY</word></line>
<line xMin="40" yMin="62" xMax="320" yMax="76"><word xMin="40" yMin="62" xMax="320" yMax="76">divya.shetty@vit.ac.in</word></line>
<line xMin="30" yMin="115" xMax="145" yMax="130"><word xMin="30" yMin="115" xMax="145" yMax="130">CORE SKILLS</word></line>
<line xMin="30" yMin="136" xMax="185" yMax="150"><word xMin="30" yMin="136" xMax="185" yMax="150">Rust, Go, C++, MQTT</word></line>
<line xMin="30" yMin="154" xMax="185" yMax="168"><word xMin="30" yMin="154" xMax="185" yMax="168">Linux, Embedded, ROS2</word></line>
<line xMin="30" yMin="190" xMax="145" yMax="205"><word xMin="30" yMin="190" xMax="145" yMax="205">EDUCATION</word></line>
<line xMin="30" yMin="210" xMax="185" yMax="224"><word xMin="30" yMin="210" xMax="185" yMax="224">B.Tech ECE, VIT Vellore</word></line>
<line xMin="230" yMin="115" xMax="390" yMax="130"><word xMin="230" yMin="115" xMax="390" yMax="130">WORK HISTORY</word></line>
<line xMin="230" yMin="136" xMax="470" yMax="150"><word xMin="230" yMin="136" xMax="470" yMax="150">NewSpace Research — Robotics Intern</word></line>
<line xMin="230" yMin="175" xMax="390" yMax="190"><word xMin="230" yMin="175" xMax="390" yMax="190">PERSONAL PROJECTS</word></line>
<line xMin="230" yMin="196" xMax="490" yMax="210"><word xMin="230" yMin="196" xMax="490" yMax="210">• swarm-link | Rust, MQTT, Embedded</word></line>
<line xMin="230" yMin="214" xMax="550" yMax="228"><word xMin="230" yMin="214" xMax="550" yMax="228">Low-latency telemetry mesh for autonomous drones on Linux.</word></line>
</page></doc></body></html>`
		txt, err := ParseBBoxLayout([]byte(bboxXML))
		if err != nil {
			t.Fatalf("ParseBBoxLayout: %v", err)
		}
		p := DeterministicParse(txt, ParseOverrides{})
		assertCore(t, "FlowCV/Canva", p, "Divya Shetty", "divya.shetty@vit.ac.in", 1, 1, []string{"Rust", "Go", "MQTT", "Embedded", "Linux"})
	})
}

func assertCore(t *testing.T, formatName string, p Profile, wantName, wantEmail string, minEdu, wantProjs int, wantSkills []string) {
	t.Helper()
	if p.Name != wantName {
		t.Errorf("[%s] Name = %q, want %q", formatName, p.Name, wantName)
	}
	if p.Email != wantEmail {
		t.Errorf("[%s] Email = %q, want %q", formatName, p.Email, wantEmail)
	}
	if len(p.Education) < minEdu {
		t.Errorf("[%s] Education len = %d (%v), want >= %d", formatName, len(p.Education), p.Education, minEdu)
	}
	if len(p.Projects) != wantProjs {
		t.Errorf("[%s] Projects len = %d (%+v), want %d", formatName, len(p.Projects), p.Projects, wantProjs)
	}
	skillSet := make(map[string]bool)
	for _, s := range p.Skills {
		skillSet[s] = true
	}
	for _, ws := range wantSkills {
		if !skillSet[ws] {
			t.Errorf("[%s] missing expected skill %q in %v", formatName, ws, p.Skills)
		}
	}
}
