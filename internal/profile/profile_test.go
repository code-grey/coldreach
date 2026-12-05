package profile

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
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

	if prof.Name != "ARJUN SHARMA" {
		t.Fatalf("expected ARJUN SHARMA, got %q", prof.Name)
	}
	if prof.Email != "arjun.sharma@iitb.ac.in" {
		t.Fatalf("expected email extracted, got %q", prof.Email)
	}
	if len(prof.Education) != 2 || strings.Contains(prof.Education[0], "Mumbai") || strings.Contains(prof.Education[1], "2027") {
		t.Fatalf("expected clean education lines without right-column city/dates, got %v", prof.Education)
	}
	if len(prof.Companies) != 2 {
		t.Fatalf("expected 2 company/role chips (not bullet sentences), got %d: %v", len(prof.Companies), prof.Companies)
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
	if prof.Name != "KAVYA MENON" {
		t.Fatalf("expected KAVYA MENON, got %q (text:\n%s)", prof.Name, text)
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
