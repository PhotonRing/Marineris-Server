<script>
  // The Heartbeat, a card of the Settings tab of the Alerts page with a form of its
  // own: an address is called as soon as it is saved. The API never gives it back.
  import { del, describe, put } from '../lib/api.js';
  import { formError } from '../lib/formerror.svelte.js';
  import { fromNow } from '../lib/fromnow.js';
  import { failureText, firstCall } from '../lib/heartbeat.js';
  import { partOf } from '../lib/part.svelte.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { inClear } from '../lib/webhooks.js';
  import Part from './Part.svelte';

  const path = '/api/alerts/heartbeat';
  const beat = partOf(path, 60);
  const isOwner = $derived(!!app.session?.rights?.owner);

  let address = $state('');
  let local = $state(false);
  const error = formError();
  let busy = $state(false);
  let called = $state(null); // how the first call went: { ok, text }

  async function save(e) {
    e.preventDefault();
    busy = true;
    called = null;
    error.clear();
    try {
      const answer = await put(path, { address, local });
      called = firstCall(answer.call);
      address = '';
      local = false;
      await beat.load();
    } catch (err) {
      error.set(err);
    } finally {
      busy = false;
    }
  }

  async function turnOff() {
    if (!confirm('Turn the Heartbeat off? Its address is forgotten. The outside service will warn you that the calls stopped, unless you pause it there.')) return;
    busy = true;
    try {
      await del(path);
      called = null;
      error.clear();
      toast('Heartbeat turned off');
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = false;
      await beat.load();
    }
  }
</script>

{#snippet moment(at)}<span title={new Date(at).toLocaleString()}>{fromNow(at)}</span>{/snippet}

{#snippet off()}<button class="danger" type="button" onclick={turnOff} disabled={busy}>Turn off</button>{/snippet}

<section class="card" aria-labelledby="hb-title">
  <h2 id="hb-title">Heartbeat</h2>
  <p class="small muted">
    Marineris cannot announce that the whole server is down. An outside monitoring service can: Marineris calls its address
    every minute, and the service warns you when the calls stop.
  </p>
  <Part part={beat} what="The Heartbeat">
    {#snippet children(b)}
      {#if b.on}
        <dl>
          <dt>Address</dt>
          <dd class="address">
            {#if b.host}{b.scheme}://{b.host}{#if b.place === 'local'}<span class="muted">&nbsp;(local network{b.scheme === 'http' ? ', not encrypted' : ''})</span>{/if}
            {:else}<span class="badge error">unreadable</span> Nothing is called: enter the address again.{/if}
          </dd>
          <dt>Last success</dt>
          <dd>{#if b.last_success_at}{@render moment(b.last_success_at)}{:else}never{/if}</dd>
          <dt>Last failure</dt>
          <dd>{#if b.last_failure}{@render moment(b.last_failure.at)}: {failureText(b.last_failure)}{:else}never{/if}</dd>
        </dl>
        {#if !b.watching}
          <div class="alert warning">No call is made for now: Marineris has not finished checking the server in the last two minutes.</div>
        {/if}
      {:else}
        <p><span class="badge">Off</span></p>
      {/if}

      {#if b.on && b.place === 'local' && !isOwner}
        <p class="small muted">Only the Owner changes this address: it is on the local network.</p>
        {@render off()}
      {:else}
        <!-- novalidate: the server says what is wrong, next to the field. -->
        <form onsubmit={save} novalidate aria-label="Heartbeat">
          <div class="field">
            <label for="hb-address">{b.on ? 'New address' : 'Address'}</label>
            <input id="hb-address" type="url" bind:value={address} autocomplete="off" spellcheck="false" placeholder={local ? 'http://192.168.1.10/…' : 'https://hc-ping.com/…'} aria-invalid={!!error.of('address')} aria-describedby="hb-help hb-error" />
            <div class="help" id="hb-help">
              {local ? 'On the local network or a VPN, by its name or its IP address. Docker’s networks are refused.' : 'HTTPS, to a server on the internet.'}
              A route of this server is refused: it would stop with it. The address is encrypted, and never shown whole again.
            </div>
            <div class="field-error" id="hb-error" role="alert">{error.of('address')}</div>
            {#if isOwner}
              <label class="check"><input type="checkbox" bind:checked={local} />On the local network</label>
            {/if}
            <div role="status">
              {#if local && inClear(address)}<div class="alert warning">With HTTP, the address can be read on the network. Use HTTPS if the service has it.</div>{/if}
            </div>
          </div>
          {#if error.general}<div class="alert error" role="alert">{error.general}</div>{/if}
          <div class="row">
            <button type="submit" disabled={busy}>{busy ? 'Calling…' : 'Save and call'}</button>
            {#if b.on}{@render off()}{/if}
          </div>
        </form>
      {/if}
    {/snippet}
  </Part>
  <div class="small result" class:failed={called && !called.ok} role="status">{called?.text ?? ''}</div>
</section>

<style>
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 0.35rem 1rem;
    margin: 0 0 1rem;
  }
  dt {
    color: var(--muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .result {
    color: var(--ok);
  }
  .result:not(:empty) {
    margin-top: 0.75rem;
  }
  .result.failed {
    color: var(--error);
  }
</style>
