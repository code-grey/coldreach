<script lang="ts">
  import {
    api,
    type DraftRecord,
    type Founder,
    type MatchResult,
    type Startup,
    type VerifyResult,
  } from '../lib/api';

  interface Props {
    founderId: string;
    onBack: () => void;
    onDraftEmail: (founderId: string) => void;
  }

  let { founderId, onBack, onDraftEmail }: Props = $props();

  let founder = $state<Founder | null>(null);
  let startup = $state<Startup | null>(null);
  let match = $state<MatchResult | null>(null);
  let existingDraft = $state<DraftRecord | null>(null);

  let loading = $state(true);
  let errorMsg = $state('');

  let deepProbe = $state(false);
  let forceRefresh = $state(false);
  let verifying = $state(false);
  let verifyResult = $state<VerifyResult | null>(null);
  let verifyErr = $state('');
  let activeVerifyCtrl: AbortController | null = null;

  function safeExternalURL(raw?: string): string | null {
    const trimmed = (raw || '').trim();
    if (!trimmed) return null;
    try {
      const u = new URL(trimmed);
      if (u.protocol === 'http:' || u.protocol === 'https:') {
        return u.toString();
      }
    } catch {
      // Ignore malformed external URL
    }
    return null;
  }

  $effect(() => {
    const id = founderId;
    if (!id) return;
    activeVerifyCtrl?.abort();
    activeVerifyCtrl = null;
    const ctrl = new AbortController();
    loading = true;
    founder = null;
    startup = null;
    match = null;
    existingDraft = null;
    errorMsg = '';
    verifyResult = null;
    verifyErr = '';
    verifying = false;
    forceRefresh = false;
    api
      .getFounder(id, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted || founderId !== id) return;
        founder = res.founder;
        startup = res.startup;
        match = res.match;
        existingDraft = res.existing_draft;
      })
      .catch((e) => {
        if (ctrl.signal.aborted) return;
        errorMsg = e instanceof Error ? e.message : 'Failed to load founder profile';
      })
      .finally(() => {
        if (!ctrl.signal.aborted) loading = false;
      });
    return () => ctrl.abort();
  });

  async function runVerify() {
    if (!founder) return;
    const targetId = founder.id;
    activeVerifyCtrl?.abort();
    const ctrl = new AbortController();
    activeVerifyCtrl = ctrl;
    verifying = true;
    verifyErr = '';
    try {
      const res = await api.verifyFounder(targetId, deepProbe, forceRefresh, ctrl.signal);
      if (ctrl.signal.aborted || founderId !== targetId) return;
      verifyResult = res;
      founder = {
        ...founder,
        mx_provider: res.mx_provider,
        spf_present: res.spf,
        dmarc_present: res.dmarc,
        email_confidence: res.confidence,
        verified_at: res.verified_at || founder.verified_at,
      };
    } catch (e) {
      if (ctrl.signal.aborted) return;
      verifyErr = e instanceof Error ? e.message : 'Domain verification failed';
    } finally {
      if (activeVerifyCtrl === ctrl) {
        verifying = false;
        activeVerifyCtrl = null;
      }
    }
  }

  function formatRelativeTime(raw?: string): string {
    const trimmed = (raw || '').trim();
    if (!trimmed) return '';
    const norm = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(trimmed)
      ? trimmed.replace(' ', 'T') + 'Z'
      : trimmed;
    const d = new Date(norm);
    if (Number.isNaN(d.getTime())) return '';
    const sec = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
    if (sec < 60) return `${sec}s ago`;
    const min = Math.floor(sec / 60);
    if (min < 60) return `${min}m ago`;
    const hr = Math.floor(min / 60);
    if (hr < 24) return `${hr}h ago`;
    return `${Math.floor(hr / 24)}d ago`;
  }

  function maskEmailDisplay(pat: string): string {
    const trimmed = (pat || '').trim();
    const at = trimmed.indexOf('@');
    if (at <= 0 || at >= trimmed.length - 1) return trimmed;
    const local = trimmed.slice(0, at);
    const domain = trimmed.slice(at + 1);
    if (local === 'first' || local === 'first.last' || local === 'flast' || local === 'firstl' || local === 'firstlast' || local === 'f.last' || local === 'first_last') {
      return trimmed;
    }
    const prefix = local.length <= 2 ? local.slice(0, 1) : local.slice(0, 2);
    return `${prefix}***@${domain}`;
  }

  function stageLabel(stage: string): string {
    switch (stage) {
      case 'cache':
        return 'Cache (24h TTL)';
      case 'same_org_cache':
        return 'Sibling Org Cache';
      case 'dns_gatekeeper':
        return '1. DNS Gatekeeper';
      case 'github_commits':
        return '2a. GitHub Commits / Atom';
      case 'hn_algolia':
        return '2b. HN Algolia Search';
      case 'domain_metadata':
        return '2c. Domain Metadata';
      case 'gravatar_sha256_https':
        return '3a. Gravatar SHA-256';
      case 'openpgp_wkd_https':
        return '3b. OpenPGP WKD HTTPS';
      case 'proton_pks_https':
        return '3c. Proton PKS HTTPS';
      case 'deep_probe_vks_smtp':
        return '4. Deep VKS & Port-25';
      default:
        return stage;
    }
  }

  function traceBadgeClass(status: string): string {
    switch (status) {
      case 'found':
      case 'pass':
      case 'hit':
      case 'pattern_inferred':
        return 'trace-ok';
      case 'rate_limited':
      case 'blocked':
      case 'catch_all':
      case 'no_mx':
      case 'null_mx':
      case 'greylisted':
        return 'trace-warn';
      default:
        return 'trace-muted';
    }
  }
