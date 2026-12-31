<script>
  import { onMount, untrack } from 'svelte';
  import { app, loadMeta, loadHomeMeta, loadSession, loadTheme, loadVisitorsHub, logout, applyBrand, applyTheme, refreshSession } from './lib/state.svelte.js';
  import { onChanged, onShareChanges, onSignedOut, onSlow, onStepUp, onUnauthenticated } from './lib/api.js';
  import { path, link, navigate } from './lib/router.js';
  import { readStackAddress, stackAddress } from './lib/stackaddress.js';
  import AlertBell from './components/AlertBell.svelte';
  import SuspendedBanner from './components/SuspendedBanner.svelte';
  import ShareChanges from './components/ShareChanges.svelte';
  import StepUp from './components/StepUp.svelte';
  import Brand from './components/Brand.svelte';
  import BrandLogo from './components/BrandLogo.svelte';
  import Setup from './pages/Setup.svelte';
  import Login from './pages/Login.svelte';
  import Dashboard from './pages/Dashboard.svelte';
  import Alerts from './pages/Alerts.svelte';
  import Hub from './pages/Hub.svelte';
  import VisitorsHub from './pages/VisitorsHub.svelte';
  import { get } from './lib/api.js';
  import Containers from './pages/Containers.svelte';
  import Stacks from './pages/Stacks.svelte';
  import StackDetail from './pages/StackDetail.svelte';
  import Storage from './pages/Storage.svelte';
  import Routes from './pages/Routes.svelte';
  import OidcClients from './pages/OidcClients.svelte';
  import Domains from './pages/Domains.svelte';
  import DNS from './pages/DNS.svelte';
  import CrowdSec from './pages/CrowdSec.svelte';
  import Config from './pages/Config.svelte';
  import Audit from './pages/Audit.svelte';
  import Webhooks from './pages/Webhooks.svelte';
  import Settings from './pages/Settings.svelte';
  import Account from './pages/Account.svelte';
  import NotAllowed from './pages/NotAllowed.svelte';
  import Users from './pages/Users.svelte';
  import UserDetail from './pages/UserDetail.svelte';
  import Groups from './pages/Groups.svelte';
  import UsersIcon from '@lucide/svelte/icons/users';
  import UsersRound from '@lucide/svelte/icons/users-round';
  import House from '@lucide/svelte/icons/house';
  import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
  import Bell from '@lucide/svelte/icons/bell';
  import Box from '@lucide/svelte/icons/box';
  import Layers from '@lucide/svelte/icons/layers';
  import HardDrive from '@lucide/svelte/icons/hard-drive';
  import Route from '@lucide/svelte/icons/route';
  import KeyRound from '@lucide/svelte/icons/key-round';
  import GlobeLock from '@lucide/svelte/icons/globe-lock';
  import Network from '@lucide/svelte/icons/network';
  import ShieldBan from '@lucide/svelte/icons/shield-ban';
  import FileCog from '@lucide/svelte/icons/file-cog';
  import ScrollText from '@lucide/svelte/icons/scroll-text';
  import Webhook from '@lucide/svelte/icons/webhook';
  import Settings2 from '@lucide/svelte/icons/settings';
  import CircleUserRound from '@lucide/svelte/icons/circle-user-round';
  import Sun from '@lucide/svelte/icons/sun';
  import Moon from '@lucide/svelte/icons/moon';

  // Icons: Lucide (ISC licence), drawn in the text colour. Pages marked
  // admin are for Administrators only (the API refuses everyone else too).
  const pages = [
    { path: '/hub', label: 'Hub', icon: House, component: Hub },
    { path: '/dashboard', label: 'Status dashboard', icon: LayoutDashboard, component: Dashboard, admin: true },
    { path: '/alerts', label: 'Alerts', icon: Bell, component: Alerts, admin: true },
    { section: 'Workloads', admin: true },
    { path: '/containers', label: 'Containers', icon: Box, component: Containers, admin: true },
    { path: '/stacks', label: 'Stacks', icon: Layers, component: Stacks, admin: true },
    { path: '/storage', label: 'Volumes & networks', icon: HardDrive, component: Storage, admin: true },
    { section: 'Edge', admin: true },
    { path: '/routes', label: 'Routes', icon: Route, component: Routes, admin: true },
    { path: '/oidc-clients', label: 'OIDC clients', icon: KeyRound, component: OidcClients, admin: true },
    { path: '/domains', label: 'Domains & certificates', icon: GlobeLock, component: Domains, admin: true },
    { path: '/dns', label: 'DNS profiles', icon: Network, component: DNS, admin: true },
    { path: '/crowdsec', label: 'CrowdSec', icon: ShieldBan, component: CrowdSec, admin: true },
    { section: 'System', admin: true },
    { path: '/users', label: 'Users', icon: UsersIcon, component: Users, admin: true },
    { path: '/groups', label: 'Groups', icon: UsersRound, component: Groups, admin: true },
    { path: '/proxy', label: 'Proxy & SSO', icon: FileCog, component: Config, admin: true },
    { path: '/audit', label: 'Audit log', icon: ScrollText, component: Audit, admin: true },
    { path: '/webhooks', label: 'Webhooks', icon: Webhook, component: Webhooks, admin: true },
    { path: '/settings', label: 'Settings', icon: Settings2, component: Settings, admin: true },
    { path: '/account', label: 'Account', icon: CircleUserRound, component: Account },
  ];

  let isAdmin = $derived(!!app.session?.rights?.administrator);
  let navPages = $derived(pages.filter((p) => isAdmin || !p.admin));

  // "/" shows the page chosen in Settings → Home page (always the Hub for
  // non-Administrators). /stacks/<name> is the page of one stack
  // (highlighted as Stacks in the menu; lib/stackaddress.js has the rest of
  // the address, which the page follows by itself),
  // /alerts/history a tab of the Alerts page,
  // /containers/<name>/metrics the Containers page with the graphs of one, and
  // /oidc-clients/new/<route> the OIDC clients page with a new one. An admin page opened by someone
  // else shows that they may not open it.
  let current = $derived.by(() => {
    const page = $path.startsWith('/stacks/')
      ? { path: stackAddress(readStackAddress($path).stack), nav: '/stacks', label: 'Stacks', component: StackDetail, admin: true }
      : $path.startsWith('/users/')
      ? { path: $path, nav: '/users', label: 'User', component: UserDetail, admin: true }
      : $path.startsWith('/containers/')
      ? pages.find((p) => p.path === '/containers')
      : $path.startsWith('/alerts/')
      ? pages.find((p) => p.path === '/alerts')
      : $path.startsWith('/oidc-clients/')
      ? pages.find((p) => p.path === '/oidc-clients')
      : pages.find((p) => p.path === ($path === '/' ? (isAdmin && app.home === 'dashboard' ? '/dashboard' : '/hub') : $path)) || pages[0];
    return page.admin && !isAdmin ? { path: page.path, label: 'Not allowed', component: NotAllowed } : page;
  });

  $effect(() => {
    // Only Administrators may read the settings; everyone else's home is the Hub.
    if (app.session && !isAdmin) app.home = 'hub';
    if (app.session && !app.home) {
      get('/api/settings')
        .then((s) => (app.home = s.home_page || 'hub'))
        .catch(() => (app.home = 'hub'));
    }
  });

  // The banner, the bell and the dot in the menu follow changes made meanwhile, by others too.
  $effect(() => {
    if ($path) untrack(refreshSession);
  });

  onMount(async () => {
    onStepUp(() => new Promise((resolve) => (app.stepUp = resolve)));
    onShareChanges((changes, again) => new Promise((resolve) => (app.shareChanges = { ...changes, again, resolve })));
    onUnauthenticated(() => (app.session = null));
    onSignedOut(toPortal);
    onChanged(refreshSession);
    onSlow((n) => (app.slow = n));
    await loadTheme();
    await start();
  });

  // The browser is on its way to another page.
  let leaving = false;

  // start finds out who is here, and what they see first.
  async function start() {
    app.loading = true;
    app.visitorsHub = null;
    try {
      // Only the home page has something for people who are not signed in; any
      // other asks for the sign-in.
      if ($path === '/') {
        if (!(await loadHomeMeta())) {
          // Closed meanwhile: the sign-in, as on any other page.
          if (!(await loadVisitorsHub())) toPortal();
          return;
        }
        if (!app.meta.signed_in && app.meta.hub_open_to_visitors) {
          if (await loadVisitorsHub()) return;
          applyBrand(app.meta.brand); // closed meanwhile: the sign-in
        }
      } else {
        await loadMeta();
      }
      if (app.meta.setup_complete && app.meta.signed_in) await loadSession();
    } catch (err) {
      if (!leaving) throw err;
    } finally {
      app.loading = leaving;
    }
  }

  // toPortal loads the page again: Authelia, in front, sends the browser to its
  // sign-in, then back here. "/" may be open to people who are not signed in:
  // the page it was showing is not.
  function toPortal() {
    leaving = true;
    if ($path === '/') window.location.assign(current.path);
    else window.location.reload();
  }

  async function doLogout() {
    app.loading = true;
    try {
      leaving = await logout();
      navigate('/', { replace: true });
      if (!leaving) await start();
      // The browser may come back to this page as it was.
      else window.addEventListener('pageshow', () => window.location.reload());
    } finally {
      app.loading = leaving;
    }
  }

  function toggleTheme() {
    applyTheme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark');
  }
