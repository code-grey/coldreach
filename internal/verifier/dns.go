package verifier

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxWorkers        = 5
	PerDomainTimeout  = 3 * time.Second
	GitHubAPITimeout  = 3 * time.Second
	GitHubAtomTimeout = 3 * time.Second
	HNAlgoliaTimeout  = 2500 * time.Millisecond
	GravatarTimeout   = 2500 * time.Millisecond
	MetadataTimeout   = 2500 * time.Millisecond
	WKDTimeout        = 2 * time.Second
	ProtonPKSTimeout  = 2500 * time.Millisecond
	OpenPGPTimeout    = 2500 * time.Millisecond
	SMTPProbeTimeout  = 1500 * time.Millisecond
	maxMetadataBytes  = 32 << 10
	maxGitHubBytes    = 512 << 10
	maxAtomBytes      = 128 << 10
	maxPatchBytes     = 2048
	maxHNBytes        = 512 << 10
	defaultGitHubBase = "https://api.github.com"
	defaultGitHubWeb  = "https://github.com"
	defaultHNBase     = "https://hn.algolia.com"
	defaultGravatar   = "https://gravatar.com"
	defaultProtonPKS  = "https://api.protonmail.ch"
	defaultOpenPGP    = "https://keys.openpgp.org"
)

// Monotonic confidence lattice constants (ordered highest -> lowest).
const (
	ConfVerifiedCryptoHTTPS     = "verified_crypto_https"
	ConfVerifiedSMTPDeliverable = "verified_smtp_deliverable"
	ConfDiscoveredDirect        = "discovered_direct"
	ConfVerifiedGravatarHTTP    = "verified_gravatar_https"
	ConfPatternConfirmedMX      = "pattern_confirmed_mx"
	ConfMXInferredPattern       = "mx_inferred_pattern"
	ConfUnverifiedNoMX          = "unverified_no_mx"
)

// Process-level default breakers (kept for backwards-compatible ResetCircuitBreakers tests;
// each Verifier also owns isolated per-instance breakers).
var (
	githubAPIRateLimitedUntil atomic.Int64
	gravatarRateLimitedUntil  atomic.Int64
)

// ResetCircuitBreakers clears in-process rate-limit circuit breakers (used in tests).
func ResetCircuitBreakers() {
	githubAPIRateLimitedUntil.Store(0)
	gravatarRateLimitedUntil.Store(0)
}

func breakerOpen(b *atomic.Int64) bool {
	until := b.Load()
	return until > 0 && time.Now().UnixNano() < until
}

func tripBreaker(b *atomic.Int64, dur time.Duration) {
	b.Store(time.Now().Add(dur).UnixNano())
}

// Resolver abstracts DNS lookups for deterministic testing.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// SMTPProber abstracts port-25 handshake probing.
type SMTPProber interface {
	Probe(ctx context.Context, mxHost, email string) string
}

// SMTPMultiProber optionally supports single-socket RSET verification across candidate patterns.
type SMTPMultiProber interface {
	ProbeCandidates(ctx context.Context, mxHost, canary string, candidates []string) (status, verifiedEmail string)
}

// HTTPDoer abstracts bounded HTTP fetches for testable HTTPS discovery stages.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// TraceStep captures execution status for one stage of the verification funnel.
type TraceStep struct {
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	DurationMs int64  `json:"duration_ms"`
}

// VerifyRequest identifies a founder + domain verification job.
type VerifyRequest struct {
	FounderID     string
	FounderName   string
	GitHubHandle  string
	StartupStage  string
	SourceURL     string
	Domain        string
	SiblingFormat string
	DeepProbe     bool
	Force         bool
}

// VerifyResult captures complete verification facts, trace steps, and masked hits.
type VerifyResult struct {
	Domain          string      `json:"domain"`
	MXProvider      string      `json:"mx_provider"`
	MXHosts         []string    `json:"mx_hosts"`
	SPF             bool        `json:"spf"`
	DMARC           bool        `json:"dmarc"`
	TLSRPT          bool        `json:"tlsrpt"`
	Patterns        []string    `json:"patterns"`
	DiscoveredEmail string      `json:"discovered_email,omitempty"`
	PatternSource   string      `json:"pattern_source,omitempty"`
	InferredFormat  string      `json:"inferred_format,omitempty"`
	GravatarHit     string      `json:"gravatar_hit,omitempty"`
	WKDHit          string      `json:"wkd_hit,omitempty"`
	ProtonHit       string      `json:"proton_hit,omitempty"`
	OpenPGPHit      string      `json:"openpgp_hit,omitempty"`
	HNEmails        []string    `json:"hn_emails,omitempty"`
	MetadataEmails  []string    `json:"metadata_emails,omitempty"`
	SMTPProbe       string      `json:"smtp_probe"`
	Confidence      string      `json:"confidence"`
	Cached          bool        `json:"cached,omitempty"`
	VerifiedAt      string      `json:"verified_at,omitempty"`
	Trace           []TraceStep `json:"trace"`
}

// VerifierOptions configures injectable endpoints and clients for deterministic testing.
type VerifierOptions struct {
	Resolver      Resolver
	SMTPProber    SMTPProber
	HTTPDoer      HTTPDoer
	GitHubAPIBase   string
	GitHubWebBase   string
	HNAPIBase       string
	GravatarBase    string
	GravatarAPIBase string
	WKDBase         string // optional test override for WKD host URL prefix
	ProtonPKSBase   string
	OpenPGPBase     string
}

// Verifier executes the failproof, circuit-broken, monotonic verification pipeline.
type Verifier struct {
	resolver        Resolver
	smtpProber      SMTPProber
	httpDoer        HTTPDoer
	githubAPIBase   string
	githubWebBase   string
	hnAPIBase       string
	gravatarBase    string
	gravatarAPIBase string
	gravatarAPIKey  string
	wkdBase         string
	protonPKSBase   string
	openpgpBase     string
	githubToken     string
	sem           chan struct{}
	ghBreaker     atomic.Int64
	gravBreaker   atomic.Int64
	lockMu        sync.Mutex
	founderLocks  map[string]*sync.Mutex
}

func (v *Verifier) lockFounder(founderID string) func() {
	if founderID == "" {
		return func() {}
	}
	v.lockMu.Lock()
	if v.founderLocks == nil {
		v.founderLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := v.founderLocks[founderID]
	if !ok {
		mu = &sync.Mutex{}
		v.founderLocks[founderID] = mu
	}
	v.lockMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func safeCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("disallowed redirect scheme")
	}
	host := strings.ToLower(req.URL.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("disallowed redirect host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errors.New("disallowed private redirect IP")
		}
	}
	return nil
}

type disabledHTTPDoer struct{}

func (disabledHTTPDoer) Do(_ *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("offline http stub")
}

// New creates a live Verifier backed by net.DefaultResolver, bounded HTTP client, and 5-worker semaphore.
func New() *Verifier {
	return NewWithOptions(VerifierOptions{
		Resolver:   net.DefaultResolver,
		SMTPProber: defaultSMTPProber{},
		HTTPDoer: &http.Client{
			Timeout:       GitHubAPITimeout,
			CheckRedirect: safeCheckRedirect,
		},
	})
}

// NewWithDeps creates an offline-safe Verifier with injectable DNS and SMTP dependencies.
func NewWithDeps(resolver Resolver, prober SMTPProber) *Verifier {
	return NewWithOptions(VerifierOptions{
		Resolver:   resolver,
		SMTPProber: prober,
		HTTPDoer:   disabledHTTPDoer{},
	})
}

// NewWithOptions creates a Verifier with full control over transport dependencies and base URLs.
func NewWithOptions(opts VerifierOptions) *Verifier {
	res := opts.Resolver
	if res == nil {
		res = net.DefaultResolver
	}
	prober := opts.SMTPProber
	if prober == nil {
		prober = defaultSMTPProber{}
	}
	doer := opts.HTTPDoer
	if doer == nil {
		doer = disabledHTTPDoer{}
	}
	ghBase := strings.TrimRight(strings.TrimSpace(opts.GitHubAPIBase), "/")
	if ghBase == "" {
		ghBase = defaultGitHubBase
	}
	ghWeb := strings.TrimRight(strings.TrimSpace(opts.GitHubWebBase), "/")
	if ghWeb == "" {
		ghWeb = defaultGitHubWeb
	}
	hnBase := strings.TrimRight(strings.TrimSpace(opts.HNAPIBase), "/")
	if hnBase == "" {
		hnBase = defaultHNBase
	}
	gravBase := strings.TrimRight(strings.TrimSpace(opts.GravatarBase), "/")
	if gravBase == "" {
		gravBase = defaultGravatar
	}
	gravAPIBase := strings.TrimRight(strings.TrimSpace(opts.GravatarAPIBase), "/")
	if gravAPIBase == "" && gravBase == defaultGravatar {
		gravAPIBase = "https://api.gravatar.com"
	}
	protonBase := strings.TrimRight(strings.TrimSpace(opts.ProtonPKSBase), "/")
	if protonBase == "" {
		protonBase = defaultProtonPKS
	}
	pgpBase := strings.TrimRight(strings.TrimSpace(opts.OpenPGPBase), "/")
	if pgpBase == "" {
		pgpBase = defaultOpenPGP
	}
	return &Verifier{
		resolver:        res,
		smtpProber:      prober,
		httpDoer:        doer,
		githubAPIBase:   ghBase,
		githubWebBase:   ghWeb,
		hnAPIBase:       hnBase,
		gravatarBase:    gravBase,
		gravatarAPIBase: gravAPIBase,
		gravatarAPIKey:  strings.TrimSpace(os.Getenv("GRAVATAR_API_KEY")),
		wkdBase:         strings.TrimRight(strings.TrimSpace(opts.WKDBase), "/"),
		protonPKSBase:   protonBase,
		openpgpBase:     pgpBase,
		githubToken:     strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		sem:             make(chan struct{}, MaxWorkers),
	}
}

