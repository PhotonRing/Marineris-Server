<script>
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import Server from '@lucide/svelte/icons/server';
  import { onMount, onDestroy } from 'svelte';
  import HubHead from '../components/HubHead.svelte';
  import HubTiles from '../components/HubTiles.svelte';
  import { get, describe } from '../lib/api.js';
  import { link } from '../lib/router.js';
  import { app } from '../lib/state.svelte.js';

  let hub = $state(null);
  let stats = $state(null);
  let error = $state('');
  // Server clock minus browser clock. The hub is read in a browser: its clock
  // shows the viewer's local time, and the tooltip the server's own zone, which
  // is UTC unless TZ is set on the container.
  let offsetMs = $state(0);
  let statsTimer;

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
  });

  onDestroy(() => clearInterval(statsTimer));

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
</script>

<div class="hub" class:hub-bg={hub?.background}>
  {#if error}
    <div class="alert error">{error}</div>
  {:else if hub}
    <HubHead title={hub.title} clock={widgets.has('clock')} {offsetMs} clockTitle={stats ? serverZone(stats) : undefined}>
      {#if stats?.hostname}
        <span class="hub-host" title="Server: the machine Marineris runs on"><Server size={14} aria-label="Server" />{stats.hostname}</span>
      {/if}
    </HubHead>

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

    <HubTiles tiles={hub.tiles}>
      {#if app.session?.rights?.administrator}
        <div class="alert">No apps yet. Publish one on the <a href="/routes" use:link>Routes</a> page: it appears here.</div>
      {:else}
        <div class="alert">No apps for you yet. Ask an Administrator of this server.</div>
      {/if}
    </HubTiles>
  {:else}
    <p class="muted">Loading…</p>
  {/if}
</div>
