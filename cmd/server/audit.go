package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"coldreach/data"
	"coldreach/internal/verifier"
)

type auditSeedStartup struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Domain     string `json:"domain"`
	WebsiteURL string `json:"website_url"`
	Stage      string `json:"stage"`
	Sector     string `json:"sector"`
	SourceURL  string `json:"source_url"`
	Founders   []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		GitHubHandle string `json:"github_handle"`
	} `json:"founders"`
}

type auditRow struct {
	StartupName    string
	Domain         string
	Sector         string
	FounderName    string
	WebsiteStatus  string
	WebsiteDead    bool
	SourceStatus   string
	SourceDead     bool
	DirectHit      string
	GravatarHit    string
	CryptoHit      string
	PatternConfirm string
	MXProvider     string
	SPF            bool
	DMARC          bool
	TLSRPT         bool
	Confidence     string
}

func runDataAudit(ctx context.Context, w io.Writer, auditFile string) error {
	targetLabel := strings.TrimSpace(auditFile)
	rawJSON := data.StartupsJSON
	if targetLabel != "" && targetLabel != "data/startups.json" {
		fileBytes, err := os.ReadFile(targetLabel)
		if err != nil {
			return fmt.Errorf("read audit file %q: %w", targetLabel, err)
		}
		rawJSON = fileBytes
	} else {
		targetLabel = "data/startups.json"
		if fileBytes, err := os.ReadFile(targetLabel); err == nil {
			rawJSON = fileBytes
		}
	}

	var seeds []auditSeedStartup
	if err := json.Unmarshal(rawJSON, &seeds); err != nil {
		return fmt.Errorf("unmarshal startups seed: %w", err)
	}

	httpClient := &http.Client{Timeout: 6 * time.Second}
	v := verifier.New()

	type task struct {
		startupIdx int
		founderIdx int
	}
	var tasks []task
	for si, s := range seeds {
		for fi := range s.Founders {
			tasks = append(tasks, task{startupIdx: si, founderIdx: fi})
		}
	}

	type urlProbe struct {
		websiteStatus string
		websiteDead   bool
		sourceStatus  string
		sourceDead    bool
	}
	siteProbes := make([]urlProbe, len(seeds))

	sem := make(chan struct{}, verifier.MaxWorkers)
	var siteWG sync.WaitGroup
	for si, s := range seeds {
		siteWG.Add(1)
		go func(idx int, st auditSeedStartup) {
			defer siteWG.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				siteProbes[idx] = urlProbe{websiteStatus: "cancelled", websiteDead: true, sourceStatus: "cancelled", sourceDead: true}
				return
			}
			ws, wd := checkHTTPURL(ctx, httpClient, st.WebsiteURL)
			ss, sd := checkHTTPURL(ctx, httpClient, st.SourceURL)
			siteProbes[idx] = urlProbe{
				websiteStatus: ws,
				websiteDead:   wd,
				sourceStatus:  ss,
				sourceDead:    sd,
			}
		}(si, s)
	}
	siteWG.Wait()

	rows := make([]auditRow, len(tasks))
	var fWG sync.WaitGroup
	for ti, t := range tasks {
		fWG.Add(1)
		go func(rowIdx int, tk task) {
			defer fWG.Done()
			st := seeds[tk.startupIdx]
			fn := st.Founders[tk.founderIdx]
			probe := siteProbes[tk.startupIdx]

			res := v.Verify(ctx, verifier.VerifyRequest{
				FounderID:    fn.ID,
				FounderName:  fn.Name,
				GitHubHandle: fn.GitHubHandle,
				StartupStage: st.Stage,
				SourceURL:    st.SourceURL,
				Domain:       st.Domain,
				DeepProbe:    false,
			})

			patConfirm := ""
			if res.PatternSource != "" && res.InferredFormat != "" {
				patConfirm = fmt.Sprintf("%s (%s)", res.InferredFormat, res.PatternSource)
			}
			cryptoHit := res.WKDHit
			if cryptoHit == "" {
				cryptoHit = res.ProtonHit
			}

			rows[rowIdx] = auditRow{
				StartupName:    st.Name,
				Domain:         st.Domain,
				Sector:         st.Sector,
				FounderName:    fn.Name,
				WebsiteStatus:  probe.websiteStatus,
				WebsiteDead:    probe.websiteDead,
				SourceStatus:   probe.sourceStatus,
				SourceDead:     probe.sourceDead,
				DirectHit:      res.DiscoveredEmail,
				GravatarHit:    res.GravatarHit,
				CryptoHit:      cryptoHit,
				PatternConfirm: patConfirm,
				MXProvider:     res.MXProvider,
				SPF:            res.SPF,
				DMARC:          res.DMARC,
				TLSRPT:         res.TLSRPT,
				Confidence:     res.Confidence,
			}
		}(ti, t)
	}
	fWG.Wait()

	mxCounts := make(map[string]int)
	confCounts := make(map[string]int)
	var spfOK, dmarcOK, tlsrptOK, directHits, gravHits, cryptoHits, patternConfirms, siteDeadCnt, srcDeadCnt, wafCnt int
	var broken []string

	seenSiteDead := make(map[string]bool)
	for si, st := range seeds {
		p := siteProbes[si]
		if strings.Contains(p.websiteStatus, "WAF") {
			wafCnt++
		}
		if p.websiteDead {
			siteDeadCnt++
			if !seenSiteDead[st.Name+":web"] {
				seenSiteDead[st.Name+":web"] = true
				broken = append(broken, fmt.Sprintf("- **%s** (`website_url`): %s -> %s", st.Name, st.WebsiteURL, p.websiteStatus))
			}
		}
		if p.sourceDead {
			srcDeadCnt++
			if !seenSiteDead[st.Name+":src"] {
				seenSiteDead[st.Name+":src"] = true
				broken = append(broken, fmt.Sprintf("- **%s** (`source_url`): %s -> %s", st.Name, st.SourceURL, p.sourceStatus))
			}
		}
	}

	for _, r := range rows {
		mxCounts[r.MXProvider]++
		confCounts[r.Confidence]++
		if r.SPF {
			spfOK++
		}
		if r.DMARC {
			dmarcOK++
		}
		if r.TLSRPT {
			tlsrptOK++
		}
		if r.DirectHit != "" {
			directHits++
		}
		if r.GravatarHit != "" {
			gravHits++
		}
		if r.CryptoHit != "" {
			cryptoHits++
		}
		if r.PatternConfirm != "" {
			patternConfirms++
		}
	}

	formatMap := func(m map[string]int) string {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s: %d", k, m[k]))
		}
		return strings.Join(parts, " · ")
	}

	fmt.Fprintf(w, "# ColdReach Seed Audit (`%s`)\n\n", targetLabel)
	fmt.Fprintf(w, "- **Startups Audited:** %d (%d reachable / %d WAF-protected, %d dead/error)\n", len(seeds), len(seeds)-siteDeadCnt, wafCnt, siteDeadCnt)
	fmt.Fprintf(w, "- **Source URLs Reachable:** %d / %d (%d dead/error)\n", len(seeds)-srcDeadCnt, len(seeds), srcDeadCnt)
	fmt.Fprintf(w, "- **Founders Audited:** %d\n", len(rows))
	fmt.Fprintf(w, "- **Direct Discovered Emails (GitHub REST/Atom + HN Algolia):** %d\n", directHits)
	fmt.Fprintf(w, "- **Gravatar SHA-256 HTTPS Verified Hits:** %d\n", gravHits)
	fmt.Fprintf(w, "- **WKD / Proton PKS Crypto HTTPS Hits:** %d\n", cryptoHits)
	fmt.Fprintf(w, "- **Company Pattern Confirmations (GitHub Org / Atom / HN / Metadata):** %d\n", patternConfirms)
	fmt.Fprintf(w, "- **Confidence Tiers:** %s\n", formatMap(confCounts))
	fmt.Fprintf(w, "- **MX Provider Breakdown:** %s\n", formatMap(mxCounts))
	fmt.Fprintf(w, "- **DNS Security Coverage:** SPF %d/%d · DMARC %d/%d · TLSRPT %d/%d\n\n", spfOK, len(rows), dmarcOK, len(rows), tlsrptOK, len(rows))

	if len(broken) > 0 {
		fmt.Fprintf(w, "## Flagged Dead / Error URLs\n")
		for _, b := range broken {
			fmt.Fprintln(w, b)
		}
		fmt.Fprintln(w)
	} else {
		fmt.Fprintf(w, "## Dead / Broken Entries\nNone — all `website_url` and `source_url` endpoints responded or are WAF-protected live hosts.\n\n")
	}

	fmt.Fprintf(w, "| Startup | Founder | Domain | Website | Source URL | Signals | Pattern | Tier | MX / Auth |\n")
	fmt.Fprintf(w, "| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range rows {
		signalParts := []string{}
		if r.DirectHit != "" {
			signalParts = append(signalParts, "direct:`"+r.DirectHit+"`")
		}
		if r.GravatarHit != "" {
			signalParts = append(signalParts, "grav:`"+r.GravatarHit+"`")
		}
		if r.CryptoHit != "" {
			signalParts = append(signalParts, "crypto:`"+r.CryptoHit+"`")
		}
		signalCell := "—"
		if len(signalParts) > 0 {
			signalCell = strings.Join(signalParts, " · ")
		}
		patCell := "—"
		if r.PatternConfirm != "" {
			patCell = r.PatternConfirm
		}
		auth := []string{}
		if r.SPF {
			auth = append(auth, "SPF")
		}
		if r.DMARC {
			auth = append(auth, "DMARC")
		}
		if r.TLSRPT {
			auth = append(auth, "TLSRPT")
		}
		mxCell := fmt.Sprintf("%s (%s)", r.MXProvider, strings.Join(auth, "/"))
		fmt.Fprintf(w, "| %s | %s | `%s` | %s | %s | %s | %s | `%s` | %s |\n",
			r.StartupName, r.FounderName, r.Domain, r.WebsiteStatus, r.SourceStatus, signalCell, patCell, r.Confidence, mxCell)
	}
	return nil
}

func checkHTTPURL(ctx context.Context, client *http.Client, rawURL string) (string, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "empty", true
	}
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return "invalid_url", true
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,application/json;q=0.8,*/*;q=0.7")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return "err: " + conciseNetErr(err), true
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return fmt.Sprintf("HTTP %d", resp.StatusCode), false
	}
	if resp.StatusCode == http.StatusForbidden {
		return "HTTP 403 (WAF)", false
	}
	return fmt.Sprintf("HTTP %d", resp.StatusCode), true
}

func conciseNetErr(err error) string {
	s := err.Error()
	if strings.Contains(s, "no such host") {
		return "dns_nxdomain"
	}
	if strings.Contains(s, "context deadline exceeded") || strings.Contains(s, "Client.Timeout") {
		return "timeout"
	}
	if strings.Contains(s, "connection refused") {
		return "conn_refused"
	}
	if strings.Contains(s, "tls:") || strings.Contains(s, "x509:") {
		return "tls_error"
	}
	if len(s) > 36 {
		return s[:36]
	}
	return s
}
