<script>
  // The Settings tab of the Alerts page: one form, one card per subject.
  import { get, put } from '../lib/api.js';
  import { formOf, serviceOptions, settingsBody, thresholdHelp, thresholds } from '../lib/alertsettings.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import AlertDestinations from './AlertDestinations.svelte';
  import Heartbeat from './Heartbeat.svelte';
  import MultiSelect from './MultiSelect.svelte';

  const path = '/api/alerts/settings';
  let settings = $state.raw(null); // those in force
  let form = $state(null);
  const error = formError();
  let busy = $state(false);

  function take(answer) {
    settings = answer;
    form = formOf(answer);
  }

  async function load() {
    error.clear();
    try {
      take(await get(path));
    } catch (err) {
      error.set(err);
    }
  }
  load();

  async function save(e) {
    e.preventDefault();
    busy = true;
    error.clear();
    try {
      take(await put(path, settingsBody($state.snapshot(form))));
      toast('Alert settings saved');
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet threshold(type, field)}
  {@const wrong = error.of(field)}
  <div class="field threshold">
    <label for="al-{field}">Threshold (%)</label>
    <input id="al-{field}" type="number" bind:value={form[field]} aria-invalid={!!wrong} aria-describedby="al-{field}-help al-{field}-error" />
    <div class="help" id="al-{field}-help">{thresholdHelp(type, form[field], settings.percent_limits)}</div>
    <div class="field-error" id="al-{field}-error" role="alert">{wrong}</div>
  </div>
{/snippet}

{#if form}
  <!-- novalidate: the server says what is wrong, next to the field. -->
  <form class="stack" onsubmit={save} novalidate aria-label="Alert settings">
    <section class="card" aria-labelledby="al-types">
      <h2 id="al-types">What opens an Alert</h2>
      <p class="small muted">Turning a type off closes its open Alerts.</p>
      <div class="types">
        {#each settings.types as t (t.id)}
          <div class="field">
            <label class="check"><input type="checkbox" bind:checked={form.on[t.id]} aria-describedby="al-{t.id}" /> {t.name}</label>
            <div class="help" id="al-{t.id}">{t.opens}</div>
            {#if thresholds[t.id] && form.on[t.id]}{@render threshold(t.id, thresholds[t.id])}{/if}
          </div>
        {/each}
      </div>
    </section>

    <section class="card" aria-labelledby="al-left-out">
      <h2 id="al-left-out">Services left out</h2>
      <p class="small muted">
        These services never open an Alert, whether they stop, restart in a loop or are unhealthy. Leaving one out closes its open
        Alert. The choice follows a stack that is renamed.
      </p>
      <MultiSelect options={serviceOptions(settings.services)} bind:value={form.left_out} label="Services left out" placeholder="Search a service…" />
      {#if !settings.services_known}
        <p class="small muted">Docker does not answer: only the services already left out are listed.</p>
      {/if}
      <div class="field-error" role="alert">{error.of('left_out')}</div>
    </section>

    <AlertDestinations {settings} bind:form wrong={error.of} />

    {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
    <button class="primary" type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  </form>
{:else if error.general}
  <div class="alert error" role="alert">The settings cannot be read: {error.general}</div>
  <button class="mt" type="button" onclick={load}>Try again</button>
{:else}
  <p class="muted">Loading…</p>
{/if}

<!-- Apart from the form: its address is saved and called by itself. -->
<div class="mt"><Heartbeat /></div>

<style>
  .types {
    display: grid;
    gap: 0.25rem 1.5rem;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 20rem), 1fr));
  }
  .threshold {
    margin: 0.6rem 0 0;
  }
  .threshold input {
    max-width: 7rem;
  }
</style>
