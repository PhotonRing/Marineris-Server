<script>
  // A searchable multi-select: picks several existing items (Users, Groups).
  // Typing filters the options, chosen items show as removable chips.
  // Keyboard: the arrows move through the options, Enter chooses or drops the
  // active one, Backspace in the empty field removes the last chip, Escape
  // closes the list. WAI-ARIA combobox with a multi-selectable listbox.
  //
  // options: [{ value, label, hint?, kind?, locked?, href? }]. A locked item
  // cannot be removed here; href turns its chip into a link.
  // kinds: [{ id, label, heading, icon }] groups the options and tells the kinds apart
  // (icon and a label for screen readers) on options and chips.
  // onchange(next, { added, removed }) follows every change of value.
  import Check from '@lucide/svelte/icons/check';
  import X from '@lucide/svelte/icons/x';
  import { link } from '../lib/router.js';
  import { filterOptions, toggle, removeLast, moveActive } from '../lib/multiselect.js';

  let {
    options = [],
    value = $bindable([]),
    label,
    placeholder = 'Search…',
    disabled = false,
    kinds = [],
    removeLabel = (o) => `Remove ${o.label}`,
    onchange = () => {},
  } = $props();

  const uid = `ms-${Math.random().toString(36).slice(2)}`;
  let query = $state('');
  let open = $state(false);
  let active = $state(-1);
  let root;

  let byValue = $derived(new Map(options.map((o) => [o.value, o])));
  let chosen = $derived(value.map((v) => byValue.get(v)).filter(Boolean));
  let locked = $derived(new Set(options.filter((o) => o.locked).map((o) => o.value)));
  let kindOf = $derived(new Map(kinds.map((k) => [k.id, k])));
  // The options shown, in the order of their kinds when there are kinds.
  let shown = $derived.by(() => {
    const found = filterOptions(options, query);
    if (!kinds.length) return found;
    return kinds.flatMap((k) => found.filter((o) => o.kind === k.id));
  });
  let sections = $derived(
    kinds.length
      ? kinds.map((k) => ({ kind: k, items: shown.filter((o) => o.kind === k.id) })).filter((s) => s.items.length)
      : [{ kind: null, items: shown }],
  );

  function optionID(o) {
    return `${uid}-o-${shown.indexOf(o)}`;
  }

  function set(next) {
    const added = next.filter((v) => !value.includes(v));
    const removed = value.filter((v) => !next.includes(v));
    value = next;
    onchange(next, { added, removed });
  }

  function pick(o) {
    if (!o || o.locked) return;
    set(toggle(value, o.value));
    query = '';
    active = shown.indexOf(o);
  }

  function move(delta) {
    open = true;
    active = moveActive(active, delta, shown.length);
  }

  function keydown(e) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      move(e.key === 'ArrowDown' ? 1 : -1);
    } else if (e.key === 'Enter') {
      // Never submits the form around it.
      e.preventDefault();
      if (open && active >= 0) pick(shown[active]);
    } else if (e.key === 'Backspace' && query === '' && value.length) {
      set(removeLast(value, locked));
    } else if (e.key === 'Escape' && open) {
      // Closes the list only, not the dialog around it.
      e.preventDefault();
      e.stopPropagation();
      open = false;
      active = -1;
    }
  }

  function typed() {
    open = true;
    active = shown.length ? 0 : -1;
  }

  // Leaving closes the list. In a dialog that moves what is below it: a click
  // on a button there ends first, or it would miss the button.
  let pressed = false;

  function focusout(e) {
    if (!pressed && !root.contains(e.relatedTarget)) close();
  }

  function released() {
    pressed = false;
    setTimeout(() => {
      if (root && !root.contains(document.activeElement)) close();
    });
  }

  function close() {
    open = false;
    active = -1;
  }

  $effect(() => {
    if (open && active >= 0) document.getElementById(`${uid}-o-${active}`)?.scrollIntoView({ block: 'nearest' });
  });
