<script>
  // Where the Alerts are sent: a card of the Settings tab of the Alerts page.
  import { destinationOptions, emailState } from '../lib/alertsettings.js';
  import { link } from '../lib/router.js';
  import MultiSelect from './MultiSelect.svelte';

  // settings are those in force, form what is being chosen; wrong(field) is the
  // error of a field.
  let { settings, form = $bindable(), wrong } = $props();

  const levels = [
    { field: 'critical_to', label: 'Critical Alerts' },
    { field: 'warning_to', label: 'Warnings' },
  ];
  const email = $derived(emailState(settings.email));
</script>

<section class="card" aria-labelledby="al-destinations">
  <h2 id="al-destinations">Where Alerts are sent</h2>
  <p class="small muted">What opens, becomes critical or ends within a minute is one message, and what stays open is recalled once a day. Nothing is sent about a muted Alert.</p>
  <div class="grid">
    {#each levels as { field, label } (field)}
      <div class="field" role="group" aria-labelledby="al-{field}">
        <div class="name" id="al-{field}">{label}</div>
        <MultiSelect
          options={destinationOptions(settings.destinations)}
          bind:value={form[field]}
          {label}
          placeholder={form[field].length ? 'Add a destination…' : 'Web interface only'}
        />
        <div class="field-error" role="alert">{wrong(field)}</div>
      </div>
    {/each}
  </div>
  <p class="small muted">
    A message that does not get through is tried again for an hour. The other destinations are then told.
    Add more in <a href="/webhooks" use:link>Webhooks</a>: ntfy, Gotify, Discord or your own script.
  </p>
  <div class={email.works ? 'small muted' : 'alert warning'}>
    {email.text}
    {#if email.page}<a href={email.page.path} use:link>{email.page.name}</a>.{/if}
    {#if settings.email.last_success_at}
      Last e-mail sent: {new Date(settings.email.last_success_at).toLocaleString()}.
    {:else if email.works}
      None has been sent yet.
    {/if}
  </div>
</section>

<style>
  .name {
    margin-bottom: 0.3rem;
    font-weight: 600;
  }
</style>
