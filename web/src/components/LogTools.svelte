<script>
  // The reading tools of a live log: its filter, the times and the wrap. match says how
  // many lines the filter leaves. onchange gets what changed: { typed }, { time } or
  // { wrap }.
  let { typed, time, wrap, match, onchange } = $props();
  const id = $props.id();

  // Escape empties the filter first; a window closes with the next one.
  function pressed(event) {
    if (event.key !== 'Escape' || !typed) return;
    event.preventDefault();
    onchange({ typed: '' });
  }
</script>

<div class="row log-tools">
  <!-- The count is not announced: it moves with each new line. -->
  <input type="search" placeholder="Filter" aria-label="Filter the lines" aria-describedby="{id}-match" autocomplete="off" autocapitalize="none" spellcheck="false"
    value={typed} oninput={(e) => onchange({ typed: e.currentTarget.value })} onkeydown={pressed} />
  <span class="muted small match" id="{id}-match">{match}</span>
  <label class="check"><input type="checkbox" checked={time} onchange={(e) => onchange({ time: e.currentTarget.checked })} /> Time</label>
  <label class="check"><input type="checkbox" checked={wrap} onchange={(e) => onchange({ wrap: e.currentTarget.checked })} /> Wrap</label>
</div>

<style>
  .log-tools {
    margin-bottom: 0.5rem;
  }
  input[type='search'] {
    flex: 1 1 8rem;
    min-width: 0;
    max-width: 20rem;
  }
  .match {
    margin-right: auto;
  }
  .check {
    margin: 0;
  }
  @media (max-width: 600px) {
    /* On a row of its own: the log does not move when the count comes. */
    input[type='search'] {
      flex-basis: 100%;
      max-width: none;
    }
  }
</style>
