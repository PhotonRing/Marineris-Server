<script>
  // The card of the daily check for Updates (lib/updateschedule.js). saved holds
  // the settings in force.
  import { zones } from '../lib/updateschedule.js';

  let { schedule = $bindable(), saved, refused } = $props();
  let timeError = $derived(refused.of('update_check_time'));
  let zoneError = $derived(refused.of('update_check_zone'));
  let list = $derived(zones(schedule.zone));
</script>

<div class="card">
  <h2>Updates</h2>
  <div class="field">
    <label class="check"><input type="checkbox" bind:checked={schedule.enabled} aria-describedby="uc-help" /> Check for updates every day</label>
    <div class="help" id="uc-help">
      {#if schedule.enabled}
        Marineris asks the registries whether they have a newer image for the services of your stacks.
      {:else}
        Automatic updates are stopped too, and new versions of Marineris are no longer announced.
      {/if}
    </div>
    <div class="help"><a href="https://github.com/PhotonRing/Marineris-Server/blob/main/docs/updates.md" target="_blank" rel="noopener noreferrer">How updates work</a></div>
  </div>
  {#if schedule.enabled}
    <div class="grid">
      <div class="field">
        <label for="uct">Time</label>
        <input id="uct" type="time" bind:value={schedule.time} required aria-invalid={!!timeError} />
        {#if timeError}<div class="field-error" role="alert">{timeError}</div>{/if}
      </div>
      <div class="field">
        <label for="ucz">Time zone</label>
        <select id="ucz" bind:value={schedule.zone} aria-invalid={!!zoneError}>
          {#each list as zone (zone)}<option value={zone}>{zone}</option>{/each}
        </select>
        {#if zoneError}<div class="field-error" role="alert">{zoneError}</div>{/if}
      </div>
    </div>
    {#if !saved.update_check_zone}
      <div class="alert">Nobody has chosen a time zone yet: the check runs at {saved.update_check_time} UTC. Saving these settings makes it {schedule.time} in {schedule.zone}.</div>
    {/if}
  {/if}
</div>
