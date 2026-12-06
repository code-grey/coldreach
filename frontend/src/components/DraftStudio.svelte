<script lang="ts">
  import {
    api,
    type DoctorReport,
    type DraftRecord,
    type Founder,
    type LintResult,
    type OutreachItem,
    type Startup,
  } from '../lib/api';

  interface Props {
    founderId: string;
    doctor: DoctorReport | null;
    onBackToProfile: () => void;
    onSentToTracker: () => void;
  }

  let { founderId, doctor, onBackToProfile, onSentToTracker }: Props = $props();

  let founder = $state<Founder | null>(null);
  let startup = $state<Startup | null>(null);
  let draft = $state<DraftRecord | null>(null);
  let sharedFacts = $state<string[]>([]);
  let lint = $state<LintResult | null>(null);

  let tone = $state<DraftRecord['tone']>('direct_technical');
  let draftLength = $state<'compact' | 'standard'>('standard');
  let templateMeta = $state<{ index: number; count: number } | null>(null);
  let regenVariant = $state(0);
  let subject = $state('');
  let body = $state('');
  let testRecipient = $state('candidate.demo@example.com');

  let generating = $state(false);
  let saving = $state(false);
  let sending = $state(false);
  let dirty = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');

  let previewModal = $state<{
    outreach: OutreachItem;
    mime_preview: string;
    mailto_url: string;
  } | null>(null);
  let priorOutreach = $state<OutreachItem[]>([]);
  let nudgeModal = $state(false);

  const toneOptions: { id: DraftRecord['tone']; label: string; desc: string }[] = [
    { id: 'direct_technical', label: 'Direct Technical', desc: 'Hook + project + stack + ask' },
    { id: 'warm_peer', label: 'Warm Peer', desc: 'Conversational engineering peer note' },
    { id: 'short_3liner', label: 'Short 3-Liner', desc: 'Ultra-concise 3-sentence pitch' },
  ];

  let studioCtrl: AbortController | null = null;
  let studioGen = 0;

  $effect(() => {
    const id = founderId;
    if (!id) return;
    founder = null;
    startup = null;
    draft = null;
    subject = '';
    body = '';
    sharedFacts = [];
    lint = null;
    templateMeta = null;
    dirty = false;
    priorOutreach = [];
    errorMsg = '';
    statusMsg = '';
    previewModal = null;
    nudgeModal = false;
    regenVariant = 0;
    void loadOrGenerate(id);
    return () => {
      studioCtrl?.abort();
    };
  });

  async function loadOrGenerate(id: string) {
    studioCtrl?.abort();
    const ctrl = new AbortController();
    studioCtrl = ctrl;
    const gen = ++studioGen;
    generating = true;
    try {
      const [info, outreachRes] = await Promise.all([
        api.getFounder(id, ctrl.signal),
        api.listOutreach('', ctrl.signal).catch(() => ({ items: [] as OutreachItem[] })),
      ]);
      if (ctrl.signal.aborted || gen !== studioGen || founderId !== id) return;
      founder = info.founder;
      startup = info.startup;
      priorOutreach = outreachRes.items.filter((it) => it.founder_id === id);

      if (info.existing_draft) {
        draft = info.existing_draft;
        tone = info.existing_draft.tone || 'direct_technical';
        draftLength = info.existing_draft.length || (info.existing_draft.body.trim().split(/\s+/).length <= 75 ? 'compact' : 'standard');
        subject = info.existing_draft.subject;
        body = info.existing_draft.body;
        dirty = false;
        sharedFacts = info.shared_facts && info.shared_facts.length > 0
          ? info.shared_facts
          : [
              ...(info.founder.hooks[0] ? [`Hook: ${info.founder.hooks[0]}`] : []),
              ...(info.match?.reasons.map((r) => `Signal: ${r.label}`) ?? []),
            ];
        lint = info.existing_draft_lint || null;
      } else {
        await regenerate(id, tone, 0, draftLength, ctrl, gen);
      }
    } catch (e) {
      if (ctrl.signal.aborted || gen !== studioGen) return;
      errorMsg = e instanceof Error ? e.message : 'Failed to prepare draft';
    } finally {
      if (gen === studioGen) generating = false;
    }
  }

  async function regenerate(
    targetId = founderId,
    selectedTone = tone,
    variant = regenVariant,
    selectedLength = draftLength,
    existingCtrl?: AbortController,
    existingGen?: number,
  ) {
    if (!targetId) return;
    let ctrl = existingCtrl;
    let gen = existingGen;
    if (!ctrl || gen === undefined) {
      studioCtrl?.abort();
      ctrl = new AbortController();
      studioCtrl = ctrl;
      gen = ++studioGen;
    }
    generating = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await api.generateDraft(targetId, selectedTone, variant, selectedLength, ctrl.signal);
      if (ctrl.signal.aborted || gen !== studioGen || founderId !== targetId) return;
      draft = res.draft;
      tone = res.draft.tone;
      draftLength = res.length || res.draft.length || selectedLength;
      if (res.template_index && res.template_count) {
        templateMeta = { index: res.template_index, count: res.template_count };
      } else {
        templateMeta = null;
      }
      subject = res.draft.subject;
      body = res.draft.body;
      sharedFacts = res.shared_facts;
      lint = res.lint;
      dirty = false;
      if (res.draft.generation_mode === 'ollama') {
        statusMsg = `Ollama Live (${draftLength} · angle #${variant + 1}).`;
      } else if (res.template_index && res.template_count) {
        statusMsg = `Template #${res.template_index} of ${res.template_count} (${draftLength} · fallback).`;
      } else {
        statusMsg = `Generated via ${res.draft.generation_mode} mode.`;
      }
    } catch (e) {
      if (ctrl.signal.aborted || gen !== studioGen) return;
      errorMsg = e instanceof Error ? e.message : 'Failed to generate draft';
    } finally {
      if (gen === studioGen) generating = false;
    }
  }

  async function saveEdits(): Promise<boolean> {
    if (!draft) return false;
    saving = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await api.updateDraft(draft.id, subject, body);
      draft = res.draft;
      lint = res.lint;
      dirty = false;
      statusMsg = 'Draft saved and re-linted.';
      return true;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to save draft edits';
      return false;
    } finally {
      saving = false;
    }
  }

  async function handleSendClick() {
    if (!draft) return;
    if (dirty) {
      const ok = await saveEdits();
      if (!ok) return;
    }
    if (priorOutreach.length > 0) {
      nudgeModal = true;
      return;
    }
    await executeSend();
  }

  async function executeSend() {
    if (!draft) return;
    nudgeModal = false;
    sending = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await api.sendOutreach(draft.id, testRecipient.trim());
      priorOutreach = [res.outreach, ...priorOutreach];
      previewModal = res;
      statusMsg = `Test outreach logged (${res.outreach.delivery_mode}).`;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Send failed';
    } finally {
      sending = false;
    }
  }

  const bannedClientTerms = [
    'passionate',
    'innovative',
    'synergy',
    'delve',
    'thrilled',
    'excited to apply',
    'cutting-edge',
    'game-changing',
    'rockstar',
    'leverage',
  ];
  let liveWords = $derived(
    body.trim() ? body.trim().split(/\s+/).length : 0,
  );
  let liveBannedHits = $derived.by(() => {
    if (!dirty && lint) return lint.banned_hits;
    const text = `${subject} ${body}`.toLowerCase();
    return bannedClientTerms.filter((t) => text.includes(t));
  });
  let liveLintOK = $derived.by(() => {
    if (!dirty && lint) return lint.ok;
    return liveWords > 0 && liveWords <= 120 && liveBannedHits.length === 0 && subject.trim().length > 0;
  });
  let meterPct = $derived(Math.min(100, Math.round((liveWords / 120) * 100)));
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape') {
      if (nudgeModal) nudgeModal = false;
      if (previewModal) previewModal = null;
    }
  }}
