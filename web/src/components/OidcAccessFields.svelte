<script>
  // Who may sign in to the app of an OIDC client.
  import AllowListField from './AllowListField.svelte';
  import RouteAccess from './RouteAccess.svelte';

  // form: { auth, allow_list }; error: formError(). groups, users: every one
  // there is. route: the linked one, whose access is shown next to it, or null.
  let { form, groups, users, route, error } = $props();
</script>

<div class="grid accesses">
  <div class="field">
    <label for="oc-access">Who may sign in</label>
    <select id="oc-access" bind:value={form.auth} aria-invalid={!!error.of('auth')}>
      <option value="authelia">Any User (two factors)</option>
      <option value="restricted">Restricted (the Allow-list, two factors)</option>
    </select>
    {#if error.of('auth')}<div class="field-error" role="alert">{error.of('auth')}</div>{/if}
  </div>
  {#if route}
    <div class="field" role="group" aria-labelledby="oc-route-access">
      <span id="oc-route-access" class="label">Who may reach its route</span>
      <div class="row"><RouteAccess {route} /></div>
      <div class="help">Set on the Routes page. The two are independent.</div>
    </div>
  {/if}
</div>
{#if form.auth === 'restricted'}
  <AllowListField bind:value={form.allow_list} {groups} {users} error={error.of('allow_list')}>
    Only these Users and the members of these Groups may sign in to the app; everyone else is refused, the Owner and
    Administrators included.
  </AllowListField>
{/if}

<style>
  /* Wide enough for the longest choice; alone, it takes the whole line. */
  .accesses {
    grid-template-columns: repeat(auto-fit, minmax(min(19rem, 100%), 1fr));
  }
</style>
