package verifier

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

type mockResolver struct {
	mx  map[string][]*net.MX
	txt map[string][]string
}

func (m mockResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if recs, ok := m.mx[name]; ok {
		return recs, nil
	}
	return nil, errors.New("no mx")
}

func (m mockResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if recs, ok := m.txt[name]; ok {
		return recs, nil
	}
	return nil, errors.New("no txt")
}

type mockProber struct {
	status string
}

func (p mockProber) Probe(_ context.Context, _, _ string) string {
	return p.status
}

type mockHTTPFunc func(req *http.Request) (*http.Response, error)

func (f mockHTTPFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func makeHTTPResp(status int, body, ct string) *http.Response {
	h := make(http.Header)
	if ct != "" {
		h.Set("Content-Type", ct)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type captureProbeFunc func(addr string) string

func (f captureProbeFunc) Probe(_ context.Context, _, email string) string {
	return f(email)
}

func TestStageAwareTop7PermutationsAndThreeWordAndHandle(t *testing.T) {
	got := GenerateEmailPatterns("Pranay Prateek", "signoz.io")
	want := []string{
		"pranay@signoz.io",
		"pranay.prateek@signoz.io",
		"pprateek@signoz.io",
		"pranayp@signoz.io",
		"pranayprateek@signoz.io",
		"p.prateek@signoz.io",
		"pranay_prateek@signoz.io",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GenerateEmailPatterns() = %v, want %v", got, want)
	}

	// 3+ word name + distinct GitHub handle.
	multi := GenerateStageAwarePatterns("Navaneeth Padanna Kalathil", "tooljet.com", "Navaneeth-pk", "Series A")
	hasMid := false
	hasHandle := false
	for _, p := range multi {
		if p == "navaneeth.pk@tooljet.com" {
			hasMid = true
		}
		if p == "navaneeth-pk@tooljet.com" {
			hasHandle = true
		}
	}
	if !hasMid || !hasHandle {
		t.Fatalf("expected 3-word middle-last init and handle@ in %v", multi)
	}
}

func TestWKDZBase32VectorAndConditionalProtonPKS(t *testing.T) {
	// RFC / GnuPG WKD standard test vector (Joe.Doe@Example.ORG -> joe.doe -> iy9q119eutrkn8s1mk4r39qejnbu3n5q).
	got := WKDHuHash("Joe.Doe")
	want := "iy9q119eutrkn8s1mk4r39qejnbu3n5q"
	if got != want {
		t.Fatalf("WKDHuHash(Joe.Doe) = %q, want %q", got, want)
	}
	if WKDHuHash("  JOE ") != WKDHuHash("joe") {
		t.Fatalf("expected case/whitespace-insensitive WKDHuHash")
	}
	joeHash := WKDHuHash("joe")

	ResetCircuitBreakers()
	defer ResetCircuitBreakers()

	// Valid RFC 4880 OpenPGP binary key packet (>64 bytes, 0x99 tag header) -> verified_crypto_https.
	validPGPKey := "\x99\x01\x0d" + strings.Repeat("\xab", 72)
	wkdV := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"gnupg.org": {{Host: "aspmx.l.google.com.", Pref: 1}}},
		},
		SMTPProber: mockProber{status: "skipped"},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "wkd.test") && strings.Contains(req.URL.Path, joeHash) {
				return makeHTTPResp(http.StatusOK, validPGPKey, "application/octet-stream"), nil
			}
			return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
		ProtonPKSBase: "https://proton.test",
		OpenPGPBase:   "https://openpgp.test",
	})
	wkdRes := wkdV.Verify(context.Background(), VerifyRequest{
		FounderName: "Joe Tester",
		Domain:      "gnupg.org",
	})
	if wkdRes.WKDHit != "jo***@gnupg.org" || wkdRes.Confidence != ConfVerifiedCryptoHTTPS {
		t.Fatalf("expected WKD verified_crypto_https, got wkd=%q conf=%q trace=%+v", wkdRes.WKDHit, wkdRes.Confidence, wkdRes.Trace)
	}

	// HTML 200 OK soft-404 and <64 byte payloads MUST be rejected by RFC 4880 guard.
	soft404WKD := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"soft404.dev": {{Host: "aspmx.l.google.com.", Pref: 1}}},
		},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "wkd.test") {
				return makeHTTPResp(http.StatusOK, "<!doctype html><html><body>Not found on WKD</body></html>"+strings.Repeat(" ", 40), "text/html"), nil
			}
			return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
		}),
		GitHubAPIBase: "https://api.github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})
	softRes := soft404WKD.Verify(context.Background(), VerifyRequest{
		FounderName: "Joe Tester",
		Domain:      "soft404.dev",
	})
	if softRes.WKDHit != "" || softRes.Confidence == ConfVerifiedCryptoHTTPS {
		t.Fatalf("expected WKD HTML soft-404 rejected, got wkd=%q conf=%q", softRes.WKDHit, softRes.Confidence)
	}

	// Verify Proton PKS runs ONLY when MX == Proton Mail and skips on Google Workspace.
	alicePGP := append(makePGPPacket(openPGPTagPublicKey, make([]byte, 72)), makePGPPacket(openPGPTagUserID, []byte("Alice Dev <alice@pm.me>"))...)
	aliceArmored := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + base64.StdEncoding.EncodeToString(alicePGP) + "\n=abcd\n-----END PGP PUBLIC KEY BLOCK-----\n"
	var protonCalls atomic.Int32
	protonHTTP := mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "proton.test") {
			protonCalls.Add(1)
			return makeHTTPResp(http.StatusOK, aliceArmored, "application/pgp-keys"), nil
		}
		return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
	})
	nonProton := NewWithOptions(VerifierOptions{
		Resolver:      mockResolver{mx: map[string][]*net.MX{"google.io": {{Host: "aspmx.l.google.com.", Pref: 1}}}},
		HTTPDoer:      protonHTTP,
		GitHubAPIBase: "https://api.github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
		ProtonPKSBase: "https://proton.test",
	})
	nonProton.Verify(context.Background(), VerifyRequest{FounderName: "Alice Dev", Domain: "google.io"})
	if protonCalls.Load() != 0 {
		t.Fatalf("Proton PKS should NOT be called for Google Workspace MX (called %d times)", protonCalls.Load())
	}

	protonV := NewWithOptions(VerifierOptions{
		Resolver:      mockResolver{mx: map[string][]*net.MX{"pm.me": {{Host: "mail.protonmail.ch.", Pref: 10}}}},
		HTTPDoer:      protonHTTP,
		GitHubAPIBase: "https://api.github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
		ProtonPKSBase: "https://proton.test",
	})
	pRes := protonV.Verify(context.Background(), VerifyRequest{FounderName: "Alice Dev", Domain: "pm.me"})
	if protonCalls.Load() != 1 || pRes.ProtonHit != "al***@pm.me" || pRes.Confidence != ConfVerifiedCryptoHTTPS {
		t.Fatalf("expected Proton PKS hit for Proton Mail MX, calls=%d hit=%q conf=%q", protonCalls.Load(), pRes.ProtonHit, pRes.Confidence)
	}
}

