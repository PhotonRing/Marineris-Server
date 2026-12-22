<script>
  // The Allow-list of a Restricted route or OIDC client: Users and Groups in
  // one searchable picker.
  import UsersIcon from '@lucide/svelte/icons/users';
  import UserIcon from '@lucide/svelte/icons/user';
  import MultiSelect from './MultiSelect.svelte';

  // value: { groups: [names], users: [ids] }, as lib/access.js allowChoice.
  // groups, users: every one there is, as the API lists them. children: what
  // the list means here.
  let { value = $bindable(), groups, users, error = '', children } = $props();
  const uid = $props.id();

  const kinds = [
    { id: 'group', label: 'Group', heading: 'Groups', icon: UsersIcon },
    { id: 'user', label: 'User', heading: 'Users', icon: UserIcon },
  ];
  let options = $derived([
    ...groups.map((g) => ({ value: 'g:' + g.name, label: g.name, kind: 'group' })),
    ...users.map((u) => ({ value: 'u:' + u.id, label: u.display_name || u.username, hint: u.username, kind: 'user' })),
  ]);
  let chosen = $derived([...value.groups.map((g) => 'g:' + g), ...value.users.map((id) => 'u:' + id)]);

  function choose(next) {
    const of = (kind) => next.filter((v) => v.startsWith(kind)).map((v) => v.slice(2));
    value = { groups: of('g:').sort(), users: of('u:').map(Number) };
  }
</script>

<div class="field" role="group" aria-labelledby={uid}>
  <span id={uid} class="label">Allow-list</span>
  <p class="small muted">{@render children()}</p>
  <MultiSelect label="Allow-list" placeholder="Search Users and Groups…" {options} value={chosen} {kinds} onchange={choose} />
  {#if error}<div class="field-error" role="alert">{error}</div>{/if}
</div>
