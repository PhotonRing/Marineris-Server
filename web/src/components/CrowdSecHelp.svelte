<script>
  // The page's help: its words, and CrowdSec's own for them, said here only.
  import { link } from '../lib/router.js';
</script>

<details class="card">
  <summary>What these words mean</summary>
  <dl>
    <dt>Ban</dt>
    <dd>An address or a range refused on every route for a set time. CrowdSec calls it a <em>decision</em>.</dd>
    <dt>Detection</dt>
    <dd>Suspicious behaviour CrowdSec recognised in your traffic, whether or not a Ban followed. CrowdSec calls it an <em>alert</em>.</dd>
    <dt>Trusted address</dt>
    <dd>
      An address or a range that is never banned. CrowdSec keeps them in an <em>allowlist</em>. Every other protection still
      applies to it: the rate limit, the sign-in and the Login ban. It leaves no Detections: whatever it does, CrowdSec
      reports nothing about it.
    </dd>
  </dl>
  <p class="small muted">
    A Ban blocks an address, not a User: too many wrong passwords lead to a Login ban, set on the
    <a href="/proxy" use:link>Proxy &amp; SSO</a> page.
  </p>
  <p class="small">
    <a href="https://github.com/PhotonRing/Marineris-Server/blob/main/docs/crowdsec.md" target="_blank" rel="noopener noreferrer">Read the full guide</a>
  </p>
</details>

<style>
  summary {
    cursor: pointer;
    font-weight: 600;
  }
  dt {
    font-weight: 600;
  }
  dd {
    margin: 0 0 0.6rem;
  }
</style>
