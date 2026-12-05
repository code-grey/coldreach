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
  let verifying = $state(false);
  let verifyResult = $state<VerifyResult | null>(null);
  let verifyErr = $state('');

  $effect(() => {
    const id = founderId;
    if (!id) return;
    loading = true;
    errorMsg = '';
    verifyResult = null;
    verifyErr = '';
    api
      .getFounder(id)
      .then((res) => {
        founder = res.founder;
        startup = res.startup;
        match = res.match;
        existingDraft = res.existing_draft;
      })
      .catch((e) => {
        errorMsg = e instanceof Error ? e.message : 'Failed to load founder profile';
      })
      .finally(() => {
        loading = false;
      });
  });

  async function runVerify() {
    if (!founder) return;
    verifying = true;
    verifyErr = '';
    try {
      const res = await api.verifyFounder(founder.id, deepProbe);
      verifyResult = res;
      founder = {
        ...founder,
        mx_provider: res.mx_provider,
        spf_present: res.spf,
        dmarc_present: res.dmarc,
        email_confidence: res.confidence,
      };
    } catch (e) {
      verifyErr = e instanceof Error ? e.message : 'Domain verification failed';
    } finally {
      verifying = false;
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
          <a class="pill" href={startup.website_url} target="_blank" rel="noreferrer">
            {startup.domain} ↗
          </a>
          <a class="pill" href={startup.source_url} target="_blank" rel="noreferrer">
            Public Source ↗
          </a>
          {#if founder.github_handle}
            <a
              class="pill pill-mono"
              href={`https://github.com/${founder.github_handle}`}
              target="_blank"
              rel="noreferrer"
            >
              github/{founder.github_handle} ↗
            </a>
          {/if}
          {#if founder.linkedin_url}
            <a class="pill" href={founder.linkedin_url} target="_blank" rel="noreferrer">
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
        </div>

        <label class="probe-toggle">
          <input type="checkbox" bind:checked={deepProbe} />
          <span>Run optional 1.5s Port-25 SMTP probe (safe fallback if blocked)</span>
        </label>

        <button type="button" class="btn btn-primary" disabled={verifying} onclick={runVerify}>
          {verifying ? 'Querying DNS...' : 'Verify Domain & MX'}
        </button>

        {#if verifyErr}
          <div class="banner banner-danger">{verifyErr}</div>
        {/if}

        {#if verifyResult}
          <div class="verify-output">
            <div class="out-head">
              <strong>Top 4 Permutations</strong>
              <span class="pill pill-mono">SMTP: {verifyResult.smtp_probe}</span>
            </div>
            <ul class="patterns-list mono">
              {#each verifyResult.patterns as pat}
                <li>{pat}</li>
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
