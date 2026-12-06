<script lang="ts">
  import type { DoctorReport } from '../lib/api';

  export type Screen = 'onboarding' | 'matches' | 'profile' | 'draft' | 'tracker';

  interface Props {
    activeScreen: Screen;
    hasProfile: boolean;
    hasFounder: boolean;
    hasDraft: boolean;
    doctor: DoctorReport | null;
    theme: 'light' | 'dark';
    onToggleTheme: () => void;
    onNavigate: (screen: Screen) => void;
    onRefreshDoctor: () => void;
  }

  let {
    activeScreen,
    hasProfile,
    hasFounder,
    hasDraft,
    doctor,
    theme,
    onToggleTheme,
    onNavigate,
    onRefreshDoctor,
  }: Props = $props();

  let showDoctorModal = $state(false);

  const steps: { id: Screen; num: string; label: string }[] = [
    { id: 'onboarding', num: '01', label: 'Background' },
    { id: 'matches', num: '02', label: 'Find People' },
    { id: 'profile', num: '03', label: 'Profile' },
    { id: 'draft', num: '04', label: 'Draft Studio' },
    { id: 'tracker', num: '05', label: 'Tracker' },
  ];

  function isDisabled(id: Screen): boolean {
    if (id === 'profile') return !hasProfile || !hasFounder;
    if (id === 'draft') return !hasProfile || (!hasFounder && !hasDraft);
    return false;
  }

  function openDoctor() {
    onRefreshDoctor();
    showDoctorModal = true;
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && showDoctorModal) {
      showDoctorModal = false;
    }
  }}
/>

