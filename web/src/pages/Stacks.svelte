<script>
  import { onMount } from 'svelte';
  import { get, post, put, del, describe } from '../lib/api.js';
  import { app, toast } from '../lib/state.svelte.js';
  import Modal from '../components/Modal.svelte';
  import AlertMark from '../components/AlertMark.svelte';
  import AppIcon from '../components/AppIcon.svelte';
  import StateBadge from '../components/StateBadge.svelte';
  import PolicyFindings from '../components/PolicyFindings.svelte';
  import AcceptDialog from '../components/AcceptDialog.svelte';
  import DeleteVolumes from '../components/DeleteVolumes.svelte';
  import ShareWait from '../components/ShareWait.svelte';
  import UpdateProblem from '../components/UpdateProblem.svelte';
  import { isPassing, updatingTitle } from '../lib/stackupdate.js';
  import { deletedToast } from '../lib/keptvolumes.js';
  import { shareKept } from '../lib/volumechanges.js';
  import { link, navigate } from '../lib/router.js';

  const template = `services:
  app:
    image: nginx:1.27-alpine
    restart: unless-stopped
    # Bind mounts must stay inside the stack folder or an allowed root (/srv, /mnt, /media).
    volumes:
      - ./html:/usr/share/nginx/html:ro
`;

  let list = $state([]);
  let loaded = $state(false);
  let error = $state('');
  let editorOpen = $state(false);
  let editing = $state(null); // existing stack name or null for new
  let version = ''; // of the stack being edited, as saved here
  let name = $state('');
  let compose = $state('');
  let envText = $state('');
  let check = $state(null);
  let busy = $state(false);
  let deploying = $state(''); // the file of the stack a button of the list deploys
  let acceptOpen = $state(false);
  let acceptStack = $state(null); // as shown to the Owner
  let acceptOpens = false; // the stack's page is opened next
  let deleteOpen = $state(false);
  let deleteName = $state('');
  let deleteReserved = $state(false);
  let deleteConfirm = $state('');
  let deleteVolumes = $state(false);

  let isOwner = $derived(!!app.session?.rights?.owner);

  async function load() {
    try {
      list = await get('/api/stacks');
      loaded = true;
      error = '';
    } catch (err) {
      // An update goes on while Marineris does not answer for a moment.
      if (!updating || !isPassing(err)) error = describe(err);
    }
  }
  onMount(load);

  // The buttons come back once the Updates are over.
  let updating = $derived(list.some((s) => s.update_running));
  $effect(() => {
    if (!updating) return;
    const timer = setInterval(() => !document.hidden && load(), 5000);
    return () => clearInterval(timer);
  });

  function newStack() {
    editing = null;
    name = '';
    compose = template;
    envText = '';
    check = null;
    editorOpen = true;
  }

  // Not deployed as it is: stopping it is more than a pause.
  const blocked = (s) => s.policy === 'waiting' || s.policy === 'refused';

  const open = (s) => navigate(`/stacks/${encodeURIComponent(s.name)}`);

  async function runCheck() {
    try {
      check = await post('/api/stacks/check', { name: name || 'check', compose, env: envText });
    } catch (err) {
      check = { error: describe(err) };
    }
  }

  async function save(deploy) {
    busy = true;
    try {
      const body = { name, compose, env: envText };
      const saved = editing ? await put(`/api/stacks/${encodeURIComponent(editing)}`, { ...body, version }) : await post('/api/stacks', body);
      editing = name;
      version = saved.version;
      const waiting = saved.policy === 'waiting';
      toast(waiting ? `Stack ${name} saved: it waits for the Owner` : `Stack ${name} saved`);
      if (deploy && waiting && isOwner) {
        editorOpen = false;
        await load();
        askAccept(saved, true);
        return;
      }
      if (deploy && !waiting) {
        await post(`/api/stacks/${encodeURIComponent(name)}/deploy`);
        toast(`Stack ${name} deployed`);
      }
      editorOpen = false;
      open({ name });
    } catch (err) {
      if (err.code === 'share_changed') {
        toast(shareKept);
        editorOpen = false;
        return open({ name });
      }
      toast(describe(err), 'error');
      await runCheck();
    } finally {
      busy = false;
    }
  }

  async function action(s, what) {
    let over = false;
    if (what === 'deploy') stored(s.name).then((st) => over || (deploying = st.compose)).catch(() => {}); // only for a notice
    try {
      await post(`/api/stacks/${encodeURIComponent(s.name)}/${what}`);
      toast(`${s.name}: ${what === 'down' ? 'stopped' : s.containers ? 'changes applied' : 'deployed'}`);
      await load();
    } catch (err) {
      if (err.code === 'share_changed') return toast(shareKept);
      if (err.code !== 'waits_for_owner' || !isOwner) return toast(describe(err), 'error');
      try {
        askAccept(await stored(s.name), false);
      } catch (failure) {
        toast(describe(failure), 'error');
      }
    } finally {
      over = true;
      if (what === 'deploy') deploying = '';
    }
  }

  const stored = (stack) => get(`/api/stacks/${encodeURIComponent(stack)}`);

  // The Owner accepts a stack that was to be deployed, which it then is.
  function askAccept(stack, opens) {
    acceptStack = stack;
    acceptOpens = opens;
    acceptOpen = true;
  }

  async function accepted() {
    await action(acceptStack, 'deploy');
    if (acceptOpens) open(acceptStack);
  }

  function askDelete(s) {
    deleteName = s.name;
    deleteReserved = s.reserved;
    deleteConfirm = '';
    deleteVolumes = false;
    deleteOpen = true;
  }

  async function doDelete() {
    try {
      toast(...deletedToast(deleteName, await del(`/api/stacks/${encodeURIComponent(deleteName)}?volumes=${deleteVolumes}`)));
      deleteOpen = false;
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    }
  }