// ConfidenceRank orders verification tiers monotonically (never downgrade).
func ConfidenceRank(conf string) int {
	switch conf {
	case ConfVerifiedCryptoHTTPS, "verified_openpgp_https":
		return 7
	case ConfVerifiedSMTPDeliverable:
		return 6
	case ConfDiscoveredDirect, "discovered_github_commit", "discovered_hn_public":
		return 5
	case ConfVerifiedGravatarHTTP:
		return 4
	case ConfPatternConfirmedMX:
		return 3
	case ConfMXInferredPattern, "mx_verified_pattern", "smtp_verified":
		return 2
	default:
		return 1
	}
}

// ElevateConfidence returns whichever verification confidence tier is strictly stronger.
func ElevateConfidence(current, candidate string) string {
	if ConfidenceRank(candidate) > ConfidenceRank(current) {
		return candidate
	}
	if current == "" {
		return ConfUnverifiedNoMX
	}
	return current
}

func maskPatterns(raw []string) []string {
	masked := make([]string, 0, len(raw))
	for _, p := range raw {
		if m := MaskEmail(p); m != "" {
			masked = append(masked, m)
		}
	}
	return masked
}

func randomCanaryAddress(domain string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("zz-probe-%s@%s", hex.EncodeToString(b[:]), domain)
	}
	return "zz-probe-9481@" + domain
}

