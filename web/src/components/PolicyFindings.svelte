<script>
  // What the API says of a stack, { findings, policy }, or { error }.
  let { check } = $props();

  // Access to Docker is refused until the server allows it, by a line in .env.
  const who = (v) => {
    if (v.accepted) return 'accepted by the Owner';
    if (v.level === 'unsafe') return 'the Owner can accept it';
    return v.docker_access ? 'the Owner can accept it once the server allows it' : 'nobody can accept it';
  };
</script>

{#if check?.error}
  <div class="alert error mt">{check.error}</div>
{:else if check && check.findings.length === 0}
  <div class="alert ok mt">No policy findings.</div>
{:else if check}
  <div class="alert mt {check.policy === 'refused' ? 'error' : 'warning'}">
    <ul class="findings" aria-label="Policy findings">
      {#each check.findings as v, i (i)}
        <li>
          {#if v.level === 'unsafe'}
            <span class="badge {v.accepted ? 'ok' : 'warn'}" title={v.accepted ? 'The Owner accepted this setting' : 'The Owner can accept this setting'}>{v.accepted ? 'accepted' : 'unsafe'}</span>
          {:else}
            <span class="badge error" title={v.docker_access ? 'The server has to allow this setting first' : 'Nobody can accept this setting'}>refused</span>
          {/if}
          <div>
            {#if v.service}<strong>{v.service}</strong>{/if}
            {#if v.setting}<code>{v.setting}{v.value ? `: ${v.value}` : ''}</code>{/if}
            <div>{v.message} <span class="muted">({who(v)})</span></div>
          </div>
        </li>
      {/each}
    </ul>
  </div>
{/if}

<style>
  .findings {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.6rem;
  }
  li {
    display: grid;
    grid-template-columns: 4.8rem 1fr;
    gap: 0.6rem;
    align-items: start;
  }
  .badge {
    justify-self: start;
  }
  li > div {
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
