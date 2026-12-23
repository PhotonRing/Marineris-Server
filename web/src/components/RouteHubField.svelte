<script>
  // The second question of the route form: who sees the app on the Hub (Hub
  // visibility), and the tile they see.
  import { link } from '../lib/router.js';
  import { visibleTextError } from '../lib/titles.js';
  import TitleField from './TitleField.svelte';

  // form: { auth, name, hub_shown, hub_everyone, hub_title, hub_subtitle };
  // hubOpen: the Hub is open to people who are not signed in; error:
  // formError(). children: the icon.
  let { form, hubOpen, error, children } = $props();
  const uid = $props.id();
</script>

<section class="question" aria-labelledby="{uid}-title">
  <h3 id="{uid}-title">Who sees it on the Hub?</h3>
  <label class="check"><input type="checkbox" bind:checked={form.hub_shown} /> Show this app on the Hub</label>
  {#if form.hub_shown && form.auth === 'none'}
    <div class="under">
      <label class="check"><input type="checkbox" bind:checked={form.hub_everyone} aria-describedby="{uid}-help" /> Also show it to people who are not signed in</label>
      <p id="{uid}-help" class="small muted">Unchecked, they do not see it on the Hub, but can still open it if they know its address.</p>
      {#if form.hub_everyone && !hubOpen}
        <div class="alert warning">The Hub is not open to people who are not signed in: turn it on in the <a href="/settings" use:link>Settings</a>.</div>
      {/if}
    </div>
  {/if}
  {#if error.of('visibility')}<div class="field-error" role="alert">{error.of('visibility')}</div>{/if}
  {#if form.hub_shown}
    <div class="grid mt">
      <TitleField id="hbt" label="Title" bind:value={form.hub_title} check={visibleTextError} placeholder={form.name || 'App name'} maxlength="64" />
      <TitleField id="hbs" label="Subtitle" bind:value={form.hub_subtitle} check={visibleTextError} placeholder="Films & séries" maxlength="120" />
    </div>
  {/if}
  {#if error.of('hub')}<div class="field-error" role="alert">{error.of('hub')}</div>{/if}
  {#if form.hub_shown}{@render children()}{/if}
</section>

<style>
  /* Under the first box, whose answer it completes. */
  .under {
    margin: 0.5rem 0 0 1.5rem;
  }
  .under p {
    margin: 0 0 0.5rem 1.5rem;
  }
</style>