func TestDNSGatekeeperShortCircuitsHTTPWhenNoMX(t *testing.T) {
	ResetCircuitBreakers()
	var httpCalls atomic.Int32
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{}, // no MX records!
		HTTPDoer: mockHTTPFunc(func(_ *http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return makeHTTPResp(http.StatusOK, "", "text/plain"), nil
		}),
	})
	res := v.Verify(context.Background(), VerifyRequest{FounderName: "No MX", Domain: "nomx.invalid"})
	if httpCalls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls when MX does not exist, got %d", httpCalls.Load())
	}
	if res.Confidence != ConfUnverifiedNoMX {
		t.Fatalf("expected %q, got %q", ConfUnverifiedNoMX, res.Confidence)
	}
}

func TestGitHubRateLimitCircuitBreakerFallsBackToAtomAndPatch(t *testing.T) {
	ResetCircuitBreakers()
	defer ResetCircuitBreakers()

	var restCalls atomic.Int32
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"accuknox.com": {{Host: "aspmx.l.google.com.", Pref: 1}}},
			txt: map[string][]string{
				"accuknox.com":           {"v=spf1 include:_spf.google.com ~all"},
				"_dmarc.accuknox.com":    {"v=DMARC1; p=reject; rua=mailto:dmarc@accuknox.com"},
				"_smtp._tls.accuknox.com": {"v=TLSRPTv1; rua=mailto:tls@accuknox.com"},
			},
		},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Host, "api.github.test"):
				restCalls.Add(1)
				return makeHTTPResp(http.StatusForbidden, `{"message":"API rate limit exceeded"}`, "application/json"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "commits.atom"):
				atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><link href="https://github.test/kubearmor/KubeArmor/commit/abc123"/></entry>
