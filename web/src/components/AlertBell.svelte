<script>
  // The bell of every page, for Administrators: how many Alerts are open, and
  // whether one is critical. It leads to them. Its figures come with the session,
  // read again when a page opens and after a change. Never by a timer: that would
  // keep the session of a forgotten tab alive.
  import Bell from '@lucide/svelte/icons/bell';
  import BellRing from '@lucide/svelte/icons/bell-ring';
  import { link, path } from '../lib/router.js';
  import { app } from '../lib/state.svelte.js';

  const open = $derived(app.session?.rights?.administrator ? app.session.open_alerts : null);
  const said = $derived.by(() => {
    if (!open?.count) return 'No open Alerts';
    return `${open.count} open ${open.count === 1 ? 'Alert' : 'Alerts'}${open.critical ? `, ${open.critical} critical` : ''}`;
  });
  // Not by the colour alone.
  const Icon = $derived(open?.critical ? BellRing : Bell);
</script>

{#if open}
  <a href="/alerts" use:link class="btn ghost small" class:critical={open.critical > 0} aria-label={said} title={said} aria-current={$path === '/alerts' ? 'page' : undefined}><Icon size={16} aria-hidden="true" />{#if open.count}<span>{open.count}</span>{/if}</a>
{/if}

<style>
  a {
    background: transparent;
    font-variant-numeric: tabular-nums;
  }
  .critical {
    color: var(--error);
    border-color: color-mix(in srgb, var(--error) 60%, transparent);
    background: color-mix(in srgb, var(--error) 12%, transparent);
    font-weight: 600;
  }
</style>
