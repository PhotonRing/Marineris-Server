<script>
  // The first question of the route form: who can open the app (Route access).
  import AllowListField from './AllowListField.svelte';

  // form: { auth, allow_list, hub_everyone }; error: formError(). groups,
  // users: every one there is.
  let { form, groups, users, error } = $props();
  const uid = $props.id();

  // Each says what happens to someone without an account.
  const choices = [
    { auth: 'none', name: 'Public', help: 'Anyone with the address opens the app, without signing in to Marineris. The app must have its own login, or be meant for everyone.' },
    { auth: 'authelia', name: 'Signed-in', help: 'Marineris asks for a sign-in first. Any User gets in.' },
    { auth: 'restricted', name: 'Restricted', help: 'Marineris asks for a sign-in first. Only the people you choose get in.' },
  ];

  // Showing the app to everyone is always a new decision: it does not come
  // back with Public.
  function choose(auth) {
    form.auth = auth;
    if (auth !== 'none') form.hub_everyone = false;
  }
</script>

<section class="question" aria-labelledby="{uid}-title">
  <h3 id="{uid}-title">Who can open the app?</h3>
  <div role="radiogroup" aria-labelledby="{uid}-title">
    {#each choices as c (c.auth)}
      <label class="choice">
        <input type="radio" name="{uid}-auth" value={c.auth} checked={form.auth === c.auth} onchange={() => choose(c.auth)} aria-labelledby="{uid}-{c.auth}" aria-describedby="{uid}-{c.auth}-help" />
        <span>
          <span id="{uid}-{c.auth}" class="name">{c.name}</span>
          <span id="{uid}-{c.auth}-help" class="small muted">{c.help}</span>
        </span>
      </label>
    {/each}
  </div>
  {#if error.of('auth')}<div class="field-error" role="alert">{error.of('auth')}</div>{/if}
  {#if form.auth === 'restricted'}
    <div class="mt">
      <AllowListField bind:value={form.allow_list} {groups} {users} error={error.of('allow_list')}>
        Only these Users and the members of these Groups get in; everyone else is refused, the Owner and Administrators included.
      </AllowListField>
    </div>
  {/if}
</section>

<style>
  .choice {
    display: flex;
    align-items: baseline;
    font-weight: 400;
    margin-bottom: 0.6rem;
    cursor: pointer;
  }
  .choice input {
    flex: none;
  }
  .choice span {
    display: block;
  }
  .choice .name {
    font-weight: 600;
  }
</style>
