<script>
  // The last line of the Status dashboard: what the server holds, each with its
  // page, then what it runs with.
  import { link } from '../lib/router.js';

  let { overview } = $props();

  const many = (n, one) => `${n} ${one}${n === 1 ? '' : 's'}`;
  const counters = $derived([
    ['/containers', overview.docker_ok ? `${overview.containers.running} / ${overview.containers.total} containers running` : 'containers unknown'],
    ['/stacks', many(overview.stacks, 'stack')],
    ['/routes', `${overview.routes.enabled} / ${overview.routes.total} routes enabled`],
    ['/domains', many(overview.domains, 'domain')],
    ['/dns', many(overview.dns_profiles, 'DNS profile')],
  ]);
</script>

<ul class="small muted">
  {#each counters as [href, words] (href)}<li><a {href} use:link>{words}</a></li>{/each}
  <li>Let's Encrypt CA: {overview.acme_staging ? 'Staging' : 'Production'}</li>
  <li>Marineris {overview.version}</li>
  <li>Docker {overview.docker_ok ? 'reachable' : 'unreachable'}</li>
</ul>

<style>
  ul {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem 1.2rem;
    list-style: none;
    margin: 0;
    padding: 0;
  }
</style>
