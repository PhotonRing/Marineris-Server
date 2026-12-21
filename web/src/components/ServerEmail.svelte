<script>
  // The Server e-mail: the one SMTP account the server sends e-mail from.
  // The Owner and Proxy & SSO Administrators edit and test it (the API
  // checks); other Administrators read it. The password is never sent back.
  import { onMount } from 'svelte';
  import { get, put, post, del, describe } from '../lib/api.js';
  import { toast } from '../lib/state.svelte.js';

  let { canEdit = false, onsaved = () => {} } = $props();

  const path = '/api/config/email';
  const ports = { tls: 465, starttls: 587 };
  const securityText = { tls: 'TLS', starttls: 'STARTTLS' };

  let loaded = $state(false);
  let saved = $state(null);
  let f = $state(null);
  let error = $state('');
  let errorField = $state('');
  let busy = $state(''); // 'save', 'test' or 'remove'
  let tested = $state(null); // the last test's answer

  // The saved password is only used with the server it was typed for.
  const typePassword = $derived(!saved || f?.host.trim().toLowerCase() !== saved.host || Number(f?.port) !== saved.port);

  function take(r) {
    saved = r.email;
    f = { host: '', port: 465, security: 'tls', username: '', sender: '', ...(saved ?? {}), password: '' };
    loaded = true;
  }

  onMount(async () => {
    try {
      take(await get(path));
    } catch (err) {
      error = describe(err);
    }
  });

  // Follow the usual port of each mode, unless another one was typed.
  function securityChanged() {
    if (Object.values(ports).includes(Number(f.port))) f.port = ports[f.security];
  }

  const body = () => ({ host: f.host, port: Math.round(Number(f.port)), security: f.security, username: f.username, password: f.password, sender: f.sender });

  async function run(what, fn) {
    busy = what;
    error = errorField = '';
    tested = null;
    try {
      await fn();
    } catch (err) {
      error = describe(err);
      errorField = err.details?.field ?? '';
      if (errorField) error = error.replace(`${errorField}: `, '');
    } finally {
      busy = '';
    }
  }

  function save(e) {
    e.preventDefault();
    run('save', async () => {
      take(await put(path, body()));
      toast('Server e-mail saved and applied');
      onsaved();
    });
  }

  const test = () => run('test', async () => (tested = await post(`${path}/test`, body())));

  function remove() {
    if (!confirm('Remove the Server e-mail? The server will no longer send any e-mail.')) return;
    run('remove', async () => {
      take(await del(path));
      toast('Server e-mail removed');
      onsaved();
    });
  }

  const errorOf = (field) => (errorField === field ? error : '');
</script>

{#snippet field(name, label, type, help, autocomplete)}
  <div class="field">
    <label for="se-{name}">{label}</label>
    <input id="se-{name}" {type} bind:value={f[name]} {autocomplete} spellcheck="false" aria-describedby="se-{name}-help" aria-invalid={!!errorOf(name)} />
    <div class="help" id="se-{name}-help">{help}</div>
    {#if errorOf(name)}<div class="field-error" role="alert">{error}</div>{/if}
  </div>
{/snippet}

{#if !loaded}
  {#if error}<div class="alert error">{error}</div>{/if}
{:else if !canEdit}
  <div class="card">
    <h2>Server e-mail</h2>
    <p class="small muted">Only the Owner and Proxy &amp; SSO Administrators can change it.</p>
    {#if saved}
      <table>
        <tbody>
          <tr><th scope="row">SMTP server</th><td class="mono small">{saved.host}:{saved.port} ({securityText[saved.security]})</td></tr>
          <tr><th scope="row">Username</th><td class="mono small">{saved.username}</td></tr>
          <tr><th scope="row">Sender</th><td class="mono small">{saved.sender}</td></tr>
        </tbody>
      </table>
    {:else}
      <p>None: the server sends no e-mail.</p>
    {/if}
  </div>
{:else}
  <!-- novalidate: the server says what is wrong, next to the field. -->
  <form class="card" onsubmit={save} novalidate aria-labelledby="se-title">
    <h2 id="se-title">Server e-mail</h2>
    <p class="small muted">
      Optional: the SMTP account Authelia sends its messages from. {saved ? '' : 'None is set: the server sends no e-mail.'}
      The connection is always encrypted. Saving restarts Authelia for a few seconds; nobody is signed out by the restart.
    </p>
    <div class="grid">
      {@render field('host', 'SMTP server', 'text', 'e.g. smtp.example.com', 'off')}
      <div class="field">
        <label for="se-security">Encryption</label>
        <select id="se-security" bind:value={f.security} onchange={securityChanged} aria-describedby="se-security-help">
          <option value="tls">TLS</option>
          <option value="starttls">STARTTLS (required)</option>
        </select>
        <div class="help" id="se-security-help">Usually TLS on port 465, or STARTTLS on port 587</div>
        {#if errorOf('security')}<div class="field-error" role="alert">{error}</div>{/if}
      </div>
      {@render field('port', 'Port', 'number', '1 to 65535', 'off')}
      {@render field('username', 'SMTP username', 'text', 'Often the full e-mail address', 'off')}
      {@render field('password', 'SMTP password', 'password', typePassword ? (saved ? 'Enter it again: the server or the port changed' : 'Stored encrypted, never shown again') : 'Leave empty to keep the current one. Changing the server or the port asks for it again.', 'new-password')}
      {@render field('sender', 'Sender', 'text', 'name@example.com or Name <name@example.com>', 'off')}
    </div>
    {#if error && !errorField}<div class="alert error">{error}</div>{/if}
    {#if tested}
      <div class="alert {tested.ok ? 'ok' : 'error'}" role="status">
        {tested.ok ? `Test e-mail sent to ${tested.to}.` : `The test e-mail to ${tested.to} failed: ${tested.error}`}
      </div>
    {/if}
    <div class="row mt">
      <button class="primary" type="submit" disabled={!!busy}>{busy === 'save' ? 'Applying…' : 'Save and apply'}</button>
      <button type="button" onclick={test} disabled={!!busy}>{busy === 'test' ? 'Sending…' : 'Send a test e-mail'}</button>
      {#if saved}<button class="danger" type="button" onclick={remove} disabled={!!busy}>{busy === 'remove' ? 'Removing…' : 'Remove'}</button>{/if}
    </div>
  </form>
{/if}