</feed>`
				return makeHTTPResp(http.StatusOK, atom, "application/atom+xml"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/abc123.patch"):
				patch := "From abc123 Mon Sep 17 00:00:00 2001\nFrom: Rahul Jadhav <rahul@accuknox.com>\nDate: Sat, 1 Jan 2026\nSubject: [PATCH] fix\n"
				return makeHTTPResp(http.StatusOK, patch, "text/plain"), nil
			default:
				return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
			}
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:    "f_accuknox_rahul",
		FounderName:  "Rahul Jadhav",
		GitHubHandle: "nyrahul",
		SourceURL:    "https://github.com/kubearmor/KubeArmor",
		Domain:       "accuknox.com",
	})

	if res.DiscoveredEmail != "ra***@accuknox.com" || res.Confidence != ConfDiscoveredDirect {
		t.Fatalf("expected atom+.patch fallback discovery ra***@accuknox.com (%s), got email=%q conf=%q trace=%+v",
			ConfDiscoveredDirect, res.DiscoveredEmail, res.Confidence, res.Trace)
	}
	if !res.TLSRPT {
		t.Fatalf("expected RFC 8460 TLSRPT detected true")
	}

	// Second call while circuit breaker is open must skip api.github.test entirely and go straight to atom+.patch!
	before := restCalls.Load()
	res2 := v.Verify(context.Background(), VerifyRequest{
		FounderID:    "f_accuknox_rahul",
		FounderName:  "Rahul Jadhav",
		GitHubHandle: "nyrahul",
		SourceURL:    "https://github.com/kubearmor/KubeArmor",
		Domain:       "accuknox.com",
	})
	if restCalls.Load() != before {
		t.Fatalf("expected breaker to bypass api.github.test while open (before=%d after=%d)", before, restCalls.Load())
	}
	if res2.DiscoveredEmail != "ra***@accuknox.com" {
		t.Fatalf("expected atom fallback on breaker open call, got %+v", res2)
	}
}

func TestGravatar429BreakerAndMonotonicConfidenceLattice(t *testing.T) {
	ResetCircuitBreakers()
	defer ResetCircuitBreakers()

	// Confirm monotonic ordering: verified_crypto_https > discovered_direct > verified_gravatar_https > pattern_confirmed_mx > mx_inferred_pattern > unverified_no_mx
	tiers := []string{
		ConfUnverifiedNoMX,
		ConfMXInferredPattern,
		ConfPatternConfirmedMX,
		ConfVerifiedGravatarHTTP,
		ConfDiscoveredDirect,
		ConfVerifiedCryptoHTTPS,
	}
	for i := 1; i < len(tiers); i++ {
		if ConfidenceRank(tiers[i]) <= ConfidenceRank(tiers[i-1]) {
			t.Fatalf("monotonic rank broken between %s and %s", tiers[i-1], tiers[i])
		}
		if ElevateConfidence(tiers[i], tiers[i-1]) != tiers[i] {
			t.Fatalf("ElevateConfidence downgraded %s to %s", tiers[i], tiers[i-1])
		}
	}

	// Verify Gravatar 429 trips breaker & reports rate_limited cleanly while preserving Stage 2 HN hit!
	targetHash := GravatarSHA256("vishnu@ente.io")
	sumCheck := sha256.Sum256([]byte("vishnu@ente.io"))
	if targetHash != hex.EncodeToString(sumCheck[:]) {
		t.Fatalf("sha256 mismatch")
	}

	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"ente.io": {{Host: "mx.zoho.com.", Pref: 10}}},
		},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Host, "hn.algolia.test"):
				return makeHTTPResp(http.StatusOK, `{"hits":[{"author":"mod","comment_text":"reach vishnu@ente.io or support@ente.io"}]}`, "application/json"), nil
			case strings.Contains(req.URL.Host, "gravatar.test"):
				return makeHTTPResp(http.StatusTooManyRequests, "slow down", "text/plain"), nil
			default:
				return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
			}
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})

	res := v.Verify(context.Background(), VerifyRequest{
		FounderName: "Vishnu Mohandas",
		Domain:      "ente.io",
	})
	if res.Confidence != ConfDiscoveredDirect {
		t.Fatalf("expected Stage 2 direct hit preserved (%s) even with Gravatar 429, got %q", ConfDiscoveredDirect, res.Confidence)
	}
	sawGravRateLimit := false
	for _, st := range res.Trace {
		if st.Stage == "gravatar_sha256_https" && st.Status == "rate_limited" {
			sawGravRateLimit = true
		}
	}
	if !sawGravRateLimit {
		t.Fatalf("expected gravatar_sha256_https status=rate_limited in trace: %+v", res.Trace)
	}
}

func TestVerifyDomainMXSPFDMARCAndDeepFallback(t *testing.T) {
	ResetCircuitBreakers()
	var seenProbeAddr string
	v := NewWithDeps(
		mockResolver{
			mx: map[string][]*net.MX{
				"signoz.io": {
					{Host: "alt1.aspmx.l.google.com.", Pref: 5},
					{Host: "aspmx.l.google.com.", Pref: 1},
				},
			},
			txt: map[string][]string{
				"signoz.io":        {"v=spf1 include:_spf.google.com ~all"},
				"_dmarc.signoz.io": {"v=DMARC1; p=quarantine;"},
			},
		},
		captureProbeFunc(func(addr string) string {
			seenProbeAddr = addr
			return "port_25_blocked"
		}),
	)

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:   "f_signoz_pranay",
		FounderName: "Pranay Prateek",
		Domain:      "signoz.io",
		DeepProbe:   true,
	})

	if res.MXProvider != "Google Workspace" || !res.SPF || !res.DMARC {
		t.Fatalf("unexpected DNS results: %+v", res)
	}
	if !strings.HasPrefix(seenProbeAddr, "zz-probe-") || res.SMTPProbe != "port_25_blocked" {
		t.Fatalf("expected randomized catch-all probe port_25_blocked, got addr=%q probe=%q", seenProbeAddr, res.SMTPProbe)
	}
	if ConfidenceRank(res.Confidence) < ConfidenceRank(ConfMXInferredPattern) {
		t.Fatalf("expected at least %s, got %q", ConfMXInferredPattern, res.Confidence)
	}
}

func TestGitHubOrgForkPoisoningFilterAndAtomBotPatchGuard(t *testing.T) {
	ResetCircuitBreakers()
	defer ResetCircuitBreakers()

	var scannedForkRepo atomic.Bool
	var scannedBotCommit atomic.Bool
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"simplismart.ai": {{Host: "aspmx.l.google.com.", Pref: 1}}},
		},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Host, "api.github.test") && (req.URL.Path == "/users/simpli-smart/repos" || req.URL.Path == "/orgs/simpli-smart/repos"):
				// Must skip fork=true tensorrt_llm and pick non-fork infer-engine.
				return makeHTTPResp(http.StatusOK, `[
					{"name":"tensorrt_llm","fork":true},
					{"name":"infer-engine","fork":false}
				]`, "application/json"), nil
			case strings.Contains(req.URL.Host, "api.github.test") && strings.Contains(req.URL.Path, "tensorrt_llm"):
				scannedForkRepo.Store(true)
				return makeHTTPResp(http.StatusOK, `[]`, "application/json"), nil
			case strings.Contains(req.URL.Host, "api.github.test") && req.URL.Path == "/repos/simpli-smart/infer-engine/commits":
				return makeHTTPResp(http.StatusForbidden, `{"message":"rate limit"}`, "application/json"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.Contains(req.URL.Path, "/simpli-smart/infer-engine/commits.atom"):
				atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><author><name>dependabot[bot]</name></author><link href="https://github.test/simpli-smart/infer-engine/commit/bot1"/></entry>
  <entry><author><name>github-actions</name></author><link href="https://github.test/simpli-smart/infer-engine/commit/bot2"/></entry>
  <entry><author><name>Devansh</name></author><link href="https://github.test/simpli-smart/infer-engine/commit/htmlbad"/></entry>
  <entry><author><name>Devansh Ghatak</name></author><link href="https://github.test/simpli-smart/infer-engine/commit/hum1"/></entry>
</feed>`
				return makeHTTPResp(http.StatusOK, atom, "application/atom+xml"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.Contains(req.URL.Path, "/commit/bot"):
				scannedBotCommit.Store(true)
				return makeHTTPResp(http.StatusOK, "From bot1\nFrom: dependabot[bot] <bot@users.noreply.github.com>\n", "text/plain"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/htmlbad.patch"):
				// HTML error page 200 OK lacking "From " header must be skipped.
				return makeHTTPResp(http.StatusOK, "<html><body>Rate limited</body></html>", "text/html"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/hum1.patch"):
				return makeHTTPResp(http.StatusOK, "From hum1 Mon Sep 17 00:00:00 2001\nFrom: Devansh Ghatak <devansh@simplismart.ai>\nDate: Sat, 1 Jan 2026\n", "text/plain"), nil
			default:
				return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
			}
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:    "f_simplismart_devansh",
		FounderName:  "Devansh Ghatak",
		GitHubHandle: "ghatakdevansh",
		SourceURL:    "https://github.com/simpli-smart",
		Domain:       "simplismart.ai",
	})
	if scannedForkRepo.Load() {
		t.Fatalf("org scanner must NEVER scan fork=true repo tensorrt_llm")
	}
	if scannedBotCommit.Load() {
		t.Fatalf("atom scanner must skip dependabot[bot] and github-actions entries")
	}
	if res.DiscoveredEmail != "de***@simplismart.ai" || res.Confidence != ConfDiscoveredDirect {
		t.Fatalf("expected de***@simplismart.ai via non-fork atom+.patch, got %q (%s) trace=%+v", res.DiscoveredEmail, res.Confidence, res.Trace)
	}
}

