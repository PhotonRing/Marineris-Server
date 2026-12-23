<script>
  // The search and the tiles of the Hub, for Users and for people who are not
  // signed in. children is shown when there is no tile at all; noMatch, when
  // the search finds none.
  import Lock from '@lucide/svelte/icons/lock';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';

  let { tiles, noMatch = '', children } = $props();
  let search = $state('');

  let found = $derived.by(() => {
    const q = search.trim().toLowerCase();
    return tiles.filter((t) => !q || t.title.toLowerCase().includes(q) || t.subtitle.toLowerCase().includes(q) || t.url.includes(q));
  });

  function initials(title) {
    return title
      .split(/\s+/)
      .map((w) => w[0])
      .join('')
      .slice(0, 2)
      .toUpperCase();
  }
</script>

<input class="hub-search" type="search" placeholder="Search apps…" bind:value={search} aria-label="Search apps" />

{#if !tiles.length}
  {@render children?.()}
{:else}
  <div class="tiles">
    {#each found as t (t.id)}
      <a class="tile" href={t.url} target="_blank" rel="noopener noreferrer">
        {#if t.icon}
          <img class="tile-icon" src={t.icon} alt="" loading="lazy" />
        {:else}
          <span class="tile-icon tile-initials" aria-hidden="true">{initials(t.title)}</span>
        {/if}
        <span class="tile-text">
          <span class="tile-title">{t.title}{#if t.auth === 'restricted'}<span class="tile-lock" title="Restricted"><ShieldCheck size={14} aria-label="Restricted" /></span>{:else if t.auth === 'authelia'}<span class="tile-lock" title="Protected by Authelia"><Lock size={14} aria-label="Protected by Authelia" /></span>{/if}</span>
          {#if t.subtitle}<span class="tile-sub muted">{t.subtitle}</span>{/if}
        </span>
      </a>
    {/each}
  </div>
  {#if noMatch}<p class="muted" role="status">{found.length ? '' : noMatch}</p>{/if}
{/if}
