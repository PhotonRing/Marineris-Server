<script>
  import Lock from '@lucide/svelte/icons/lock';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import Server from '@lucide/svelte/icons/server';
  import { onMount, onDestroy } from 'svelte';
  import { get, describe } from '../lib/api.js';
  import { link } from '../lib/router.js';
  import { app } from '../lib/state.svelte.js';

  let hub = $state(null);
  let stats = $state(null);
  let error = $state('');
  let search = $state('');
  let now = $state(Date.now());
  let offsetMs = 0; // server clock minus browser clock
  let statsTimer;
  let clockTimer;

  let tiles = $derived(
    (hub?.tiles || []).filter((t) => {
      const q = search.trim().toLowerCase();
      return !q || t.title.toLowerCase().includes(q) || t.subtitle.toLowerCase().includes(q) || t.url.includes(q);
    }),
  );
  let widgets = $derived(new Set(hub?.widgets || []));

  async function loadStats() {
    if (document.hidden) return;
    try {
      stats = await get('/api/system/stats');
      offsetMs = new Date(stats.time).getTime() - Date.now();
    } catch {
      stats = null;
    }
  }

  onMount(async () => {
    try {
      hub = await get('/api/hub');
    } catch (err) {
      error = describe(err);
      return;
    }
    if (hub.widgets.length) {
      await loadStats();
      statsTimer = setInterval(loadStats, 3000);
    }
    clockTimer = setInterval(() => (now = Date.now()), 1000);
  });

  onDestroy(() => {
    clearInterval(statsTimer);
    clearInterval(clockTimer);
  });

  // The hub is read in a browser: the clock shows the viewer's local time
  // (corrected by the server's clock when known), and the tooltip the server's
  // own zone, which is UTC unless TZ is set on the container.
  function localClock(n) {
    const d = new Date(n + offsetMs);
    return {
      time: d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }),
      date: d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' }),
    };
  }
  let clock = $derived(localClock(now));

  function serverZone(s) {
    if (!s) return '';
    const m = Math.abs(s.utc_offset) / 60;
    const off = `UTC${s.utc_offset < 0 ? '−' : '+'}${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
    return `Your local time. Server: ${s.timezone} (${off})`;
  }

  function bytes(n) {
    if (!n) return '0 B';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1);
    return `${(n / 1024 ** i).toFixed(i ? 1 : 0)} ${u[i]}`;
  }
  const pct = (a, b) => (b ? Math.round((a / b) * 100) : 0);
  function uptime(s) {
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    return d ? `${d} d ${h} h` : `${h} h ${m} min`;
  }
  function level(p) {
    return p >= 90 ? 'error' : p >= 75 ? 'warn' : 'ok';
  }
  function initials(title) {
    return title
      .split(/\s+/)
      .map((w) => w[0])
      .join('')
      .slice(0, 2)
      .toUpperCase();
  }
</script>

<div class="hub" class:hub-bg={hub?.background}>
  {#if error}
    <div class="alert error">{error}</div>
  {:else if hub}
    <div class="spread hub-head">
      <div>
        <h2 class="hub-title">{hub.title || 'Marineris'}</h2>
        {#if widgets.has('clock')}
          <div class="muted hub-date">
            <span>{clock.date}</span>
            {#if stats?.hostname}
              <span class="hub-host" title="Server: the machine Marineris runs on"><Server size={14} aria-label="Server" />{stats.hostname}</span>
            {/if}
          </div>
        {/if}
      </div>
      {#if widgets.has('clock')}
        <div class="hub-clock" title={stats ? serverZone(stats) : 'Your local time'}>{clock.time}</div>
      {/if}
    </div>

    {#if stats && widgets.size}
      <div class="widgets">
        {#if widgets.has('cpu')}
          <div class="widget">
            <div class="w-label">CPU <span class="muted">· {stats.cpus} cores</span></div>
            <div class="w-value">{Math.round(stats.cpu_percent)} %</div>
            <div class="bar"><span class="bar-fill {level(stats.cpu_percent)}" style:width={`${stats.cpu_percent}%`}></span></div>
            <div class="w-sub muted">load {stats.load1.toFixed(2)}</div>
          </div>
        {/if}
        {#if widgets.has('memory')}
          {@const p = pct(stats.mem_used, stats.mem_total)}
          <div class="widget">
            <div class="w-label">Memory</div>
            <div class="w-value">{p} %</div>
            <div class="bar"><span class="bar-fill {level(p)}" style:width={`${p}%`}></span></div>
            <div class="w-sub muted">{bytes(stats.mem_used)} / {bytes(stats.mem_total)}</div>
          </div>
        {/if}
        {#if widgets.has('disk')}
          {@const p = pct(stats.disk_used, stats.disk_total)}
          <div class="widget">
            <div class="w-label">Disk</div>
            <div class="w-value">{p} %</div>
            <div class="bar"><span class="bar-fill {level(p)}" style:width={`${p}%`}></span></div>
            <div class="w-sub muted">{bytes(stats.disk_used)} / {bytes(stats.disk_total)}</div>
          </div>
        {/if}
        {#if widgets.has('network')}
          <div class="widget">
            <div class="w-label">Network{stats.net_host ? '' : ' (container)'}</div>
            <div class="w-value net"><span class="row tight"><ArrowDown size={16} aria-label="received" />{bytes(stats.net_rx_rate)}/s</span><span class="row tight"><ArrowUp size={16} aria-label="sent" />{bytes(stats.net_tx_rate)}/s</span></div>
          </div>
        {/if}
        {#if widgets.has('uptime')}
          <div class="widget">
            <div class="w-label">Uptime</div>
            <div class="w-value">{uptime(stats.uptime_seconds)}</div>
          </div>
        {/if}
      </div>
    {/if}

    <input class="hub-search" type="search" placeholder="Search apps…" bind:value={search} aria-label="Search apps" />

    {#if !hub.tiles.length}
      {#if app.session?.rights?.administrator}
        <div class="alert">No apps yet. Publish one on the <a href="/routes" use:link>Routes</a> page: it appears here.</div>
      {:else}
        <div class="alert">No apps for you yet. Ask an Administrator of this server.</div>
      {/if}
    {:else}
      <div class="tiles">
        {#each tiles as t (t.id)}
          <a class="tile" href={t.url} target="_blank" rel="noopener noreferrer">
            {#if t.icon}
              <img class="tile-icon" src={t.icon} alt="" loading="lazy" />
            {:else}
              <span class="tile-icon tile-initials" aria-hidden="true">{initials(t.title)}</span>
            {/if}
            <span class="tile-text">
              <span class="tile-title">{t.title}{#if t.auth === 'admins'}<span class="tile-lock" title="Administrators only"><ShieldCheck size={14} aria-label="Administrators only" /></span>{:else if t.auth === 'authelia'}<span class="tile-lock" title="Protected by Authelia"><Lock size={14} aria-label="Protected by Authelia" /></span>{/if}</span>
              {#if t.subtitle}<span class="tile-sub muted">{t.subtitle}</span>{/if}
            </span>
          </a>
        {/each}
      </div>
    {/if}
  {:else}
    <p class="muted">Loading…</p>
  {/if}
</div>