// Verify runs the 4-stage DNS-first, circuit-broken, fail-open, monotonic verification pipeline.
func (v *Verifier) Verify(ctx context.Context, req VerifyRequest) VerifyResult {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(req.Domain)), ".")
	basePatterns := GenerateStageAwarePatterns(req.FounderName, domain, req.GitHubHandle, req.StartupStage)

	select {
	case v.sem <- struct{}{}:
		defer func() { <-v.sem }()
	case <-ctx.Done():
		return VerifyResult{
			Domain:     domain,
			MXProvider: "Unknown",
			MXHosts:    []string{},
			Patterns:   maskPatterns(basePatterns),
			SMTPProbe:  "skipped",
			Confidence: ConfUnverifiedNoMX,
			Trace: []TraceStep{
				{Stage: "queue", Status: "cancelled", Detail: "Request context cancelled before worker acquired"},
			},
		}
	}

	trace := make([]TraceStep, 0, 8)
	confidence := ConfUnverifiedNoMX
	var discoveredEmail string
	var inferredFormat string
	var patternSource string
	var metadataEmails []string

	// =========================================================================
	// STAGE 1: DNS Gatekeeper First (MX, SPF, DMARC, RFC 8460 TLSRPT + Sibling Cache)
	// =========================================================================
	s1Start := time.Now()
	mxProvider, mxHosts, spf, dmarc, tlsrpt, nullMX, dnsMeta, dnsFmt := v.runDNSGatekeeper(ctx, domain)
	metadataEmails = appendUniqueEmails(metadataEmails, dnsMeta)

	if len(mxHosts) == 0 {
		s1Status := "no_mx"
		s1Detail := fmt.Sprintf("No MX records resolved for %s; short-circuited HTTPS probes", domain)
		resolvedProv := "None"
		if nullMX {
			s1Status = "null_mx"
			s1Detail = fmt.Sprintf("Domain %s publishes RFC 7505 Null MX (0 .); email explicitly not accepted", domain)
			resolvedProv = "Null MX (No Mail)"
		}
		trace = append(trace, TraceStep{
			Stage:      "dns_gatekeeper",
			Status:     s1Status,
			Detail:     s1Detail,
			DurationMs: time.Since(s1Start).Milliseconds(),
		})
		return VerifyResult{
			Domain:         domain,
			MXProvider:     resolvedProv,
			MXHosts:        []string{},
			SPF:            spf,
			DMARC:          dmarc,
			TLSRPT:         tlsrpt,
			Patterns:       maskPatterns(basePatterns),
			MetadataEmails: metadataEmails,
			SMTPProbe:      "skipped",
			Confidence:     ConfUnverifiedNoMX,
			Trace:          trace,
		}
	}

	confidence = ElevateConfidence(confidence, ConfMXInferredPattern)
	if dnsFmt != "" {
		inferredFormat = dnsFmt
		patternSource = "dns_rua_hint"
		confidence = ElevateConfidence(confidence, ConfPatternConfirmedMX)
	}
	if strings.TrimSpace(req.SiblingFormat) != "" {
		inferredFormat = strings.TrimSpace(req.SiblingFormat)
		patternSource = "same_org_cache"
		confidence = ElevateConfidence(confidence, ConfPatternConfirmedMX)
		trace = append(trace, TraceStep{
			Stage:      "same_org_cache",
			Status:     "hit",
			Detail:     fmt.Sprintf("Seeded org format %s from sibling founder cache", inferredFormat),
			DurationMs: 0,
		})
	}
	trace = append(trace, TraceStep{
		Stage:      "dns_gatekeeper",
		Status:     "pass",
		Detail:     fmt.Sprintf("MX: %s (%d host) · SPF: %t · DMARC: %t · TLSRPT: %t", mxProvider, len(mxHosts), spf, dmarc, tlsrpt),
		DurationMs: time.Since(s1Start).Milliseconds(),
	})

	// =========================================================================
	// STAGE 2: Concurrent Fail-Open HTTPS Evidence Fan-Out (isolated timeouts)
	// =========================================================================
	var (
		ghEmail, ghFmt, ghSrc, ghStatus, ghDetail string
		ghDur                                     int64

		hnDirect, hnFmt, hnStatus, hnDetail string
		hnEmails                            []string
		hnDur                               int64

		metaFound                       []string
		metaFmt, metaStatus, metaDetail string
		metaDur                         int64

		fanWG sync.WaitGroup
	)
	fanWG.Add(3)

	// 2a. GitHub Commits (with automatic REST -> commits.atom + .patch circuit breaker).
	go func() {
		defer fanWG.Done()
		st := time.Now()
		ghEmail, ghFmt, ghSrc, ghStatus, ghDetail = v.runGitHubCommitAndAtomMining(ctx, req.GitHubHandle, req.FounderName, req.SourceURL, domain)
		ghDur = time.Since(st).Milliseconds()
	}()

	// 2b. Hacker News Algolia Search.
	go func() {
		defer fanWG.Done()
		st := time.Now()
		hnDirect, hnEmails, hnFmt, hnStatus, hnDetail = v.searchHNAlgolia(ctx, req.FounderName, domain)
		hnDur = time.Since(st).Milliseconds()
	}()

	// 2c. Public Domain Metadata (security.txt / humans.txt).
	go func() {
		defer fanWG.Done()
		st := time.Now()
		metaFound, metaFmt, metaStatus, metaDetail = v.fetchPublicDomainMetadataStep(ctx, domain)
		metaDur = time.Since(st).Milliseconds()
	}()
	fanWG.Wait()

	trace = append(trace,
		TraceStep{Stage: "github_commits", Status: ghStatus, Detail: ghDetail, DurationMs: ghDur},
		TraceStep{Stage: "hn_algolia", Status: hnStatus, Detail: hnDetail, DurationMs: hnDur},
		TraceStep{Stage: "domain_metadata", Status: metaStatus, Detail: metaDetail, DurationMs: metaDur},
	)

	metadataEmails = appendUniqueEmails(metadataEmails, metaFound)
	if ghEmail != "" {
		discoveredEmail = ghEmail
		confidence = ElevateConfidence(confidence, ConfDiscoveredDirect)
	}
	if hnDirect != "" {
		if discoveredEmail == "" {
			discoveredEmail = hnDirect
		}
		confidence = ElevateConfidence(confidence, ConfDiscoveredDirect)
	}
	// Pattern confirmation priority (sibling/GitHub org/HN/meta).
	if ghFmt != "" {
		inferredFormat = ghFmt
		patternSource = ghSrc
		confidence = ElevateConfidence(confidence, ConfPatternConfirmedMX)
	} else if inferredFormat == "" && hnFmt != "" {
		inferredFormat = hnFmt
		patternSource = "hn_algolia_pattern"
		confidence = ElevateConfidence(confidence, ConfPatternConfirmedMX)
	} else if inferredFormat == "" && metaFmt != "" {
		inferredFormat = metaFmt
		patternSource = "domain_metadata_hint"
		confidence = ElevateConfidence(confidence, ConfPatternConfirmedMX)
	}

	// Re-rank top 6 permutations so confirmed org pattern sits #1 before probing existence oracles.
	patterns := prioritizePatterns(basePatterns, req.FounderName, domain, inferredFormat, "")

	// =========================================================================
	// STAGE 3: Port-443 Existence & Cryptographic Oracles (Gravatar + WKD + Proton PKS)
	// =========================================================================
	var (
		gravMasked, gravRaw, gravV3Direct, gravStatus, gravDetail string
		gravDur                                                   int64

		wkdHit, wkdRaw, wkdStatus, wkdDetail string
		wkdDur                               int64

		protonHit, protonRaw, protonStatus, protonDetail string
		protonDur                                        int64

		oracleWG sync.WaitGroup
	)
	if ctx.Err() == nil {
		oracleWG.Add(3)

		// 3a. Gravatar SHA-256 across up to 9 candidates, triggering v3 identity confirmation ONLY on 200 OK hit.
		go func() {
			defer oracleWG.Done()
			st := time.Now()
			gravMasked, gravRaw, gravV3Direct, gravStatus, gravDetail = v.checkGravatarPermutations(ctx, patterns, req.FounderName, req.GitHubHandle, domain)
			gravDur = time.Since(st).Milliseconds()
		}()

		// 3b. OpenPGP WKD pure HTTPS check (probes top-1 when confirmed, up to 3 when unconfirmed).
		go func() {
			defer oracleWG.Done()
			st := time.Now()
			limit := 1
			if inferredFormat == "" {
				limit = 3
			}
			if len(patterns) > 0 {
				if limit > len(patterns) {
					limit = len(patterns)
				}
				for _, pat := range patterns[:limit] {
					wkdHit, wkdStatus, wkdDetail = v.checkOpenPGPWKD(ctx, pat, domain)
					if wkdHit != "" {
						wkdRaw = pat
						break
					}
				}
			} else {
				wkdStatus = "skipped"
				wkdDetail = "No permutation to probe"
			}
			wkdDur = time.Since(st).Milliseconds()
		}()

		// 3c. Conditional Proton Mail PKS lookup ONLY when MX == Proton Mail.
		go func() {
			defer oracleWG.Done()
			st := time.Now()
			if mxProvider == "Proton Mail" && len(patterns) > 0 {
				limit := 1
				if inferredFormat == "" {
					limit = 3
				}
				if limit > len(patterns) {
					limit = len(patterns)
				}
				for _, pat := range patterns[:limit] {
					protonHit, protonStatus, protonDetail = v.checkProtonPKS(ctx, pat)
					if protonHit != "" {
						protonRaw = pat
						break
					}
				}
			} else {
				protonStatus = "skipped"
				protonDetail = fmt.Sprintf("Skipped: MX is %s (not Proton Mail)", mxProvider)
			}
			protonDur = time.Since(st).Milliseconds()
		}()
		oracleWG.Wait()
	} else {
		gravStatus, gravDetail = "skipped", "Context cancelled"
		wkdStatus, wkdDetail = "skipped", "Context cancelled"
		protonStatus, protonDetail = "skipped", "Context cancelled"
	}

	trace = append(trace,
		TraceStep{Stage: "gravatar_sha256_https", Status: gravStatus, Detail: gravDetail, DurationMs: gravDur},
		TraceStep{Stage: "openpgp_wkd_https", Status: wkdStatus, Detail: wkdDetail, DurationMs: wkdDur},
		TraceStep{Stage: "proton_pks_https", Status: protonStatus, Detail: protonDetail, DurationMs: protonDur},
	)

	if gravRaw != "" {
		patterns = prioritizePatterns(patterns, req.FounderName, domain, "", gravRaw)
		confidence = ElevateConfidence(confidence, ConfVerifiedGravatarHTTP)
		if gravV3Direct != "" {
			confidence = ElevateConfidence(confidence, ConfDiscoveredDirect)
			if discoveredEmail == "" {
				discoveredEmail = gravV3Direct
				patternSource = "gravatar_v3_verified"
			}
		}
		if inferredFormat == "" {
			if gf := inferFormatFromRawEmail(req.FounderName, gravRaw); gf != "" {
				inferredFormat = gf
				if patternSource == "" {
					patternSource = "gravatar_https"
				}
			}
		}
	}
	if wkdHit != "" || protonHit != "" {
		confidence = ElevateConfidence(confidence, ConfVerifiedCryptoHTTPS)
		rawCrypto := wkdRaw
		srcCrypto := "wkd"
		if rawCrypto == "" {
			rawCrypto = protonRaw
			srcCrypto = "proton_pks"
		}
		if rawCrypto != "" {
			patterns = prioritizePatterns(patterns, req.FounderName, domain, "", rawCrypto)
			if discoveredEmail == "" {
				discoveredEmail = MaskEmail(rawCrypto)
				patternSource = srcCrypto
			}
			if inferredFormat == "" {
				if cf := inferFormatFromRawEmail(req.FounderName, rawCrypto); cf != "" {
					inferredFormat = cf
					if patternSource == "" {
						patternSource = srcCrypto
					}
				}
			}
		}
	}

	// =========================================================================
	// STAGE 4 (Optional deep_probe=true): OpenPGP VKS + Port-25 Catch-All Probe
	// =========================================================================
	var openpgpHit string
	smtpProbe := "skipped"
	s4Start := time.Now()
	s4Status := "skipped"
	s4Detail := "Optional deep check disabled (enable for OpenPGP VKS & Port-25)"
	if req.DeepProbe && ctx.Err() == nil {
		var parts []string
		if len(patterns) > 0 {
			limit := 1
			if inferredFormat == "" {
				limit = 3
			}
			if limit > len(patterns) {
				limit = len(patterns)
			}
			var pgpHit, pgpStatus, pgpMsg, pgpRaw string
			for _, pat := range patterns[:limit] {
				pgpHit, pgpStatus, pgpMsg = v.checkOpenPGPVKS(ctx, pat)
				if pgpStatus == "found" {
					pgpRaw = pat
					break
				}
			}
			openpgpHit = pgpHit
			parts = append(parts, "OpenPGP VKS: "+pgpMsg)
			if pgpStatus == "found" && pgpRaw != "" {
				s4Status = "found"
				confidence = ElevateConfidence(confidence, ConfVerifiedCryptoHTTPS)
				patterns = prioritizePatterns(patterns, req.FounderName, domain, "", pgpRaw)
				if discoveredEmail == "" {
					discoveredEmail = MaskEmail(pgpRaw)
					patternSource = "openpgp_vks"
				}
				if inferredFormat == "" {
					if vf := inferFormatFromRawEmail(req.FounderName, pgpRaw); vf != "" {
						inferredFormat = vf
						if patternSource == "" {
							patternSource = "openpgp_vks"
						}
					}
				}
			}
		}
		probeAddr := randomCanaryAddress(domain)
		var verifiedSMTPAddr string
		if mp, ok := v.smtpProber.(SMTPMultiProber); ok {
			smtpProbe, verifiedSMTPAddr = mp.ProbeCandidates(ctx, mxHosts[0], probeAddr, patterns)
		} else {
			smtpProbe = v.smtpProber.Probe(ctx, mxHosts[0], probeAddr)
		}
		switch smtpProbe {
		case "smtp_verified_deliverable":
			s4Status = "found"
			if verifiedSMTPAddr != "" {
				confidence = ElevateConfidence(confidence, ConfVerifiedSMTPDeliverable)
				patterns = prioritizePatterns(patterns, req.FounderName, domain, "", verifiedSMTPAddr)
				if discoveredEmail == "" {
					discoveredEmail = MaskEmail(verifiedSMTPAddr)
					patternSource = "smtp_rset_probe"
				}
				if inferredFormat == "" {
					if sf := inferFormatFromRawEmail(req.FounderName, verifiedSMTPAddr); sf != "" {
						inferredFormat = sf
					}
				}
				parts = append(parts, "Port-25: smtp_verified_deliverable ("+MaskEmail(verifiedSMTPAddr)+")")
			} else {
				parts = append(parts, "Port-25: smtp_verified_deliverable")
			}
		case "port_25_blocked":
			if s4Status != "found" {
				s4Status = "blocked"
			}
			parts = append(parts, "Port-25: port_25_blocked")
		case "smtp_greylisted":
			if s4Status != "found" {
				s4Status = "greylisted"
			}
			parts = append(parts, "Port-25: smtp_greylisted (temporary 4xx)")
		case "smtp_accepted":
			smtpProbe = "catch_all_detected"
			if s4Status != "found" {
				s4Status = "catch_all"
			}
			parts = append(parts, "Port-25: catch_all_detected ("+probeAddr+")")
		case "smtp_rcpt_rejected":
			if s4Status != "found" {
				s4Status = "pass"
			}
			parts = append(parts, "Port-25: non-catch-all MX verified")
		default:
			if s4Status != "found" {
				s4Status = "checked"
			}
			parts = append(parts, "Port-25: "+smtpProbe)
		}
		s4Detail = strings.Join(parts, " · ")
	}
	trace = append(trace, TraceStep{
		Stage:      "deep_probe_vks_smtp",
		Status:     s4Status,
		Detail:     s4Detail,
		DurationMs: time.Since(s4Start).Milliseconds(),
	})

	return VerifyResult{
		Domain:          domain,
		MXProvider:      mxProvider,
		MXHosts:         mxHosts,
		SPF:             spf,
		DMARC:           dmarc,
		TLSRPT:          tlsrpt,
		Patterns:        maskPatterns(patterns),
		DiscoveredEmail: discoveredEmail,
		PatternSource:   patternSource,
		InferredFormat:  inferredFormat,
		GravatarHit:     gravMasked,
		WKDHit:          wkdHit,
		ProtonHit:       protonHit,
		OpenPGPHit:      openpgpHit,
		HNEmails:        hnEmails,
		MetadataEmails:  metadataEmails,
		SMTPProbe:       smtpProbe,
		Confidence:      confidence,
		Trace:           trace,
	}
}

func (v *Verifier) runDNSGatekeeper(ctx context.Context, domain string) (mxProvider string, mxHosts []string, spf, dmarc, tlsrpt, nullMX bool, ruaEmails []string, ruaFmt string) {
	mxHosts = []string{}
	mxProvider = "None"
	if domain == "" {
		return
	}

	lookupCtx, cancel := context.WithTimeout(ctx, PerDomainTimeout)
	defer cancel()

	var (
		mxRecords []*net.MX
		mxErr     error
		txtRoot   []string
		txtDMARC  []string
		txtTLSRPT []string
		wg        sync.WaitGroup
	)
	wg.Add(4)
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
	go func() {
		defer wg.Done()
		txtTLSRPT, _ = v.resolver.LookupTXT(lookupCtx, "_smtp._tls."+domain)
	}()
	wg.Wait()

	if len(mxRecords) == 0 && mxErr != nil {
		var dnsErr *net.DNSError
		if errors.As(mxErr, &dnsErr) && strings.Contains(dnsErr.Err, "malformed DNS records") {
			nullMX = true
		}
	}
	if len(mxRecords) > 0 {
		mxHosts = extractSortedMXHosts(mxRecords)
		if len(mxHosts) > 0 {
			mxProvider = ClassifyMXProvider(mxHosts)
		}
	}
	spf = hasTXTPrefix(txtRoot, "v=spf1")
	dmarc = hasTXTPrefix(txtDMARC, "v=dmarc1")
	tlsrpt = hasTXTPrefix(txtTLSRPT, "v=tlsrptv1")

	domainSuffix := "@" + domain
	for _, rec := range append(append([]string(nil), txtDMARC...), txtTLSRPT...) {
		for _, m := range metaEmailRegex.FindAllString(rec, -1) {
			addr := strings.ToLower(strings.TrimSpace(m))
			if strings.HasSuffix(addr, domainSuffix) {
				ruaEmails = appendUniqueEmails(ruaEmails, []string{MaskEmail(addr)})
				if !isGenericRoleEmail(addr) && ruaFmt == "" {
					if fg := inferEmailFormat("", localPart(addr)); fg != "" {
						ruaFmt = fg
					}
				}
			}
		}
	}
	return
}