</script>

{#snippet kindTag(o)}
  {@const k = kindOf.get(o.kind)}
  {#if k}
    {@const Icon = k.icon}
    {#if Icon}<Icon size={14} aria-hidden="true" />{/if}<span class="visually-hidden">{k.label}</span>
  {/if}
{/snippet}

<svelte:window onpointerdowncapture={() => (pressed = true)} onpointerup={released} onpointercancel={released} />

<div class="ms" bind:this={root} onfocusout={focusout}>
  {#if chosen.length}
    <ul class="ms-chips" aria-label="Chosen: {label}">
      {#each chosen as o (o.value)}
        <li class="badge ms-chip">
          {@render kindTag(o)}
          {#if o.href}<a href={o.href} use:link>{o.label}</a>{:else}{o.label}{/if}
          {#if !o.locked && !disabled}
            <button type="button" class="ghost small" aria-label={removeLabel(o)} title={removeLabel(o)} onclick={() => set(value.filter((v) => v !== o.value))}
              ><X size={12} aria-hidden="true" /></button
            >
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  <input
    type="text"
    role="combobox"
    aria-label={label}
    aria-expanded={open}
    aria-controls="{uid}-list"
    aria-autocomplete="list"
    aria-activedescendant={open && active >= 0 ? `${uid}-o-${active}` : undefined}
    autocomplete="off"
    {placeholder}
    {disabled}
    bind:value={query}
    oninput={typed}
    onkeydown={keydown}
    onclick={() => (open = true)}
  />
  {#if open && !disabled}
    <ul id="{uid}-list" class="ms-list" role="listbox" aria-multiselectable="true" aria-label={label}>
      {#each sections as s (s.kind?.id ?? '')}
        {#if s.kind}<li class="ms-head small muted" role="presentation">{s.kind.heading ?? s.kind.label}</li>{/if}
        {#each s.items as o (o.value)}
          {@const on = value.includes(o.value)}
          <!-- The keyboard reaches the options through the combobox (aria-activedescendant). -->
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <li
            id={optionID(o)}
            role="option"
            aria-selected={on}
            aria-disabled={o.locked || undefined}
            class="ms-option"
            class:active={shown.indexOf(o) === active}
            class:locked={o.locked}
            onmousedown={(e) => e.preventDefault()}
            onclick={() => pick(o)}
          >
            <span class="ms-tick">{#if on}<Check size={14} aria-hidden="true" />{/if}</span>
            {@render kindTag(o)}
            {o.label}{#if o.hint && o.hint !== o.label}<span class="small muted">&nbsp;({o.hint})</span>{/if}
          </li>
        {/each}
      {:else}
        <li class="ms-head small muted" role="presentation">No match</li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .ms {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
  }
  .ms-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .ms-chip {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
  }
  .ms-chip button {
    padding: 0 0.15rem;
    line-height: 1;
  }
  .ms-list {
    position: absolute;
    top: 100%;
    left: 0;
    right: 0;
    z-index: 20;
    max-height: 15rem;
    overflow-y: auto;
    margin: 0.2rem 0 0;
    padding: 0.25rem;
    list-style: none;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
  }
  /* A dialog cuts what goes past its edge, and its buttons are often next. */
  :global(dialog) .ms-list {
    position: static;
    box-shadow: none;
  }
  .ms-head {
    padding: 0.3rem 0.5rem 0.15rem;
  }
  .ms-option {
    display: flex;
    align-items: center;
    gap: 0.35rem;
    padding: 0.35rem 0.5rem;
    border-radius: 6px;
    cursor: pointer;
  }
  .ms-option.active,
  .ms-option:hover {
    background: var(--surface-2);
  }
  .ms-option.locked {
    cursor: default;
    opacity: 0.6;
  }
  .ms-tick {
    display: inline-flex;
    width: 14px;
    color: var(--accent);
  }
</style>
