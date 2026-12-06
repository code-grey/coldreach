<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type DoctorReport, type Profile } from './lib/api';
  import TopNav, { type Screen } from './components/TopNav.svelte';
  import Onboarding from './components/Onboarding.svelte';
  import MatchList from './components/MatchList.svelte';
  import FounderDrawer from './components/FounderDrawer.svelte';
  import DraftStudio from './components/DraftStudio.svelte';
  import Tracker from './components/Tracker.svelte';
  import FlythroughCanvas from './components/FlythroughCanvas.svelte';

  let activeScreen = $state<Screen>('onboarding');
  let onboardingStage = $state<'upload' | 'review'>('upload');
  let profile = $state<Profile | null>(null);
  let selectedFounderId = $state<string>('');
  let doctor = $state<DoctorReport | null>(null);
  let outreachCount = $state(0);
  let booting = $state(true);
  let theme = $state<'light' | 'dark'>('light');

  function applyTheme(next: 'light' | 'dark') {
    theme = next;
    if (typeof document !== 'undefined') {
      document.documentElement.dataset.theme = next;
    }
    try {
      localStorage.setItem('coldreach_theme', next);
    } catch {
      // Ignore storage errors in private browsing
    }
  }

  function toggleTheme() {
    applyTheme(theme === 'dark' ? 'light' : 'dark');
  }

  async function refreshDoctor() {
    try {
      doctor = await api.doctor();
    } catch {
      // Keep previous report on transient network errors
    }
  }

  async function refreshOutreachCount() {
    try {
      const res = await api.listOutreach();
      outreachCount = res.items.length;
    } catch {
      // Ignore transient errors
    }
  }

  onMount(async () => {
    try {
      const savedTheme = localStorage.getItem('coldreach_theme');
      if (savedTheme === 'dark' || savedTheme === 'light') {
        applyTheme(savedTheme);
      } else if (window.matchMedia?.('(prefers-color-scheme: dark)').matches) {
        applyTheme('dark');
      }
    } catch {
      // Default light
    }

    try {
      const [doc, prof, out] = await Promise.all([
        api.doctor().catch(() => null),
        api.getCurrentProfile().catch(() => null),
        api.listOutreach().catch(() => ({ items: [] })),
      ]);
      doctor = doc;
      profile = prof;
      outreachCount = out.items.length;
      if (prof) {
        activeScreen = 'matches';
        onboardingStage = 'review';
      }
    } finally {
      booting = false;
    }
  });

  function handleProfileReady(prof: Profile, goToMatches: boolean) {
    profile = prof;
    if (goToMatches) {
      activeScreen = 'matches';
    }
  }
</script>

<div class="app-shell">
  <FlythroughCanvas {theme} transitionKey={`${activeScreen}:${onboardingStage}:${selectedFounderId}`} />
  <TopNav
    {activeScreen}
    hasProfile={Boolean(profile)}
    hasFounder={Boolean(selectedFounderId)}
    hasDraft={Boolean(selectedFounderId)}
    {doctor}
    {theme}
    onToggleTheme={toggleTheme}
    onNavigate={(s) => {
      if (s === 'onboarding') {
        onboardingStage = 'upload';
      }
      activeScreen = s;
    }}
    onRefreshDoctor={refreshDoctor}
  />

  <main class="container content-layer">
    {#if booting}
      <div class="card boot-card stage-enter">Loading ColdReach workspace...</div>
    {:else if activeScreen === 'onboarding'}
      <div class="stage-enter">
        <Onboarding
          {profile}
          {outreachCount}
          initialStage={onboardingStage}
          onProfileReady={handleProfileReady}
          onStageChange={(st) => (onboardingStage = st)}
          onOpenTracker={() => (activeScreen = 'tracker')}
        />
      </div>
    {:else if activeScreen === 'matches'}
      <div class="stage-enter">
        <MatchList
          {profile}
          onSelectFounder={(id) => {
            selectedFounderId = id;
            activeScreen = 'profile';
          }}
          onQuickDraft={(id) => {
            selectedFounderId = id;
            activeScreen = 'draft';
          }}
          onEditProfile={() => {
            onboardingStage = profile ? 'review' : 'upload';
            activeScreen = 'onboarding';
          }}
          onProfileLoaded={(p) => {
            profile = p;
          }}
        />
      </div>
    {:else if activeScreen === 'profile' && selectedFounderId}
      <div class="stage-enter">
        <FounderDrawer
          founderId={selectedFounderId}
          onBack={() => (activeScreen = 'matches')}
          onDraftEmail={(id) => {
            selectedFounderId = id;
            activeScreen = 'draft';
          }}
        />
      </div>
    {:else if activeScreen === 'draft' && selectedFounderId}
      <div class="stage-enter">
        <DraftStudio
          founderId={selectedFounderId}
          {doctor}
          onBackToProfile={() => (activeScreen = 'profile')}
          onSentToTracker={() => {
            void refreshOutreachCount();
            activeScreen = 'tracker';
          }}
        />
      </div>
    {:else if activeScreen === 'tracker'}
      <div class="stage-enter">
        <Tracker onExploreMatches={() => (activeScreen = profile ? 'matches' : 'onboarding')} />
      </div>
    {:else}
      <div class="stage-enter">
        <Onboarding
          {profile}
          {outreachCount}
          initialStage="upload"
          onProfileReady={handleProfileReady}
          onOpenTracker={() => (activeScreen = 'tracker')}
        />
      </div>
    {/if}
  </main>
</div>

<style>
  .app-shell {
    min-height: 100vh;
    display: flex;
    flex-direction: column;
    position: relative;
  }

  .content-layer {
    position: relative;
    z-index: 1;
    width: 100%;
  }

  .boot-card {
    padding: 40px 20px;
    text-align: center;
    color: var(--ink-secondary);
  }
</style>