func (v *Verifier) offlineHTTP() bool {
	_, isOff := v.httpDoer.(disabledHTTPDoer)
	return isOff
}

func (v *Verifier) doGitHubGET(ctx context.Context, path string, out any) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, GitHubAPITimeout)
	defer cancel()

	endpoint := v.githubAPIBase + path
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	if v.githubToken != "" {
		req.Header.Set("Authorization", "Bearer "+v.githubToken)
	}

	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusTooManyRequests {
		return http.StatusTooManyRequests, nil
	}
	if resp.StatusCode == http.StatusForbidden {
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
			return http.StatusTooManyRequests, nil
		}
		peek, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if strings.Contains(strings.ToLower(string(peek)), "rate limit") || len(peek) == 0 {
			return http.StatusTooManyRequests, nil
		}
		return http.StatusForbidden, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out == nil {
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGitHubBytes)).Decode(out); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}

func isGitHubRateLimit(code int) bool {
	return code == http.StatusTooManyRequests
}

func parseGitHubSourceURL(raw string) (org, repo string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && host != "www.github.com" {
		return "", ""
	}
	segs := strings.FieldsFunc(strings.Trim(u.Path, "/"), func(r rune) bool { return r == '/' })
	if len(segs) >= 2 && strings.EqualFold(segs[0], "orgs") {
		return segs[1], ""
	}
	if len(segs) >= 2 {
		return segs[0], strings.TrimSuffix(segs[1], ".git")
	}
	if len(segs) == 1 {
		return segs[0], ""
	}
	return "", ""
}

