<script lang="ts">
  import { api, type MatchResult, type Profile, type VerifierStats } from '../lib/api';

  interface Props {
    profile: Profile | null;
    onSelectFounder: (founderId: string) => void;
    onQuickDraft: (founderId: string) => void;
    onEditProfile: () => void;
    onProfileLoaded?: (prof: Profile) => void;
  }

  let { profile, onSelectFounder, onQuickDraft, onEditProfile, onProfileLoaded }: Props = $props();

  const sectors = ['', 'DevTools & Infra', 'Cybersecurity', 'AI Systems', 'DeepTech/Data'];
  const sectorColors: Record<string, string> = {
    'DevTools & Infra': '#5b46f6',
    Cybersecurity: '#0d9488',
    'AI Systems': '#d97706',
    'DeepTech/Data': '#db2777',
  };

  let selectedSector = $state('');
  let searchQuery = $state('');
  let showAnalytics = $state(false);
  let expandedReasons = $state<Record<string, boolean>>({});
  let expandedStack = $state<Record<string, boolean>>({});
  let allMatches = $state<MatchResult[]>([]);
  let matches = $state<MatchResult[]>([]);
  let verifierStats = $state<VerifierStats | null>(null);
  let loading = $state(false);
  let errorMsg = $state('');

  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let matchesCtrl: AbortController | null = null;
  let matchesGen = 0;

  let sampleLoading = $state<'systems' | 'fullstack' | ''>('');

  async function quickLoadSample(key: 'systems' | 'fullstack') {
    sampleLoading = key;
    errorMsg = '';
    try {
      const prof = await api.loadSampleProfile(key);
      onProfileLoaded?.(prof);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load demo persona';
    } finally {
      sampleLoading = '';
    }
  }

  async function fetchMatches(sector: string, q: string) {
    if (!profile) {
      matches = [];
      allMatches = [];
      return;
    }
    matchesCtrl?.abort();
    const ctrl = new AbortController();
    matchesCtrl = ctrl;
    const gen = ++matchesGen;
    loading = true;
    errorMsg = '';
    try {
      const [filteredRes, overviewRes] = await Promise.all([
        api.listMatches(sector, q, ctrl.signal),
        sector || q
          ? api.listMatches('', '', ctrl.signal).catch(() => null)
          : Promise.resolve(null),
      ]);
      if (ctrl.signal.aborted || gen !== matchesGen) return;
      matches = filteredRes.matches;
      if (filteredRes.verifier_stats) verifierStats = filteredRes.verifier_stats;
      if (!sector && !q) {
        allMatches = filteredRes.matches;
      } else if (overviewRes) {
        allMatches = overviewRes.matches;
        if (overviewRes.verifier_stats) verifierStats = overviewRes.verifier_stats;
      }
    } catch (e) {
      if (ctrl.signal.aborted || gen !== matchesGen) return;
      errorMsg = e instanceof Error ? e.message : 'Failed to load matches';
    } finally {
      if (gen === matchesGen) {
        loading = false;
      }
    }
  }

  $effect(() => {
    if (!profile) {
      matchesCtrl?.abort();
      matches = [];
      allMatches = [];
      return;
    }
    void profile.id;
    void profile.updated_at;
    const sec = selectedSector;
    const q = searchQuery;
    if (debounceTimer) clearTimeout(debounceTimer);
    const delay = !sec && !q ? 0 : 100;
    debounceTimer = setTimeout(() => {
      void fetchMatches(sec, q);
    }, delay);
    return () => {
      if (debounceTimer) clearTimeout(debounceTimer);
      matchesCtrl?.abort();
    };
  });

  const circumference = 2 * Math.PI * 38;

  let sectorSegments = $derived.by(() => {
    const counts = new Map<string, number>();
    for (const s of sectors.slice(1)) counts.set(s, 0);
    for (const m of allMatches) {
      counts.set(m.startup.sector, (counts.get(m.startup.sector) || 0) + 1);
    }
    const total = Math.max(allMatches.length, 1);
    let offset = 0;
    return sectors.slice(1).map((sec) => {
      const count = counts.get(sec) || 0;
      const pct = count / total;
      const len = pct * circumference;
      const seg = {
        sector: sec,
        count,
        pct: Math.round(pct * 100),
        color: sectorColors[sec] || '#64748b',
        dasharray: `${len} ${circumference - len}`,
        dashoffset: -offset,
      };
      offset += len;
      return seg;
    });
  });

  let topBars = $derived(matches.slice(0, 6));
  let strongCount = $derived(allMatches.filter((m) => m.score >= 65).length);
  let avgTop5 = $derived.by(() => {
    const slice = allMatches.slice(0, 5);
    if (slice.length === 0) return 0;
    return Math.round(slice.reduce((acc, m) => acc + m.score, 0) / slice.length);
  });
  let verifiedMXCount = $derived(
    allMatches.filter((m) => m.founder.mx_provider && m.founder.mx_provider !== 'None').length,
  );

  function scoreTone(score: number): string {
    if (score >= 65) return 'score-high';
    if (score >= 40) return 'score-mid';
    return 'score-low';
  }

  function discoveryBadge(m: MatchResult): { label: string; cls: string } {
    switch (m.founder.email_confidence) {
      case 'verified_crypto_https':
      case 'verified_openpgp_https':
        return { label: 'Crypto Verified', cls: 'pill-ok' };
      case 'verified_smtp_deliverable':
        return { label: 'SMTP Verified', cls: 'pill-ok' };
      case 'discovered_direct':
      case 'discovered_github_commit':
      case 'discovered_hn_public':
        return { label: 'Direct Verified', cls: 'pill-ok' };
      case 'verified_gravatar_https':
        return { label: 'Gravatar HTTPS', cls: 'pill-ok' };
      case 'pattern_confirmed_mx':
        return { label: 'Pattern Confirmed', cls: 'pill-ok' };
      case 'mx_inferred_pattern':
      case 'mx_verified_pattern':
      case 'smtp_verified':
        return { label: 'MX Verified Pattern', cls: 'pill-accent' };
      case 'unverified_no_mx':
        return { label: 'No MX', cls: '' };
    }
    if (m.founder.mx_provider && m.founder.mx_provider !== 'None') {
      return { label: 'MX Verified Pattern', cls: 'pill-accent' };
    }
    return { label: 'Pending Sweep', cls: '' };
  }

  function toggleReasons(id: string) {
    expandedReasons = { ...expandedReasons, [id]: !expandedReasons[id] };
  }

  function toggleStack(id: string) {
    expandedStack = { ...expandedStack, [id]: !expandedStack[id] };
  }
