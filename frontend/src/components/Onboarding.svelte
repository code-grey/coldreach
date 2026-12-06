<script lang="ts">
  import { onDestroy } from 'svelte';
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

  // In-memory-only resume reference state (never stored in localStorage or SQLite).
  let pdfBlobUrl = $state('');
  let uploadFailedWithPdf = $state(false);
  let referenceRawText = $state('');
  let parseMode = $state('');
  let showResumePanel = $state(false);
  let resumeRefTab = $state<'pdf' | 'text'>('pdf');
  let smartAutoOpenNotice = $state(false);
  let copiedRawText = $state(false);

  function revokePdfBlobUrl() {
    if (pdfBlobUrl) {
      URL.revokeObjectURL(pdfBlobUrl);
      pdfBlobUrl = '';
    }
  }

  onDestroy(() => {
    revokePdfBlobUrl();
  });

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
    } else {
      editProfile = null;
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
      revokePdfBlobUrl();
      uploadFailedWithPdf = false;
      referenceRawText = '';
      parseMode = '';
      showResumePanel = false;
      smartAutoOpenNotice = false;
      resumeRefTab = 'text';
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

  function setSelectedPdf(f: File) {
    revokePdfBlobUrl();
    selectedFile = f;
    pdfBlobUrl = URL.createObjectURL(f);
    uploadFailedWithPdf = false;
    errorMsg = '';
  }

  function onDropFile(e: DragEvent) {
    e.preventDefault();
    dragOver = false;
    const f = e.dataTransfer?.files?.[0];
    if (f) {
      setSelectedPdf(f);
    }
  }

  function onFilePick(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const f = input.files?.[0];
    if (f) {
      setSelectedPdf(f);
    }
  }

  function fillFactChipsManually() {
    const roles = targetRolesInput
      .split(',')
      .map((r) => r.trim())
      .filter(Boolean);
    const manualProfile: Profile = {
      id: 0,
      name: optionalName.trim() || 'Engineering Candidate',
      email: optionalEmail.trim(),
      headline: '',
      education: [],
      companies: [],
      skills: [],
      projects: proudestProject.trim()
        ? [{ name: proudestProject.trim(), summary: '', tech: [] }]
        : [],
      interests: [],
      target_roles: roles,
      raw_text: '',
    };
    errorMsg = '';
    referenceRawText = rawText.trim();
    parseMode = '';
    smartAutoOpenNotice = false;
    resumeRefTab = pdfBlobUrl ? 'pdf' : 'text';
    showResumePanel = Boolean(pdfBlobUrl || referenceRawText);
    editProfile = manualProfile;
    infoMsg = 'Fill in your Fact Chips alongside your uploaded PDF preview, then continue.';
    onProfileReady(manualProfile, false);
    setStage('review');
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
        if (!pdfBlobUrl) {
          pdfBlobUrl = URL.createObjectURL(selectedFile);
        }
        const form = new FormData();
        form.append('file', selectedFile);
        if (optionalName.trim()) form.append('name', optionalName.trim());
        if (optionalEmail.trim()) form.append('email', optionalEmail.trim());
        if (targetRolesInput.trim()) form.append('target_roles', targetRolesInput.trim());
        if (proudestProject.trim()) form.append('proudest_project', proudestProject.trim());
        parsed = await api.parseProfilePDF(form);
        uploadFailedWithPdf = false;
      } else {
        parsed = await api.parseProfileJSON({
          raw_text: rawText,
          name: optionalName.trim() || undefined,
          email: optionalEmail.trim() || undefined,
          target_roles: roles.length ? roles : undefined,
          proudest_project: proudestProject.trim() || undefined,
        });
        uploadFailedWithPdf = false;
      }

      referenceRawText = parsed.raw_text || (inputTab === 'text' ? rawText : '');
      parseMode = parsed.parse_mode || '';
      copiedRawText = false;
      resumeRefTab = pdfBlobUrl ? 'pdf' : 'text';

      const sparse = (parsed.projects?.length ?? 0) === 0 || (parsed.skills?.length ?? 0) < 3;
      const hasRef = Boolean(pdfBlobUrl || referenceRawText);
      smartAutoOpenNotice = sparse && hasRef;
      // Open the Resume Reference 3rd column by default whenever user arrives from an uploaded PDF or pasted resume text.
      showResumePanel = hasRef;

      // Keep raw_text out of editProfile so PUT /api/profile/current never persists uploaded CV text to SQLite.
      const cleanEditable = cloneProfile(parsed);
      cleanEditable.raw_text = '';
      editProfile = cleanEditable;
      infoMsg = 'Resume parsed cleanly. Tweak any Fact Chip if needed, then continue.';
      onProfileReady(cleanEditable, false);
      setStage('review');
    } catch (e) {
      if (inputTab === 'pdf' && pdfBlobUrl) {
        uploadFailedWithPdf = true;
      }
      if (e instanceof ApiError && e.status === 422) {
        inputTab = 'text';
        const baseMsg = e.message.trim().replace(/[.\s]+$/, '');
        errorMsg = `${baseMsg}. Switched to Paste Plain Text so you can paste your CV directly.`;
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

  function clearNoisySkills() {
    if (!editProfile) return;
    const before = editProfile.skills.length;
    const seen = new Set<string>();
    const cleaned: string[] = [];
    for (const raw of editProfile.skills) {
      const s = raw.trim().replace(/^[,.;:\-–—]+|[,.;:\-–—]+$/g, '').trim();
      if (!s || s.length < 2 || s.length > 32) continue;
      const openCount = (s.match(/\(/g) || []).length;
      const closeCount = (s.match(/\)/g) || []).length;
      if (openCount !== closeCount) continue;
      if (s.split(/\s+/).length > 3) continue;
      const key = s.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      cleaned.push(s);
      if (cleaned.length >= 20) break;
    }
    editProfile.skills = cleaned;
    const removed = before - cleaned.length;
    infoMsg =
      removed > 0
        ? `Cleaned ${removed} noisy or duplicate skill chip${removed === 1 ? '' : 's'}.`
        : 'Skills list already looks clean.';
  }

  async function copyReferenceText() {
    if (!referenceRawText) return;
    try {
      await navigator.clipboard.writeText(referenceRawText);
      copiedRawText = true;
      setTimeout(() => {
        copiedRawText = false;
      }, 1800);
    } catch {
      // Clipboard may be unavailable in restricted contexts; <pre> remains selectable.
    }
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
  <section class="upload-shell stage-enter" class:with-pdf-preview={inputTab === 'text' && Boolean(pdfBlobUrl)}>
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

    <div class="upload-workspace" class:with-pdf={inputTab === 'text' && Boolean(pdfBlobUrl)}>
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
          {#if profile && editProfile}
            <button type="button" class="btn btn-lg" onclick={() => setStage('review')}>
              Review Current Facts →
            </button>
          {/if}
          {#if pdfBlobUrl && uploadFailedWithPdf}
            <button type="button" class="btn btn-lg" disabled={loading} onclick={fillFactChipsManually}>
              Fill Fact Chips Manually →
            </button>
          {/if}
          <button type="button" class="btn btn-primary btn-lg" disabled={loading} onclick={parseBackground}>
            {loading ? 'Extracting Facts...' : 'Parse & Review →'}
          </button>
        </div>
      </div>
    </div>

    {#if inputTab === 'text' && pdfBlobUrl}
      <aside class="card resume-ref-panel upload-pdf-panel" aria-label="Uploaded PDF preview">
        <div class="resume-ref-head">
          <div class="resume-ref-title-group">
            <span class="chip-section-head">PDF Preview</span>
            {#if selectedFile}
              <span class="pill pill-mono">{selectedFile.name}</span>
            {/if}
          </div>
          <a href={pdfBlobUrl} target="_blank" rel="noopener noreferrer" class="btn btn-sm">
            Open in new tab ↗
          </a>
        </div>
        {#if uploadFailedWithPdf}
          <p class="resume-ref-hint">
            Scanned/image-only PDFs have no selectable text—read off this preview to fill Fact Chips manually, or paste from your source doc.
          </p>
        {:else}
          <p class="resume-ref-hint">
            Read or copy text directly from your PDF into Paste Plain Text.
          </p>
        {/if}
        <iframe src={pdfBlobUrl} title="Uploaded Resume Preview" class="pdf-preview-frame"></iframe>
      </aside>
    {/if}
    </div>

    {#if outreachCount > 0}
      <div class="returning-bar">
        <span>
          Check outreach tracker for {outreachCount} test email{outreachCount === 1 ? '' : 's'} you already sent?
        </span>
        <button type="button" class="link-btn" onclick={onOpenTracker}>
          Open Outreach Tracker →
        </button>
      </div>
    {/if}
    <p class="session-isolation-note">
      Demo session isolated to your browser — user logins &amp; cross-device sync planned for v2.
    </p>
  </section>
{:else if editProfile}
  <section class="review-shell stage-enter">
    <div class="review-header">
      <div>
        <div class="review-eyebrow-row">
          <span class="eyebrow">01 / VERIFY EXTRACTED FACTS</span>
          {#if parseMode}
            <span class="pill pill-mono parse-mode-badge" class:pill-ok={parseMode === 'ollama'}>
              {parseMode === 'ollama' ? 'Ollama' : 'Heuristic parser'}
            </span>
          {/if}
        </div>
        <h1 class="page-title">Review your Fact Chips</h1>
        <p class="lead">
          Clean up or add skills and projects before running the hybrid startup matcher.
        </p>
      </div>
      <div class="review-nav">
        {#if pdfBlobUrl || referenceRawText}
          <button
            type="button"
            class="btn toggle-resume-pill"
            class:active={showResumePanel}
            onclick={() => (showResumePanel = !showResumePanel)}
          >
            {showResumePanel ? 'Hide Resume' : 'Show Resume'}
          </button>
        {/if}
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

    <div class="review-workspace" class:with-resume={showResumePanel && Boolean(pdfBlobUrl || referenceRawText)}>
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
          <div class="chip-section-row">
            <span class="chip-section-head">Skills & Stack ({editProfile.skills.length})</span>
            <button type="button" class="clean-chips-btn" onclick={clearNoisySkills}>
              Clear noisy chips
            </button>
          </div>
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
                <button type="button" class="chip-x" aria-label={`Remove ${role}`} onclick={() => removeChip('target_roles', i)}>×</button>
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
                <button type="button" class="chip-x" aria-label={`Remove ${intr}`} onclick={() => removeChip('interests', i)}>×</button>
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
                <button type="button" class="chip-x" aria-label={`Remove ${edu}`} onclick={() => removeChip('education', i)}>×</button>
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
                  <button type="button" class="chip-x" aria-label={`Remove ${comp}`} onclick={() => removeChip('companies', i)}>×</button>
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
                  <button
                    type="button"
                    class="btn btn-sm proj-remove-btn"
                    aria-label={`Remove ${proj.name || 'project'}`}
                    title="Remove project"
                    onclick={() => removeProject(i)}
                  >
                    × Remove
                  </button>
                </div>
                <textarea
                  class="textarea proj-summary-input"
                  rows="2"
                  bind:value={proj.summary}
                  placeholder="1-sentence summary of what you built"
                ></textarea>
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

    {#if showResumePanel && (pdfBlobUrl || referenceRawText)}
      <aside class="card resume-ref-panel" aria-label="Uploaded resume reference panel">
        <div class="resume-ref-title-row">
          <span class="chip-section-head">Resume Reference</span>
          {#if pdfBlobUrl && resumeRefTab === 'pdf'}
            <a href={pdfBlobUrl} target="_blank" rel="noopener noreferrer" class="btn btn-sm">
              Open in new tab ↗
            </a>
          {:else}
            <button type="button" class="btn btn-sm" onclick={copyReferenceText}>
              {copiedRawText ? 'Copied' : 'Copy Text'}
            </button>
          {/if}
        </div>
        <p class="resume-ref-hint">
          Reference your resume here to quickly fix or add any Fact Chips.
        </p>
        <div class="resume-ref-head">
          <div class="tab-bar">
            {#if pdfBlobUrl}
              <button
                type="button"
                class="tab-btn"
                class:active={resumeRefTab === 'pdf'}
                onclick={() => (resumeRefTab = 'pdf')}
              >
                PDF Preview
              </button>
            {/if}
            <button
              type="button"
              class="tab-btn"
              class:active={resumeRefTab === 'text' || !pdfBlobUrl}
              onclick={() => (resumeRefTab = 'text')}
            >
              Extracted Text
            </button>
          </div>
        </div>

        {#if smartAutoOpenNotice}
          <div class="resume-ref-notice">
            Sparse extraction detected ({editProfile.projects.length} project{editProfile.projects.length === 1 ? '' : 's'}, {editProfile.skills.length} skill{editProfile.skills.length === 1 ? '' : 's'}) — copy missing facts from your CV here.
          </div>
        {/if}

        {#if pdfBlobUrl && resumeRefTab === 'pdf'}
          {#if uploadFailedWithPdf}
            <p class="resume-ref-hint">
              Scanned/image-only PDFs have no selectable text—read off this preview to fill Fact Chips manually, or paste from your source doc.
            </p>
          {/if}
          <iframe src={pdfBlobUrl} title="Uploaded Resume Preview" class="pdf-preview-frame"></iframe>
        {:else}
          <pre class="raw-text-pre">{referenceRawText}</pre>
        {/if}
      </aside>
    {/if}
    </div>

    {#if outreachCount > 0}
      <div class="returning-bar">
        <span>
          Check outreach tracker for {outreachCount} test email{outreachCount === 1 ? '' : 's'} you already sent?
        </span>
        <button type="button" class="link-btn" onclick={onOpenTracker}>
          Open Outreach Tracker →
        </button>
      </div>
    {/if}
    <p class="session-isolation-note">
      Demo session isolated to your browser — user logins &amp; cross-device sync planned for v2.
    </p>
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

  .upload-shell.with-pdf-preview {
    max-width: 1140px;
  }

  .upload-workspace {
    display: grid;
    grid-template-columns: 1fr;
    gap: 18px;
    align-items: start;
  }

  .upload-workspace.with-pdf {
    grid-template-columns: minmax(0, 1.08fr) minmax(320px, 0.92fr);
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

  .session-isolation-note {
    margin: 0;
    text-align: center;
    font-size: 12px;
    color: var(--ink-muted);
  }

  /* Stage 1B: Balanced Review Grid */
  .review-shell {
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .review-header {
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

  .review-eyebrow-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .parse-mode-badge {
    font-size: 11px;
    padding: 2px 7px;
  }

  .toggle-resume-pill.active {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--accent);
  }

  .review-workspace {
    display: grid;
    grid-template-columns: 1fr;
    gap: 18px;
    align-items: start;
  }

  .review-workspace.with-resume {
    grid-template-columns: minmax(0, 1.35fr) minmax(320px, 0.95fr);
  }

  .resume-ref-panel {
    position: sticky;
    top: 76px;
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-height: calc(100vh - 96px);
  }

  .resume-ref-title-row,
  .resume-ref-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .resume-ref-title-group {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .resume-ref-notice {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    background: var(--warn-soft);
    border: 1px solid var(--warn-border);
    color: var(--warn);
    font-size: 12px;
    line-height: 1.4;
  }

  .resume-ref-hint {
    margin: 0;
    font-size: 12px;
    color: var(--ink-muted);
  }

  .pdf-preview-frame {
    width: 100%;
    height: 620px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    position: relative;
    z-index: 1;
    pointer-events: auto;
  }

  .raw-text-pre {
    margin: 0;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg);
    font-family: var(--font-mono);
    font-size: 11.5px;
    line-height: 1.45;
    white-space: pre-wrap;
    word-break: break-word;
    overflow: auto;
    max-height: 620px;
    user-select: text;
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

  .chip-section-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }

  .chip-section-head {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-muted);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .clean-chips-btn {
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--ink-secondary);
    border-radius: var(--radius-sm);
    padding: 2px 8px;
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }
  .clean-chips-btn:hover {
    border-color: var(--accent-border);
    color: var(--accent);
  }

  .proj-summary-input {
    resize: vertical;
    min-height: 54px;
    line-height: 1.4;
    font-size: 13px;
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

  @media (max-width: 1024px) {
    .upload-workspace.with-pdf,
    .review-workspace.with-resume {
      grid-template-columns: 1fr;
    }

    .resume-ref-panel {
      position: static;
      max-height: none;
    }

    .pdf-preview-frame,
    .raw-text-pre {
      height: 440px;
      max-height: 440px;
    }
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