type ghCommitItem struct {
	Commit struct {
		Author struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"author"`
	} `json:"commit"`
}

func (v *Verifier) runGitHubCommitAndAtomMining(ctx context.Context, rawHandle, founderName, sourceURL, domain string) (discoveredMasked, inferredFmt, patternSrc, status, detail string) {
	if domain == "" {
		return "", "", "", "skipped", "No target domain specified"
	}
	if v.offlineHTTP() {
		return "", "", "", "skipped", "Offline test mode"
	}

	handle := normalizeGitHubHandle(rawHandle)
	org, repo := parseGitHubSourceURL(sourceURL)
	if handle == "" && org == "" {
		return "", "", "", "skipped", "No GitHub handle or repo source_url"
	}

	domainSuffix := "@" + domain
	var orgReposToScan []string
	if org != "" && repo != "" {
		orgReposToScan = []string{repo}
	}

	// Zero-REST-quota OpenPGP User ID check via https://github.com/{handle}.gpg.
	if handle != "" && ctx.Err() == nil {
		if gpgMasked, gpgFmt, gpgDetail := v.fetchGitHubUserGPGKey(ctx, handle, founderName, domain); gpgMasked != "" {
			return gpgMasked, gpgFmt, "github_gpg_key", "found", gpgDetail
		}
	}

	// Check isolated instance breaker (or process test breaker) first.
	if !breakerOpen(&v.ghBreaker) && !breakerOpen(&githubAPIRateLimitedUntil) {
		rateLimited := false

		// Resolve strictly NON-FORK pushed repos when source_url points only to the org (e.g. github.com/simpli-smart).
		if org != "" && repo == "" {
			var orgRepos []struct {
				Name string `json:"name"`
				Fork bool   `json:"fork"`
			}
			code, err := v.doGitHubGET(ctx, fmt.Sprintf("/orgs/%s/repos?sort=pushed&per_page=10&type=sources", url.PathEscape(org)), &orgRepos)
			if code == http.StatusNotFound {
				code, err = v.doGitHubGET(ctx, fmt.Sprintf("/users/%s/repos?sort=pushed&per_page=10", url.PathEscape(org)), &orgRepos)
			}
			if isGitHubRateLimit(code) {
				rateLimited = true
			} else if err == nil && code == http.StatusOK {
				for _, r := range orgRepos {
					if r.Fork || r.Name == "" {
						continue
					}
					orgReposToScan = append(orgReposToScan, r.Name)
					if len(orgReposToScan) >= 3 {
						break
					}
				}
				if len(orgReposToScan) > 0 {
					repo = orgReposToScan[0]
				}
			}
		}

		if handle != "" && !rateLimited && ctx.Err() == nil {
			var userObj struct {
				Email string `json:"email"`
			}
			code, err := v.doGitHubGET(ctx, "/users/"+url.PathEscape(handle), &userObj)
			if isGitHubRateLimit(code) {
				rateLimited = true
			} else if err == nil && code == http.StatusOK {
				addr := strings.ToLower(strings.TrimSpace(userObj.Email))
				if isValidCorporateEmail(addr, domainSuffix) {
					masked := MaskEmail(addr)
					return masked, inferEmailFormat(founderName, localPart(addr)), "github_profile", "found",
						fmt.Sprintf("Matched @%s email (%s) on @%s GitHub profile", domain, masked, handle)
				}
			}

			for _, scanRepo := range orgReposToScan {
				if rateLimited || org == "" || ctx.Err() != nil {
					break
				}
				var commits []ghCommitItem
				path := fmt.Sprintf("/repos/%s/%s/commits?author=%s&per_page=10", url.PathEscape(org), url.PathEscape(scanRepo), url.QueryEscape(handle))
				cCode, cErr := v.doGitHubGET(ctx, path, &commits)
				if isGitHubRateLimit(cCode) {
					rateLimited = true
					break
				}
				if cErr == nil && cCode == http.StatusOK {
					for _, item := range commits {
						addr := strings.ToLower(strings.TrimSpace(item.Commit.Author.Email))
						if isValidCorporateEmail(addr, domainSuffix) {
							masked := MaskEmail(addr)
							fg := inferEmailFormat(item.Commit.Author.Name, localPart(addr))
							if fg == "" {
								fg = inferEmailFormat(founderName, localPart(addr))
							}
							return masked, fg, "github_commit", "found",
								fmt.Sprintf("Extracted %s from @%s commit in %s/%s", masked, handle, org, scanRepo)
						}
					}
				}
			}

			if !rateLimited && ctx.Err() == nil {
				var userRepos []struct {
					FullName string `json:"full_name"`
					Fork     bool   `json:"fork"`
				}
				rCode, rErr := v.doGitHubGET(ctx, fmt.Sprintf("/users/%s/repos?sort=pushed&per_page=5", url.PathEscape(handle)), &userRepos)
				if isGitHubRateLimit(rCode) {
					rateLimited = true
				} else if rErr == nil && rCode == http.StatusOK {
					checked := 0
					for _, rp := range userRepos {
						if rp.Fork || rp.FullName == "" || ctx.Err() != nil {
							continue
						}
						checked++
						if checked > 3 {
							break
						}
						var commits []ghCommitItem
						path := fmt.Sprintf("/repos/%s/commits?author=%s&per_page=5", rp.FullName, url.QueryEscape(handle))
						cCode, cErr := v.doGitHubGET(ctx, path, &commits)
						if isGitHubRateLimit(cCode) {
							rateLimited = true
							break
						}
						if cErr == nil && cCode == http.StatusOK {
							for _, item := range commits {
								addr := strings.ToLower(strings.TrimSpace(item.Commit.Author.Email))
								if isValidCorporateEmail(addr, domainSuffix) {
									masked := MaskEmail(addr)
									fg := inferEmailFormat(item.Commit.Author.Name, localPart(addr))
									if fg == "" {
										fg = inferEmailFormat(founderName, localPart(addr))
									}
									return masked, fg, "github_commit", "found",
										fmt.Sprintf("Extracted %s from @%s commit in %s", masked, handle, rp.FullName)
								}
							}
						}
					}
				}
			}
		}

		for _, scanRepo := range orgReposToScan {
			if rateLimited || org == "" || ctx.Err() != nil {
				break
			}
			var orgCommits []ghCommitItem
			path := fmt.Sprintf("/repos/%s/%s/commits?per_page=15", url.PathEscape(org), url.PathEscape(scanRepo))
			cCode, cErr := v.doGitHubGET(ctx, path, &orgCommits)
			if isGitHubRateLimit(cCode) {
				rateLimited = true
				break
			}
			if cErr == nil && cCode == http.StatusOK {
				for _, item := range orgCommits {
					addr := strings.ToLower(strings.TrimSpace(item.Commit.Author.Email))
					if isValidCorporateEmail(addr, domainSuffix) {
						if fg := inferEmailFormat(item.Commit.Author.Name, localPart(addr)); fg != "" {
							return "", fg, "github_org_commit_pattern", "pattern_inferred",
								fmt.Sprintf("Confirmed org pattern %s via %s in %s/%s", fg, MaskEmail(addr), org, scanRepo)
						}
					}
				}
			}
		}

		if !rateLimited {
			if org != "" && len(orgReposToScan) == 0 && repo == "" {
				return "", "", "", "miss", fmt.Sprintf("Org @%s has no non-fork public repos to scan", org)
			}
			if handle != "" && org != "" {
				return "", "", "", "miss", fmt.Sprintf("Checked @%s profile & %s non-fork repos; no @%s email", handle, org, domain)
			}
			if handle != "" {
				return "", "", "", "miss", fmt.Sprintf("Checked @%s profile & repos; no @%s email", handle, domain)
			}
			return "", "", "", "miss", fmt.Sprintf("Checked %s recent non-fork commits; no @%s author", org, domain)
		}

		tripBreaker(&v.ghBreaker, 15*time.Minute)
	}

	// Circuit-breaker open OR REST quota hit -> fallback seamlessly to HTML org repo discovery + commits.atom + .patch!
	if org != "" && len(orgReposToScan) == 0 && ctx.Err() == nil {
		orgReposToScan = v.fetchGitHubOrgSourceReposHTML(ctx, org)
	}
	var patEmail, patFmt, patSrc, patStatus, patDetail string
	for _, scanRepo := range orgReposToScan {
		if ctx.Err() != nil {
			break
		}
		aEmail, aFmt, aSrc, aStatus, aDetail := v.mineGitHubAtomAndPatch(ctx, org, scanRepo, handle, founderName, domain)
		if aStatus == "found" && aEmail != "" {
			return aEmail, aFmt, aSrc, aStatus, aDetail
		}
		if aStatus == "pattern_inferred" && patFmt == "" {
			patEmail, patFmt, patSrc, patStatus, patDetail = aEmail, aFmt, aSrc, aStatus, aDetail
		}
	}
	if patStatus != "" {
		return patEmail, patFmt, patSrc, patStatus, patDetail
	}
	if len(orgReposToScan) > 0 {
		return "", "", "", "atom_fallback_miss", "REST rate-limited; checked " + org + " commits.atom+.patch (no @" + domain + " hit)"
	}
	return "", "", "", "rate_limited", "GitHub REST rate-limited (no non-fork repo for commits.atom fallback)"
}

func (v *Verifier) fetchGitHubUserGPGKey(ctx context.Context, handle, founderName, domain string) (masked, fmtPattern, detail string) {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	target := fmt.Sprintf("%s/%s.gpg", v.githubWebBase, url.PathEscape(handle))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", ""
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", "", ""
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK {
		return "", "", ""
	}

	addr, uidName := extractMatchingPGPEmail(raw, domain)
	if addr == "" {
		return "", "", ""
	}
	masked = MaskEmail(addr)
	fmtPattern = inferEmailFormat(uidName, localPart(addr))
	if fmtPattern == "" {
		fmtPattern = inferEmailFormat(founderName, localPart(addr))
	}
	return masked, fmtPattern, fmt.Sprintf("Extracted %s from @%s OpenPGP key (%s.gpg Tag 13)", masked, handle, handle)
}

func (v *Verifier) fetchGitHubOrgSourceReposHTML(ctx context.Context, org string) []string {
	reqCtx, cancel := context.WithTimeout(ctx, GitHubAtomTimeout)
	defer cancel()

	target := fmt.Sprintf("%s/orgs/%s/repositories?type=source", v.githubWebBase, url.PathEscape(org))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return nil
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}

	linkRe := regexp.MustCompile(`href="/` + regexp.QuoteMeta(org) + `/([A-Za-z0-9._-]+)"`)
	matches := linkRe.FindAllStringSubmatch(string(raw), -1)
	seen := make(map[string]bool)
	var repos []string
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		repo := m[1]
		switch strings.ToLower(repo) {
		case "repositories", "people", "teams", "projects", "packages", "settings", "sponsors":
			continue
		}
		if !seen[repo] {
			seen[repo] = true
			repos = append(repos, repo)
			if len(repos) >= 3 {
				break
			}
		}
	}
	return repos
}

func (v *Verifier) mineGitHubAtomAndPatch(ctx context.Context, org, repo, handle, founderName, domain string) (discoveredMasked, inferredFmt, patternSrc, status, detail string) {
	feedPaths := []string{}
	if handle != "" {
		feedPaths = append(feedPaths, fmt.Sprintf("%s/%s/%s/commits.atom?author=%s", v.githubWebBase, org, repo, url.QueryEscape(handle)))
	}
	feedPaths = append(feedPaths, fmt.Sprintf("%s/%s/%s/commits.atom", v.githubWebBase, org, repo))

	domainSuffix := "@" + domain
	first, last := splitFounderFirstLast(founderName)
	webBaseURL, _ := url.Parse(v.githubWebBase)

	var bestPatFmt, bestPatMasked string
	for _, feedURL := range feedPaths {
		if ctx.Err() != nil {
			break
		}
		reqCtx, cancel := context.WithTimeout(ctx, GitHubAtomTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, feedURL, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
		resp, err := v.httpDoer.Do(req)
		if err != nil {
			cancel()
			continue
		}
		atomBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAtomBytes))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}

		var feed struct {
			Entries []struct {
				Link struct {
					Href string `xml:"href,attr"`
				} `xml:"link"`
				Author struct {
					Name string `xml:"name"`
				} `xml:"author"`
			} `xml:"entry"`
		}
		if err := xml.Unmarshal(atomBytes, &feed); err != nil {
			continue
		}

		scanLimit := len(feed.Entries)
		if scanLimit > 10 {
			scanLimit = 10
		}
		humanPatches := 0
		for _, entry := range feed.Entries[:scanLimit] {
			if isAutomatedBotName(entry.Author.Name) {
				continue
			}
			commitLink := strings.TrimSpace(entry.Link.Href)
			if commitLink == "" {
				continue
			}
			if strings.HasPrefix(commitLink, "/") {
				commitLink = v.githubWebBase + commitLink
			} else if parsedLink, pErr := url.Parse(commitLink); pErr != nil || webBaseURL == nil || !strings.EqualFold(parsedLink.Hostname(), webBaseURL.Hostname()) || (parsedLink.Scheme != "https" && parsedLink.Scheme != "http") {
				continue
			}
			authorName, authorEmail, validPatch := v.fetchPatchAuthor(ctx, commitLink+".patch")
			if !validPatch {
				continue
			}
			humanPatches++
			if isValidCorporateEmail(authorEmail, domainSuffix) {
				lp := localPart(authorEmail)
				fg := inferEmailFormat(authorName, lp)
				if fg == "" {
					fg = inferEmailFormat(founderName, lp)
				}
				nameMatchesFounder := first != "" && (lp == first || (last != "" && strings.Contains(lp, first) && strings.Contains(lp, last)) || (strings.Contains(strings.ToLower(authorName), first) && (last == "" || strings.Contains(strings.ToLower(authorName), last))))
				handleMatchesAuthor := handle != "" && strings.EqualFold(strings.TrimSpace(entry.Author.Name), handle)
				if nameMatchesFounder || handleMatchesAuthor {
					masked := MaskEmail(authorEmail)
					return masked, fg, "github_atom_patch", "found",
						fmt.Sprintf("Atom+.patch fallback extracted %s from %s/%s", masked, org, repo)
				}
				if fg != "" && bestPatFmt == "" {
					bestPatFmt = fg
					bestPatMasked = MaskEmail(authorEmail)
				}
			}
			if humanPatches >= 3 {
				break
			}
		}
	}
	if bestPatFmt != "" {
		return "", bestPatFmt, "github_atom_org_pattern", "pattern_inferred",
			fmt.Sprintf("Atom+.patch confirmed org format %s via %s", bestPatFmt, bestPatMasked)
	}
	return "", "", "", "miss", "No matching commit patch email in atom feed"
}

func isAutomatedBotName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	return strings.Contains(low, "[bot]") ||
		strings.Contains(low, "dependabot") ||
		strings.Contains(low, "renovate") ||
		strings.Contains(low, "github-actions")
}

func (v *Verifier) fetchPatchAuthor(ctx context.Context, patchURL string) (name, email string, valid bool) {
	reqCtx, cancel := context.WithTimeout(ctx, GitHubAtomTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, patchURL, nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", "", false
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPatchBytes))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", false
	}
	patchStr := string(raw)
	if !strings.HasPrefix(patchStr, "From ") {
		return "", "", false
	}
	n, e := parsePatchFromHeader(patchStr)
	return n, e, true
}

var patchFromRegex = regexp.MustCompile(`(?m)^From:\s*(.*?)\s*<([^>\s]+)>\s*$`)

func parsePatchFromHeader(patchHead string) (name, email string) {
	headerBlock := patchHead
	if idx := strings.Index(headerBlock, "\r\n\r\n"); idx >= 0 {
		headerBlock = headerBlock[:idx]
	} else if idx := strings.Index(headerBlock, "\n\n"); idx >= 0 {
		headerBlock = headerBlock[:idx]
	}
	if m := patchFromRegex.FindStringSubmatch(headerBlock); len(m) == 3 {
		dec := new(mime.WordDecoder)
		rawName := strings.Trim(strings.TrimSpace(m[1]), `"'`)
		if decoded, err := dec.DecodeHeader(rawName); err == nil {
			rawName = decoded
		}
		return strings.TrimSpace(rawName), strings.ToLower(strings.TrimSpace(m[2]))
	}
	for _, line := range strings.Split(headerBlock, "\n") {
		if strings.HasPrefix(line, "From:") {
			if em := metaEmailRegex.FindString(line); em != "" {
				return "", strings.ToLower(strings.TrimSpace(em))
			}
		}
	}
	return "", ""
}

