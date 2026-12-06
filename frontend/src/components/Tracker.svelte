<script lang="ts">
  import { api, type OutreachItem } from '../lib/api';

  interface Props {
    onExploreMatches: () => void;
  }

  let { onExploreMatches }: Props = $props();

  const statuses: { value: '' | OutreachItem['status']; label: string; color: string }[] = [
    { value: '', label: 'All', color: '#64748b' },
    { value: 'draft', label: 'Draft', color: '#64748b' },
    { value: 'test_sent', label: 'Test Sent', color: '#5b46f6' },
    { value: 'replied', label: 'Replied', color: '#0d9488' },
    { value: 'coffee_chat', label: 'Coffee Chat', color: '#10b981' },
    { value: 'no_response', label: 'No Response', color: '#e11d48' },
  ];

  let statusFilter = $state<'' | OutreachItem['status']>('');
  let allItems = $state<OutreachItem[]>([]);
  let items = $state<OutreachItem[]>([]);
  let loading = $state(true);
  let savingId = $state<number | null>(null);
  let errorMsg = $state('');
  let toastMsg = $state('');

  let loadCtrl: AbortController | null = null;
  let loadGen = 0;

  $effect(() => {
    const filter = statusFilter;
    void loadItems(filter);
    return () => {
      loadCtrl?.abort();
    };
  });

  async function loadItems(status: string) {
    loadCtrl?.abort();
    const ctrl = new AbortController();
    loadCtrl = ctrl;
    const gen = ++loadGen;
    loading = true;
    errorMsg = '';
    try {
      const [filteredRes, fullRes] = await Promise.all([
        api.listOutreach(status, ctrl.signal),
        status ? api.listOutreach('', ctrl.signal) : Promise.resolve(null),
      ]);
      if (ctrl.signal.aborted || gen !== loadGen) return;
      items = filteredRes.items;
      allItems = fullRes ? fullRes.items : filteredRes.items;
    } catch (e) {
      if (ctrl.signal.aborted || gen !== loadGen) return;
      errorMsg = e instanceof Error ? e.message : 'Failed to load outreach tracker';
    } finally {
      if (gen === loadGen) loading = false;
    }
  }

  async function patchRow(
    item: OutreachItem,
    patch: Partial<Pick<OutreachItem, 'status' | 'notes' | 'followup_due_at'>>,
  ): Promise<boolean> {
    savingId = item.id;
    errorMsg = '';
    toastMsg = '';
    try {
      const updated = await api.updateOutreach(item.id, patch);
      items = items.map((row) => (row.id === item.id ? updated : row));
      allItems = allItems.map((row) => (row.id === item.id ? updated : row));
      toastMsg = `Saved update for ${updated.startup_name || updated.founder_id}.`;
      return true;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to update outreach row';
      return false;
    } finally {
      savingId = null;
    }
  }

  function exportJSON() {
    const payload = allItems.length > 0 ? allItems : items;
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `coldreach-tracker-${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  const circumference = 2 * Math.PI * 36;

  let pipelineStats = $derived.by(() => {
    const stageMeta = statuses.slice(1);
    const counts = new Map<string, number>();
    for (const s of stageMeta) counts.set(s.value, 0);
    for (const it of allItems) {
      counts.set(it.status, (counts.get(it.status) || 0) + 1);
    }
    const total = Math.max(allItems.length, 1);
    const maxCount = Math.max(1, ...Array.from(counts.values()));
    let offset = 0;

    const segments = stageMeta.map((s) => {
      const count = counts.get(s.value) || 0;
      const len = (count / total) * circumference;
      const seg = {
        status: s.value as OutreachItem['status'],
        label: s.label,
        color: s.color,
        count,
        barPct: Math.round((count / maxCount) * 100),
        dasharray: `${len} ${circumference - len}`,
        dashoffset: -offset,
      };
      offset += len;
      return seg;
    });

    const repliedOrBetter = (counts.get('replied') || 0) + (counts.get('coffee_chat') || 0);
    const replyRate = allItems.length > 0 ? Math.round((repliedOrBetter / allItems.length) * 100) : 0;

    return { segments, repliedOrBetter, replyRate };
  });

  function formatSentTime(raw: string): string {
    const trimmed = (raw || '').trim();
    if (!trimmed) return '—';
    const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(trimmed)
      ? trimmed.replace(' ', 'T') + 'Z'
      : trimmed;
    const d = new Date(normalized);
    if (Number.isNaN(d.getTime())) return trimmed;
    const datePart = d.toLocaleDateString(undefined, {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
    });
    const timePart = d.toLocaleTimeString(undefined, {
      hour: 'numeric',
      minute: '2-digit',
    });
    return `${datePart} · ${timePart}`;
  }
</script>

<section class="page">
  <div class="header-row">
    <div>
      <span class="eyebrow">05 / OUTREACH PIPELINE</span>
      <h1>Track Outreach & Follow-Ups</h1>
      <p class="lead">
        Manage test sends, follow-up due dates, and conversation notes across target founders.
      </p>
    </div>

    <div class="head-actions">
      <button type="button" class="btn" disabled={items.length === 0} onclick={exportJSON}>
        Export JSON
      </button>
      <button type="button" class="btn btn-primary" onclick={onExploreMatches}>
        Find More Founders
      </button>
    </div>
  </div>

  {#if allItems.length > 0}
    <div class="tracker-viz-grid">
      <div class="card viz-card">
        <div class="viz-head">
          <span class="viz-title">Status Mix</span>
          {#if statusFilter}
            <button type="button" class="clear-link" onclick={() => (statusFilter = '')}>
              Show all
            </button>
          {:else}
            <span class="viz-hint">Click to filter</span>
          {/if}
        </div>
        <div class="donut-row">
          <svg viewBox="0 0 96 96" class="donut-svg" aria-label="Outreach pipeline status chart">
            <circle cx="48" cy="48" r="36" fill="none" stroke="var(--border)" stroke-width="11" />
            {#each pipelineStats.segments as seg}
              {#if seg.count > 0}
                <circle
                  cx="48"
                  cy="48"
                  r="36"
                  fill="none"
                  stroke={seg.color}
                  stroke-width={statusFilter === seg.status ? '13' : '11'}
                  stroke-dasharray={seg.dasharray}
                  stroke-dashoffset={seg.dashoffset}
                  transform="rotate(-90 48 48)"
                  class="donut-slice"
                  class:dimmed={statusFilter !== '' && statusFilter !== seg.status}
                  role="button"
                  tabindex="0"
                  aria-label={`Filter by ${seg.label} (${seg.count})`}
                  aria-pressed={statusFilter === seg.status}
                  onclick={() =>
                    (statusFilter = statusFilter === seg.status ? '' : seg.status)}
                  onkeydown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      statusFilter = statusFilter === seg.status ? '' : seg.status;
                    }
                  }}
                />
              {/if}
            {/each}
            <text x="48" y="47" text-anchor="middle" class="donut-num mono">
              {allItems.length}
            </text>
            <text x="48" y="59" text-anchor="middle" class="donut-lbl">SENT</text>
          </svg>

          <div class="kpi-col">
            <div class="mini-kpi">
              <span class="mono mini-val">{pipelineStats.replyRate}%</span>
              <span class="mini-lbl">Reply + Chat Rate</span>
            </div>
            <div class="mini-kpi">
              <span class="mono mini-val">{pipelineStats.repliedOrBetter}</span>
              <span class="mini-lbl">Active Conversations</span>
            </div>
          </div>
        </div>
      </div>

      <div class="card viz-card">
        <div class="viz-head">
          <span class="viz-title">Pipeline Funnel</span>
          <span class="viz-hint">Click any stage to filter table</span>
        </div>
        <div class="funnel-bars">
          {#each pipelineStats.segments as seg}
            <button
              type="button"
              class="funnel-row"
              class:active={statusFilter === seg.status}
              onclick={() =>
                (statusFilter = statusFilter === seg.status ? '' : seg.status)}
            >
              <span class="f-lbl">{seg.label}</span>
              <span class="f-track">
                <span
                  class="f-fill"
                  style={`width:${seg.count > 0 ? Math.max(seg.barPct, 8) : 0}%; background:${seg.color}`}
                ></span>
              </span>
              <span class="mono f-cnt">{seg.count}</span>
            </button>
          {/each}
        </div>
      </div>
    </div>
  {/if}

  <div class="card filter-bar">
    <div class="filter-chips">
      {#each statuses as st}
        <button
          type="button"
          class="filter-btn"
          class:active={statusFilter === st.value}
          onclick={() => (statusFilter = st.value)}
        >
          {st.label}
        </button>
      {/each}
    </div>
    <button type="button" class="btn btn-sm" onclick={() => loadItems(statusFilter)}>
      Refresh
    </button>
  </div>

  {#if errorMsg}
    <div class="banner banner-danger">{errorMsg}</div>
  {/if}
  {#if toastMsg}
    <div class="banner banner-ok">{toastMsg}</div>
  {/if}

  {#if loading}
    <div class="card empty">Loading outreach pipeline...</div>
  {:else if items.length === 0}
    <div class="card empty">
      <p>No outreach logs yet.</p>
      <p class="sub">Pick a matched founder, generate a grounded email, and send a test email.</p>
    </div>
  {:else}
    <div class="card table-wrap">
      <table>
        <thead>
          <tr>
            <th>Founder & Startup</th>
            <th>Test Recipient & Mode</th>
            <th>Sent</th>
            <th>Status</th>
            <th>Follow-Up</th>
            <th>Notes</th>
          </tr>
        </thead>
        <tbody>
          {#each items as item (item.id)}
            <tr>
              <td>
                <div class="f-name">{item.founder_name || item.founder_id}</div>
                <div class="f-sub">
                  {item.startup_name || ''} · <span class="mono">{item.startup_domain || ''}</span>
                </div>
              </td>
              <td>
                <div class="mono rec">{item.test_recipient}</div>
                <span class="pill pill-mono">{item.delivery_mode}</span>
              </td>
              <td class="sent-col">{formatSentTime(item.sent_at)}</td>
              <td>
                <select
                  class="select select-sm"
                  value={item.status}
                  disabled={savingId === item.id}
                  onchange={async (e) => {
                    const sel = e.currentTarget as HTMLSelectElement;
                    const ok = await patchRow(item, {
                      status: sel.value as OutreachItem['status'],
                    });
                    if (!ok) sel.value = item.status;
                  }}
                >
                  <option value="draft">Draft</option>
                  <option value="test_sent">Test Sent</option>
                  <option value="replied">Replied</option>
                  <option value="coffee_chat">Coffee Chat</option>
                  <option value="no_response">No Response</option>
                </select>
              </td>
              <td>
                <input
                  type="date"
                  class="input input-sm mono"
                  value={item.followup_due_at ? item.followup_due_at.slice(0, 10) : ''}
                  disabled={savingId === item.id}
                  onchange={async (e) => {
                    const inp = e.currentTarget as HTMLInputElement;
                    const ok = await patchRow(item, {
                      followup_due_at: inp.value,
                    });
                    if (!ok) inp.value = item.followup_due_at ? item.followup_due_at.slice(0, 10) : '';
                  }}
                />
              </td>
              <td>
                <div class="notes-cell">
                  <input
                    class="input input-sm"
                    bind:value={item.notes}
                    placeholder="Add reply notes..."
                  />
                  <button
                    type="button"
                    class="btn btn-sm"
                    disabled={savingId === item.id}
                    onclick={() => patchRow(item, { notes: item.notes })}
                  >
                    Save
                  </button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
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

  .head-actions {
    display: flex;
    gap: 8px;
  }

  .tracker-viz-grid {
    display: grid;
    grid-template-columns: 0.9fr 1.2fr;
    gap: 14px;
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

  .donut-row {
    display: grid;
    grid-template-columns: 100px 1fr;
    gap: 16px;
    align-items: center;
  }

  .donut-svg {
    width: 100px;
    height: 100px;
    outline: none;
  }

  .donut-slice {
    cursor: pointer;
    outline: none;
    transition: opacity 0.14s ease, stroke-width 0.14s ease;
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

  .kpi-col {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .mini-kpi {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    padding: 8px 12px;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .mini-val {
    font-size: 17px;
    font-weight: 700;
  }

  .mini-lbl {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .funnel-bars {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .funnel-row {
    display: grid;
    grid-template-columns: 96px 1fr 28px;
    align-items: center;
    gap: 10px;
    padding: 3px 6px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    background: transparent;
    text-align: left;
    cursor: pointer;
  }
  .funnel-row:hover {
    background: var(--surface-subtle);
  }
  .funnel-row.active {
    background: var(--accent-soft);
    border-color: var(--accent-border);
  }

  .f-lbl {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink);
  }

  .f-track {
    height: 8px;
    border-radius: 4px;
    background: var(--surface-subtle);
    overflow: hidden;
  }

  .f-fill {
    display: block;
    height: 100%;
    border-radius: 4px;
    transition: width 0.28s cubic-bezier(0.16, 1, 0.3, 1);
  }

  .f-cnt {
    font-size: 12px;
    color: var(--ink-secondary);
    text-align: right;
  }

  .filter-bar {
    padding: 10px 14px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }

  .filter-chips {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }

  .filter-btn {
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--ink-secondary);
    padding: 5px 11px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 500;
    cursor: pointer;
  }
  .filter-btn.active {
    background: var(--accent);
    border-color: var(--accent);
    color: #ffffff;
  }

  .table-wrap {
    overflow-x: auto;
  }

  table {
    width: 100%;
    border-collapse: collapse;
    min-width: 840px;
  }

  th {
    text-align: left;
    font-size: 11.5px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--ink-muted);
    padding: 12px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }

  td {
    padding: 12px 14px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  tr:last-child td {
    border-bottom: none;
  }

  .f-name {
    font-weight: 600;
    color: var(--ink);
  }

  .f-sub {
    font-size: 12px;
    color: var(--ink-muted);
    margin-top: 2px;
  }

  .rec {
    font-size: 12.5px;
    margin-bottom: 4px;
  }

  .sent-col {
    font-size: 12px;
    color: var(--ink-secondary);
    white-space: nowrap;
  }

  .select-sm,
  .input-sm {
    padding: 5px 8px;
    font-size: 12.5px;
    height: 32px;
  }

  .notes-cell {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 6px;
    min-width: 210px;
  }

  .empty {
    padding: 40px 20px;
    text-align: center;
    color: var(--ink-secondary);
  }

  .sub {
    margin: 4px 0 0;
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  @media (max-width: 820px) {
    .tracker-viz-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
