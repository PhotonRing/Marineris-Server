<script>
  // How Authelia signs Users in: sessions, Login ban and password policy.
  // The Owner and Proxy & SSO Administrators edit them (the API checks);
  // other Administrators read them.
  import { onMount } from 'svelte';
  import { get, put, describe } from '../lib/api.js';
  import { toast, loadSession } from '../lib/state.svelte.js';
  import { split, join, text, rangeText } from '../lib/duration.js';
  import DurationField from './DurationField.svelte';

  let { canEdit = false, onsaved = () => {} } = $props();

  const path = '/api/config/authelia/settings';
  const day = 86400;

  let settings = $state(null);
  let limits = $state(null);
  let f = $state(null); // the form: durations as { value, unit }
  let error = $state('');
  let errorField = $state('');
  let busy = $state(false);

  function take(r) {
    settings = r.settings;
    limits = r.limits;
    f = {
      inactivity: split(settings.inactivity),
      expiration: split(settings.expiration),
      remember: settings.remember_me > 0,
      remember_me: split(settings.remember_me || 30 * day),
      ban_retries: settings.ban_retries,
      ban_window: split(settings.ban_window),
      ban_time: split(settings.ban_time),
      password_min_length: settings.password_min_length,
      password_min_score: settings.password_min_score,
    };
  }

  onMount(async () => {
    try {
      take(await get(path));
    } catch (err) {
      error = describe(err);
    }
  });

  async function save(e) {
    e.preventDefault();
    busy = true;
    error = errorField = '';
    try {
      take(
        await put(path, {
          inactivity: join(f.inactivity),
          expiration: join(f.expiration),
          remember_me: f.remember ? join(f.remember_me) : 0,
          ban_retries: Math.round(Number(f.ban_retries)),
          ban_window: join(f.ban_window),
          ban_time: join(f.ban_time),
          password_min_length: Math.round(Number(f.password_min_length)),
          password_min_score: f.password_min_score,
        }),
      );
      toast('Authelia settings saved and applied');
      await loadSession(); // carries the password policy
      onsaved();
    } catch (err) {
      error = describe(err);
      errorField = err.details?.field ?? '';
      // The field is known: say what is wrong next to it, without its API name.
      if (errorField) error = error.replace(`${errorField}: `, '');
    } finally {
      busy = false;
    }
  }

  const errorOf = (field) => (errorField === field ? error : '');
</script>

{#if !settings}
  {#if error}<div class="alert error">{error}</div>{/if}
{:else if !canEdit}
  <div class="card">
    <h2>Authelia settings</h2>
    <p class="small muted">Only the Owner and Proxy &amp; SSO Administrators can change them.</p>
    <table>
      <tbody>
        <tr><th scope="row">Session</th><td>ends after {text(settings.inactivity)} of inactivity, and after {text(settings.expiration)} in all</td></tr>
        <tr><th scope="row">Remember me</th><td>{settings.remember_me ? text(settings.remember_me) : 'off'}</td></tr>
        <tr><th scope="row">Login ban</th><td>{settings.ban_retries} failed sign-ins in {text(settings.ban_window)} block the Username for {text(settings.ban_time)}</td></tr>
        <tr><th scope="row">Passwords</th><td>at least {settings.password_min_length} characters{settings.password_min_score ? `, strength ${settings.password_min_score} of 4 or more` : ''}</td></tr>
      </tbody>
    </table>
  </div>
{:else}
  <!-- novalidate: the server says what is out of range, next to the field. -->
  <form class="card" onsubmit={save} novalidate aria-labelledby="as-title">
    <h2 id="as-title">Authelia settings</h2>
    <p class="small muted">Saving restarts Authelia for a few seconds; nobody is signed out by the restart.</p>

    <h3>Sessions</h3>
    <div class="grid">
      <DurationField id="as-inactivity" label="Longest inactivity" bind:value={f.inactivity} error={errorOf('inactivity')} help={rangeText(limits.inactivity)} />
      <DurationField id="as-expiration" label="Longest session" bind:value={f.expiration} error={errorOf('expiration')} help="{rangeText(limits.expiration)}, never shorter than the inactivity" />
      <div>
        <label class="check"><input type="checkbox" bind:checked={f.remember} /> Offer “remember me” on the sign-in page</label>
        {#if f.remember}
          <DurationField id="as-remember" label="Remember for" bind:value={f.remember_me} error={errorOf('remember_me')} help={rangeText(limits.remember_me)} />
        {/if}
      </div>
    </div>

    <h3>Login ban</h3>
    <p class="small muted">Blocks a Username after too many failed sign-ins. It cannot be turned off.</p>
    <div class="grid">
      <div class="field">
        <label for="as-retries">Failed sign-ins</label>
        <input id="as-retries" type="number" bind:value={f.ban_retries} aria-describedby="as-retries-help" aria-invalid={!!errorOf('ban_retries')} />
        <div class="help" id="as-retries-help">{rangeText(limits.ban_retries)}</div>
        {#if errorOf('ban_retries')}<div class="field-error" role="alert">{error}</div>{/if}
      </div>
      <DurationField id="as-window" label="Counted within" bind:value={f.ban_window} error={errorOf('ban_window')} help={rangeText(limits.ban_window)} />
      <DurationField id="as-ban" label="Ban lasts" bind:value={f.ban_time} error={errorOf('ban_time')} help="{rangeText(limits.ban_time)}, never shorter than the time failed sign-ins are counted within" />
    </div>

    <h3>Passwords</h3>
    <p class="small muted">For new passwords, wherever they are chosen: Invites, Reset links and the Account page. Current passwords keep working.</p>
    <div class="grid">
      <div class="field">
        <label for="as-length">Minimum length</label>
        <input id="as-length" type="number" bind:value={f.password_min_length} aria-describedby="as-length-help" aria-invalid={!!errorOf('password_min_length')} />
        <div class="help" id="as-length-help">{rangeText(limits.password_min_length)} characters</div>
        {#if errorOf('password_min_length')}<div class="field-error" role="alert">{error}</div>{/if}
      </div>
      <div class="field">
        <label for="as-score">Minimum strength</label>
        <select id="as-score" bind:value={f.password_min_score} aria-describedby="as-score-help">
          <option value={0}>Off</option>
          <option value={1}>1: not among the first guesses</option>
          <option value={2}>2: some effort to guess</option>
          <option value={3}>3: hard to guess</option>
          <option value={4}>4: very hard to guess</option>
        </select>
        <div class="help" id="as-score-help">Refuses long but predictable passwords (zxcvbn score)</div>
        {#if errorOf('password_min_score')}<div class="field-error" role="alert">{error}</div>{/if}
      </div>
    </div>

    {#if error && !errorField}<div class="alert error">{error}</div>{/if}
    <button class="primary" type="submit" disabled={busy}>{busy ? 'Applying…' : 'Save and apply'}</button>
  </form>
{/if}