func (v *Verifier) searchHNAlgolia(ctx context.Context, founderName, domain string) (directMasked string, allMasked []string, inferredFmt, status, detail string) {
	if domain == "" {
		return "", nil, "", "skipped", "No target domain specified"
	}
	if v.offlineHTTP() {
		return "", nil, "", "skipped", "Offline test mode"
	}

	reqCtx, cancel := context.WithTimeout(ctx, HNAlgoliaTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/api/v1/search?query=%s&tags=comment&hitsPerPage=10",
		v.hnAPIBase, url.QueryEscape(`"`+domain+`"`))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", nil, "", "skipped", "Invalid HN search URL"
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")

	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", nil, "", "unavailable", "HN Algolia timed out or unreachable"
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return "", nil, "", "rate_limited", fmt.Sprintf("HN Algolia HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, "", "unavailable", fmt.Sprintf("HN Algolia HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Hits []struct {
			Author      string `json:"author"`
			CommentText string `json:"comment_text"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxHNBytes)).Decode(&payload); err != nil {
		return "", nil, "", "unavailable", "Failed decoding HN Algolia JSON"
	}

	first, last := splitFounderFirstLast(founderName)
	domainSuffix := "@" + domain
	seen := make(map[string]bool)

	for _, h := range payload.Hits {
		text := html.UnescapeString(h.CommentText)
		for _, match := range metaEmailRegex.FindAllString(text, -1) {
			addr := strings.ToLower(strings.TrimSpace(match))
			if !strings.HasSuffix(addr, domainSuffix) || isGenericRoleEmail(addr) {
				continue
			}
			if !seen[addr] {
				seen[addr] = true
				allMasked = append(allMasked, MaskEmail(addr))
			}
			lp := localPart(addr)
			matchesFounder := first != "" && (lp == first || (last != "" && strings.Contains(lp, first) && (strings.Contains(lp, last) || strings.HasPrefix(strings.TrimPrefix(lp, first), last[:1]))))
			if directMasked == "" && matchesFounder {
				directMasked = MaskEmail(addr)
			}
			if inferredFmt == "" {
				if matchesFounder {
					if fg := inferFormatFromRawEmail(founderName, addr); fg != "" {
						inferredFmt = fg
					}
				} else if fg := inferEmailFormat("", lp); fg != "" {
					inferredFmt = fg
				}
			}
		}
	}

	if directMasked != "" {
		return directMasked, allMasked, inferredFmt, "found", fmt.Sprintf("Matched founder email (%s) in HN comments", directMasked)
	}
	if inferredFmt != "" {
		return "", allMasked, inferredFmt, "pattern_inferred", fmt.Sprintf("Inferred team format (%s) from %d HN hit(s)", inferredFmt, len(allMasked))
	}
	return "", allMasked, "", "miss", fmt.Sprintf("Scanned %d HN comments; no personal @%s hit", len(payload.Hits), domain)
}

func (v *Verifier) fetchPublicDomainMetadataStep(ctx context.Context, domain string) (foundEmails []string, patternHint, status, detail string) {
	if domain == "" {
		return nil, "", "skipped", "No domain specified"
	}
	if v.offlineHTTP() {
		return nil, "", "skipped", "Offline test mode"
	}

	paths := []string{
		fmt.Sprintf("https://%s/.well-known/security.txt", domain),
		fmt.Sprintf("https://%s/humans.txt", domain),
	}

	domainSuffix := "@" + strings.ToLower(domain)
	seen := make(map[string]bool)

	for _, target := range paths {
		reqCtx, cancel := context.WithTimeout(ctx, MetadataTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
		resp, err := v.httpDoer.Do(req)
		if err != nil {
			cancel()
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes))
		_ = resp.Body.Close()
		cancel()

		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/html") {
			continue
		}
		for _, m := range metaEmailRegex.FindAllString(string(raw), -1) {
			addr := strings.ToLower(strings.TrimSpace(m))
			if strings.HasSuffix(addr, domainSuffix) && !seen[addr] {
				seen[addr] = true
				if !isGenericRoleEmail(addr) && patternHint == "" {
					if fmtGuess := inferEmailFormat("", localPart(addr)); fmtGuess != "" {
						patternHint = fmtGuess
					}
				}
				foundEmails = append(foundEmails, MaskEmail(addr))
			}
		}
	}

	if len(foundEmails) > 0 {
		return foundEmails, patternHint, "found", fmt.Sprintf("Found %d public @%s address(es) in domain metadata", len(foundEmails), domain)
	}
	return nil, "", "miss", "No public security.txt/humans.txt emails on " + domain
}

// GravatarSHA256 returns the lowercase SHA-256 hex digest expected by Gravatar's avatar API.
func GravatarSHA256(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:])
}

func (v *Verifier) checkGravatarPermutations(ctx context.Context, patterns []string, founderName, githubHandle, domain string) (maskedHit, rawPat, v3VerifiedMasked, status, detail string) {
	if len(patterns) == 0 {
		return "", "", "", "skipped", "No email permutations to check"
	}
	if v.offlineHTTP() {
		return "", "", "", "skipped", "Offline test mode"
	}
	if breakerOpen(&v.gravBreaker) || breakerOpen(&gravatarRateLimitedUntil) {
		return "", "", "", "rate_limited", "Gravatar breaker open (429 cooldown)"
	}

	limit := len(patterns)
	if limit > 9 {
		limit = 9
	}

	results := make([]int, limit) // 0=miss, 200=hit, 429=rate_limited, -1=net/5xx
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		wg.Add(1)
		go func(idx int, email string) {
			defer wg.Done()
			reqCtx, cancel := context.WithTimeout(ctx, GravatarTimeout)
			defer cancel()

			hash := GravatarSHA256(email)
			target := fmt.Sprintf("%s/avatar/%s?d=404", v.gravatarBase, hash)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, target, nil)
			if err != nil {
				results[idx] = -1
				return
			}
			req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
			resp, err := v.httpDoer.Do(req)
			if err != nil {
				results[idx] = -1
				return
			}
			ct := strings.ToLower(resp.Header.Get("Content-Type"))
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && (ct == "" || strings.HasPrefix(ct, "image/")) {
				results[idx] = http.StatusOK
			} else if resp.StatusCode == http.StatusTooManyRequests {
				results[idx] = http.StatusTooManyRequests
			} else if resp.StatusCode >= 500 || resp.StatusCode == http.StatusForbidden {
				results[idx] = -1
			}
		}(i, patterns[i])
	}
	wg.Wait()

	sawRateLimit := false
	errCount := 0
	for i, code := range results {
		if code == http.StatusOK {
			masked := MaskEmail(patterns[i])
			detail := fmt.Sprintf("Gravatar HTTPS 200 OK for %s", masked)
			var verifiedDirect string
			if v.gravatarAPIBase != "" {
				if linkNote, confirmed := v.confirmGravatarV3Profile(ctx, GravatarSHA256(patterns[i]), founderName, githubHandle, domain); confirmed {
					verifiedDirect = masked
					detail = fmt.Sprintf("Gravatar v3 identity confirmed for %s (%s)", masked, linkNote)
				}
			}
			return masked, patterns[i], verifiedDirect, "found", detail
		}
		if code == http.StatusTooManyRequests {
			sawRateLimit = true
		} else if code == -1 {
			errCount++
		}
	}
	if sawRateLimit {
		tripBreaker(&v.gravBreaker, 5*time.Minute)
		return "", "", "", "rate_limited", "Gravatar returned HTTP 429 (circuit breaker tripped)"
	}
	if errCount == limit {
		return "", "", "", "unavailable", fmt.Sprintf("Gravatar unavailable across %d checks", limit)
	}
	return "", "", "", "miss", fmt.Sprintf("Checked %d SHA-256 Gravatar hashes (%d 404 / %d err)", limit, limit-errCount, errCount)
}

func (v *Verifier) confirmGravatarV3Profile(ctx context.Context, sha256Hex, founderName, githubHandle, domain string) (string, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	target := fmt.Sprintf("%s/v3/profiles/%s", v.gravatarAPIBase, sha256Hex)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	if v.gravatarAPIKey != "" {
		req.Header.Set("Authorization", "Bearer "+v.gravatarAPIKey)
	}
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var prof struct {
		DisplayName      string `json:"display_name"`
		VerifiedAccounts []struct {
			ServiceType string `json:"service_type"`
			URL         string `json:"url"`
		} `json:"verified_accounts"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&prof); err != nil {
		return "", false
	}
	gh := strings.ToLower(normalizeGitHubHandle(githubHandle))
	for _, acc := range prof.VerifiedAccounts {
		uLow := strings.ToLower(acc.URL)
		if gh != "" && strings.Contains(uLow, "github.com/"+gh) {
			return "GitHub @" + gh, true
		}
		if domain != "" && strings.Contains(uLow, domain) {
			return domain + " link", true
		}
	}
	first, last := splitFounderFirstLast(founderName)
	dispLow := strings.ToLower(prof.DisplayName)
	if first != "" && last != "" && strings.Contains(dispLow, first) && strings.Contains(dispLow, last) {
		return "display_name match", true
	}
	return "", false
}

const zbase32Alphabet = "ybndrfg8ejkmcpqxot1uwisza345h769"

// ZBase32 encodes arbitrary bytes into lower-case z-base-32 (RFC 6189 / WKD).
func ZBase32(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var out strings.Builder
	out.Grow((len(data)*8 + 4) / 5)

	var buffer uint32
	var bitsLeft int
	for _, b := range data {
		buffer = (buffer << 8) | uint32(b)
		bitsLeft += 8
		for bitsLeft >= 5 {
			bitsLeft -= 5
			idx := (buffer >> bitsLeft) & 0x1f
			out.WriteByte(zbase32Alphabet[idx])
		}
	}
	if bitsLeft > 0 {
		idx := (buffer << (5 - bitsLeft)) & 0x1f
		out.WriteByte(zbase32Alphabet[idx])
	}
	return out.String()
}

// WKDHuHash computes z-base-32(SHA1(lowercase(localPart))) for OpenPGP Web Key Directory lookups.
func WKDHuHash(localPart string) string {
	norm := strings.ToLower(strings.TrimSpace(localPart))
	sum := sha1.Sum([]byte(norm))
	return ZBase32(sum[:])
}

func (v *Verifier) checkOpenPGPWKD(ctx context.Context, email, domain string) (maskedHit, status, detail string) {
	if v.offlineHTTP() {
		return "", "skipped", "Offline test mode"
	}
	lp := localPart(email)
	if lp == "" || domain == "" {
		return "", "skipped", "Missing local-part or domain"
	}
	huHash := WKDHuHash(lp)

	var targets []string
	if v.wkdBase != "" {
		targets = []string{
			fmt.Sprintf("%s/.well-known/openpgpkey/%s/hu/%s?l=%s", v.wkdBase, domain, huHash, url.QueryEscape(lp)),
			fmt.Sprintf("%s/.well-known/openpgpkey/hu/%s?l=%s", v.wkdBase, huHash, url.QueryEscape(lp)),
		}
	} else {
		targets = []string{
			fmt.Sprintf("https://openpgpkey.%s/.well-known/openpgpkey/%s/hu/%s?l=%s", domain, domain, huHash, url.QueryEscape(lp)),
			fmt.Sprintf("https://%s/.well-known/openpgpkey/hu/%s?l=%s", domain, huHash, url.QueryEscape(lp)),
		}
	}

	for _, target := range targets {
		reqCtx, cancel := context.WithTimeout(ctx, WKDTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
		resp, err := v.httpDoer.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		_ = resp.Body.Close()
		cancel()

		if readErr == nil && resp.StatusCode == http.StatusOK && !strings.Contains(ct, "text/html") && isValidRFC4880PublicKeyPacket(body) && pgpMatchesCandidateEmail(body, email) {
			masked := MaskEmail(email)
			return masked, "found", fmt.Sprintf("WKD RFC 4880 key published for %s (hu=%s)", masked, huHash[:8])
		}
	}
	return "", "miss", fmt.Sprintf("No OpenPGP WKD key for top candidate (hu=%s)", huHash[:8])
}

func isValidRFC4880PublicKeyPacket(body []byte) bool {
	if len(body) <= 64 {
		return false
	}
	b := body[0]
	// Old-format Public-Key Packet tag 6 (0x98..0x9B) or new-format packet tag 6 (0xC6).
	return (b&0xFC) == 0x98 || b == 0xC6
}

func (v *Verifier) checkProtonPKS(ctx context.Context, email string) (maskedHit, status, detail string) {
	if v.offlineHTTP() {
		return "", "skipped", "Offline test mode"
	}
	reqCtx, cancel := context.WithTimeout(ctx, ProtonPKSTimeout)
	defer cancel()

	target := fmt.Sprintf("%s/pks/lookup?op=get&search=%s", v.protonPKSBase, url.QueryEscape(strings.ToLower(strings.TrimSpace(email))))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return "", "skipped", "invalid email"
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", "unavailable", "Proton PKS unreachable"
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusOK && strings.Contains(string(raw), "BEGIN PGP PUBLIC KEY BLOCK") && pgpMatchesCandidateEmail(raw, email) {
		masked := MaskEmail(email)
		return masked, "found", "Proton PKS PGP key verified for " + masked
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", "miss", "No Proton PKS key (404)"
	}
	return "", "miss", fmt.Sprintf("Proton PKS HTTP %d", resp.StatusCode)
}

func (v *Verifier) checkOpenPGPVKS(ctx context.Context, topEmail string) (maskedHit, status, detail string) {
	if v.offlineHTTP() {
		return "", "skipped", "Offline test mode"
	}
	reqCtx, cancel := context.WithTimeout(ctx, OpenPGPTimeout)
	defer cancel()

	target := fmt.Sprintf("%s/vks/v1/by-email/%s", v.openpgpBase, url.PathEscape(strings.ToLower(strings.TrimSpace(topEmail))))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return "", "skipped", "invalid_email"
	}
	req.Header.Set("User-Agent", "ColdReach-Verifier/1.0")
	resp, err := v.httpDoer.Do(req)
	if err != nil {
		return "", "unavailable", "unreachable"
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		if readErr == nil && strings.Contains(string(raw), "BEGIN PGP PUBLIC KEY BLOCK") && pgpMatchesCandidateEmail(raw, topEmail) {
			masked := MaskEmail(topEmail)
			return masked, "found", "verified key for " + masked
		}
		return "", "miss", "invalid or non-PGP VKS payload"
	case http.StatusNotFound:
		return "", "miss", "no key published (404)"
	case http.StatusTooManyRequests, http.StatusForbidden:
		return "", "rate_limited", fmt.Sprintf("rate limited (%d)", resp.StatusCode)
	default:
		return "", "miss", fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
}

func prioritizePatterns(base []string, founderName, domain, inferredFormat, gravRaw string) []string {
	if len(base) == 0 {
		return base
	}
	preferred := strings.ToLower(strings.TrimSpace(gravRaw))
	if preferred == "" && inferredFormat != "" {
		preferred = patternForFormat(founderName, domain, inferredFormat)
	}
	if preferred == "" {
		return base
	}
	out := []string{preferred}
	for _, p := range base {
		if !strings.EqualFold(p, preferred) {
			out = append(out, p)
		}
	}
	return out
}

func patternForFormat(founderName, domain, format string) string {
	first, _, last := splitFounderFirstMiddleLast(founderName)
	if first == "" || domain == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(format, "first@"):
		return first + "@" + domain
	case strings.HasPrefix(format, "first.last@") && last != "":
		return first + "." + last + "@" + domain
	case strings.HasPrefix(format, "flast@") && last != "":
		return fmt.Sprintf("%c%s@%s", first[0], last, domain)
	case strings.HasPrefix(format, "firstlast@") && last != "":
		return first + last + "@" + domain
	case strings.HasPrefix(format, "f.last@") && last != "":
		return fmt.Sprintf("%c.%s@%s", first[0], last, domain)
	case strings.HasPrefix(format, "first_last@") && last != "":
		return first + "_" + last + "@" + domain
	case strings.HasPrefix(format, "firstl@") && last != "":
		return fmt.Sprintf("%s%c@%s", first, last[0], domain)
	default:
		return ""
	}
}

func inferEmailFormat(fullName, lp string) string {
	first, _, last := splitFounderFirstMiddleLast(fullName)
	lp = strings.ToLower(strings.TrimSpace(lp))
	if lp == "" || isGenericRoleLocalPart(lp) {
		return ""
	}
	if first != "" && len(first) > 1 && lp == first {
		return "first@"
	}
	if first != "" && last != "" {
		if len(first) == 1 && lp == first+"."+last {
			return "f.last@"
		}
		if len(last) == 1 && lp == first+last {
			return "firstl@"
		}
		switch lp {
		case first + "." + last:
			return "first.last@"
		case fmt.Sprintf("%c%s", first[0], last):
			return "flast@"
		case first + last:
			return "firstlast@"
		case fmt.Sprintf("%c.%s", first[0], last):
			return "f.last@"
		case first + "_" + last:
			return "first_last@"
		case fmt.Sprintf("%s%c", first, last[0]):
			return "firstl@"
		}
	}
	// Unknown fullName (HN / DMARC rua / metadata): only infer format on clear alphabetical tokens (never v1.20 or dmarc_agg).
	if strings.Contains(lp, "_") {
		segs := strings.Split(lp, "_")
		if len(segs) == 2 && isPureLetters(segs[0]) && len(segs[0]) > 1 && isPureLetters(segs[1]) && len(segs[1]) > 1 {
			return "first_last@"
		}
	}
	if strings.Contains(lp, ".") {
		segs := strings.Split(lp, ".")
		if len(segs) == 2 && isPureLetters(segs[0]) && isPureLetters(segs[1]) {
			if len(segs[0]) == 1 && len(segs[1]) > 1 {
				return "f.last@"
			}
			if len(segs[0]) > 1 && len(segs[1]) > 1 {
				return "first.last@"
			}
		}
	}
	return ""
}

func isPureLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func inferFormatFromRawEmail(fullName, rawEmail string) string {
	return inferEmailFormat(fullName, localPart(rawEmail))
}

func splitFounderFirstLast(founderName string) (first, last string) {
	f, _, l := splitFounderFirstMiddleLast(founderName)
	return f, l
}

func splitFounderFirstMiddleLast(founderName string) (first, middle, last string) {
	parts := strings.Fields(strings.ToLower(founderName))
	var clean []string
	for _, p := range parts {
		if c := cleanAlphaLetters(p); c != "" {
			if len(clean) == 0 && (c == "dr" || c == "mr" || c == "ms" || c == "mrs" || c == "prof") {
				continue
			}
			clean = append(clean, c)
		}
	}
	if len(clean) == 0 {
		return "", "", ""
	}
	if len(clean) == 1 {
		return clean[0], "", ""
	}
	if len(clean) == 2 {
		return clean[0], "", clean[1]
	}
	return clean[0], clean[1], clean[len(clean)-1]
}

func cleanAlphaLetters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func localPart(email string) string {
	at := strings.IndexByte(email, '@')
	if at <= 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[:at]))
}

