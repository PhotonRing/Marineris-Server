<script>
  // What a part of a page (lib/part.svelte.js) shows: its data once they are
  // there, else that it loads, or its own error. what: "The certificates".
  let { part, what, children } = $props();
</script>

{#if part.data}
  {@render children(part.data)}
{:else if part.error}
  <div class="alert error failed" role="alert">
    <span>{what} cannot be read: {part.error}</span>
    <button class="small" type="button" aria-label="Try again: {what}" disabled={part.loading} onclick={part.load}>Try again</button>
  </div>
{:else}
  <p class="muted loading">Loading…</p>
{/if}

<style>
  .failed {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem 1rem;
  }
  .failed span {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .loading {
    margin: 0;
  }
</style>
