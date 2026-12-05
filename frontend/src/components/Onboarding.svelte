<script lang="ts">
  import { api, ApiError, type Profile, type Project } from '../lib/api';

  interface Props {
    profile: Profile | null;
    outreachCount: number;
    initialStage?: 'upload' | 'review';
    onProfileReady: (prof: Profile, goToMatches: boolean) => void;
    onStageChange?: (stage: 'upload' | 'review') => void;
    onOpenTracker: () => void;
  }

  let {
    profile,
    outreachCount,
    initialStage = 'upload',
    onProfileReady,
    onStageChange,
    onOpenTracker,
  }: Props = $props();

  let stage = $state<'upload' | 'review'>('upload');
  let inputTab = $state<'pdf' | 'text'>('pdf');
  let dragOver = $state(false);
  let selectedFile = $state<File | null>(null);

  let rawText = $state('');
  let optionalName = $state('');
  let optionalEmail = $state('');
  let targetRolesInput = $state('');
  let proudestProject = $state('');

  let loading = $state(false);
  let saving = $state(false);
  let errorMsg = $state('');
  let infoMsg = $state('');

  let editProfile = $state<Profile | null>(null);
  let newSkill = $state('');
  let newEdu = $state('');
  let newCompany = $state('');
  let newInterest = $state('');
  let newRole = $state('');
  let newProjName = $state('');
  let newProjSummary = $state('');

  function cloneProfile(p: Profile): Profile {
    return JSON.parse(JSON.stringify(p)) as Profile;
  }

  function setStage(next: 'upload' | 'review') {
    stage = next;
    onStageChange?.(next);
  }

  $effect(() => {
    stage = initialStage === 'review' && profile ? 'review' : 'upload';
  });

  $effect(() => {
    if (profile) {
      editProfile = cloneProfile(profile);
    }
  });

  const supportedFormats = [
    "Jake's Resume (Overleaf)",
    'Deedy (2-Column)',
    'Awesome-CV / RenderCV',
    'Harvard OCS',
    'IIT / NIT Placement CV',
    'Google Docs / Notion',
    'FlowCV / Canva (2-Column)',
  ];

  async function loadSample(key: 'systems' | 'fullstack') {
    errorMsg = '';
    infoMsg = '';
    loading = true;
    try {
      const p = await api.loadSampleProfile(key);
      editProfile = cloneProfile(p);
      infoMsg = `Loaded "${key}" demo persona. Review your extracted Fact Chips below.`;
      onProfileReady(p, false);
      setStage('review');
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load sample persona';
    } finally {
      loading = false;
    }
  }

  function onDropFile(e: DragEvent) {
    e.preventDefault();
    dragOver = false;
    const f = e.dataTransfer?.files?.[0];
    if (f) {
      selectedFile = f;
      errorMsg = '';
    }
  }

  function onFilePick(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const f = input.files?.[0];
    if (f) {
      selectedFile = f;
      errorMsg = '';
    }
  }

  async function parseBackground() {
    errorMsg = '';
    infoMsg = '';
    loading = true;
    try {
      const roles = targetRolesInput
        .split(',')
        .map((r) => r.trim())
        .filter(Boolean);

      let parsed: Profile;
      if (inputTab === 'pdf') {
        if (!selectedFile) {
          errorMsg = 'Choose a PDF file first, or switch to Paste Plain Text.';
          loading = false;
          return;
        }
        const form = new FormData();
        form.append('file', selectedFile);
        if (optionalName.trim()) form.append('name', optionalName.trim());
        if (optionalEmail.trim()) form.append('email', optionalEmail.trim());
        if (targetRolesInput.trim()) form.append('target_roles', targetRolesInput.trim());
        if (proudestProject.trim()) form.append('proudest_project', proudestProject.trim());
        parsed = await api.parseProfilePDF(form);
      } else {
        parsed = await api.parseProfileJSON({
          raw_text: rawText,
          name: optionalName.trim() || undefined,
          email: optionalEmail.trim() || undefined,
          target_roles: roles.length ? roles : undefined,
          proudest_project: proudestProject.trim() || undefined,
        });
      }

      editProfile = cloneProfile(parsed);
      infoMsg = 'Resume parsed cleanly. Tweak any Fact Chip if needed, then continue.';
      onProfileReady(parsed, false);
      setStage('review');
    } catch (e) {
      if (e instanceof ApiError && e.status === 422) {
        inputTab = 'text';
        errorMsg = `${e.message} Switched to Paste Plain Text so you can paste your CV directly.`;
      } else {
        errorMsg = e instanceof Error ? e.message : 'Failed to parse resume';
      }
    } finally {
      loading = false;
    }
  }

  function addChip(
    field: 'education' | 'companies' | 'skills' | 'interests' | 'target_roles',
    val: string,
    clear: () => void,
  ) {
    const trimmed = val.trim();
    if (!trimmed || !editProfile) return;
    if (!editProfile[field].some((x) => x.toLowerCase() === trimmed.toLowerCase())) {
      editProfile[field] = [...editProfile[field], trimmed];
    }
    clear();
  }

  function removeChip(
    field: 'education' | 'companies' | 'skills' | 'interests' | 'target_roles',
    idx: number,
  ) {
    if (!editProfile) return;
    editProfile[field] = editProfile[field].filter((_, i) => i !== idx);
  }

  function addProject() {
    if (!editProfile || !newProjName.trim()) return;
    const p: Project = {
      name: newProjName.trim(),
      summary: newProjSummary.trim(),
      tech: [],
    };
    editProfile.projects = [p, ...editProfile.projects];
    newProjName = '';
    newProjSummary = '';
  }

  function removeProject(idx: number) {
    if (!editProfile) return;
    editProfile.projects = editProfile.projects.filter((_, i) => i !== idx);
  }

  async function saveAndMatch() {
    if (!editProfile) return;
    saving = true;
    errorMsg = '';
    try {
      const updated = await api.updateProfile(editProfile);
      editProfile = cloneProfile(updated);
      onProfileReady(updated, true);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to save profile';
    } finally {
      saving = false;
    }
  }