</script>

<section class="page">
  <div class="header-row">
    <div>
      <span class="eyebrow">02 / HYBRID MATCHER · 65% OVERLAP + 35% TF-IDF</span>
      <h1>Find the right startup founders</h1>
      <p class="lead">
        {#if profile}
          Ranked for <strong>{profile.name}</strong> · {profile.headline}
        {:else}
          Upload your resume or pick a 1-click demo persona to rank 30 Indian tech startups.
        {/if}
      </p>
    </div>
    <button type="button" class="btn" onclick={onEditProfile}>
      {profile ? '← Previous: Fact Chips' : '← Upload Resume / CV'}
    </button>
  </div>

  {#if !profile}
    <div class="card fresh-session-card">
      <div class="fresh-copy">
        <h2>Fresh session ready</h2>
        <p class="sub">
          This browser session doesn't have an active resume yet. Pick a 1-click demo persona to explore matches immediately, or upload your own CV.
        </p>
      </div>
      <div class="fresh-actions">
        <button
          type="button"
          class="btn btn-primary"
          disabled={sampleLoading !== ''}
          onclick={() => quickLoadSample('systems')}
        >
          {sampleLoading === 'systems' ? 'Loading...' : 'Load Systems Intern Persona'}
        </button>
        <button
          type="button"
          class="btn"
          disabled={sampleLoading !== ''}
          onclick={() => quickLoadSample('fullstack')}
        >
          {sampleLoading === 'fullstack' ? 'Loading...' : 'Load Full-Stack / AI Persona'}
        </button>
        <button type="button" class="btn" onclick={onEditProfile}>
          Upload PDF / Paste CV →
        </button>
      </div>
    </div>
  {:else}

  {#if allMatches.length > 0}
    <div class="card summary-bar">
      <div class="summary-stats mono">
        <span><strong>{allMatches.length}</strong> Founders</span>
        <span class="dot">·</span>
        <span>Avg Top-5: <strong>{avgTop5}%</strong></span>
        <span class="dot">·</span>
        <span><strong>{strongCount}</strong> Strong Fits</span>
        <span class="dot">·</span>
        <span><strong>{verifiedMXCount}</strong> MX Verified</span>
        {#if verifierStats && verifierStats.enabled}
          <span class="dot">·</span>
          <span class="sweeper-status">
            Background Verifier:
            <strong>
              {verifierStats.status === 'idle_fresh'
                ? `${verifierStats.verified_count}/${verifierStats.total_count} fresh (1/${verifierStats.pacing_sec}s)`
                : `Sweeping ${verifierStats.verified_count}/${verifierStats.total_count} · 1/${verifierStats.pacing_sec}s`}
            </strong>
          </span>
        {/if}
      </div>
      <button
        type="button"
        class="btn btn-sm analytics-toggle"
        aria-expanded={showAnalytics}
        onclick={() => (showAnalytics = !showAnalytics)}
      >
        {showAnalytics ? 'Hide Analytics ▴' : 'Show Analytics ▾'}
      </button>
    </div>

    {#if showAnalytics}
      <div class="analytics-grid">
        <!-- Card 1: Sector Breakdown Donut -->
        <div class="card viz-card">
          <div class="viz-head">
            <span class="viz-title">Sector Breakdown</span>
            {#if selectedSector}
              <button type="button" class="clear-link" onclick={() => (selectedSector = '')}>
                Reset filter
              </button>
            {:else}
              <span class="viz-hint">Click slice to filter</span>
            {/if}
          </div>
          <div class="donut-wrap">
            <svg viewBox="0 0 100 100" class="donut-svg" aria-label="Matched founders by sector">
              <circle cx="50" cy="50" r="38" fill="none" stroke="var(--border)" stroke-width="11" />
              {#each sectorSegments as seg}
                {#if seg.count > 0}
                  <circle
                    cx="50"
                    cy="50"
                    r="38"
                    fill="none"
                    stroke={seg.color}
                    stroke-width={selectedSector === seg.sector ? '14' : '11'}
                    stroke-dasharray={seg.dasharray}
                    stroke-dashoffset={seg.dashoffset}
                    transform="rotate(-90 50 50)"
                    class="donut-slice"
                    class:dimmed={selectedSector !== '' && selectedSector !== seg.sector}
                    role="button"
                    tabindex="0"
                    aria-label={`Filter by ${seg.sector} (${seg.count})`}
                    aria-pressed={selectedSector === seg.sector}
                    onclick={() =>
                      (selectedSector = selectedSector === seg.sector ? '' : seg.sector)}
                    onkeydown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        selectedSector = selectedSector === seg.sector ? '' : seg.sector;
                      }
                    }}
                  />
                {/if}
              {/each}
              <text x="50" y="48" text-anchor="middle" class="donut-num mono">
                {matches.length}
              </text>
              <text x="50" y="61" text-anchor="middle" class="donut-lbl">FOUNDERS</text>
            </svg>

            <div class="legend-list">
              {#each sectorSegments as seg}
                <button
                  type="button"
                  class="legend-row"
                  class:active={selectedSector === seg.sector}
                  onclick={() =>
                    (selectedSector = selectedSector === seg.sector ? '' : seg.sector)}
                >
                  <span class="swatch" style={`background:${seg.color}`}></span>
                  <span class="leg-name">{seg.sector}</span>
                  <span class="mono leg-count">{seg.count}</span>
                </button>
              {/each}
            </div>
          </div>
        </div>

        <!-- Card 2: Top Match Scores Bar Chart (Click to jump straight to dossier) -->
        <div class="card viz-card">
          <div class="viz-head">
            <span class="viz-title">Top Match Leaderboard</span>
            <span class="viz-hint">Click bar to inspect dossier</span>
          </div>
          <div class="bars-list">
            {#each topBars as m}
              <button
                type="button"
                class="bar-row"
                onclick={() => onSelectFounder(m.founder.id)}
                title={`Open ${m.founder.name} (${m.startup.name})`}
              >
                <span class="bar-label">{m.startup.name}</span>
                <span class="bar-track">
                  <span
                    class="bar-fill"
                    style={`width:${Math.max(m.score, 6)}%; background:${sectorColors[m.startup.sector] || 'var(--accent)'}`}
                  ></span>
                </span>
                <span class="mono bar-val">{m.score}%</span>
              </button>
            {/each}
          </div>
        </div>

        <!-- Card 3: Quick Signal KPIs -->
        <div class="card viz-card kpi-card">
          <div class="viz-head">
            <span class="viz-title">At a Glance</span>
          </div>
          <div class="kpi-grid">
            <div class="kpi-box">
              <span class="kpi-num mono">{avgTop5}%</span>
              <span class="kpi-lbl">Avg Top-5 Score</span>
            </div>
            <div class="kpi-box">
              <span class="kpi-num mono">{strongCount}</span>
              <span class="kpi-lbl">Strong Fits (65%+)</span>
            </div>
            <div class="kpi-box">
              <span class="kpi-num mono">{verifiedMXCount}</span>
              <span class="kpi-lbl">MX Verified</span>
            </div>
            <div class="kpi-box">
              <span class="kpi-num mono">{profile.skills.length}</span>
              <span class="kpi-lbl">Active Skills</span>
            </div>
          </div>
        </div>
      </div>
    {/if}
  {/if}

  <div class="card toolbar">
    <div class="sector-chips" role="tablist" aria-label="Sector filters">
      {#each sectors as sec}
        <button
          type="button"
          role="tab"
          aria-selected={selectedSector === sec}
          class="sector-btn"
          class:active={selectedSector === sec}
          onclick={() => (selectedSector = sec)}
        >
          {sec || 'All Sectors'}
        </button>
      {/each}
    </div>

    <div class="search-box">
      <input
        class="input"
        type="search"
        bind:value={searchQuery}
        placeholder="Search founder, startup, Go, eBPF, Bengaluru, ClickHouse..."
      />
    </div>
  </div>

  {#if errorMsg}
    <div class="banner banner-danger">{errorMsg}</div>
  {/if}

  {#if loading && matches.length === 0}
    <div class="card empty-state">Ranking 30 Indian tech startups...</div>
  {:else if matches.length === 0}
    <div class="card empty-state">
      No matches for those filters. Clear search or switch sector.
    </div>
  {:else}
    <div class="results-meta mono">
      Showing {matches.length} ranked founder{matches.length === 1 ? '' : 's'}
    </div>

    <div class="match-list">
      {#each matches as m (m.founder.id)}
        {@const badge = discoveryBadge(m)}
        {@const visibleReasons = expandedReasons[m.founder.id] ? m.reasons : m.reasons.slice(0, 3)}
        {@const hiddenReasonCount = Math.max(0, m.reasons.length - 3)}
        {@const visibleStack = expandedStack[m.founder.id] ? m.startup.stack : m.startup.stack.slice(0, 5)}
        {@const hiddenStackCount = Math.max(0, m.startup.stack.length - 5)}
        <article class="card match-card">
          <div class="score-col">
            <div class="score-badge mono {scoreTone(m.score)}">
              <span class="score-val">{m.score}</span>
              <span class="score-pct">%</span>
            </div>
            <span class="score-cap">MATCH</span>
          </div>

          <div class="info-col">
            <div class="top-line">
              <div>
                <h2 class="founder-name">{m.founder.name}</h2>
                <span class="founder-role">{m.founder.role}</span>
              </div>
              <div class="startup-meta">
                <span class="startup-name">{m.startup.name}</span>
                <span class="pill">{m.startup.stage}</span>
                <span class="pill">{m.startup.city}</span>
                <span class="pill pill-accent">{m.startup.sector}</span>
                <span class="pill {badge.cls}">{badge.label}</span>
              </div>
            </div>

            <p class="summary">{m.startup.summary}</p>

            <div class="reasons-row">
              <span class="why-label">Why you match:</span>
              {#if m.reasons.length === 0}
                <span class="pill">General domain profile</span>
              {:else}
                {#each visibleReasons as r}
                  <span class="pill pill-ok">
                    {r.label}
                    <span class="mono">+{r.weight}</span>
                  </span>
                {/each}
                {#if hiddenReasonCount > 0}
                  <button
                    type="button"
                    class="pill pill-more"
                    title={m.reasons
                      .slice(3)
                      .map((r) => `${r.label} (+${r.weight})`)
                      .join(' · ')}
                    onclick={() => toggleReasons(m.founder.id)}
                  >
                    {expandedReasons[m.founder.id] ? 'Show less' : `+${hiddenReasonCount} more`}
                  </button>
                {/if}
              {/if}
            </div>

            <div class="stack-row">
              {#each visibleStack as tag}
                <span class="pill pill-mono">{tag}</span>
              {/each}
              {#if hiddenStackCount > 0}
                <button
                  type="button"
                  class="pill pill-mono pill-more"
                  title={m.startup.stack.slice(5).join(', ')}
                  onclick={() => toggleStack(m.founder.id)}
                >
                  {expandedStack[m.founder.id] ? 'Less' : `+${hiddenStackCount}`}
                </button>
              {/if}
            </div>
          </div>

          <div class="action-col">
            <button
              type="button"
              class="btn btn-primary"
              onclick={() => onSelectFounder(m.founder.id)}
            >
              Inspect Profile
            </button>
            <button
              type="button"
              class="btn"
              onclick={() => onQuickDraft(m.founder.id)}
            >
              Draft Email
            </button>
          </div>
        </article>
      {/each}
    </div>
  {/if}
  {/if}
</section>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .header-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: 16px;
    flex-wrap: wrap;
  }

  h1 {
    margin: 4px 0 4px;
    font-size: 28px;
    font-weight: 800;
    letter-spacing: -0.03em;
  }

  .lead {
    margin: 0;
    color: var(--ink-secondary);
  }

  /* Collapsible Analytics Summary Bar */
  .summary-bar {
    padding: 10px 14px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }

  .summary-stats {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }
  .summary-stats strong {
    color: var(--ink);
  }
  .summary-stats .dot {
    color: var(--ink-muted);
  }

  .analytics-toggle {
    white-space: nowrap;
  }

  /* At-a-glance Analytics Strip */
  .analytics-grid {
    display: grid;
    grid-template-columns: 1.05fr 1.15fr 0.8fr;
    gap: 14px;
    align-items: stretch;
  }

  .viz-card {
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .viz-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }

  .viz-title {
    font-size: 12px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--ink-secondary);
  }

  .viz-hint {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .clear-link {
    border: none;
    background: transparent;
    padding: 0;
    font-size: 12px;
    font-weight: 600;
    color: var(--accent);
    cursor: pointer;
  }

  .donut-wrap {
    display: grid;
    grid-template-columns: 108px 1fr;
    gap: 14px;
    align-items: center;
  }

  .donut-svg {
    width: 108px;
    height: 108px;
  }

  .donut-slice {
    cursor: pointer;
    outline: none;
    transition: stroke-width 0.15s ease, opacity 0.15s ease;
  }
  .donut-slice:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .donut-slice.dimmed {
    opacity: 0.28;
  }

  .donut-num {
    fill: var(--ink);
    font-size: 18px;
    font-weight: 700;
  }
  .donut-lbl {
    fill: var(--ink-muted);
    font-size: 7.5px;
    font-weight: 700;
    letter-spacing: 0.08em;
  }

  .legend-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .legend-row {
    display: grid;
    grid-template-columns: 10px 1fr auto;
    align-items: center;
    gap: 8px;
    padding: 4px 6px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    background: transparent;
    text-align: left;
    cursor: pointer;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }
  .legend-row:hover {
    background: var(--surface-subtle);
  }
  .legend-row.active {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--ink);
    font-weight: 600;
  }

  .swatch {
    width: 9px;
    height: 9px;
    border-radius: 3px;
  }

  .leg-name {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .leg-count {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .bars-list {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .bar-row {
    display: grid;
    grid-template-columns: 92px 1fr 38px;
    align-items: center;
    gap: 10px;
    padding: 3px 4px;
    border: none;
    border-radius: var(--radius-sm);
    background: transparent;
    cursor: pointer;
    text-align: left;
    transition: background-color 0.12s ease;
  }
  .bar-row:hover {
    background: var(--surface-subtle);
  }

  .bar-label {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .bar-track {
    height: 8px;
    border-radius: 4px;
    background: var(--surface-subtle);
    overflow: hidden;
  }

  .bar-fill {
    display: block;
    height: 100%;
    border-radius: 4px;
    transition: width 0.3s cubic-bezier(0.16, 1, 0.3, 1);
  }

  .bar-val {
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-secondary);
    text-align: right;
  }

  .kpi-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
    flex: 1;
  }

  .kpi-box {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    justify-content: center;
  }

  .kpi-num {
    font-size: 20px;
    font-weight: 700;
    line-height: 1.15;
    color: var(--ink);
  }

  .kpi-lbl {
    font-size: 11px;
    color: var(--ink-muted);
    margin-top: 2px;
  }

  .toolbar {
    padding: 12px 14px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }

  .sector-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .sector-btn {
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--ink-secondary);
    padding: 5px 11px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 500;
    cursor: pointer;
  }
  .sector-btn:hover {
    background: var(--surface-subtle);
  }
  .sector-btn.active {
    background: var(--accent);
    border-color: var(--accent);
    color: #ffffff;
  }

  .search-box {
    min-width: 280px;
    flex: 1;
    max-width: 380px;
  }

  .results-meta {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .match-list {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .match-card {
    padding: 20px 22px;
    display: grid;
    grid-template-columns: 78px 1fr auto;
    gap: 20px;
    align-items: start;
    transition: border-color 0.14s ease, transform 0.14s ease;
  }
  .match-card:hover {
    border-color: var(--border-strong);
    transform: translateY(-1px);
  }

  .score-col {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
  }

  .score-badge {
    width: 64px;
    height: 64px;
    border-radius: var(--radius-md);
    display: flex;
    align-items: baseline;
    justify-content: center;
    padding-top: 15px;
    border: 1px solid;
  }

  .score-val {
    font-size: 22px;
    font-weight: 700;
    line-height: 1;
  }
  .score-pct {
    font-size: 11px;
    margin-left: 1px;
  }

  .score-high {
    background: var(--ok-soft);
    border-color: var(--ok-border);
    color: var(--ok);
  }
  .score-mid {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--accent);
  }
  .score-low {
    background: var(--surface-subtle);
    border-color: var(--border);
    color: var(--ink-secondary);
  }

  .score-cap {
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.06em;
    color: var(--ink-muted);
  }

  .info-col {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }

  .top-line {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    flex-wrap: wrap;
  }

  .founder-name {
    margin: 0;
    font-size: 17px;
    display: inline;
  }

  .founder-role {
    color: var(--ink-secondary);
    font-size: 13px;
    margin-left: 8px;
  }

  .startup-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }

  .startup-name {
    font-weight: 600;
    color: var(--ink);
  }

  .summary {
    margin: 0;
    color: var(--ink-secondary);
    font-size: 13.5px;
  }

  .reasons-row,
  .stack-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .why-label {
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-muted);
  }

  .pill-more {
    cursor: pointer;
    background: var(--surface-subtle);
    border-color: var(--border-strong);
    color: var(--ink-secondary);
  }
  .pill-more:hover {
    color: var(--ink);
    border-color: var(--accent-border);
  }

  .action-col {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 140px;
  }

  .empty-state {
    padding: 36px 20px;
    text-align: center;
    color: var(--ink-secondary);
  }

  .fresh-session-card {
    padding: 24px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .fresh-copy h2 {
    margin: 0 0 4px;
    font-size: 18px;
  }
  .fresh-copy .sub {
    margin: 0;
    color: var(--ink-secondary);
  }
  .fresh-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  @media (max-width: 980px) {
    .analytics-grid {
      grid-template-columns: 1fr;
    }
  }

  @media (max-width: 820px) {
    .match-card {
      grid-template-columns: 1fr;
    }
    .score-col {
      flex-direction: row;
    }
    .action-col {
      flex-direction: row;
    }
  }
</style>
