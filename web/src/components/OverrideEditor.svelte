<script>
  // The Override of a component: a patch, in the file's own format, kept over
  // the configuration Marineris generates. The Owner and Proxy & SSO
  // Administrators edit it (the API checks); other Administrators see that it
  // exists, never what it says.
  import { onMount } from 'svelte';
  import { get, put, post, del } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { suspendedReason, toast } from '../lib/state.svelte.js';

  // state: what the summary says of it. help: a snippet on what may be written.
  // accepted: what a good Preview has established.
  let { component, name, state: current, canEdit = false, placeholder = '', accepted = 'Valid.', help, onsaved = () => {} } = $props();

  const path = $derived(`/api/config/overrides/${component}`);
  const title = $derived(`${name} Override`);

  let saved = $state('');
  let text = $state('');
  let loaded = $state(false);
  const error = formError();
  let preview = $state(null);
  let busy = $state('');

  onMount(async () => {
    if (!canEdit) return;
    try {
      saved = text = (await get(path)).text;
      loaded = true;
    } catch (err) {
      error.set(err);
    }
  });

  // Runs an action of the form; its error shows in the form.
  async function run(what, action) {
    busy = what;
    error.clear();
    try {
      await action();
    } catch (err) {
      error.set(err);
    } finally {
      busy = '';
    }
  }

  const check = () =>
    run('preview', async () => {
      preview = null;
      preview = await post(`/api/config/components/${component}/preview`, { override: text });
    });

  function save(e) {
    e.preventDefault();
    run('save', async () => {
      saved = text = (await put(path, { text })).text;
      preview = null;
      toast(`${title} saved and applied`);
      onsaved();
    });
  }

  function remove() {
    if (!confirm(`Delete the ${title}? ${name} goes back to the configuration Marineris generates.`)) return;
    run('delete', async () => {
      await del(path);
      saved = text = '';
      preview = null;
      toast(`${title} deleted`);
      onsaved();
    });
  }

  const kind = (line) => (/^(---|\+\+\+|@@)/.test(line) ? 'head' : line[0] === '+' ? 'add' : line[0] === '-' ? 'del' : '');
  const when = (at) => new Date(at).toLocaleString();
</script>

{#if !canEdit}
  <div class="card">
    <h2>{title}</h2>
    {#if current?.set}
      <p><span class="badge warn">An Override is set</span>{#if current.suspended}{' '}<span class="badge warn">suspended</span>{/if} last changed by {current.updated_by}, {when(current.updated_at)}</p>
      <p class="small muted">{current.suspended ? `${name} runs without it until it is fixed.` : 'It changes the configuration shown on this page.'} Only the Owner and Proxy &amp; SSO Administrators can read and change it.</p>
    {:else}
      <p>None: {name} runs the configuration Marineris generates.</p>
    {/if}
  </div>
{:else}
  <form class="card" onsubmit={save} novalidate aria-labelledby="ov-{component}-title">
    <h2 id="ov-{component}-title">{title}</h2>
    {#if current?.suspended}
      <div class="alert warning suspended">
        <p><span class="badge warn">Suspended</span> {name} runs the configuration Marineris generates, without this Override.</p>
        {#if suspendedReason(component)}<p>Reason: {suspendedReason(component)}</p>{/if}
        <p>Correct the text, or keep it if it fits again, and click Apply. Or delete it.</p>
      </div>
    {/if}
    {@render help?.()}
    {#if current?.set}<p class="small muted">Last changed by {current.updated_by}, {when(current.updated_at)}</p>{/if}
    {#if loaded}
      <div class="field">
        <label for="ov-{component}">Text</label>
        <textarea id="ov-{component}" class="code short" bind:value={text} oninput={() => (preview = null)} {placeholder} spellcheck="false" autocapitalize="off" autocomplete="off"></textarea>
      </div>
      {#if preview}
        <div role="status">
          {#if preview.valid}
            <div class="alert ok">{accepted} {preview.diff ? 'Nothing is applied yet; it would change:' : 'It changes nothing.'}</div>
          {:else}
            <div class="alert error">Refused: {preview.errors.join('; ')}</div>
          {/if}
          {#if preview.note}<div class="alert warning mt">{preview.note}.</div>{/if}
        </div>
        {#if preview.diff}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex (scrolls with the keyboard) -->
          <pre class="diff" role="region" aria-label="Generated configuration compared with the merged one" tabindex="0">{#each preview.diff.trimEnd().split('\n') as line, i (i)}<span class={kind(line)}>{line}{'\n'}</span>{/each}</pre>
        {/if}
      {/if}
    {/if}
    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    {#if loaded}
      <div class="row mt">
        <button type="button" onclick={check} disabled={!!busy || !text.trim()}>{busy === 'preview' ? 'Checking…' : 'Preview'}</button>
        <button class="primary" type="submit" disabled={!!busy || !text.trim()}>{busy === 'save' ? 'Applying…' : 'Apply'}</button>
        {#if saved}<button class="danger" type="button" onclick={remove} disabled={!!busy}>{busy === 'delete' ? 'Deleting…' : 'Delete'}</button>{/if}
      </div>
    {/if}
  </form>
{/if}
