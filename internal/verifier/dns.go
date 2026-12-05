package verifier

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxWorkers       = 5
	PerDomainTimeout = 3 * time.Second
	SMTPProbeTimeout = 1500 * time.Millisecond
)

// Resolver abstracts DNS lookups for deterministic testing.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// SMTPProber abstracts port-25 handshake probing.
type SMTPProber interface {
	Probe(ctx context.Context, mxHost, email string) string
}

// VerifyRequest identifies a founder + domain check.
type VerifyRequest struct {
	FounderID   string
	FounderName string
	Domain      string
	DeepProbe   bool
}

// VerifyResult matches the POST /api/founders/{id}/verify contract.
type VerifyResult struct {
	Domain     string   `json:"domain"`
	MXProvider string   `json:"mx_provider"`
	MXHosts    []string `json:"mx_hosts"`
	SPF        bool     `json:"spf"`
	DMARC      bool     `json:"dmarc"`
	Patterns   []string `json:"patterns"`
	SMTPProbe  string   `json:"smtp_probe"`
	Confidence string   `json:"confidence"`
}

// Verifier executes bounded concurrent DNS/MX/SPF/DMARC checks and optional SMTP probes.
type Verifier struct {
	resolver   Resolver
	smtpProber SMTPProber
	sem        chan struct{}
}

// New creates a Verifier backed by net.DefaultResolver and a 5-worker semaphore.
func New() *Verifier {
	return &Verifier{
		resolver:   net.DefaultResolver,
		smtpProber: defaultSMTPProber{},
		sem:        make(chan struct{}, MaxWorkers),
	}
}

// NewWithDeps creates a Verifier with injectable DNS and SMTP dependencies.
func NewWithDeps(resolver Resolver, prober SMTPProber) *Verifier {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if prober == nil {
		prober = defaultSMTPProber{}
	}
	return &Verifier{
		resolver:   resolver,
		smtpProber: prober,
		sem:        make(chan struct{}, MaxWorkers),
	}
}

// Verify checks a single founder + domain respecting the bounded worker pool and 3s timeout.
func (v *Verifier) Verify(ctx context.Context, req VerifyRequest) VerifyResult {
	select {
	case v.sem <- struct{}{}:
		defer func() { <-v.sem }()
	case <-ctx.Done():
		return VerifyResult{
			Domain:     strings.ToLower(strings.TrimSpace(req.Domain)),
			MXProvider: "Unknown",
			MXHosts:    []string{},
			Patterns:   GenerateEmailPatterns(req.FounderName, req.Domain),
			SMTPProbe:  "skipped",
			Confidence: "mx_unverified",
		}
	}

	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	patterns := GenerateEmailPatterns(req.FounderName, domain)

	lookupCtx, cancel := context.WithTimeout(ctx, PerDomainTimeout)
	defer cancel()

	var (
		mxRecords []*net.MX
		mxErr     error
		txtRoot   []string
		txtDMARC  []string
		wg        sync.WaitGroup
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		mxRecords, mxErr = v.resolver.LookupMX(lookupCtx, domain)
	}()
	go func() {
		defer wg.Done()
		txtRoot, _ = v.resolver.LookupTXT(lookupCtx, domain)
	}()
	go func() {
		defer wg.Done()
		txtDMARC, _ = v.resolver.LookupTXT(lookupCtx, "_dmarc."+domain)
	}()
	wg.Wait()

	var mxHosts []string
	provider := "None"
	if mxErr == nil {
		mxHosts = extractSortedMXHosts(mxRecords)
		if len(mxHosts) > 0 {
			provider = ClassifyMXProvider(mxHosts)
		}
	} else {
		mxHosts = []string{}
	}

	spf := hasTXTPrefix(txtRoot, "v=spf1")
	dmarc := hasTXTPrefix(txtDMARC, "v=dmarc1")

	smtpProbe := "skipped"
	if req.DeepProbe {
		if len(mxHosts) == 0 || len(patterns) == 0 {
			smtpProbe = "no_mx_record"
		} else {
			smtpProbe = v.smtpProber.Probe(ctx, mxHosts[0], patterns[0])
		}
	}

	confidence := "mx_unverified"
	if len(mxHosts) > 0 {
		confidence = "mx_verified_pattern"
	}
	if smtpProbe == "smtp_accepted" {
		confidence = "smtp_verified"
	}

	return VerifyResult{
		Domain:     domain,
		MXProvider: provider,
		MXHosts:    mxHosts,
		SPF:        spf,
		DMARC:      dmarc,
		Patterns:   patterns,
		SMTPProbe:  smtpProbe,
		Confidence: confidence,
	}
}