/>

<section class="page">
  <div class="header-row">
    <div>
      <span class="eyebrow">04 / GROUNDED DRAFT STUDIO</span>
      <h1>
        {#if founder && startup}
          Drafting for {founder.name} ({startup.name})
        {:else}
          Review & Send Test Email
        {/if}
      </h1>
    </div>
    <button type="button" class="btn" onclick={onBackToProfile}>← Previous: Founder Profile</button>
  </div>

  {#if errorMsg}
    <div class="banner banner-danger">{errorMsg}</div>
  {/if}
  {#if statusMsg}
    <div class="banner banner-ok">{statusMsg}</div>
  {/if}

  <div class="studio-grid">
    <!-- Left Panel: Shared Facts + Linter + Tone -->
    <aside class="left-col">
      <div class="card panel">
        <h2>Tone & Synthesis</h2>
        <div class="tone-list">
          {#each toneOptions as opt}
            <button
              type="button"
              class="tone-btn"
              class:active={tone === opt.id}
              disabled={generating || sending}
              onclick={() => {
                tone = opt.id;
                regenVariant = 0;
                void regenerate(founderId, opt.id, 0, draftLength);
              }}
            >
              <span class="tone-name">{opt.label}</span>
              <span class="tone-desc">{opt.desc}</span>
            </button>
          {/each}
        </div>

        <div class="length-row">
          <span class="field-label length-lbl">Length</span>
          <div class="length-pills" role="group" aria-label="Draft length">
            <button
              type="button"
              class="length-pill"
              class:active={draftLength === 'compact'}
              disabled={generating || sending}
              onclick={() => {
                draftLength = 'compact';
                void regenerate(founderId, tone, regenVariant, 'compact');
              }}
            >
              Compact (~55w)
            </button>
            <button
              type="button"
              class="length-pill"
              class:active={draftLength === 'standard'}
              disabled={generating || sending}
              onclick={() => {
                draftLength = 'standard';
                void regenerate(founderId, tone, regenVariant, 'standard');
              }}
            >
              Standard (~95w)
            </button>
          </div>
        </div>

        <button
          type="button"
          class="btn"
          disabled={generating || sending || !founderId}
          onclick={() => {
            regenVariant += 1;
            void regenerate(founderId, tone, regenVariant, draftLength);
          }}
        >
          {generating ? 'Synthesizing...' : templateMeta ? `Regenerate Draft (${templateMeta.index}/${templateMeta.count})` : 'Regenerate Draft'}
        </button>
      </div>

      <div class="card panel">
        <div class="panel-head">
          <h2>Draft Quality Linter</h2>
          {#if lint || dirty}
            <span class="pill pill-mono {liveLintOK ? 'pill-ok' : 'pill-warn'}">
              {liveLintOK ? 'PASS' : 'NEEDS REVIEW'}
            </span>
          {/if}
        </div>

        <div class="meter-wrap">
          <div class="meter-labels mono">
            <span>Word Count: {liveWords} / 120</span>
            <span>{liveWords <= 110 ? 'Crisp' : liveWords <= 120 ? 'Near Cap' : 'Too Long'}</span>
          </div>
          <div class="meter-track">
            <div
              class="meter-fill"
              class:meter-warn={liveWords > 110 && liveWords <= 120}
              class:meter-bad={liveWords > 120}
              style={`width: ${meterPct}%`}
            ></div>
          </div>
        </div>

        {#if lint || dirty}
          <div class="lint-row">
            <span>Buzzword Scan</span>
            {#if liveBannedHits.length === 0}
              <span class="pill pill-ok pill-mono">0 banned words</span>
            {:else}
              <span class="pill pill-danger pill-mono">
                Hits: {liveBannedHits.join(', ')}
              </span>
            {/if}
          </div>

          {#if lint.warnings.length > 0}
            <ul class="warn-list">
              {#each lint.warnings as w}
                <li>{w}</li>
              {/each}
            </ul>
          {/if}
        {/if}
      </div>

      <div class="card panel">
        <h2>Shared Facts Used</h2>
        {#if sharedFacts.length === 0}
          <p class="sub">No shared facts populated yet.</p>
        {:else}
          <ul class="facts-list">
            {#each sharedFacts as fact}
              <li>{fact}</li>
            {/each}
          </ul>
        {/if}
      </div>
    </aside>

    <!-- Right Panel: Editable Subject + Body + Safety-Locked Send -->
    <div class="card panel editor-panel">
      <div class="banner banner-warn">
        <strong>Hard Email Safety Lock Active:</strong> Real startup domains (like
        <code class="mono">{startup?.domain || 'signoz.io'}</code>) are rejected (<code class="mono">400</code>) by the API.
        Send test emails only to your own test inbox or Mailpit.
      </div>

      <div>
        <label class="field-label" for="draft-subject">Subject</label>
        <input
          id="draft-subject"
          class="input"
          bind:value={subject}
          disabled={generating || sending}
          oninput={() => (dirty = true)}
          placeholder="Email subject line"
        />
      </div>

      <div class="body-field">
        <label class="field-label" for="draft-body">Email Body</label>
        <textarea
          id="draft-body"
          class="textarea body-textarea"
          rows="11"
          bind:value={body}
          disabled={generating || sending}
          oninput={() => (dirty = true)}
        ></textarea>
      </div>

      <p class="human-touch-callout">
        <strong>Friends don't let friends become a spam cannon.</strong>
        ColdReach handles the boring detective work, but founders can smell an untouched template from three sprints away. Give this a 15-second read, tweak a line so it actually sounds like you, and then hit send.
      </p>

      <div class="editor-actions">
        <button
          type="button"
          class="btn"
          disabled={generating || saving || sending || !draft}
          onclick={saveEdits}
        >
          {saving ? 'Saving...' : dirty ? 'Save Edits & Re-Lint*' : 'Re-Lint Saved Draft'}
        </button>
      </div>

      <div class="send-box">
        <div>
          <label class="field-label" for="test-recipient">Test Recipient Email</label>
          <input
            id="test-recipient"
            class="input"
            type="email"
            bind:value={testRecipient}
            disabled={generating || sending}
            placeholder="you@example.com"
          />
        </div>
        <button
          type="button"
          class="btn btn-primary send-btn"
          disabled={generating || sending || !draft}
          onclick={handleSendClick}
        >
          {sending
            ? 'Sending...'
            : doctor?.smtp.configured
              ? 'Send Test via SMTP'
              : 'Generate Safe Test Preview'}
        </button>
      </div>
    </div>
  </div>
</section>

{#if nudgeModal}
  <div
    class="modal-backdrop"
    role="presentation"
    onclick={(e) => e.target === e.currentTarget && (nudgeModal = false)}
  >
    <div class="modal card modal-animate" role="dialog" aria-modal="true" aria-labelledby="nudge-title">
      <div class="modal-head">
        <div>
          <span class="pill pill-warn pill-mono">JUST A NUDGE</span>
          <h3 id="nudge-title">You already logged an email here</h3>
        </div>
        <button type="button" class="btn btn-sm" onclick={() => (nudgeModal = false)}>Close</button>
      </div>

      <p class="sub">
        You've already logged {priorOutreach.length} outreach item{priorOutreach.length === 1 ? '' : 's'}
        for <strong>{founder?.name}</strong> ({startup?.name}). Send another test email anyway?
      </p>

      <div class="prior-list">
        {#each priorOutreach.slice(0, 3) as prev}
          <div class="prior-row">
            <span class="mono">{prev.test_recipient}</span>
            <span class="pill pill-mono">{prev.status} · {prev.sent_at}</span>
          </div>
        {/each}
      </div>

      <div class="modal-foot">
        <button type="button" class="btn" onclick={() => (nudgeModal = false)}>Cancel</button>
        <button
          type="button"
          class="btn btn-primary"
          disabled={sending}
          onclick={executeSend}
        >
          Send Anyway
        </button>
      </div>
    </div>
  </div>
{/if}

{#if previewModal}
  <div
    class="modal-backdrop"
    role="presentation"
    onclick={(e) => e.target === e.currentTarget && (previewModal = null)}
  >
    <div class="modal card modal-animate" role="dialog" aria-modal="true" aria-labelledby="preview-title">
      <div class="modal-head">
        <div>
          <span class="pill pill-ok pill-mono">{previewModal.outreach.delivery_mode}</span>
          <h3 id="preview-title">Test Outreach Logged</h3>
        </div>
        <button type="button" class="btn btn-sm" onclick={() => (previewModal = null)}>Close</button>
      </div>

      {#if previewModal.outreach.delivery_mode === 'smtp'}
        <div class="banner banner-ok">
          Sent RFC-5322 email via configured SMTP relay. Check
          Mailpit (<code class="mono">:8025</code>) if running via Docker Compose.
        </div>
      {:else}
        <div class="banner">
          Hosted Zero-Key Demo Mode (<code class="mono">SMTP_HOST</code> unset): logged as
          <code class="mono">test_sent</code> with full RFC-5322 preview below.
        </div>
      {/if}

      <pre class="mime-pre mono">{previewModal.mime_preview}</pre>

      <div class="modal-foot">
        <a class="btn" href={previewModal.mailto_url}>Open in Mail Client ↗</a>
        <button
          type="button"
          class="btn btn-primary"
          onclick={() => {
            previewModal = null;
            onSentToTracker();
          }}
        >
          Go to Outreach Tracker →
        </button>
      </div>
    </div>
  </div>
{/if}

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
    margin: 4px 0 0;
    font-size: 28px;
    font-weight: 800;
    letter-spacing: -0.03em;
  }

  .studio-grid {
    display: grid;
    grid-template-columns: 0.92fr 1.35fr;
    gap: 20px;
    align-items: start;
  }

  .left-col {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .panel {
    padding: 18px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .panel h2 {
    margin: 0;
    font-size: 15px;
  }

  .panel-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .tone-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .tone-btn {
    text-align: left;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .tone-btn:hover:not(:disabled) {
    border-color: var(--border-strong);
  }
  .tone-btn.active {
    background: var(--accent-soft);
    border-color: var(--accent-border);
  }

  .tone-name {
    font-weight: 600;
    font-size: 13px;
    color: var(--ink);
  }
  .tone-desc {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .length-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }

  .length-lbl {
    margin: 0;
  }

  .length-pills {
    display: inline-flex;
    gap: 4px;
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 3px;
  }

  .length-pill {
    border: none;
    background: transparent;
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 600;
    padding: 4px 8px;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .length-pill.active {
    background: var(--accent);
    color: #ffffff;
  }

  .meter-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .meter-labels {
    display: flex;
    justify-content: space-between;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .meter-track {
    height: 7px;
    border-radius: 999px;
    background: var(--surface-subtle);
    overflow: hidden;
  }

  .meter-fill {
    height: 100%;
    background: var(--ok);
    transition: width 0.15s ease;
  }
  .meter-fill.meter-warn {
    background: var(--warn);
  }
  .meter-fill.meter-bad {
    background: var(--danger);
  }

  .lint-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 13px;
  }

  .warn-list,
  .facts-list {
    margin: 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }

  .warn-list {
    color: var(--warn);
  }

  .sub {
    margin: 0;
    color: var(--ink-muted);
    font-size: 12.5px;
  }

  .field-label {
    display: block;
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-secondary);
    margin-bottom: 5px;
  }

  .body-textarea {
    resize: vertical;
    line-height: 1.55;
    min-height: 230px;
  }

  .human-touch-callout {
    margin: 0;
    padding: 8px 11px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.4;
  }

  .human-touch-callout strong {
    color: var(--ink);
  }

  .editor-actions {
    display: flex;
    justify-content: flex-end;
  }

  .send-box {
    border-top: 1px solid var(--border);
    padding-top: 14px;
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 12px;
    align-items: end;
  }

  .send-btn {
    height: 38px;
  }

  .modal-backdrop {
    position: fixed;
    inset: 0;
    z-index: 60;
    background: var(--backdrop);
    backdrop-filter: blur(4px);
    display: grid;
    place-items: center;
    padding: 16px;
  }

  .prior-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .prior-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    font-size: 12.5px;
    flex-wrap: wrap;
  }

  .modal {
    width: 100%;
    max-width: 640px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    box-shadow: var(--shadow-md);
  }

  .modal-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
  }

  .modal-head h3 {
    margin: 6px 0 0;
    font-size: 17px;
  }

  .mime-pre {
    margin: 0;
    padding: 12px;
    border-radius: var(--radius-md);
    background: var(--bg);
    border: 1px solid var(--border);
    font-size: 12px;
    white-space: pre-wrap;
    word-break: break-word;
    max-height: 300px;
    overflow: auto;
  }

  .modal-foot {
    display: flex;
    justify-content: flex-end;
    gap: 10px;
    flex-wrap: wrap;
  }

  @media (max-width: 900px) {
    .studio-grid,
    .send-box {
      grid-template-columns: 1fr;
    }
  }
</style>
