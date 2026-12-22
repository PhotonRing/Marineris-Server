<script>
  // Groups: create, rename and delete custom Groups, add and remove members.
  // admins and proxy-admins are built-in: listed here, their members changed
  // by the Owner only.
  // Only the Owner acts on Administrators and on the Owner; the controls
  // follow that rule, the API enforces it (mayActOn).
  import { onMount } from 'svelte';
  import { get, post, put, del, describe } from '../lib/api.js';
  import { namesOf } from '../lib/access.js';
  import { link } from '../lib/router.js';
  import { app, toast } from '../lib/state.svelte.js';
  import Modal from '../components/Modal.svelte';
  import MultiSelect from '../components/MultiSelect.svelte';

  let groups = $state([]);
  let users = $state([]);
  let error = $state('');
  let loaded = $state(false);
  let newName = $state('');
  let createError = $state('');
  let busy = $state('');
  let renaming = $state(null); // the Group being renamed
  let renameOpen = $state(false);
  let renameTo = $state('');
  let renameError = $state('');

  let viewerIsOwner = $derived(!!app.session?.rights?.owner);
  let myID = $derived(app.session?.user?.id);

  // Same rule as the API: an Administrator does not act on another
  // Administrator or on the Owner.
  function mayAct(u) {
    return viewerIsOwner || u.id === myID || (!u.owner && !u.groups.includes('admins'));
  }

  // The built-in Groups' members are the Owner's (with step-up); only
  // Administrators join proxy-admins, and the Owner stays in admins.
  function editable(g) {
    return !g.builtin || viewerIsOwner;
  }

  function candidates(g) {
    const inGroup = new Set(g.members.map((m) => m.id));
    return users.filter(
      (u) => !inGroup.has(u.id) && mayAct(u) && (g.name !== 'proxy-admins' || u.groups.includes('admins')),
    );
  }

  // The members picker: the members (locked when they may not be removed
  // here) and the Users who may join.
  function memberOptions(g) {
    return [
      ...g.members.map((m) => ({ value: m.id, label: m.display_name || m.username, hint: m.username, href: `/users/${m.id}`, locked: !memberMayBeRemoved(g, m) })),
      ...candidates(g).map((u) => ({ value: u.id, label: u.display_name || u.username, hint: u.username })),
    ];
  }

  // One change of the picker: applied at once, then the page reloads (which
  // also puts back a change that was refused).
  async function membersChanged(g, { added, removed }) {
    for (const id of added) await member(g, id, true);
    for (const id of removed) await member(g, id, false);
    await load();
  }

  function memberMayBeRemoved(g, m) {
    const u = users.find((x) => x.id === m.id);
    if (!u || !editable(g)) return false;
    if (g.name === 'admins' && (u.owner || g.members.length === 1)) return false;
    return mayAct(u);
  }

  async function load() {
    try {
      [groups, users] = await Promise.all([get('/api/groups'), get('/api/users')]);
    } catch (err) {
      error = describe(err);
    } finally {
      loaded = true;
    }
  }
  onMount(load);

  async function create(e) {
    e.preventDefault();
    busy = 'create';
    createError = '';
    try {
      const g = await post('/api/groups', { name: newName.trim() });
      toast(`Group ${g.name} created`);
      newName = '';
      await load();
    } catch (err) {
      createError = describe(err);
    } finally {
      busy = '';
    }
  }

  function startRename(g) {
    renaming = g;
    renameTo = g.name;
    renameError = '';
    renameOpen = true;
  }

  async function rename(e) {
    e.preventDefault();
    busy = 'rename';
    renameError = '';
    try {
      await put(`/api/groups/${encodeURIComponent(renaming.name)}`, { name: renameTo.trim() });
      toast(`Group renamed to ${renameTo.trim()}`);
      renameOpen = false;
      await load();
    } catch (err) {
      renameError = describe(err);
    } finally {
      busy = '';
    }
  }

  // The delete confirmation: whose access goes, and which routes and OIDC
  // clients will refuse everyone (the Group was their only Allow-list entry).
  function deleteQuestion(g) {
    const n = g.members.length;
    let q = `Delete the Group ${g.name}? Its ${n} member${n === 1 ? '' : 's'} stay, without this Group.`;
    const routes = g.routes || [];
    if (routes.length) q += `\n\nIt leaves the Allow-list of: ${namesOf(routes)}.`;
    const clients = g.clients || [];
    if (clients.length) q += `\n\nIt leaves the Allow-list of the OIDC client${clients.length === 1 ? '' : 's'}: ${namesOf(clients)}. Members admitted only through it can no longer sign in there. The app itself may keep them signed in until its own session ends.`;
    const last = [...routes, ...clients].filter((x) => x.last).map((x) => x.name);
    if (last.length) q += `\n\n${last.join(', ')} will refuse everyone until ${last.length === 1 ? 'it gets' : 'they get'} another Allow-list.`;
    return q;
  }

  async function remove(g) {
    if (!confirm(deleteQuestion(g))) return;
    busy = 'delete:' + g.name;
    try {
      await del(`/api/groups/${encodeURIComponent(g.name)}`);
      toast(`Group ${g.name} deleted`);
      await load();
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      busy = '';
    }
  }

  async function member(g, id, add) {
    const u = users.find((x) => x.id === Number(id));
    if (!add && g.name === 'admins' && u?.groups.includes('proxy-admins') &&
      !confirm(`${u.username} also stops being a Proxy & SSO Administrator. Continue?`)) return;
    try {
      const path = `/api/groups/${encodeURIComponent(g.name)}/members/${id}`;
      if (add) await put(path);
      else await del(path);
    } catch (err) {
      toast(describe(err), 'error');
    }
  }