</script>

{#if stage === 'upload'}
  <section class="upload-shell stage-enter">
    <div class="upload-hero">
      <span class="eyebrow">01 / GROUNDED OUTREACH · ZERO API KEYS</span>
      <h1 class="hero-title">
        Cold-email Indian founders <em class="serif-accent">without</em> the cringe.
      </h1>
      <p class="hero-lead">
        Upload your resume. Match 30 curated startups. Ship sharp, fact-grounded emails.
      </p>
    </div>

    {#if errorMsg}
      <div class="banner banner-danger">{errorMsg}</div>
    {/if}

    <div class="card upload-card">
      <div class="card-top">
        <div class="tab-bar">
          <button
            type="button"
            class="tab-btn"
            class:active={inputTab === 'pdf'}
            onclick={() => (inputTab = 'pdf')}
          >
            Upload PDF
          </button>
          <button
            type="button"
            class="tab-btn"
            class:active={inputTab === 'text'}
            onclick={() => (inputTab = 'text')}
          >
            Paste Plain Text
          </button>
        </div>

        <div class="demo-inline">
          <span class="demo-lbl">Quick demo:</span>
          <button type="button" class="btn btn-sm" disabled={loading} onclick={() => loadSample('systems')}>
            Systems Intern
          </button>
          <button type="button" class="btn btn-sm" disabled={loading} onclick={() => loadSample('fullstack')}>
            Full-Stack / AI
          </button>
        </div>
      </div>

      {#if inputTab === 'pdf'}
        <div
          class="dropzone"
          class:dragover={dragOver}
          role="region"
          aria-label="PDF resume dropzone"
          ondragover={(e) => {
            e.preventDefault();
            dragOver = true;
          }}
          ondragleave={() => (dragOver = false)}
          ondrop={onDropFile}
        >
          <input
            id="pdf-input"
            type="file"
            accept=".pdf,application/pdf"
            class="sr-only"
            onchange={onFilePick}
          />
          <label for="pdf-input" class="drop-label">
            <span class="drop-icon">↑</span>
            <span class="drop-title">
              {selectedFile ? selectedFile.name : 'Drop your resume PDF here, or click to browse'}
            </span>
            <span class="drop-hint">
              Max 5 MB · Validated by <code class="mono">%PDF-</code> signature & geometric column parsing
            </span>
          </label>
        </div>
      {:else}
        <textarea
          class="textarea"
          rows="9"
          bind:value={rawText}
          placeholder="Paste your resume text (Education, Experience, Projects, Technical Skills)..."
        ></textarea>
      {/if}

      <details class="optional-drawer">
        <summary>Optional: target role, proudest project, or name override</summary>
        <div class="optional-grid">
          <div>
            <label class="field-label" for="opt-roles">Target Roles</label>
            <input
              id="opt-roles"
              class="input"
              bind:value={targetRolesInput}
              placeholder="e.g. Systems Intern, Backend Intern"
            />
          </div>
          <div>
            <label class="field-label" for="opt-proj">Proudest Project</label>
            <input
              id="opt-proj"
              class="input"
              bind:value={proudestProject}
              placeholder="e.g. cbox-oci: Linux container runtime in Go"
            />
          </div>
          <div>
            <label class="field-label" for="opt-name">Name Override</label>
            <input id="opt-name" class="input" bind:value={optionalName} placeholder="Arjun Mehta" />
          </div>
          <div>
            <label class="field-label" for="opt-email">Email Override</label>
            <input
              id="opt-email"
              class="input"
              bind:value={optionalEmail}
              placeholder="you@college.edu"
            />
          </div>
        </div>
      </details>

      <div class="upload-actions">
        <details class="formats-details">
          <summary>Best supported resume formats (7 templates)</summary>
          <div class="formats-pills">
            {#each supportedFormats as fmt}
              <span class="pill">{fmt}</span>
            {/each}
          </div>
          <p class="formats-hint">
            Scanned/image-only PDFs prompt for plain-text paste. Every extracted field is editable in the next step.
          </p>
        </details>

        <div class="cta-group">
          {#if editProfile}
            <button type="button" class="btn btn-lg" onclick={() => setStage('review')}>
              Review Current Facts →
            </button>
          {/if}
          <button type="button" class="btn btn-primary btn-lg" disabled={loading} onclick={parseBackground}>
            {loading ? 'Extracting Facts...' : 'Parse & Review →'}
          </button>
        </div>
      </div>
    </div>

    <div class="returning-bar">
      <span>
        {outreachCount > 0
          ? `Tracking ${outreachCount} test email${outreachCount === 1 ? '' : 's'} you already sent?`
          : 'Tracking outreach you already sent?'}
      </span>
      <button type="button" class="link-btn" onclick={onOpenTracker}>
        Open Outreach Tracker →
      </button>
    </div>
  </section>
{:else if editProfile}
  <section class="review-shell stage-enter">
    <div class="review-header">
      <div>
        <span class="eyebrow">01 / VERIFY EXTRACTED FACTS</span>
        <h1 class="page-title">Review your Fact Chips</h1>
        <p class="lead">
          Clean up or add skills and projects before running the hybrid startup matcher.
        </p>
      </div>
      <div class="review-nav">
        <button type="button" class="btn" onclick={() => setStage('upload')}>
          ← Previous: Upload CV
        </button>
        <button type="button" class="btn btn-primary" disabled={saving} onclick={saveAndMatch}>
          {saving ? 'Saving...' : 'Next: Find Matches →'}
        </button>
      </div>
    </div>

    {#if errorMsg}
      <div class="banner banner-danger">{errorMsg}</div>
    {/if}
    {#if infoMsg}
      <div class="banner banner-ok">{infoMsg}</div>
    {/if}

    <div class="balanced-grid">
      <!-- Left column: Identity + Skills + Roles + Interests -->
      <div class="card panel">
        <div class="identity-grid">
          <div>
            <label class="field-label" for="prof-name">Candidate Name</label>
            <input id="prof-name" class="input" bind:value={editProfile.name} />
          </div>
          <div>
            <label class="field-label" for="prof-headline">Headline</label>
            <input id="prof-headline" class="input" bind:value={editProfile.headline} />
          </div>
        </div>

        <div class="chip-section">
          <div class="chip-section-head">Skills & Stack ({editProfile.skills.length})</div>
          <div class="chip-scroll">
            <div class="chip-list">
              {#each editProfile.skills as skill, i}
                <span class="pill pill-mono chip">
                  {skill}
                  <button
                    type="button"
                    class="chip-x"
                    onclick={() => removeChip('skills', i)}
                    aria-label="Remove {skill}"
                  >
                    ×
                  </button>
                </span>
              {/each}
            </div>
          </div>
          <form
            class="add-row"
            onsubmit={(e) => {
              e.preventDefault();
              addChip('skills', newSkill, () => (newSkill = ''));
            }}
          >
            <input class="input" bind:value={newSkill} placeholder="Add skill (e.g. Go, eBPF, FastAPI)" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>

        <div class="chip-section">
          <div class="chip-section-head">Target Roles ({editProfile.target_roles.length})</div>
          <div class="chip-list">
            {#each editProfile.target_roles as role, i}
              <span class="pill pill-accent chip">
                {role}
                <button type="button" class="chip-x" onclick={() => removeChip('target_roles', i)}>×</button>
              </span>
            {/each}
          </div>
          <form
            class="add-row"
            onsubmit={(e) => {
              e.preventDefault();
              addChip('target_roles', newRole, () => (newRole = ''));
            }}
          >
            <input class="input" bind:value={newRole} placeholder="Add target role" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>

        <div class="chip-section">
          <div class="chip-section-head">Interests & Sectors ({editProfile.interests.length})</div>
          <div class="chip-list">
            {#each editProfile.interests as intr, i}
              <span class="pill chip">
                {intr}
                <button type="button" class="chip-x" onclick={() => removeChip('interests', i)}>×</button>
              </span>
            {/each}
          </div>
          <form
            class="add-row"
            onsubmit={(e) => {
              e.preventDefault();
              addChip('interests', newInterest, () => (newInterest = ''));
            }}
          >
            <input class="input" bind:value={newInterest} placeholder="Add sector interest" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>
      </div>

      <!-- Right column: Education + Experience + Projects -->
      <div class="card panel">
        <div class="chip-section">
          <div class="chip-section-head">Education ({editProfile.education.length})</div>
          <div class="chip-list">
            {#each editProfile.education as edu, i}
              <span class="pill chip">
                {edu}
                <button type="button" class="chip-x" onclick={() => removeChip('education', i)}>×</button>
              </span>
            {/each}
          </div>
          <form
            class="add-row"
            onsubmit={(e) => {
              e.preventDefault();
              addChip('education', newEdu, () => (newEdu = ''));
            }}
          >
            <input class="input" bind:value={newEdu} placeholder="Add degree / institute" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>

        <div class="chip-section">
          <div class="chip-section-head">Companies & Experience ({editProfile.companies.length})</div>
          <div class="chip-scroll">
            <div class="chip-list">
              {#each editProfile.companies as comp, i}
                <span class="pill chip">
                  {comp}
                  <button type="button" class="chip-x" onclick={() => removeChip('companies', i)}>×</button>
                </span>
              {/each}
            </div>
          </div>
          <form
            class="add-row"
            onsubmit={(e) => {
              e.preventDefault();
              addChip('companies', newCompany, () => (newCompany = ''));
            }}
          >
            <input class="input" bind:value={newCompany} placeholder="Add company or internship role" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>

        <div class="chip-section">
          <div class="chip-section-head">Projects ({editProfile.projects.length})</div>
          <div class="proj-scroll">
            {#each editProfile.projects as proj, i}
              <div class="proj-card">
                <div class="proj-top">
                  <input class="input proj-name" bind:value={proj.name} placeholder="Project name" />
                  <button type="button" class="btn btn-sm" onclick={() => removeProject(i)}>Remove</button>
                </div>
                <input class="input" bind:value={proj.summary} placeholder="1-line summary of what you built" />
              </div>
            {/each}
          </div>
          <form
            class="add-proj"
            onsubmit={(e) => {
              e.preventDefault();
              addProject();
            }}
          >
            <input class="input" bind:value={newProjName} placeholder="Project name" />
            <input class="input" bind:value={newProjSummary} placeholder="Short technical summary" />
            <button type="submit" class="btn btn-sm">Add</button>
          </form>
        </div>
      </div>
    </div>

    <div class="bottom-nav">
      <button type="button" class="btn" onclick={() => setStage('upload')}>
        ← Previous: Upload CV
      </button>
      <button type="button" class="btn btn-primary" disabled={saving} onclick={saveAndMatch}>
        {saving ? 'Saving...' : 'Save & Find Matches →'}
      </button>
    </div>
  </section>
{/if}

<style>
  .upload-shell {
    max-width: 780px;
    margin: 22px auto 0;
    display: flex;
    flex-direction: column;
    gap: 22px;
  }

  .upload-hero {
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    padding: 8px 0 4px;
  }

  .hero-title {
    margin: 0;
    font-size: clamp(2.25rem, 4.9vw, 3.65rem);
    font-weight: 800;
    line-height: 1.04;
    letter-spacing: -0.04em;
    max-width: 16ch;
  }

  .serif-accent {
    font-family: var(--font-serif);
    font-style: italic;
    font-weight: 400;
    font-size: 1.13em;
    letter-spacing: -0.015em;
    color: var(--accent);
  }

  .hero-lead {
    margin: 0;
    font-size: 16.5px;
    line-height: 1.5;
    color: var(--ink-secondary);
    max-width: 48ch;
  }

  .page-title {
    margin: 4px 0 4px;
    font-size: 28px;
    font-weight: 800;
    line-height: 1.15;
    letter-spacing: -0.03em;
  }

  .lead {
    margin: 0;
    color: var(--ink-secondary);
    max-width: 58ch;
  }

  .btn-lg {
    height: 42px;
    padding: 0 20px;
    font-size: 14px;
  }

  .upload-card {
    padding: 26px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .card-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }

  .tab-bar {
    display: inline-flex;
    padding: 3px;
    border-radius: var(--radius-md);
    background: var(--surface-subtle);
    border: 1px solid var(--border);
  }

  .tab-btn {
    border: none;
    background: transparent;
    padding: 6px 12px;
    border-radius: 6px;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .tab-btn.active {
    background: var(--surface);
    color: var(--ink);
    box-shadow: var(--shadow-sm);
  }

  .demo-inline {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }

  .demo-lbl {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .dropzone {
    border: 1.5px dashed var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--bg);
    padding: 44px 24px;
    text-align: center;
    transition: border-color 0.14s ease, background-color 0.14s ease, transform 0.14s ease;
  }
  .dropzone:hover,
  .dropzone.dragover {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }

  .drop-label {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    cursor: pointer;
  }

  .drop-icon {
    width: 34px;
    height: 34px;
    border-radius: 999px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    display: grid;
    place-items: center;
    font-weight: 700;
    color: var(--accent);
    margin-bottom: 4px;
  }

  .drop-title {
    font-weight: 600;
    font-size: 14.5px;
    color: var(--ink);
  }

  .drop-hint {
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  .optional-drawer summary,
  .formats-details summary {
    cursor: pointer;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    user-select: none;
  }

  .optional-grid {
    margin-top: 12px;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .field-label {
    display: block;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    margin-bottom: 4px;
  }

  .upload-actions {
    border-top: 1px solid var(--border);
    padding-top: 14px;
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 14px;
    flex-wrap: wrap;
  }

  .formats-details {
    flex: 1;
    min-width: 220px;
  }

  .formats-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
  }

  .formats-hint {
    margin: 6px 0 0;
    font-size: 12px;
    color: var(--ink-muted);
  }

  .cta-group {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .returning-bar {
    display: flex;
    justify-content: center;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border);
    background: var(--surface);
    font-size: 13px;
    color: var(--ink-secondary);
    flex-wrap: wrap;
  }

  .link-btn {
    border: none;
    background: transparent;
    color: var(--accent);
    font-weight: 600;
    cursor: pointer;
    padding: 0;
  }
  .link-btn:hover {
    text-decoration: underline;
  }

  /* Stage 1B: Balanced Review Grid */
  .review-shell {
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .review-header,
  .bottom-nav {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: 14px;
    flex-wrap: wrap;
  }

  .review-nav {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .balanced-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 18px;
    align-items: stretch;
  }

  .panel {
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .identity-grid {
    display: grid;
    grid-template-columns: 1fr 1.3fr;
    gap: 10px;
  }

  .chip-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .chip-section-head {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-muted);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .chip-scroll {
    max-height: 150px;
    overflow-y: auto;
    padding-right: 4px;
  }

  .chip-list {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    padding-right: 6px;
  }

  .chip-x {
    border: none;
    background: transparent;
    padding: 0 2px;
    cursor: pointer;
    color: inherit;
    opacity: 0.65;
    font-weight: 700;
  }
  .chip-x:hover {
    opacity: 1;
  }

  .add-row {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 8px;
  }

  .proj-scroll {
    max-height: 280px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-right: 4px;
  }

  .proj-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 10px;
    background: var(--bg);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .proj-top {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 8px;
  }

  .proj-name {
    font-weight: 600;
  }

  .add-proj {
    display: grid;
    grid-template-columns: 0.7fr 1.3fr auto;
    gap: 8px;
  }

  @media (max-width: 860px) {
    .balanced-grid,
    .optional-grid,
    .identity-grid,
    .add-proj {
      grid-template-columns: 1fr;
    }
  }
</style>