func isValidCorporateEmail(addr, domainSuffix string) bool {
	if addr == "" || !utf8.ValidString(addr) {
		return false
	}
	if strings.Contains(addr, "users.noreply.github.com") {
		return false
	}
	if !strings.HasSuffix(addr, domainSuffix) {
		return false
	}
	return !isGenericRoleEmail(addr)
}

func isGenericRoleLocalPart(lp string) bool {
	if lp == "" {
		return true
	}
	roleTokens := map[string]bool{
		"support": true, "hello": true, "info": true, "careers": true, "jobs": true,
		"contact": true, "security": true, "secops": true, "infosec": true, "admin": true,
		"sysadmin": true, "team": true, "sales": true, "marketing": true, "noreply": true,
		"no-reply": true, "press": true, "feedback": true, "hi": true, "founders": true,
		"hr": true, "privacy": true, "legal": true, "dmarc": true, "postmaster": true,
		"hostmaster": true, "webmaster": true, "tlsrpt": true, "tls": true, "abuse": true,
		"compliance": true, "reports": true, "report": true, "reporting": true, "alerts": true,
		"alert": true, "noc": true, "soc": true, "devops": true, "infra": true, "billing": true,
		"accounts": true, "bounces": true, "mailer-daemon": true, "bounty": true,
	}
	if roleTokens[lp] {
		return true
	}
	for _, seg := range strings.FieldsFunc(lp, func(r rune) bool { return r == '.' || r == '_' || r == '-' }) {
		if roleTokens[seg] {
			return true
		}
	}
	return false
}