func TestMaskPatternsStageOrderSouthIndianAndDMARCRoleFilter(t *testing.T) {
	// Series B growth stage prioritizes first.last@ ahead of first@.
	growth := GenerateStageAwarePatterns("Pranay Prateek", "acme.io", "", "Series B")
	if len(growth) < 3 || growth[0] != "pranay.prateek@acme.io" {
		t.Fatalf("expected first.last@ first for Series B growth stage, got %v", growth)
	}
	// Seed/Growth prefers first@ ahead of first.last@.
	seed := GenerateStageAwarePatterns("Pranay Prateek", "signoz.io", "", "Seed / Growth")
	if len(seed) == 0 || seed[0] != "pranay@signoz.io" {
		t.Fatalf("expected first@ first for Seed / Growth stage, got %v", seed)
	}
	// South Indian trailing initial includes pranav.raj@.
	chatwootPats := GenerateStageAwarePatterns("Pranav Raj S", "chatwoot.com", "pranavrajs", "Series A")
	foundPranavRaj := false
	for _, p := range chatwootPats {
		if p == "pranav.raj@chatwoot.com" {
			foundPranavRaj = true
		}
	}
	if !foundPranavRaj {
		t.Fatalf("expected pranav.raj@chatwoot.com in %v", chatwootPats)
	}
	if got := inferEmailFormat("Pranav Raj S", "pranavs"); got != "firstl@" {
		t.Fatalf("expected firstl@ for Pranav Raj S -> pranavs, got %q", got)
	}
	// DMARC role alias must never infer first.last@.
	if got := inferEmailFormat("", "dmarc.reports"); got != "" {
		t.Fatalf("expected role email dmarc.reports ignored, got %q", got)
	}
	if got := inferEmailFormat("", "v1.20"); got != "" {
		t.Fatalf("expected numeric alias v1.20 ignored, got %q", got)
	}
}

