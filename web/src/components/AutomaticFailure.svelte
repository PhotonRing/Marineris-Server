<script>
  // An Automatic update of a stack that failed: told on the Status dashboard and
  // on the page of the stack until an Administrator closes it, or an update succeeds. Its
  // text is in a region that is always there, as in UpdateProgress.
  import { post, describe } from '../lib/api.js';
  import { link } from '../lib/router.js';
  import { toast } from '../lib/state.svelte.js';
  import { fromNow } from '../lib/fromnow.js';
  import { describeFailure } from '../lib/stackupdate.js';

  // update is null without a failure. linked: with a link to the stack. onlogs shows the logs of a service that
  // logsOf says has some. bare: without a frame, in a list. alert is the ID of its
  // Alert, when that is what is shown; children are other buttons.
  let { stack, update, alert = '', onclosed, children, linked = false, bare = false, logsOf = () => false, onlogs } = $props();
  let said = $derived(update && describeFailure(update));
  let busy = $state(false);

  async function close() {
    busy = true;
    try {
      await post(alert ? `/api/alerts/${encodeURIComponent(alert)}/close` : `/api/stacks/${encodeURIComponent(stack)}/automatic-failure/close`, { started_at: update.started_at });
      toast('Closed for every Administrator');
      await onclosed();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
    }
  }
</script>

<div class={['failure', said && !bare && ['alert', said.tone]]} role={said ? 'group' : undefined} aria-label={said ? `Automatic update of ${stack}` : undefined}>
  <div role="status">
    {#if said}
      <strong>{#if linked}<a href="/stacks/{encodeURIComponent(stack)}" use:link>{stack}</a>{' · '}{/if}{said.title}</strong>
      {#each said.lines as line (line)}<p>{line}</p>{/each}
    {/if}
  </div>
  {#if said}
    <div class="row">
      {#each said.logs.filter(logsOf) as name (name)}<button class="small" onclick={() => onlogs(name)}>Logs of {name}</button>{/each}
      <button class="small" onclick={close} disabled={busy} title="Close this notice for every Administrator">Close</button>
      {@render children?.()}
      <span class="muted small">Ended {fromNow(update.ended_at)}</span>
    </div>
  {/if}
</div>

<style>
  .failure {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .failure:not(.alert) {
    margin: 0;
  }
  p {
    margin: 0.3rem 0 0;
  }
  .row {
    margin-top: 0.5rem;
  }
</style>