// VerifyBatch runs concurrent verification across up to MaxWorkers (5) goroutines.
func (v *Verifier) VerifyBatch(ctx context.Context, reqs []VerifyRequest) []VerifyResult {
	results := make([]VerifyResult, len(reqs))
	var wg sync.WaitGroup
	for i, req := range reqs {
		wg.Add(1)
		go func(idx int, r VerifyRequest) {
			defer wg.Done()
			results[idx] = v.Verify(ctx, r)
		}(i, req)
	}
	wg.Wait()
	return results
}

var nonAlpha = regexp.MustCompile(`[^a-z]`)

// GenerateEmailPatterns builds the top 4 founder email permutations.
func GenerateEmailPatterns(founderName, domain string) []string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return []string{}
	}

	parts := strings.Fields(strings.ToLower(founderName))
	var clean []string
	for _, p := range parts {
		if c := nonAlpha.ReplaceAllString(p, ""); c != "" {
			if len(clean) == 0 && (c == "dr" || c == "mr" || c == "ms" || c == "mrs" || c == "prof") {
				continue
			}
			clean = append(clean, c)
		}
	}
	if len(clean) == 0 {
		return []string{"founder@" + domain}
	}

	first := clean[0]
	if len(clean) == 1 {
		return []string{
			first + "@" + domain,
			"hello@" + domain,
		}
	}

	last := clean[len(clean)-1]
	candidates := []string{
		fmt.Sprintf("%s@%s", first, domain),
		fmt.Sprintf("%s.%s@%s", first, last, domain),
		fmt.Sprintf("%c.%s@%s", first[0], last, domain),
		fmt.Sprintf("%s%c@%s", first, last[0], domain),
	}

	seen := make(map[string]bool, 4)
	out := make([]string, 0, 4)
	for _, c := range candidates {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// ClassifyMXProvider maps MX hostnames to common workspace mail providers.
func ClassifyMXProvider(hosts []string) string {
	if len(hosts) == 0 {
		return "None"
	}
	joined := strings.ToLower(strings.Join(hosts, " "))
	switch {
	case strings.Contains(joined, "google") || strings.Contains(joined, "googlemail") || strings.Contains(joined, "aspmx.l"):
		return "Google Workspace"
	case strings.Contains(joined, "outlook.com") || strings.Contains(joined, "protection.outlook"):
		return "Microsoft 365"
	case strings.Contains(joined, "zoho"):
		return "Zoho"
	case strings.Contains(joined, "protonmail") || strings.Contains(joined, "proton.ch"):
		return "Proton"
	default:
		return "Custom"
	}
}

func extractSortedMXHosts(records []*net.MX) []string {
	if len(records) == 0 {
		return []string{}
	}
	sorted := make([]*net.MX, len(records))
	copy(sorted, records)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Pref != sorted[j].Pref {
			return sorted[i].Pref < sorted[j].Pref
		}
		return sorted[i].Host < sorted[j].Host
	})
	hosts := make([]string, 0, len(sorted))
	for _, r := range sorted {
		h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Host)), ".")
		if h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func hasTXTPrefix(records []string, prefix string) bool {
	lowPrefix := strings.ToLower(prefix)
	for _, r := range records {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), lowPrefix) {
			return true
		}
	}
	return false
}

type defaultSMTPProber struct{}

func (defaultSMTPProber) Probe(ctx context.Context, mxHost, email string) string {
	deadline := time.Now().Add(SMTPProbeTimeout)
	probeCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	d := net.Dialer{Timeout: SMTPProbeTimeout}
	conn, err := d.DialContext(probeCtx, "tcp", net.JoinHostPort(mxHost, "25"))
	if err != nil {
		return "port_25_blocked"
	}
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, mxHost)
	if err != nil {
		_ = conn.Close()
		return "port_25_blocked"
	}
	defer func() { _ = client.Close() }()

	if err := client.Hello("coldreach.local"); err != nil {
		return "port_25_blocked"
	}
	if err := client.Mail("probe@coldreach.local"); err != nil {
		return "smtp_handshake_rejected"
	}
	if err := client.Rcpt(email); err != nil {
		return "smtp_rcpt_rejected"
	}
	return "smtp_accepted"
}