func TestVerifyMasksReturnedPatternsAndRejectsMisattributedAtomAuthor(t *testing.T) {
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{
			mx: map[string][]*net.MX{"signoz.io": {{Host: "aspmx.l.google.com.", Pref: 1}}},
		},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Host, "api.github.test"):
				return makeHTTPResp(http.StatusTooManyRequests, "rate limited", "application/json"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.Contains(req.URL.Path, "commits.atom"):
				// Entry 1 is by a coworker even in ?author=pranay01 feed; Entry 2 is by Pranay.
				atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><author><name>coworker</name></author><link href="https://github.test/SigNoz/signoz/commit/c1"/></entry>
  <entry><author><name>pranay01</name></author><link href="https://github.test/SigNoz/signoz/commit/c2"/></entry>
</feed>`
				return makeHTTPResp(http.StatusOK, atom, "application/atom+xml"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/c1.patch"):
				return makeHTTPResp(http.StatusOK, "From c1\nFrom: Ravi Kumar <ravi.kumar@signoz.io>\nDate: Sat, 1 Jan 2026\n", "text/plain"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/c2.patch"):
				return makeHTTPResp(http.StatusOK, "From c2\nFrom: =?UTF-8?q?Pranay=20Prateek?= <pranay@signoz.io>\nDate: Sat, 1 Jan 2026\n", "text/plain"), nil
			default:
				return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
			}
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:    "f_signoz_pranay",
		FounderName:  "Pranay Prateek",
		GitHubHandle: "pranay01",
		SourceURL:    "https://github.com/SigNoz/signoz",
		Domain:       "signoz.io.",
	})
	if res.DiscoveredEmail != "pr***@signoz.io" || res.InferredFormat != "first@" {
		t.Fatalf("expected pranay direct email after coworker commit and RFC2047 decode, got email=%q fmt=%q", res.DiscoveredEmail, res.InferredFormat)
	}
	for _, pat := range res.Patterns {
		if !strings.Contains(pat, "***@") {
			t.Fatalf("VerifyResult.Patterns leaked unmasked email: %q", pat)
		}
	}
}

func makePGPPacket(tag byte, body []byte) []byte {
	hdr := byte(0xC0 | (tag & 0x3F))
	l := len(body)
	if l < 192 {
		return append([]byte{hdr, byte(l)}, body...)
	}
	return append([]byte{hdr, 255, byte(l >> 24), byte(l >> 16), byte(l >> 8), byte(l)}, body...)
}

func TestOpenPGPTag13ExtractorAndGitHubGPGKey(t *testing.T) {
	pubPkt := makePGPPacket(openPGPTagPublicKey, make([]byte, 72))
	uidPkt := makePGPPacket(openPGPTagUserID, []byte("Pranay Prateek <pranay@signoz.io>"))
	rawKey := append(pubPkt, uidPkt...)
	armored := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" +
		base64.StdEncoding.EncodeToString(rawKey) + "\n=abcd\n-----END PGP PUBLIC KEY BLOCK-----\n"

	var restCalls atomic.Int32
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{mx: map[string][]*net.MX{"signoz.io": {{Host: "aspmx.l.google.com.", Pref: 1}}}},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "api.github.test") {
				restCalls.Add(1)
				return makeHTTPResp(http.StatusOK, `{}`, "application/json"), nil
			}
			if strings.Contains(req.URL.Host, "github.test") && req.URL.Path == "/pranay01.gpg" {
				return makeHTTPResp(http.StatusOK, armored, "text/plain"), nil
			}
			return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:    "f_signoz_pranay",
		FounderName:  "Pranay Prateek",
		GitHubHandle: "pranay01",
		Domain:       "signoz.io",
	})
	if restCalls.Load() != 0 {
		t.Fatalf("expected github.com/{handle}.gpg to short-circuit without consuming REST quota, got %d REST calls", restCalls.Load())
	}
	if res.DiscoveredEmail != "pr***@signoz.io" || res.PatternSource != "github_gpg_key" || res.Confidence != ConfDiscoveredDirect {
		t.Fatalf("expected pr***@signoz.io via github_gpg_key, got email=%q src=%q conf=%q", res.DiscoveredEmail, res.PatternSource, res.Confidence)
	}

	// WKD Tag 13 mismatch guard: key with different Tag 13 User ID must not match joe@gnupg.org.
	wrongUID := append(makePGPPacket(openPGPTagPublicKey, make([]byte, 72)), makePGPPacket(openPGPTagUserID, []byte("Wrong Person <wrong@gnupg.org>"))...)
	if pgpMatchesCandidateEmail(wrongUID, "joe@gnupg.org") {
		t.Fatalf("expected mismatched Tag 13 User ID rejected for joe@gnupg.org")
	}
	if !pgpMatchesCandidateEmail(rawKey, "pranay@signoz.io") {
		t.Fatalf("expected matching Tag 13 User ID accepted for pranay@signoz.io")
	}
}

type nullMXResolver struct{}

func (nullMXResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "malformed DNS records", Name: name}
}
func (nullMXResolver) LookupTXT(_ context.Context, _ string) ([]string, error) { return nil, nil }

func TestHTMLOrgRepoFallbackAndNullMX(t *testing.T) {
	// 1. HTML org repo fallback when api.github is rate-limited for org-only URL.
	v := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{mx: map[string][]*net.MX{"simplismart.ai": {{Host: "aspmx.l.google.com.", Pref: 1}}}},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Host, "api.github.test"):
				return makeHTTPResp(http.StatusTooManyRequests, `{"message":"rate limit"}`, "application/json"), nil
			case strings.Contains(req.URL.Host, "github.test") && req.URL.Path == "/orgs/simpli-smart/repositories":
				htmlBody := `<a href="/simpli-smart/vllm-engine" itemprop="name codeRepository">vllm-engine</a>`
				return makeHTTPResp(http.StatusOK, htmlBody, "text/html"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.Contains(req.URL.Path, "/simpli-smart/vllm-engine/commits.atom"):
				atom := `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><entry><author><name>Devansh Ghatak</name></author><link href="https://github.test/simpli-smart/vllm-engine/commit/c1"/></entry></feed>`
				return makeHTTPResp(http.StatusOK, atom, "application/atom+xml"), nil
			case strings.Contains(req.URL.Host, "github.test") && strings.HasSuffix(req.URL.Path, "/commit/c1.patch"):
				return makeHTTPResp(http.StatusOK, "From c1\nFrom: Devansh Ghatak <devansh@simplismart.ai>\nDate: Sat, 1 Jan 2026\n", "text/plain"), nil
			default:
				return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
			}
		}),
		GitHubAPIBase: "https://api.github.test",
		GitHubWebBase: "https://github.test",
		HNAPIBase:     "https://hn.algolia.test",
		GravatarBase:  "https://gravatar.test",
		WKDBase:       "https://wkd.test",
	})
	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:   "f_simplismart_devansh",
		FounderName: "Devansh Ghatak",
		SourceURL:   "https://github.com/simpli-smart",
		Domain:      "simplismart.ai",
	})
	if res.DiscoveredEmail != "de***@simplismart.ai" || res.Confidence != ConfDiscoveredDirect {
		t.Fatalf("expected HTML org repo fallback to find de***@simplismart.ai, got %+v", res)
	}

	// 2. RFC 7505 Null MX short-circuits explicitly.
	nullV := NewWithOptions(VerifierOptions{Resolver: nullMXResolver{}})
	nullRes := nullV.Verify(context.Background(), VerifyRequest{FounderName: "No Mail", Domain: "example.invalid"})
	if nullRes.MXProvider != "Null MX (No Mail)" || len(nullRes.Trace) == 0 || nullRes.Trace[0].Status != "null_mx" {
		t.Fatalf("expected RFC 7505 null_mx trace and provider, got %+v", nullRes)
	}
}

func TestGravatarV3ProfileConfirmationAndOptInSMTPRSET(t *testing.T) {
	var v3Calls atomic.Int32
	targetHash := GravatarSHA256("devansh@simplismart.ai")

	vMiss := NewWithOptions(VerifierOptions{
		Resolver: mockResolver{mx: map[string][]*net.MX{"nomatch.io": {{Host: "aspmx.l.google.com.", Pref: 1}}}},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "grav-api.test") {
				v3Calls.Add(1)
			}
			return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
		}),
		GitHubAPIBase:   "https://api.github.test",
		HNAPIBase:       "https://hn.algolia.test",
		GravatarBase:    "https://gravatar.test",
		GravatarAPIBase: "https://grav-api.test",
	})
	vMiss.Verify(context.Background(), VerifyRequest{FounderName: "Miss User", Domain: "nomatch.io"})
	if v3Calls.Load() != 0 {
		t.Fatalf("expected ZERO Gravatar v3 calls when ?d=404 misses, got %d", v3Calls.Load())
	}

	// Now simulate ?d=404 200 OK hit followed by v3 profile confirmation + opt-in RSET probe.
	vHit := NewWithOptions(VerifierOptions{
		Resolver:   mockResolver{mx: map[string][]*net.MX{"simplismart.ai": {{Host: "aspmx.l.google.com.", Pref: 1}}}},
		SMTPProber: mockMultiProber{status: "smtp_verified_deliverable", email: "devansh@simplismart.ai"},
		HTTPDoer: mockHTTPFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "gravatar.test") && strings.Contains(req.URL.Path, targetHash) {
				return makeHTTPResp(http.StatusOK, "", "image/png"), nil
			}
			if strings.Contains(req.URL.Host, "grav-api.test") && strings.Contains(req.URL.Path, targetHash) {
				v3Calls.Add(1)
				return makeHTTPResp(http.StatusOK, `{"display_name":"Devansh Ghatak","verified_accounts":[{"service_type":"github","url":"https://github.com/ghatakdevansh"}]}`, "application/json"), nil
			}
			return makeHTTPResp(http.StatusNotFound, "", "text/plain"), nil
		}),
		GitHubAPIBase:   "https://api.github.test",
		HNAPIBase:       "https://hn.algolia.test",
		GravatarBase:    "https://gravatar.test",
		GravatarAPIBase: "https://grav-api.test",
	})
	// deep_probe=false: Gravatar v3 promotes to discovered_direct cleanly, SMTP skipped.
	rNoDeep := vHit.Verify(context.Background(), VerifyRequest{
		FounderName:  "Devansh Ghatak",
		GitHubHandle: "ghatakdevansh",
		Domain:       "simplismart.ai",
		DeepProbe:    false,
	})
	if v3Calls.Load() != 1 || rNoDeep.Confidence != ConfDiscoveredDirect || rNoDeep.PatternSource != "gravatar_v3_verified" {
		t.Fatalf("expected Gravatar v3 confirmation without deep probe, got v3Calls=%d conf=%q src=%q", v3Calls.Load(), rNoDeep.Confidence, rNoDeep.PatternSource)
	}
	// deep_probe=true: SMTP RSET promotes cleanly to verified_smtp_deliverable.
	rDeep := vHit.Verify(context.Background(), VerifyRequest{
		FounderName:  "Devansh Ghatak",
		GitHubHandle: "ghatakdevansh",
		Domain:       "simplismart.ai",
		DeepProbe:    true,
	})
	if rDeep.Confidence != ConfVerifiedSMTPDeliverable || rDeep.SMTPProbe != "smtp_verified_deliverable" {
		t.Fatalf("expected verified_smtp_deliverable under deep_probe=true, got conf=%q probe=%q", rDeep.Confidence, rDeep.SMTPProbe)
	}
}

type mockMultiProber struct {
	status string
	email  string
}

func (m mockMultiProber) Probe(_ context.Context, _, _ string) string { return m.status }
func (m mockMultiProber) ProbeCandidates(_ context.Context, _, _ string, _ []string) (string, string) {
	return m.status, m.email
}