func isGenericRoleEmail(addr string) bool {
	return isGenericRoleLocalPart(localPart(addr))
}

func normalizeGitHubHandle(raw string) string {
	h := strings.TrimSpace(raw)
	h = strings.TrimPrefix(h, "https://github.com/")
	h = strings.TrimPrefix(h, "http://github.com/")
	h = strings.TrimPrefix(h, "@")
	h = strings.Trim(h, "/")
	if idx := strings.IndexAny(h, "/?# "); idx >= 0 {
		h = h[:idx]
	}
	return h
}

// MaskEmail obscures the local part of an email address for safe UI/API display (e.g. "ra***@accuknox.com").
func MaskEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return ""
	}
	local := email[:at]
	dom := email[at+1:]
	runes := []rune(local)
	prefixLen := 2
	if len(runes) <= 2 {
		prefixLen = 1
	}
	return string(runes[:prefixLen]) + "***@" + dom
}

var metaEmailRegex = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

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

var (
	nonAlpha      = regexp.MustCompile(`[^a-z]`)
	validHandleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,38}$`)
)

// GenerateEmailPatterns builds the optimal top-6 permutations (and 3+ word initial pattern).
func GenerateEmailPatterns(founderName, domain string) []string {
	return GenerateStageAwarePatterns(founderName, domain, "", "")
}

// GenerateStageAwarePatterns generates statistically optimal founder email permutations,
// stage-aware ordering (first@ for early stage; promoting first.last@ + flast@ for Series B+/Growth),
// optional {first}.{middle_init}{last_init}@ for 3+ word names, and distinct {github_handle}@.
func GenerateStageAwarePatterns(founderName, domain, githubHandle, stage string) []string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return []string{}
	}

	first, middle, last := splitFounderFirstMiddleLast(founderName)
	if first == "" {
		return []string{"founder@" + domain}
	}
	if last == "" {
		out := []string{first + "@" + domain}
		gh := sanitizeHandleLocalPart(githubHandle)
		if gh != "" && gh != first {
			out = append(out, gh+"@"+domain)
		}
		out = append(out, "hello@"+domain)
		return out
	}

	// Canonical top 7: first@, first.last@, flast@, firstl@, firstlast@, f.last@, first_last@
	pFirst := fmt.Sprintf("%s@%s", first, domain)
	pFirstDotLast := fmt.Sprintf("%s.%s@%s", first, last, domain)
	pFLast := fmt.Sprintf("%c%s@%s", first[0], last, domain)
	pFirstL := fmt.Sprintf("%s%c@%s", first, last[0], domain)
	pFirstLast := fmt.Sprintf("%s%s@%s", first, last, domain)
	pFDotLast := fmt.Sprintf("%c.%s@%s", first[0], last, domain)
	pFirstUnderscoreLast := fmt.Sprintf("%s_%s@%s", first, last, domain)

	var candidates []string
	if isGrowthStage(stage) {
		candidates = []string{pFirstDotLast, pFLast, pFirst, pFirstL, pFirstLast, pFDotLast, pFirstUnderscoreLast}
	} else {
		candidates = []string{pFirst, pFirstDotLast, pFLast, pFirstL, pFirstLast, pFDotLast, pFirstUnderscoreLast}
	}

	if middle != "" {
		// South Indian single-letter surname initial (e.g. "Pranav Raj S" -> also add pranav.raj@ + praj@).
		if len(last) == 1 && len(middle) > 1 {
			candidates = append(candidates,
				fmt.Sprintf("%s.%s@%s", first, middle, domain),
				fmt.Sprintf("%c%s@%s", first[0], middle, domain),
			)
		}
		candidates = append(candidates, fmt.Sprintf("%s.%c%c@%s", first, middle[0], last[0], domain))
	}
	if gh := sanitizeHandleLocalPart(githubHandle); gh != "" && gh != first {
		candidates = append(candidates, fmt.Sprintf("%s@%s", gh, domain))
	}

	seen := make(map[string]bool, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func isGrowthStage(stage string) bool {
	low := strings.ToLower(strings.TrimSpace(stage))
	if strings.Contains(low, "seed") && !strings.Contains(low, "series b") && !strings.Contains(low, "series c") && !strings.Contains(low, "series d") {
		return false
	}
	return strings.Contains(low, "series b") || strings.Contains(low, "series c") || strings.Contains(low, "series d") || strings.Contains(low, "growth")
}

func sanitizeHandleLocalPart(rawHandle string) string {
	h := strings.ToLower(normalizeGitHubHandle(rawHandle))
	if validHandleRe.MatchString(h) {
		return h
	}
	return ""
}

func matchesHostSuffix(host, suffix string) bool {
	return host == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(host, suffix)
}

// ClassifyMXProvider maps MX hostnames (lowest-preference primary first) to common workspace mail providers.
func ClassifyMXProvider(hosts []string) string {
	if len(hosts) == 0 {
		return "None"
	}
	for _, raw := range hosts {
		h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
		switch {
		case matchesHostSuffix(h, ".google.com") || matchesHostSuffix(h, ".googlemail.com") || strings.Contains(h, "aspmx.l.google.com") || strings.HasSuffix(h, ".smtp.goog"):
			return "Google Workspace"
		case matchesHostSuffix(h, ".protection.outlook.com") || matchesHostSuffix(h, ".mail.protection.outlook.com"):
			return "Microsoft 365"
		case matchesHostSuffix(h, ".zoho.com") || matchesHostSuffix(h, ".zoho.in") || matchesHostSuffix(h, ".zoho.eu"):
			return "Zoho"
		case matchesHostSuffix(h, ".protonmail.ch") || matchesHostSuffix(h, ".proton.ch"):
			return "Proton Mail"
		}
	}
	return "Custom"
}

func appendUniqueEmails(dst, src []string) []string {
	seen := make(map[string]bool, len(dst))
	for _, s := range dst {
		seen[strings.ToLower(s)] = true
	}
	for _, s := range src {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		k := strings.ToLower(t)
		if !seen[k] {
			seen[k] = true
			dst = append(dst, t)
		}
	}
	return dst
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
		trimmed := strings.ToLower(strings.TrimSpace(r))
		if trimmed == lowPrefix || strings.HasPrefix(trimmed, lowPrefix+" ") || strings.HasPrefix(trimmed, lowPrefix+";") {
			return true
		}
	}
	return false
}

type defaultSMTPProber struct{}

func isTransientSMTPError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.HasPrefix(msg, "4") || strings.Contains(msg, "450") || strings.Contains(msg, "451") || strings.Contains(msg, "421")
}

func (defaultSMTPProber) Probe(ctx context.Context, mxHost, email string) string {
	status, _ := (defaultSMTPProber{}).ProbeCandidates(ctx, mxHost, email, nil)
	if status == "smtp_verified_deliverable" {
		return "smtp_accepted"
	}
	return status
}

// ProbeCandidates opens a single port-25 connection (max 4s total deadline), tests canary
// to distinguish catch-all vs non-catch-all (Google 550 5.1.1 / M365 DBEB 550 5.4.1),
// and if non-catch-all, runs RSET + RCPT TO across up to Top-3 candidate permutations.
func (defaultSMTPProber) ProbeCandidates(ctx context.Context, mxHost, canary string, candidates []string) (string, string) {
	deadline := time.Now().Add(4 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	probeCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	d := net.Dialer{Timeout: SMTPProbeTimeout}
	conn, err := d.DialContext(probeCtx, "tcp", net.JoinHostPort(mxHost, "25"))
	if err != nil {
		return "port_25_blocked", ""
	}
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, mxHost)
	if err != nil {
		_ = conn.Close()
		return "smtp_handshake_rejected", ""
	}
	defer func() { _ = client.Close() }()

	if err := client.Hello("probe.coldreach.invalid"); err != nil {
		return "smtp_handshake_rejected", ""
	}
	if err := client.Mail("probe@coldreach.invalid"); err != nil {
		return "smtp_handshake_rejected", ""
	}
	if err := client.Rcpt(canary); err != nil {
		if isTransientSMTPError(err) {
			_ = client.Quit()
			return "smtp_greylisted", ""
		}
		// Non-catch-all (e.g. Google 550 5.1.1 or M365 550 5.4.1 DBEB): probe Top-3 candidates via RSET on same socket.
		limit := len(candidates)
		if limit > 3 {
			limit = 3
		}
		for i := 0; i < limit; i++ {
			if time.Until(deadline) <= 250*time.Millisecond {
				break
			}
			cand := candidates[i]
			if err := client.Reset(); err != nil {
				break
			}
			if err := client.Mail("probe@coldreach.invalid"); err != nil {
				break
			}
			if rcptErr := client.Rcpt(cand); rcptErr == nil {
				_ = client.Quit()
				return "smtp_verified_deliverable", cand
			} else if isTransientSMTPError(rcptErr) {
				break
			}
		}
		_ = client.Quit()
		return "smtp_rcpt_rejected", ""
	}
	_ = client.Quit()
	return "smtp_accepted", ""
}
