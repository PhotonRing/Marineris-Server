<script>
  // Where the update of a stack is, then how it ended (lib/stackupdate.js). The
  // text is in a region that is always there, so that screen readers tell each
  // change of it; what changes for other reasons, like the time, is outside.
  import { describeUpdate, isUpdating, stepNames } from '../lib/stackupdate.js';
  import { fromNow } from '../lib/fromnow.js';

  // lost: Marineris does not answer for the moment. onlogs shows those of a service.
  let { summary, lost = false, onlogs } = $props();
  let said = $derived(describeUpdate(summary.update));
  let running = $derived(isUpdating(summary));
  let withLogs = $derived((said?.logs || []).filter((name) => summary.services.some((s) => s.name === name && s.containers.length)));
  let box;

  // Where the keyboard goes once the update has started: its button is off.
  export const focus = () => box.focus();
</script>

<div bind:this={box} class={['update-progress', said && 'alert', said?.tone]} tabindex="-1" role={said ? 'group' : undefined} aria-label={said ? 'Last update' : undefined}>
  {#if running}
    <ol class="row small" aria-label="Steps">
      {#each said.steps as step, n (step)}
        <li class={{ badge: true, info: step === summary.update.step, later: n > said.steps.indexOf(summary.update.step) }} aria-current={step === summary.update.step ? 'step' : undefined}>{stepNames[step]}</li>
      {/each}
    </ol>
  {/if}
  <div role="status">
    {#if said}
      <strong>{said.title}</strong>
      {#each said.lines as line (line)}<p>{line}</p>{/each}
      {#if running && lost}<p>Marineris does not answer for the moment. The update is not lost: this page keeps asking.</p>{/if}
    {/if}
  </div>
  {#if said}
    {#if running}<p class="muted small">You can leave this page: it goes on by itself. Until it is over, nothing else can change the stack; its logs and icons still work.</p>{/if}
    <div class="row foot">
      {#each withLogs as name (name)}<button class="small" onclick={() => onlogs(name)}>Logs of {name}</button>{/each}
      <span class="muted small">{running ? `Started ${fromNow(summary.update.started_at)}` : `Ended ${fromNow(summary.update.ended_at)}, started`} by {summary.update.actor}</span>
    </div>
  {/if}
</div>

<style>
  .update-progress {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .update-progress:not(.alert) {
    margin: 0;
  }
  ol {
    list-style: none;
    margin: 0 0 0.5rem;
    padding: 0;
  }
  .later {
    color: var(--muted);
    border-style: dashed;
  }
  p {
    margin: 0.3rem 0 0;
  }
  .foot {
    margin-top: 0.5rem;
  }
</style>