</script>

{#if app.loading}
  <div class="center"><p class="muted">Loading…</p></div>
{:else if app.visitorsHub && $path === '/'}
  <VisitorsHub hub={app.visitorsHub} />
{:else if !app.meta}
  <div class="center"><div class="alert error">Cannot reach the Marineris API.</div></div>
{:else if !app.meta.setup_complete && !app.session}
  {#if app.meta.listener === 'local'}
    <Setup />
  {:else}
    <div class="center auth-bg">
      <div class="card auth-card stack">
        <BrandLogo />
        <h2>Setup pending</h2>
        <p>
          This server has not been set up yet. For security, the first-run setup is only available on the local listener.
          Open an SSH tunnel to the server and continue there:
        </p>
        <pre>ssh -L 8081:127.0.0.1:8081 you@your-server
# then open http://localhost:8081</pre>
      </div>
    </div>
  {/if}
{:else if !app.session}
  <Login />
{:else}
  <div class="shell">
    <aside class="sidebar">
      <!-- On a phone the menu comes before the header: the bell is on its first line. -->
      <div class="brand-line"><Brand /><span class="narrow-only"><AlertBell /></span></div>
      <nav class="nav">
        {#each navPages as p (p.path || p.section)}
          {#if p.section}
            <div class="section">{p.section}</div>
          {:else}
            {@const news = p.path === '/dashboard' && app.session.new_version ? 'A new version of Marineris is available' : ''}
            <a href={p.path} use:link class:active={(current.nav || current.path) === p.path} aria-describedby={news ? 'menu-news' : undefined} title={news || undefined}><p.icon size={18} aria-hidden="true" />{p.label}{#if news}<span class="dot news" aria-hidden="true"></span>{/if}</a>
            {#if news}<span id="menu-news" hidden>{news}</span>{/if}
          {/if}
        {/each}
      </nav>
    </aside>
    <main class="main">
      <div class="topbar">
        {#if current.path === '/hub'}<span></span>{:else}<h1>{current.label}</h1>{/if}
        <div class="row">
          {#if app.meta.listener === 'local'}<span class="badge warn" title="Connected through the loopback listener">break-glass</span>{/if}
          <span class="muted small row user-chip"><CircleUserRound size={16} aria-hidden="true" />{app.session.user.username}</span>
          <span class="wide-only"><AlertBell /></span>
          <button class="ghost small" onclick={toggleTheme} aria-label="Toggle theme" title="Light / dark"><Sun size={16} aria-hidden="true" /><Moon size={16} aria-hidden="true" /></button>
          <button class="small" onclick={doLogout}>Log out</button>
        </div>
      </div>
      <SuspendedBanner />
      {#key current.path}
        <current.component />
      {/key}
    </main>
  </div>
{/if}

<StepUp />
<ShareChanges />

<div class="toasts" aria-live="polite">
  {#if app.slow}
    <div class="toast busy">Still working: applying a change and checking it can take a few minutes. Keep this page open.</div>
  {/if}
  {#each app.toasts as t (t.id)}
    <div class="toast {t.kind}">{t.message}</div>
  {/each}
</div>
