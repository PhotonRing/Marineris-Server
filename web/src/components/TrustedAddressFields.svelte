<script>
  // The note and the last day of a Trusted address, in the forms that add and
  // change one. failure: the form's formError().
  import { dayIn } from '../lib/trustedend.js';

  let { note = $bindable(''), day = $bindable(''), failure } = $props();
</script>

<div class="field">
  <label for="trusted-note">Note (optional)</label>
  <input id="trusted-note" bind:value={note} maxlength="200" autocomplete="off" aria-invalid={!!failure.of('note')} aria-describedby="trusted-note-error" />
  <div id="trusted-note-error" class="field-error" role="alert">{failure.of('note')}</div>
</div>
<div class="field">
  <label for="trusted-day">Trusted until the end of (optional)</label>
  <input id="trusted-day" type="date" bind:value={day} min={dayIn(0)} aria-invalid={!!failure.of('ends_at')} aria-describedby="trusted-day-help" />
  <div id="trusted-day-help" class="help">Empty: trusted until you remove it.</div>
  <div class="field-error" role="alert">{failure.of('ends_at')}</div>
</div>
