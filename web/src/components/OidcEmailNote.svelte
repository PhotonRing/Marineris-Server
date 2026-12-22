<script>
  // The Users an OIDC client admits and its app refuses, for want of an e-mail.
  // One line: an alert shows the line breaks of its text.
  import { link } from '../lib/router.js';

  let { users } = $props();
</script>

<div class="alert warning note">
  This app needs an e-mail address, and gets none for: {users.join(', ')}. They have none, or share it with another User, and cannot use the app until they have their own on the <a href="/users" use:link>Users</a> page.
</div>

<style>
  .note {
    margin-bottom: 1rem;
    overflow-wrap: anywhere;
  }
</style>