</script>

<div class="stack">
  <div class="card">
    <h2>Groups</h2>
    {#if error}<div class="alert error">{error}</div>{/if}
    <p class="small muted">
      A User may be in several Groups. Changes reach Authelia at once. The built-in <code>admins</code> and
      <code>proxy-admins</code> are managed by the Owner. Each Group shows the Restricted routes and OIDC clients that
      admit it; the others are open to every User.
    </p>
    <form onsubmit={create} class="row">
      <input bind:value={newName} placeholder="new-group" aria-label="New Group name" maxlength="32" required />
      <button class="primary" type="submit" disabled={busy === 'create'}>Create</button>
    </form>
    <p class="small muted">2 to 32 characters: lowercase letters, digits, <code>-</code> or <code>_</code>.</p>
    {#if createError}<div class="alert error">{createError}</div>{/if}
  </div>

  {#each groups as g (g.name)}
    <div class="card">
      <div class="spread">
        <h2>
          {g.name}
          {#if g.builtin}<span class="badge">built-in</span>{/if}
        </h2>
        {#if !g.builtin}
          <div class="row">
            <button onclick={() => startRename(g)}>Rename</button>
            <button class="danger" onclick={() => remove(g)} disabled={busy === 'delete:' + g.name}>Delete</button>
          </div>
        {/if}
      </div>
      {#if !g.members.length && !(editable(g) && candidates(g).length)}
        <p class="small muted">No members.</p>
      {:else}
        <MultiSelect
          label="Members of {g.name}"
          placeholder="Add a member…"
          options={memberOptions(g)}
          value={g.members.map((m) => m.id)}
          disabled={!editable(g)}
          removeLabel={(o) => `Remove ${o.hint} from ${g.name}`}
          onchange={(_, change) => membersChanged(g, change)}
        />
      {/if}
      {#if g.routes?.length}
        <p class="small">
          Allowed on
          {#each g.routes as r, i (r.id)}{i ? ', ' : ' '}<a href="/routes" use:link>{r.name}</a>{/each}
        </p>
      {/if}
      {#if g.clients?.length}
        <p class="small">
          May sign in to
          {#each g.clients as c, i (c.id)}{i ? ', ' : ' '}<a href="/oidc-clients" use:link>{c.name}</a>{/each}.
          <span class="muted">Someone who leaves the Group may stay signed in until the app's own session ends.</span>
        </p>
      {/if}
      {#if !editable(g)}<p class="small muted">Managed by the Owner.</p>{/if}
    </div>
  {:else}
    <div class="card"><p class="muted">{loaded ? 'No Groups.' : 'Loading…'}</p></div>
  {/each}
</div>

<Modal bind:open={renameOpen} title="Rename {renaming?.name}">
  <form id="rename" onsubmit={rename} class="stack">
    {#if renameError}<div class="alert error">{renameError}</div>{/if}
    <div class="field">
      <label for="rn">New name</label>
      <input id="rn" bind:value={renameTo} maxlength="32" required />
    </div>
    {#if renaming?.member_clients?.length}
      <!-- One line: an alert keeps line breaks. -->
      <div class="alert warning">These OIDC clients admit members of this Group: <strong>{namesOf(renaming.member_clients)}</strong>. Their apps receive the new name at the next sign-in: where a role is set up with the old one, change it in the app.</div>
    {/if}
  </form>
  {#snippet actions()}
    <button onclick={() => (renameOpen = false)}>Cancel</button>
    <button class="primary" type="submit" form="rename" disabled={busy === 'rename'}>Rename</button>
  {/snippet}
</Modal>
