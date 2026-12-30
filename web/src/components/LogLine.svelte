<script module>
  // One for all the lines: making one takes longer than showing a line.
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'full', timeStyle: 'long' });
</script>

<script>
  // A line of a live log. who: whose name is in front of it (speakerOf, livelog.js).
  // What a container writes is hostile: only ever shown as text, never {@html}. Its
  // colours are classes, since the Content-Security-Policy forbids inline styles.
  import { clock, speakerOf } from '../lib/livelog.js';
  import { CUT, partsOf } from '../lib/logtools.js';

  let { row, who = '' } = $props();
</script>

<div class="line" data-row>{#if row.output === 'stderr'}<span class="sign" aria-hidden="true">!</span><span class="visually-hidden">error output:{' '}</span>{/if}<span class="at"><time datetime={row.at} title={date.format(new Date(row.at))}>{clock(row.at)}</time>{' '}</span>{#if who}<span class="speaker">{speakerOf(row, who)}</span>{' '}{/if}{#each partsOf(row) as { text, look }, i (i)}{#if look}<span class={look}>{text}</span>{:else}{text}{/if}{/each}{#if row.cut}<span class="muted">{CUT}</span>{/if}</div>

<style>
  .line {
    position: relative; /* for the sign and the hidden words */
    /* The next lines of a long one begin a little further; the sign has its place. */
    padding-left: 2.5rem;
    text-indent: -1.5rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .sign {
    position: absolute;
    left: 0.2rem;
    text-indent: 0;
    color: var(--error);
    font-weight: 700;
  }
  /* Neither is part of what the container wrote: they are not copied with it. */
  .sign,
  .visually-hidden {
    user-select: none;
  }
  time {
    color: var(--muted);
  }
  .speaker {
    /* The accent alone, which Settings change, may be hard to read. */
    color: color-mix(in srgb, var(--accent) 60%, var(--text));
    font-weight: 600;
  }
  .bold {
    font-weight: 700;
  }

  /* The 16 basic colours of a terminal, readable on --surface-2 in each theme: "black"
     and "white" are greys where they would not show. */
  .ansi-black { color: #9296a3; }
  .ansi-red { color: #f0705f; }
  .ansi-green { color: #6cc070; }
  .ansi-yellow { color: #d9a93a; }
  .ansi-blue { color: #6ca6f0; }
  .ansi-magenta { color: #d58ae0; }
  .ansi-cyan { color: #4fbfc9; }
  .ansi-white { color: #cfd0d8; }
  .ansi-bright-black { color: #a3a6b2; }
  .ansi-bright-red { color: #ff9386; }
  .ansi-bright-green { color: #93dc96; }
  .ansi-bright-yellow { color: #f2cc6b; }
  .ansi-bright-blue { color: #97c3ff; }
  .ansi-bright-magenta { color: #ecb0f4; }
  .ansi-bright-cyan { color: #86dfe7; }
  .ansi-bright-white { color: #ffffff; }
  :global([data-theme='light']) .ansi-black { color: #1c1d21; }
  :global([data-theme='light']) .ansi-red { color: #b42318; }
  :global([data-theme='light']) .ansi-green { color: #23702c; }
  :global([data-theme='light']) .ansi-yellow { color: #7d5600; }
  :global([data-theme='light']) .ansi-blue { color: #1f5fbf; }
  :global([data-theme='light']) .ansi-magenta { color: #8e3a9d; }
  :global([data-theme='light']) .ansi-cyan { color: #0f6b76; }
  :global([data-theme='light']) .ansi-white { color: #5a5d68; }
  :global([data-theme='light']) .ansi-bright-black { color: #5f626d; }
  :global([data-theme='light']) .ansi-bright-red { color: #c22a1c; }
  :global([data-theme='light']) .ansi-bright-green { color: #1f7a2b; }
  :global([data-theme='light']) .ansi-bright-yellow { color: #876000; }
  :global([data-theme='light']) .ansi-bright-blue { color: #2563d0; }
  :global([data-theme='light']) .ansi-bright-magenta { color: #a03cb0; }
  :global([data-theme='light']) .ansi-bright-cyan { color: #0a7280; }
  :global([data-theme='light']) .ansi-bright-white { color: #3d4049; }
</style>
