<script>
  // Who may sign in to the app of an OIDC client.
  import AllowListField from './AllowListField.svelte';

  // form: { auth, allow_list }; error: formError(). groups, users: every one
  // there is.
  let { form, groups, users, error } = $props();
</script>

<div class="field">
  <label for="oc-access">Who may sign in</label>
  <select id="oc-access" bind:value={form.auth} aria-invalid={!!error.of('auth')}>
    <option value="authelia">Any User (two factors)</option>
    <option value="restricted">Restricted (the Allow-list, two factors)</option>
  </select>
  {#if error.of('auth')}<div class="field-error" role="alert">{error.of('auth')}</div>{/if}
</div>
{#if form.auth === 'restricted'}
  <AllowListField bind:value={form.allow_list} {groups} {users} error={error.of('allow_list')}>
    Only these Users and the members of these Groups may sign in to the app; everyone else is refused, the Owner and
    Administrators included.
  </AllowListField>
{/if}
