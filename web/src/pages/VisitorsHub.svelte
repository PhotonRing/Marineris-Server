<script>
  // The Hub of someone who is not signed in: the apps shown to everyone.
  let { hub } = $props();
</script>

<main class="main">
  <div class="spread hub-head">
    <h1 class="hub-title">{hub.title || 'Marineris'}</h1>
    <!-- A full page load, not use:link: Authelia sends /hub to the sign-in, then back to the full Hub. -->
    <a class="btn primary" href="/hub">Sign in</a>
  </div>
  {#if !hub.tiles.length}
    <div class="alert">No apps to show here. Sign in to see yours.</div>
  {:else}
    <div class="tiles">
      {#each hub.tiles as t (t.id)}
        <a class="tile" href={t.url} target="_blank" rel="noopener noreferrer">
          {#if t.icon}<img class="tile-icon" src={t.icon} alt="" loading="lazy" />{/if}
          <span class="tile-text">
            <span class="tile-title">{t.title}</span>
            {#if t.subtitle}<span class="tile-sub muted">{t.subtitle}</span>{/if}
          </span>
        </a>
      {/each}
    </div>
  {/if}
</main>