</script>

<section class="page">
  <div class="top-actions">
    <button type="button" class="btn" onclick={onBack}>← Previous: Matches</button>
    {#if founder}
      <button type="button" class="btn btn-primary" onclick={() => onDraftEmail(founder!.id)}>
        {existingDraft ? 'Next: Draft Studio →' : 'Next: Draft Cold Email →'}
      </button>
    {/if}
  </div>

  {#if loading}
    <div class="card empty">Loading founder dossier...</div>
  {:else if errorMsg}
    <div class="banner banner-danger">{errorMsg}</div>
  {:else if founder && startup}
    <div class="dossier-grid">
      <div class="card main-card">
        <div class="profile-head">
          <div>
            <span class="eyebrow">03 / FOUNDER DOSSIER</span>
            <h1>{founder.name}</h1>
            <p class="role">{founder.role} at <strong>{startup.name}</strong></p>
          </div>
          {#if match}
            <div class="match-pill mono">
              <span class="m-num">{match.score}%</span>
              <span class="m-lbl">MATCH</span>
            </div>
          {/if}
        </div>

        <p class="company-summary">{startup.summary}</p>

        <div class="meta-strip">
          <span class="pill">{startup.sector}</span>
          <span class="pill">{startup.stage}</span>
          <span class="pill">{startup.city}</span>
          {#if safeExternalURL(startup.website_url)}
            <a class="pill" href={safeExternalURL(startup.website_url)} target="_blank" rel="noreferrer">
              {startup.domain} ↗
            </a>
          {/if}
          {#if safeExternalURL(startup.source_url)}
            <a class="pill" href={safeExternalURL(startup.source_url)} target="_blank" rel="noreferrer">
              Public Source ↗
            </a>
          {/if}
          {#if founder.github_handle}
            <a
              class="pill pill-mono"
              href={`https://github.com/${encodeURIComponent(founder.github_handle)}`}
              target="_blank"
              rel="noreferrer"
            >
              github/{founder.github_handle} ↗
            </a>
          {/if}
          {#if safeExternalURL(founder.linkedin_url)}
            <a class="pill" href={safeExternalURL(founder.linkedin_url)} target="_blank" rel="noreferrer">
              LinkedIn ↗
            </a>
          {/if}
        </div>

        <div class="section">
          <h3>Verified Concrete Hooks (Used for Grounding)</h3>
          <ul class="hooks-list">
            {#each founder.hooks as hook}
              <li>{hook}</li>
            {/each}
          </ul>
        </div>

        <div class="dual-meta">
          <div class="section">
            <h3>Education</h3>
            <p class="val">{founder.education || 'Not listed'}</p>
          </div>
          <div class="section">
            <h3>Past Companies</h3>
            <div class="pill-wrap">
              {#if founder.past_companies.length === 0}
                <span class="val">Not listed</span>
              {:else}
                {#each founder.past_companies as comp}
                  <span class="pill">{comp}</span>
                {/each}
              {/if}
            </div>
          </div>
        </div>

        <div class="section">
          <h3>Tech Stack</h3>
          <div class="pill-wrap">
            {#each startup.stack as tag}
              <span class="pill pill-mono">{tag}</span>
            {/each}
          </div>
        </div>

        {#if match && match.reasons.length > 0}
          <div class="section">
            <h3>Why You Match</h3>
            <div class="pill-wrap">
              {#each match.reasons as r}
                <span class="pill pill-ok">
                  {r.label} <span class="mono">+{r.weight}</span>
                </span>
              {/each}
            </div>
          </div>
        {/if}
      </div>

      <aside class="card verify-card">
        <div class="verify-head">
          <div>
            <h2>Domain & Email Verifier</h2>
            <p class="sub">
              Live DNS MX, SPF, and DMARC checks on <code class="mono">{startup.domain}</code>
            </p>
          </div>
        </div>

        <div class="kv-list">
          <div class="kv-row">
            <span>Inferred Pattern</span>
            <code class="mono">{founder.email_pattern}</code>
          </div>
          <div class="kv-row">
            <span>MX Provider</span>
            <span class="pill pill-mono {founder.mx_provider ? 'pill-ok' : ''}">
              {founder.mx_provider || 'Not checked'}
            </span>
          </div>
          <div class="kv-row">
            <span>SPF Record</span>
            <span class="pill pill-mono {founder.spf_present ? 'pill-ok' : ''}">
              {founder.spf_present ? 'Present' : 'Unknown / Missing'}
            </span>
          </div>
          <div class="kv-row">
            <span>DMARC Record</span>
            <span class="pill pill-mono {founder.dmarc_present ? 'pill-ok' : ''}">
              {founder.dmarc_present ? 'Present' : 'Unknown / Missing'}
            </span>
          </div>
          <div class="kv-row">
            <span>Confidence</span>
            <span class="pill pill-mono">{founder.email_confidence}</span>
          </div>
          {#if founder.verified_at || verifyResult?.verified_at}
            {@const rel = formatRelativeTime(verifyResult?.verified_at || founder.verified_at)}
            <div class="kv-row">
              <span>Last Checked</span>
              <span class="mono fresh-note">
                {verifyResult?.cached ? `Cached (${rel})` : rel || 'Fresh'}
              </span>
            </div>
          {/if}
        </div>

        <label class="probe-toggle">
          <input type="checkbox" bind:checked={forceRefresh} />
          <span>Force live re-check (bypass 24h cache, 5s cooldown)</span>
        </label>

        <label class="probe-toggle">
          <input type="checkbox" bind:checked={deepProbe} />
          <span>Run optional deep check (OpenPGP VKS + 1.5s Port-25 probe)</span>
        </label>

        <button type="button" class="btn btn-primary" disabled={verifying} onclick={runVerify}>
          {verifying ? 'Running Verification Funnel...' : founder.verified_at && !forceRefresh && !deepProbe ? 'Inspect Cached Verification' : 'Verify Domain & Email'}
        </button>

        {#if verifyErr}
          <div class="banner banner-danger">{verifyErr}</div>
        {/if}

        {#if verifyResult}
          <div class="verify-output">
            {#if verifyResult.trace && verifyResult.trace.length > 0}
              <div class="trace-block">
                <div class="mx-lbl">Verification Pipeline Trace</div>
                <ul class="trace-list mono">
                  {#each verifyResult.trace as step}
                    <li class="trace-item">
                      <div class="trace-row">
                        <span class="trace-stage">{stageLabel(step.stage)}</span>
                        <span class="trace-right">
                          <span class="trace-badge {traceBadgeClass(step.status)}">{step.status}</span>
                          <span class="trace-ms">{step.duration_ms}ms</span>
                        </span>
                      </div>
                      <div class="trace-detail">{step.detail}</div>
                    </li>
                  {/each}
                </ul>
              </div>
            {/if}

            {#if verifyResult.discovered_email}
              <div class="kv-row">
                <span>Discovered Email (Masked)</span>
                <code class="mono">{verifyResult.discovered_email}</code>
              </div>
            {/if}
            {#if verifyResult.gravatar_hit}
              <div class="kv-row">
                <span>Gravatar HTTPS Hit</span>
                <code class="mono">{verifyResult.gravatar_hit}</code>
              </div>
            {/if}
            {#if verifyResult.wkd_hit}
              <div class="kv-row">
                <span>OpenPGP WKD Hit</span>
                <code class="mono">{verifyResult.wkd_hit}</code>
              </div>
            {/if}
            {#if verifyResult.proton_hit}
              <div class="kv-row">
                <span>Proton PKS Hit</span>
                <code class="mono">{verifyResult.proton_hit}</code>
              </div>
            {/if}
            {#if verifyResult.openpgp_hit}
              <div class="kv-row">
                <span>OpenPGP VKS Hit</span>
                <code class="mono">{verifyResult.openpgp_hit}</code>
              </div>
            {/if}
            {#if verifyResult.inferred_format}
              <div class="kv-row">
                <span>Confirmed Format</span>
                <code class="mono">{verifyResult.inferred_format} ({verifyResult.pattern_source || 'inferred'})</code>
              </div>
            {/if}

            <div class="out-head">
              <strong>Top {verifyResult.patterns.length} Permutations (Masked)</strong>
              <span class="pill pill-mono">SMTP: {verifyResult.smtp_probe}</span>
            </div>
            <ul class="patterns-list mono">
              {#each verifyResult.patterns as pat}
                <li>{maskEmailDisplay(pat)}</li>
              {/each}
            </ul>
            {#if verifyResult.mx_hosts.length > 0}
              <div class="mx-hosts">
                <div class="mx-lbl">MX Hosts</div>
                {#each verifyResult.mx_hosts as host}
                  <div class="mono host-item">{host}</div>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      </aside>
    </div>
  {/if}
</section>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .top-actions {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
  }

  .dossier-grid {
    display: grid;
    grid-template-columns: 1.45fr 1fr;
    gap: 20px;
    align-items: start;
  }

  .main-card,
  .verify-card {
    padding: 22px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .profile-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
  }

  h1 {
    margin: 4px 0 4px;
    font-size: 28px;
    font-weight: 800;
    letter-spacing: -0.03em;
  }

  .role {
    margin: 0;
    color: var(--ink-secondary);
    font-size: 14.5px;
  }

  .match-pill {
    padding: 10px 14px;
    border-radius: var(--radius-md);
    background: var(--ok-soft);
    border: 1px solid var(--ok-border);
    color: var(--ok);
    text-align: center;
  }
  .m-num {
    display: block;
    font-size: 20px;
    font-weight: 700;
    line-height: 1.1;
  }
  .m-lbl {
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.06em;
  }

  .company-summary {
    margin: 0;
    color: var(--ink);
    font-size: 14.5px;
    line-height: 1.55;
  }

  .meta-strip,
  .pill-wrap {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .section h3 {
    margin: 0 0 8px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--ink-muted);
  }

  .hooks-list {
    margin: 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    color: var(--ink);
  }

  .dual-meta {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 14px;
  }

  .val {
    margin: 0;
    color: var(--ink-secondary);
  }

  .verify-head h2 {
    margin: 0 0 4px;
    font-size: 17px;
  }
  .sub {
    margin: 0;
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  .kv-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .kv-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    font-size: 13px;
  }

  .probe-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12.5px;
    color: var(--ink-secondary);
    cursor: pointer;
  }

  .verify-output {
    border-top: 1px solid var(--border);
    padding-top: 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .out-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 13px;
  }

  .patterns-list {
    margin: 0;
    padding: 10px 12px 10px 26px;
    border-radius: var(--radius-md);
    background: var(--bg);
    border: 1px solid var(--border);
    font-size: 12.5px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .mx-hosts {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .mx-lbl {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-muted);
    text-transform: uppercase;
  }

  .host-item {
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .fresh-note {
    font-size: 12px;
    color: var(--ok);
  }

  .trace-block {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .trace-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .trace-item {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    padding: 7px 9px;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .trace-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    font-size: 11.5px;
  }

  .trace-stage {
    font-weight: 600;
    color: var(--ink);
  }

  .trace-right {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .trace-badge {
    padding: 1px 6px;
    border-radius: 4px;
    font-size: 10.5px;
    font-weight: 600;
    border: 1px solid var(--border);
  }
  .trace-ok {
    background: var(--ok-soft);
    border-color: var(--ok-border);
    color: var(--ok);
  }
  .trace-warn {
    background: var(--warn-soft);
    border-color: var(--warn-border);
    color: var(--warn);
  }
  .trace-muted {
    background: var(--surface-subtle);
    color: var(--ink-muted);
  }

  .trace-ms {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .trace-detail {
    font-size: 11px;
    color: var(--ink-secondary);
    line-height: 1.35;
    word-break: break-word;
  }

  .empty {
    padding: 36px;
    text-align: center;
    color: var(--ink-secondary);
  }

  @media (max-width: 900px) {
    .dossier-grid,
    .dual-meta {
      grid-template-columns: 1fr;
    }
  }
</style>