<header class="topnav">
  <div class="topnav-inner">
    <button class="brand" type="button" onclick={() => onNavigate('onboarding')}>
      <span class="brand-mark">CR</span>
      <span class="brand-name">ColdReach</span>
      <span class="pill pill-mono brand-tag">IN STARTUPS</span>
    </button>

    <nav class="stepper" aria-label="Outreach workflow steps">
      {#each steps as step}
        {@const disabled = isDisabled(step.id)}
        {@const active = activeScreen === step.id}
        <button
          type="button"
          class="step-btn"
          class:active
          {disabled}
          onclick={() => !disabled && onNavigate(step.id)}
          title={disabled ? 'Complete earlier steps first' : step.label}
        >
          <span class="step-num mono">{step.num}</span>
          <span>{step.label}</span>
        </button>
      {/each}
    </nav>

    <div class="nav-right">
      <button
        type="button"
        class="theme-btn"
        onclick={onToggleTheme}
        aria-label={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
        title={theme === 'dark' ? 'Light mode' : 'Dark mode'}
      >
        {#if theme === 'dark'}
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="4" />
            <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
          </svg>
        {:else}
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M21 12.79A9 9 0 1 1 11.21 3a7 7 0 0 0 9.79 9.79z" />
          </svg>
        {/if}
      </button>

      <button
        type="button"
        class="mode-pill"
        class:mode-ollama={doctor?.inference_mode === 'ollama'}
        onclick={openDoctor}
        title="Inspect runtime diagnostics (/api/doctor)"
      >
        <span class="dot" class:dot-ok={doctor?.inference_mode === 'ollama'}></span>
        <span>
          {doctor?.inference_mode === 'ollama' ? 'Local Ollama' : 'Zero-Key Mode'}
        </span>
      </button>
    </div>
  </div>
</header>

{#if showDoctorModal}
  <div
    class="modal-backdrop"
    role="presentation"
    onclick={(e) => e.target === e.currentTarget && (showDoctorModal = false)}
  >
    <div class="modal card modal-animate" role="dialog" aria-modal="true" aria-labelledby="doctor-title">
      <div class="modal-header">
        <div>
          <h3 id="doctor-title">Runtime Diagnostics</h3>
          <p class="sub">Live capability check from <code class="mono">GET /api/doctor</code></p>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn btn-sm" onclick={onRefreshDoctor}>Refresh</button>
          <button type="button" class="btn btn-sm" onclick={() => (showDoctorModal = false)}>
            Close
          </button>
        </div>
      </div>

      {#if doctor}
        <div class="diag-grid">
          <div class="diag-row">
            <span>Inference Mode</span>
            <span class="pill pill-mono {doctor.inference_mode === 'ollama' ? 'pill-ok' : 'pill-accent'}">
              {doctor.inference_mode}
            </span>
          </div>
          <div class="diag-row">
            <span>SQLite WAL Journal</span>
            <span class="pill pill-mono {doctor.sqlite_wal ? 'pill-ok' : 'pill-danger'}">
              {doctor.sqlite_wal ? 'WAL active' : 'inactive'}
            </span>
          </div>
          <div class="diag-row">
            <span>PDF Extractor (<code class="mono">pdftotext</code>)</span>
            <span class="pill pill-mono {doctor.pdftotext ? 'pill-ok' : 'pill-warn'}">
              {doctor.pdftotext ? 'installed' : 'unavailable (paste text)'}
            </span>
          </div>
          <div class="diag-row">
            <span>Ollama ({doctor.ollama.model})</span>
            <span class="pill pill-mono {doctor.ollama.reachable ? 'pill-ok' : 'pill-warn'}">
              {doctor.ollama.reachable ? 'reachable' : 'offline -> fallback'}
            </span>
          </div>
          <div class="diag-row">
            <span>SMTP Relay</span>
            <span class="pill pill-mono {doctor.smtp.configured ? 'pill-ok' : 'pill-accent'}">
              {doctor.smtp.configured ? 'smtp configured' : 'preview_only'}
            </span>
          </div>
          {#if doctor.background_verifier}
            {@const bg = doctor.background_verifier}
            <div class="diag-row">
              <span>Background Verifier</span>
              <span class="pill pill-mono {bg.status === 'idle_fresh' ? 'pill-ok' : bg.enabled ? 'pill-accent' : ''}">
                {#if !bg.enabled}
                  disabled
                {:else if bg.status === 'idle_fresh'}
                  {bg.verified_count}/{bg.total_count} fresh (1/{bg.pacing_sec}s)
                {:else}
                  sweeping {bg.verified_count}/{bg.total_count} · 1/{bg.pacing_sec}s
                {/if}
              </span>
            </div>
          {/if}
        </div>
      {:else}
        <p class="sub">Checking system capabilities...</p>
      {/if}
    </div>
  </div>
{/if}

<style>
  .topnav {
    position: sticky;
    top: 0;
    z-index: 40;
    background: var(--nav-bg);
    backdrop-filter: blur(14px);
    -webkit-backdrop-filter: blur(14px);
    border-bottom: 1px solid var(--border);
    transition: background-color 0.2s ease, border-color 0.2s ease;
  }

  .topnav-inner {
    max-width: 1180px;
    margin: 0 auto;
    padding: 0 20px;
    min-height: 58px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }

  .brand {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    background: transparent;
    border: none;
    padding: 4px 0;
    cursor: pointer;
  }

  .brand-mark {
    width: 26px;
    height: 26px;
    border-radius: 6px;
    background: var(--accent);
    color: #ffffff;
    font-weight: 800;
    font-size: 11px;
    display: grid;
    place-items: center;
    letter-spacing: 0.03em;
  }

  .brand-name {
    font-weight: 800;
    font-size: 15.5px;
    letter-spacing: -0.03em;
    color: var(--ink);
  }

  .brand-tag {
    font-size: 10.5px;
    padding: 1px 6px;
  }

  .stepper {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }

  .step-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-radius: var(--radius-md);
    border: 1px solid transparent;
    background: transparent;
    color: var(--ink-secondary);
    font-size: 13px;
    font-weight: 500;
    cursor: pointer;
    transition: all 0.14s ease;
  }

  .step-btn:hover:not(:disabled) {
    background: var(--surface-subtle);
    color: var(--ink);
  }

  .step-btn.active {
    background: var(--surface);
    border-color: var(--border-strong);
    color: var(--ink);
    font-weight: 600;
    box-shadow: var(--shadow-sm);
  }
  .step-btn.active .step-num {
    color: var(--accent);
    opacity: 1;
  }

  .step-btn:disabled {
    opacity: 0.38;
    cursor: not-allowed;
  }

  .step-num {
    font-size: 11px;
    opacity: 0.75;
  }

  .nav-right {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .theme-btn {
    width: 32px;
    height: 32px;
    border-radius: 999px;
    border: 1px solid var(--border-strong);
    background: var(--surface);
    color: var(--ink-secondary);
    display: grid;
    place-items: center;
    cursor: pointer;
    transition: background-color 0.14s ease, color 0.14s ease, transform 0.12s ease;
  }
  .theme-btn:hover {
    background: var(--surface-subtle);
    color: var(--ink);
    transform: translateY(-1px);
  }

  .mode-pill {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    padding: 5px 11px;
    border-radius: 999px;
    border: 1px solid var(--border-strong);
    background: var(--surface);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .mode-pill:hover {
    background: var(--surface-subtle);
  }
  .mode-pill.mode-ollama {
    background: var(--ok-soft);
    border-color: var(--ok-border);
    color: var(--ok);
  }

  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--accent);
  }
  .dot.dot-ok {
    background: var(--ok);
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

  .modal {
    width: 100%;
    max-width: 480px;
    padding: 20px;
    box-shadow: var(--shadow-md);
  }

  .modal-header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    margin-bottom: 16px;
  }

  .modal-header h3 {
    margin: 0;
    font-size: 16px;
  }

  .sub {
    margin: 4px 0 0;
    color: var(--ink-muted);
    font-size: 12.5px;
  }

  .modal-actions {
    display: flex;
    gap: 8px;
  }

  .diag-grid {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .diag-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 9px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    font-size: 13px;
  }
</style>
