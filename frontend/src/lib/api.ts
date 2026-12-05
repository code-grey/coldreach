export interface Project {
  name: string;
  summary: string;
  tech: string[];
}

export interface Profile {
  id: number;
  name: string;
  email: string;
  headline: string;
  education: string[];
  companies: string[];
  skills: string[];
  projects: Project[];
  interests: string[];
  target_roles: string[];
  raw_text: string;
  updated_at?: string;
}

export interface Startup {
  id: string;
  name: string;
  domain: string;
  website_url: string;
  stage: string;
  city: string;
  sector: string;
  stack: string[];
  summary: string;
  source_url: string;
}

export interface Founder {
  id: string;
  startup_id: string;
  name: string;
  role: string;
  linkedin_url: string;
  github_handle: string;
  education: string;
  past_companies: string[];
  hooks: string[];
  email_pattern: string;
  email_confidence: string;
  mx_provider: string;
  spf_present: boolean;
  dmarc_present: boolean;
}

export interface MatchReason {
  category: string;
  label: string;
  weight: number;
}

export interface MatchResult {
  founder: Founder;
  startup: Startup;
  score: number;
  reasons: MatchReason[];
}

export interface VerifyResult {
  domain: string;
  mx_provider: string;
  mx_hosts: string[];
  spf: boolean;
  dmarc: boolean;
  patterns: string[];
  smtp_probe: string;
  confidence: string;
}

export interface DraftRecord {
  id: number;
  profile_id: number;
  founder_id: string;
  match_score: number;
  match_reasons: MatchReason[];
  tone: 'direct_technical' | 'warm_peer' | 'short_3liner';
  subject: string;
  body: string;
  generation_mode: string;
  updated_at: string;
}

export interface LintResult {
  word_count: number;
  ok: boolean;
  warnings: string[];
  banned_hits: string[];
}

export interface OutreachItem {
  id: number;
  draft_id: number;
  founder_id: string;
  founder_name?: string;
  founder_role?: string;
  startup_name?: string;
  startup_domain?: string;
  test_recipient: string;
  delivery_mode: string;
  status: 'draft' | 'test_sent' | 'replied' | 'coffee_chat' | 'no_response';
  sent_at: string;
  followup_due_at: string;
  notes: string;
  subject?: string;
  body?: string;
}

export interface DoctorReport {
  pdftotext: boolean;
  sqlite_wal: boolean;
  ollama: {
    reachable: boolean;
    url: string;
    model: string;
  };
  smtp: {
    configured: boolean;
    host: string;
  };
  port_25_open: boolean;
  inference_mode: 'ollama' | 'fallback';
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init);
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      throw new ApiError(res.status, text || `HTTP ${res.status}`);
    }
  }
  if (!res.ok) {
    const errObj = data as { error?: string } | null;
    throw new ApiError(res.status, errObj?.error || `HTTP ${res.status}`);
  }
  return data as T;
}

export const api = {
  doctor: () => request<DoctorReport>('/api/doctor'),

  getCurrentProfile: () => request<Profile | null>('/api/profile/current'),

  loadSampleProfile: (key: 'systems' | 'fullstack') =>
    request<Profile>(`/api/profile/sample/${key}`, { method: 'POST' }),

  parseProfileJSON: (payload: {
    raw_text: string;
    name?: string;
    email?: string;
    target_roles?: string[];
    proudest_project?: string;
  }) =>
    request<Profile>('/api/profile/parse', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),

  parseProfilePDF: (form: FormData) =>
    request<Profile>('/api/profile/parse', {
      method: 'POST',
      body: form,
    }),

  updateProfile: (profile: Profile) =>
    request<Profile>('/api/profile/current', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(profile),
    }),

  listMatches: (sector = '', q = '') => {
    const params = new URLSearchParams();
    if (sector) params.set('sector', sector);
    if (q) params.set('q', q);
    const qs = params.toString();
    return request<{ profile_id: number; matches: MatchResult[] }>(
      `/api/matches${qs ? `?${qs}` : ''}`,
    );
  },

  getFounder: (id: string) =>
    request<{
      founder: Founder;
      startup: Startup;
      match: MatchResult | null;
      existing_draft: DraftRecord | null;
    }>(`/api/founders/${encodeURIComponent(id)}`),

  verifyFounder: (id: string, deepProbe = false) =>
    request<VerifyResult>(`/api/founders/${encodeURIComponent(id)}/verify`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ deep_probe: deepProbe }),
    }),

  generateDraft: (founderId: string, tone: DraftRecord['tone'], variant = 0) =>
    request<{ draft: DraftRecord; shared_facts: string[]; lint: LintResult }>(
      '/api/drafts/generate',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ founder_id: founderId, tone, variant }),
      },
    ),

  updateDraft: (draftId: number, subject: string, body: string) =>
    request<{ draft: DraftRecord; lint: LintResult }>(`/api/drafts/${draftId}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ subject, body }),
    }),

  sendOutreach: (draftId: number, testRecipient: string) =>
    request<{ outreach: OutreachItem; mime_preview: string; mailto_url: string }>(
      '/api/outreach/send',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ draft_id: draftId, test_recipient: testRecipient }),
      },
    ),

  listOutreach: (status = '') => {
    const qs = status ? `?status=${encodeURIComponent(status)}` : '';
    return request<{ items: OutreachItem[] }>(`/api/outreach${qs}`);
  },

  updateOutreach: (
    id: number,
    patch: Partial<Pick<OutreachItem, 'status' | 'notes' | 'followup_due_at'>>,
  ) =>
    request<OutreachItem>(`/api/outreach/${id}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
};