</script>

<div class="stack">
  <div class="spread">
    <p class="muted small">Docker Compose stacks managed by Marineris. Every stack is checked against the security policy before it is deployed.</p>
    <button class="primary" onclick={newStack} title="Import or write a docker-compose file">New stack</button>
  </div>
  {#if error}<div class="alert error">{error}</div>{/if}
  <ShareWait busy={!!deploying} compose={deploying} />
  <UpdateProblem problem={list[0]?.update_problem} />
  <div class="card table-wrap">
    <table>
      <thead><tr><th>Name</th><th>Status</th><th>Containers</th><th>Deployed</th><th></th></tr></thead>
      <tbody>
        {#each list as s (s.name)}
          <tr>
            <td>
              <a class="row stack-link" href={`/stacks/${encodeURIComponent(s.name)}`} use:link>
                <AppIcon src={s.icon} name={s.name} size={36} />
                <span><strong>{s.name}</strong>{#if s.services !== undefined}<span class="muted small">&nbsp;· {s.services} service{s.services === 1 ? '' : 's'}</span>{/if}</span>
              </a>
              <AlertMark alerts={s.alerts} />
              {#if s.reserved}<span class="badge warn" title="This is the name of Marineris's own Compose project: this stack can only be opened and deleted">reserved name</span>
              {:else if s.policy === 'waiting'}<span class="badge warn" title="Its unsafe settings have to be accepted by the Owner before its next deployment: open it to see them">to accept</span>
              {:else if s.policy === 'refused'}<span class="badge error" title="It cannot be deployed as it is: open it to see why. Its containers are left as they are">refused</span>{/if}
              {#if s.update_running}<span class="badge info" title={updatingTitle}>Update running</span>
              {:else if s.update_available}<span class="badge info" title="The registry has a newer image under the tag a service follows: open the stack to see which">Update available</span>{/if}
            </td>
            <td><StateBadge state={s.state} /></td>
            <td>{s.running} / {s.containers} running</td>
            <td class="small muted">{s.deployed_at ? new Date(s.deployed_at).toLocaleString() : 'never'}</td>
            <td>
              <div class="row end">
                <button class="small" onclick={() => open(s)} title="Services, logs, settings and compose.yaml of this stack">Open</button>
                {#if s.reserved}
                  <!-- Its name is Marineris's: nothing else is possible. -->
                {:else if s.state === 'not_deployed' || !s.containers}
                  <button class="small" disabled={s.update_running} onclick={() => action(s, 'deploy')} title="Create and start the containers described in compose.yaml">Deploy</button>
                {:else}
                  {#if s.pending_changes}<button class="small" disabled={s.update_running} onclick={() => action(s, 'deploy')} title="compose.yaml was saved but not applied: recreate the services whose definition changed">Apply changes</button>{/if}
                  <button class="small" disabled={s.update_running} onclick={() => action(s, 'down')} title={`Stop and remove the containers. Volumes, files and settings are kept${blocked(s) ? '. It can then not be deployed again as it is' : ''}`}>Stop</button>
                {/if}
                <button class="small danger" disabled={s.update_running || (s.locked && !isOwner)} onclick={() => askDelete(s)} title={s.locked && !isOwner ? 'Only the Owner can delete this stack: they accepted unsafe settings of it' : s.reserved ? 'Remove the entry and the files of this stack; containers and volumes are not touched' : 'Remove the containers and files of the stack (volumes only if you choose so)'}>Delete</button>
              </div>
            </td>
          </tr>
        {:else}
          {#if loaded || !error}
            <tr><td colspan="5" class="muted">{loaded ? 'No stacks yet. Import a docker-compose file with “New stack”.' : 'Loading…'}</td></tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
</div>

<Modal bind:open={editorOpen} title="New stack" wide>
  <div class="field">
    <label for="sn">Name</label>
    <input id="sn" bind:value={name} disabled={!!editing} placeholder="media" />
  </div>
  <div class="field">
    <label for="sc">compose.yaml</label>
    <textarea id="sc" class="code" bind:value={compose} spellcheck="false"></textarea>
  </div>
  <div class="field">
    <label for="se">.env <span class="muted small">(encrypted at rest; used for ${'{'}VARIABLE{'}'} interpolation)</span></label>
    <textarea id="se" class="code" bind:value={envText} spellcheck="false" placeholder="TZ=Europe/Paris"></textarea>
  </div>
  <PolicyFindings {check} />
  <ShareWait {busy} {compose} />
  {#snippet actions()}
    <button onclick={runCheck}>Check policy</button>
    <button onclick={() => save(false)} disabled={busy || !name}>Save</button>
    <button class="primary" onclick={() => save(true)} disabled={busy || !name}>Save & deploy</button>
  {/snippet}
</Modal>

<AcceptDialog bind:open={acceptOpen} stack={acceptStack} deploys onaccepted={accepted} onchanged={async () => (acceptStack = await stored(acceptStack.name))} oncancel={() => acceptOpens && open(acceptStack)} />

<Modal bind:open={deleteOpen} title="Delete stack">
  {#if deleteReserved}
    <p>This removes <strong>{deleteName}</strong> from the list and deletes its files. No container or volume is touched.</p>
  {:else}
    <p>This stops and removes the containers of <strong>{deleteName}</strong> and deletes its files.</p>
    <DeleteVolumes stack={deleteName} bind:checked={deleteVolumes} />
  {/if}
  <div class="field">
    <label for="dc">Type the stack name to confirm</label>
    <input id="dc" bind:value={deleteConfirm} autocomplete="off" />
  </div>
  {#snippet actions()}
    <button onclick={() => (deleteOpen = false)}>Cancel</button>
    <button class="danger" disabled={deleteConfirm !== deleteName} onclick={doDelete}>Delete</button>
  {/snippet}
</Modal>
