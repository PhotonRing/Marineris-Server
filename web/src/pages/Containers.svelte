<script>
  import { onMount } from 'svelte';
  import { get, post, del, describe } from '../lib/api.js';
  import { containerLogsAddress, containerMetricsAddress, readContainerAddress } from '../lib/containeraddress.js';
  import { isUp } from '../lib/containerstate.js';
  import { navigate, path } from '../lib/router.js';
  import { metricsAddress } from '../lib/stackaddress.js';
  import { toast } from '../lib/state.svelte.js';
  import { updatingTitle } from '../lib/stackupdate.js';
  import LiveLog from '../components/LiveLog.svelte';
  import Modal from '../components/Modal.svelte';
  import ServiceGraphs from '../components/ServiceGraphs.svelte';

  let list = $state([]);
  let loaded = $state(false);
  let error = $state('');
  let filter = $state('');
  let busy = $state('');
  let detailOpen = $state(false);
  let detail = $state(null);

  let shown = $derived(
    list.filter((c) => !filter || c.name.includes(filter) || c.image.includes(filter) || (c.stack || '').includes(filter)),
  );

  async function load() {
    try {
      list = await get('/api/containers');
      loaded = true;
      error = '';
    } catch (err) {
      error = describe(err);
    }
  }
  onMount(load);

  // The graphs open for the container of the address. One whose service has a page
  // has them there.
  let measuredName = $derived(readContainerAddress($path).metricsOf);
  let measured = $derived(list.find((c) => c.name === measuredName));
  // Compose made it: the history is that of its service.
  let together = $derived(measured?.stack && measured.service ? list.filter((c) => c.stack === measured.stack && c.service === measured.service) : []);
  $effect(() => {
    if (measured?.service_page) navigate(metricsAddress(measured.stack, measured.service), { replace: true });
  });

  function showMetrics(c) {
    if (c.service_page) navigate(metricsAddress(c.stack, c.service));
    else navigate(containerMetricsAddress(c.name), { stay: true });
  }

  // The log open is that of the container of the address too.
  let logName = $derived(readContainerAddress($path).logsOf);

  // The buttons come back once the Updates are over.
  let updating = $derived(list.some((c) => c.update_running));
  $effect(() => {
    if (!updating) return;
    const timer = setInterval(() => !document.hidden && load(), 5000);
    return () => clearInterval(timer);
  });

  async function act(c, action) {
    busy = c.id + action;
    try {
      await post(`/api/containers/${encodeURIComponent(c.name)}/${action}`);
      toast(`${c.name}: ${action} done`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = '';
    }
  }

  async function remove(c) {
    if (!confirm(`Remove container ${c.name}? Its anonymous data is lost.`)) return;
    try {
      await del(`/api/containers/${encodeURIComponent(c.name)}`);
      toast(`${c.name} removed`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    }
  }

  async function showDetail(c) {
    detail = null;
    detailOpen = true;
    try {
      detail = await get(`/api/containers/${encodeURIComponent(c.name)}`);
    } catch (err) {
      toast(describe(err), 'error');
    }
  }

  function stateBadge(s) {
    return s === 'running' ? 'ok' : s === 'exited' || s === 'dead' ? 'error' : 'warn';
  }
</script>

<div class="stack">
  <div class="spread">
    <input class="w-full" placeholder="Filter by name, image or stack…" bind:value={filter} />
    <button onclick={load}>Refresh</button>
  </div>
  {#if error}<div class="alert error">{error}</div>{/if}
  <div class="card table-wrap">
    <table>
      <thead>
        <tr><th>Name</th><th>State</th><th>Image</th><th>Ports</th><th>Stack</th><th></th></tr>
      </thead>
      <tbody>
        {#each shown as c (c.id)}
          <tr>
            <td>
              <button class="ghost small" onclick={() => showDetail(c)}>{c.name}</button>
              {#if c.system}<span class="badge" title="Part of Marineris">system</span>{/if}
            </td>
            <td><span class="badge {stateBadge(c.state)}">{c.state}</span>{#if c.health}<span class="badge">{c.health}</span>{/if}</td>
            <td class="mono small image">{c.image}</td>
            <td class="mono small">{c.ports.join(', ')}</td>
            <td>{c.stack || ''}{#if c.update_running}{' '}<span class="badge" title={updatingTitle}>Update running</span>{/if}</td>
            <td class="right">
              <div class="row nowrap end">
                {#if isUp(c)}
                  <button class="small" disabled={!!busy || c.update_running} onclick={() => act(c, 'restart')}>Restart</button>
                  {#if !c.system}<button class="small" disabled={!!busy || c.update_running} onclick={() => act(c, 'stop')}>Stop</button>{/if}
                {:else}
                  <button class="small" disabled={!!busy || c.update_running} onclick={() => act(c, 'start')}>Start</button>
                  {#if !c.system}<button class="small danger" disabled={c.update_running} onclick={() => remove(c)}>Remove</button>{/if}
                {/if}
                {#if !c.logs_hidden}<button class="small" onclick={() => navigate(containerLogsAddress(c.name), { stay: true })}>Logs</button>{/if}
                <button class="small" onclick={() => showMetrics(c)}>Metrics</button>
              </div>
            </td>
          </tr>
        {:else}
          <tr><td colspan="6" class="muted">No containers.</td></tr>
        {/each}
      </tbody>
    </table>
  </div>
</div>

<Modal open={!!logName} title={'Logs · ' + logName} wide onclose={() => logName && navigate('/containers', { stay: true })}>
  <LiveLog path={`/api/containers/${logName}/logs/live`} name={logName} container={logName} />
</Modal>

<Modal open={loaded && !!measuredName && !measured?.service_page} title={'Metrics · ' + measuredName} wide onclose={() => measuredName && navigate('/containers', { stay: true })}>
  {#if together.length > 1}
    <p class="small muted">The {together.length} containers of the service {measured.service}, in the Compose project {measured.stack}, added up: {together.map((c) => c.name).join(', ')}.</p>
  {/if}
  <div><ServiceGraphs path={`/api/containers/${measuredName}/measurements`} /></div>
</Modal>

<Modal bind:open={detailOpen} title={detail?.name || 'Container'} wide>
  {#if detail}
    <div class="grid">
      <div><div class="muted small">Image</div><div class="mono small">{detail.image}</div></div>
      <div><div class="muted small">State</div>{detail.state} {detail.exit_code ? `(exit ${detail.exit_code})` : ''}</div>
      <div><div class="muted small">Restart policy</div>{detail.restart_policy || '—'}</div>
      <div><div class="muted small">Networks</div>{detail.networks.join(', ')}</div>
      <div><div class="muted small">Exposed ports</div>{detail.exposed_ports.join(', ') || '—'}</div>
      <div><div class="muted small">Reachable by Caddy</div>{detail.routable ? 'yes' : 'no'}</div>
    </div>
    <h3 class="mt">Command</h3>
    <pre>{detail.command.join(' ')}</pre>
    <h3>Mounts</h3>
    <pre>{detail.mounts.join('\n') || '—'}</pre>
    <h3>Environment <span class="muted small">(values hidden)</span></h3>
    <pre>{detail.env.join('\n') || '—'}</pre>
  {:else}
    <p class="muted">Loading…</p>
  {/if}
</Modal>

<style>
  /* A long name wraps: the buttons keep their line. */
  .image {
    min-width: 12rem;
    overflow-wrap: anywhere;
  }
</style>
