<script>
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import ScrollText from '@lucide/svelte/icons/scroll-text';
  import Star from '@lucide/svelte/icons/star';
  import Rocket from '@lucide/svelte/icons/rocket';
  import CheckCheck from '@lucide/svelte/icons/check-check';
  import Play from '@lucide/svelte/icons/play';
  import Square from '@lucide/svelte/icons/square';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import RefreshCcw from '@lucide/svelte/icons/refresh-ccw';
  import Undo2 from '@lucide/svelte/icons/undo-2';
  import Download from '@lucide/svelte/icons/download';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  // One stack: its services with their status and actions, and per-service
  // tabs to read logs and measurements, and edit the service (written back to compose.yaml).
  import { onMount, onDestroy, tick, untrack } from 'svelte';
  import { get, post, put, del, describe } from '../lib/api.js';
  import { deletedToast } from '../lib/keptvolumes.js';
  import { path, navigate, link } from '../lib/router.js';
  import { logsAddress, metricsAddress, readStackAddress, stackAddress } from '../lib/stackaddress.js';
  import { app, toast } from '../lib/state.svelte.js';
  import { isUp } from '../lib/containerstate.js';
  import { fromNow } from '../lib/fromnow.js';
  import { isPassing, isUpdating, returnOff, sayFollowers, stackUpdateOff, updateOff } from '../lib/stackupdate.js';
  import { describeOff, describeSkipped, isUnsafe, serviceChoice, stackChoice } from '../lib/automatic.js';
  import Modal from '../components/Modal.svelte';
  import AlertMark from '../components/AlertMark.svelte';
  import AppIcon from '../components/AppIcon.svelte';
  import StateBadge from '../components/StateBadge.svelte';
  import UpdateCheck from '../components/UpdateCheck.svelte';
  import AutomaticFailure from '../components/AutomaticFailure.svelte';
  import AutomaticChoice from '../components/AutomaticChoice.svelte';
  import ListEditor from '../components/ListEditor.svelte';
  import EnvEditor from '../components/EnvEditor.svelte';
  import MountsEditor from '../components/MountsEditor.svelte';
  import { memoryProblem } from '../lib/memory.js';
  import { mountError, mountRows, mountToSend } from '../lib/mounts.js';
  import { shareError, shareRows, sharesToSend } from '../lib/shares.js';
  import { describeVolumeChange, shareKept, volumeChangesMark } from '../lib/volumechanges.js';
  import PolicyFindings from '../components/PolicyFindings.svelte';
  import AcceptDialog from '../components/AcceptDialog.svelte';
  import DeleteVolumes from '../components/DeleteVolumes.svelte';
  import ShareWait from '../components/ShareWait.svelte';
  import UpdateProblem from '../components/UpdateProblem.svelte';
  import UpdateDialog from '../components/UpdateDialog.svelte';
  import LiveLog from '../components/LiveLog.svelte';
  import ServiceGraphs from '../components/ServiceGraphs.svelte';
  import StackUse from '../components/StackUse.svelte';
  import UpdateProgress from '../components/UpdateProgress.svelte';

  // The rest of the address says what is shown (showFrom).
  const { stack: name } = readStackAddress($path);
  const base = `/api/stacks/${encodeURIComponent(name)}`;
  const restartPolicies = ['', 'no', 'always', 'unless-stopped', 'on-failure'];
  const tabs = [
    ['overview', 'Overview'],
    ['logs', 'Logs'],
    ['metrics', 'Metrics'],
    ['env', 'Environment'],
    ['mounts', 'Mounts'],
    ['network', 'Network'],
    ['labels', 'Labels'],
    ['icon', 'Icon'],
    ['terminal', 'Terminal'],
  ];

  let summary = $state(null);
  let stack = $state(null);
  let error = $state('');
  let selected = $state(''); // service name; '' = the compose file, or the logs of all
  let tab = $state('overview');
  let form = $state(null);
  let wrongMount = $state(null); // what the server refused of the mounts
  let saved = $state(''); // JSON of the form as loaded, to detect changes
  let busy = $state('');
  let mountFailure = $state(''); // of the last action, until the next one
  let networkNames = $state([]);
  let dockerVolumes = $state([]);

  // Labels Marineris reads, offered when typing a label name.
  const labelSuggestions = [
    { key: 'io.marineris.main', values: ['true', 'false'], help: 'Main service: its icon represents the stack.' },
    { key: 'io.marineris.icon', placeholder: 'jellyfin or https://…/icon.png', help: 'Icon: a dashboard-icons name or an https URL, downloaded at the next deployment.' },
  ];

  // Compose editor (whole stack).
  let compose = $state('');
  let envText = $state('');
  let check = $state(null);
  let automaticOff = $state([]); // services a change stopped updating automatically
  let outdated = $state(false); // unsaved text, of a file that changed since

  // Logs: the container chosen among those of the service, '' for all.
  let logsFrom = $state('');

  // Icon.
  let iconMode = $state('name');
  let iconName = $state('');
  let iconURL = $state('');
  let iconData = $state('');

  // Delete.
  let deleteOpen = $state(false);
  let renameOpen = $state(false);
  let newName = $state('');
  let renameError = $state('');
  let deleteConfirm = $state('');
  let deleteVolumes = $state(false);

  let svc = $derived(summary?.services.find((s) => s.name === selected));
  // The one chosen stays while a deployment replaces it.
  let logChoices = $derived([...new Set([...(svc?.containers ?? []).map((c) => c.name), logsFrom])].filter(Boolean));
  let dirty = $derived(!!form && JSON.stringify(form) !== saved);
  let volumeChanges = $derived(stack?.reserved ? [] : (summary?.volume_changes ?? []));
  let long = $derived(new Set(svc?.long_syntax || []));

  // Marineris did not answer the last time, during an update: it goes on.
  let lost = $state(false);
  let asked = 0;
  let answered = 0;

  async function loadSummary() {
    const turn = ++asked;
    let next;
    let failure = null;
    try {
      next = await get(`${base}/services`);
    } catch (err) {
      failure = err;
    }
    if (turn < answered) return; // a newer answer is shown
    answered = turn;
    lost = !!failure && updating && isPassing(failure);
    if (lost) return;
    error = failure ? describe(failure) : '';
    if (!failure) summary = next;
  }

  // Shows the stored stack. Text that was not saved stays in the editors, which
  // then tell that the stored file is another one.
  function show(next) {
    const unsaved = !!stack && (compose !== stack.compose || envText !== stack.env) && (compose !== next.compose || envText !== next.env);
    outdated = unsaved && (outdated || next.version !== stack.version);
    stack = next;
    if (next.automatic_off) automaticOff = next.automatic_off;
    if (!unsaved) showStored();
  }

  function showStored() {
    compose = stack.compose;
    envText = stack.env;
    outdated = false;
  }

  const loadStack = async () => show(await get(base));

  onMount(async () => {
    try {
      await loadStack();
    } catch (err) {
      error = describe(err);
      return;
    }
    await loadSummary();
    if (summary) {
      pick(stack.reserved ? '' : summary.main || summary.services[0]?.name || '');
      showFrom($path);
      opened = true;
    }
    get('/api/networks')
      .then((ns) => (networkNames = ns.map((n) => n.name)))
      .catch(() => {});
    get('/api/volumes')
      .then((vs) => (dockerVolumes = vs.filter((v) => !v.system && v.stack !== name).map((v) => v.name)))
      .catch(() => {});
  });

  // An update is followed step by step.
  $effect(() => {
    if (!stack) return;
    const timer = setInterval(() => !document.hidden && loadSummary(), updating ? 1000 : 5000);
    return () => clearInterval(timer);
  });

  function resetForm() {
    wrongMount = null;
    if (!svc) {
      form = null;
      return;
    }
    form = {
      image: svc.image,
      restart: svc.restart,
      environment: svc.environment.map((v) => ({ key: v.key, value: v.value, unset: !!v.unset })),
      mounts: mountRows(svc.mounts),
      shares: shareRows(summary.shares),
      labels: svc.labels.map((v) => ({ key: v.key, value: v.value, unset: !!v.unset })),
      ports: [...svc.ports],
      networks: [...svc.networks],
    };
    saved = JSON.stringify(form);
  }

  // showFrom shows what an address of this stack leads to. One that says nothing, or
  // names no service of the stack, leaves the graphs and the logs.
  function showFrom(address) {
    const { stack: of, metricsOf, logsOf, allLogs } = readStackAddress(address);
    // Under a reserved name there is only the file to read.
    if (of !== name || stack.reserved) return;
    const service = metricsOf || logsOf;
    if (allLogs) {
      pick('');
      tab = 'logs';
    } else if (service && summary.services.some((s) => s.name === service)) {
      if (selected !== service) pick(service);
      tab = metricsOf ? 'metrics' : 'logs';
    } else if (selected === '' && tab === 'logs') {
      tab = 'overview';
      pick(summary.main || summary.services[0]?.name || '');
    } else if (['logs', 'metrics'].includes(tab)) tab = 'overview';
  }
  let opened = $state(false);
  $effect(() => {
    const address = $path;
    // What is shown has this address already, unless the browser went back or a link led here.
    untrack(() => opened && address !== shownAddress() && showFrom(address));
  });

  function shownAddress() {
    if (tab === 'logs') return logsAddress(name, selected);
    return tab === 'metrics' ? metricsAddress(name, selected) : stackAddress(name);
  }
  // The page stays as it is scrolled.
  const showAddress = () => navigate(shownAddress(), { stay: true });

  // What the menu and the tabs open.
  function choose(service) {
    pick(service);
    showAddress();
  }

  function pick(service) {
    selected = service;
    if (!service) {
      tab = 'compose';
      check = null;
    } else if (tab === 'compose') {
      tab = 'overview';
    }
    resetForm();
    iconName = summary?.services.find((s) => s.name === service)?.image.split('/').pop().split(':')[0] || '';
    logsFrom = '';
  }

  function openTab(t) {
    tab = t;
    showAddress();
  }

  function openAllLogs() {
    pick('');
    openTab('logs');
  }

  // Nothing changes the stack during its Update (the API refuses it too).
  let updating = $derived(isUpdating(summary));
  let off = $derived(!!busy || updating);

  let isOwner = $derived(!!app.session?.rights?.owner);
  // The Owner accepted settings of this stack: the others only run it.
  let lockedOut = $derived(!!stack?.locked && !isOwner);
  let readOnly = $derived(!!stack?.reserved || lockedOut);
  let acceptOpen = $state(false);
  let afterAccept = $state(null); // the deployment the acceptance was for

  function askAccept(then = null) {
    afterAccept = then;
    acceptOpen = true;
  }

  async function accepted(now) {
    toast(`Unsafe settings of ${name} accepted`);
    show(now);
    await afterAccept?.();
  }

  async function run(key, fn, done) {
    busy = key;
    mountFailure = '';
    try {
      await fn();
      if (done) toast(done);
      await loadSummary();
    } catch (err) {
      if (err.code === 'waits_for_owner' && isOwner) await askAcceptShown(() => run(key, fn, done));
      else await failed(err);
    } finally {
      busy = '';
    }
  }

  // The Owner accepts the file this page shows, not one stored since.
  async function askAcceptShown(then) {
    const { version } = stack;
    try {
      await loadStack();
    } catch (err) {
      return toast(describe(err), 'error');
    }
    if (stack.version === version) askAccept(then);
    else toast(changed, 'error');
  }

  const changed = 'The stack changed since this page showed it, and nothing was done. The page now has the stored file: read it, then try again.';

  const changedUnderText = 'The stack changed since this page showed it, and nothing was done. Your text in compose.yaml is kept: compare it with the stored file, then try again.';

  // Tells an error. Someone else may have changed the stack, or the Owner
  // accepted it, while it was open here.
  async function failed(err) {
    // It can come after minutes, and says what to look at: it stays on the page.
    if (err.details?.reason === 'mount') {
      mountFailure = err.message;
      return loadSummary();
    }
    if (['stack_changed', 'stack_locked', 'stack_unsafe'].includes(err.code)) await loadStack().catch(() => {});
    if (err.code === 'update_running') await loadSummary();
    if (err.code === 'share_changed') {
      toast(shareKept);
      return loadSummary();
    }
    if (err.code !== 'stack_changed') toast(describe(err), 'error');
    else toast(outdated ? changedUnderText : changed, 'error');
  }

  // The check covers every stack; it goes on when this page is left.
  let checking = $state(false);
  let left = false;
  onDestroy(() => (left = true));

  async function checkNow() {
    checking = true;
    const before = summary.last_check.finished_at;
    try {
      await post('/api/updates/check');
      do {
        await new Promise((done) => setTimeout(done, 1000));
        if (left) return;
        await loadSummary();
      } while (!error && summary.last_check.running);
      if (error) return;
      if (summary.last_check.finished_at === before) toast('The check did not finish: the log of Marineris says why', 'error');
      else toast(summary.update_available ? 'Check finished: an update is available for this stack' : 'Check finished: no update found for this stack');
    } catch (err) {
      toast(describe(err), 'error');
    } finally {
      checking = false;
    }
  }

  // An update, or a return, is confirmed first: service is '' for the whole stack.
  let ask = $state({ service: '', returning: false });
  let askOpen = $state(false);
  let progress = $state(null);
  let panel = $state(null);

  function askUpdate(service, returning = false) {
    ask = { service, returning };
    askOpen = true;
  }

  async function startUpdate({ service, returning }) {
    const before = summary.update?.started_at;
    let failure = null;
    busy = 'update';
    try {
      await post(`${base}${service && `/services/${encodeURIComponent(service)}`}/${returning ? 'return' : 'update'}`);
    } catch (err) {
      failure = err;
    }
    try {
      if (failure?.code === 'waits_for_owner' && isOwner) return await askAcceptShown(() => startUpdate({ service, returning }));
      if (failure && !isPassing(failure)) return await failed(failure);
      await loadSummary();
      // Without the answer, only the stack tells whether it started.
      if (failure && summary.update?.started_at === before) return toast(describe(failure), 'error');
    } finally {
      busy = '';
    }
    await tick();
    progress?.focus();
  }

  async function chooseAutomatic(service, automatic) {
    try {
      await put(`${base}/services/${encodeURIComponent(service)}/automatic`, { automatic });
      toast(automatic ? `${service} is updated automatically from now on` : `${service} is no longer updated automatically`);
      automaticOff = [];
    } catch (err) {
      await failed(err);
    }
    await loadSummary();
  }

  let unsafe = $derived(!!stack && isUnsafe(stack));

  const showLogs = (service) => showTab(service, 'logs');

  async function showTab(service, tab) {
    if (selected !== service) pick(service);
    openTab(tab);
    await tick();
    panel?.querySelector('[role=tab][aria-selected=true]')?.focus();
  }

  const stackAction = (action, done) => run(action, () => post(`${base}/${action}`), done);

  async function doRename(e) {
    e.preventDefault();
    renameError = '';
    busy = 'rename';
    try {
      const res = await post(`${base}/rename`, { name: newName.trim() });
      toast(`Stack renamed to ${res.name}`);
      renameOpen = false;
      navigate(`/stacks/${encodeURIComponent(res.name)}`, { replace: true });
    } catch (err) {
      renameError = describe(err);
      if (err.code === 'stack_locked') await loadStack().catch(() => {});
    } finally {
      busy = '';
    }
  }

  // What the stack buttons can do in its current state.
  let deployed = $derived(summary && summary.state !== 'not_deployed');
  // Why neither the stack nor the service shown can be updated or returned.
  let noStackUpdate = $derived(summary ? stackUpdateOff(summary) : '');
  let noUpdate = $derived(svc ? updateOff(summary, svc) : '');
  let noReturn = $derived(svc ? returnOff(summary, svc) : '');
  const stopNote = 'Stopping it removes its containers: it then needs a deployment to run again.';
  let anyRunning = $derived(!!summary?.services.some((s) => s.containers.some(isUp)));
  let anyStopped = $derived(!!summary?.services.some((s) => s.containers.some((c) => !isUp(c))));
  const serviceAction = (action, done) => run(action, () => post(`${base}/services/${encodeURIComponent(selected)}/${action}`), done);

  function showWrongMount(wrong) {
    if (tab !== 'mounts') openTab('mounts');
    wrongMount = wrong; // shown next to its field
  }

  async function saveService(deploy) {
    const body = { deploy, version: stack.version };
    for (const k of ['image', 'restart', 'environment', 'ports', 'networks', 'labels']) {
      if (!long.has(k)) body[k] = $state.snapshot(form[k]);
    }
    const wrong = memoryProblem(form.mounts);
    if (wrong) return showWrongMount(wrong);
    body.mounts = form.mounts.map(mountToSend);
    const sentShares = sharesToSend(form.mounts, form.shares, JSON.parse(saved).shares);
    body.shares = sentShares.map((s) => s.share);
    wrongMount = null;
    // The user may pick another service while this one is saved: only reset
    // the form of the service that was saved, and only when it was saved
    // (a refused change stays in the form to be corrected).
    const service = selected;
    let stored = null;
    await run('save', async () => {
      try {
        stored = await put(`${base}/services/${encodeURIComponent(service)}`, body);
      } catch (err) {
        if (deploy && err.code === 'docker') {
          // It was saved before Docker failed: the form is that of the new file.
          const now = await get(base).catch(() => null);
          if (now && now.version !== stack.version) show((stored = now));
          throw err;
        }
        const wrong = mountError(err) ?? shareError(err, sentShares);
        if (!wrong || selected !== service) throw err;
        return showWrongMount(wrong);
      }
      show(stored);
      if (stored.policy === 'waiting') toast(`${service} saved: the stack waits for the Owner`);
      else if (stored.shares_changed) toast(`${service} saved`);
      else toast(stored.deployed ? `${service} saved and recreated` : `${service} saved — recreate it to apply`);
    });
    if (stored && selected === service) resetForm();
    const recreate = () => run('recreate', () => post(`${base}/services/${encodeURIComponent(service)}/recreate`), `${service} recreated`);
    if (stored?.policy === 'waiting' && deploy && isOwner) askAccept(recreate);
    // It asks first, or says why the share cannot be changed.
    if (stored?.shares_changed) await recreate();
  }

  async function runCheck() {
    try {
      check = await post('/api/stacks/check', { name, compose, env: envText });
    } catch (err) {
      check = { error: describe(err) };
    }
  }

  async function saveCompose(deploy) {
    busy = 'compose';
    mountFailure = '';
    try {
      const saved = await put(base, { name, compose, env: envText, version: stack.version });
      outdated = false;
      show(saved);
      const waiting = saved.policy === 'waiting';
      toast(waiting ? `Stack ${name} saved: it waits for the Owner` : `Stack ${name} saved`);
      if (deploy && !waiting) {
        await post(`${base}/deploy`);
        toast(`Stack ${name} deployed`);
        await loadStack();
      }
      await loadSummary();
      check = null;
      if (deploy && waiting && isOwner) askAccept(() => stackAction('deploy', `Stack ${name} deployed`));
    } catch (err) {
      await failed(err);
      if (err.code !== 'share_changed') await runCheck();
    } finally {
      busy = '';
    }
  }

  function pickIconFile(e) {
    const f = e.currentTarget.files?.[0];
    if (!f) return;
    if (f.size > 512 * 1024) {
      toast('Icons are limited to 512 KB.', 'error');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => (iconData = String(reader.result).split(',')[1] || '');
    reader.readAsDataURL(f);
  }

  function saveIcon() {
    const url = `${base}/icons/${encodeURIComponent(selected)}`;
    let body = null;
    if (iconMode === 'name' && iconName.trim()) body = { name: iconName.trim() };
    if (iconMode === 'url' && iconURL.trim()) body = { url: iconURL.trim() };
    if (iconMode === 'upload' && iconData) body = { data: iconData };
    if (!body) return;
    run('icon', () => put(url, body), 'Icon updated');
  }

  async function doDelete() {
    try {
      toast(...deletedToast(name, await del(`${base}?volumes=${deleteVolumes}`)));
      deleteOpen = false;
      navigate('/stacks');
    } catch (err) {
      await failed(err);
    }
  }

  const running = (s) => s?.containers.some(isUp);
</script>

<div class="stack">
  <a href="/stacks" use:link class="small row tight"><ArrowLeft size={14} aria-hidden="true" />All stacks</a>
  {#if error}<div class="alert error">{error}</div>{/if}

  {#if stack && summary}
    <div class="card spread">
      <div class="row service-head">
        <AppIcon src={summary.icon} {name} size={52} />
        <div>
          <h2 class="no-margin">{name}</h2>
          <div class="row small">
            <StateBadge state={summary.state} />
            <span class="muted">{summary.services.length} service{summary.services.length === 1 ? '' : 's'} · deployed {stack.deployed_at ? new Date(stack.deployed_at).toLocaleString() : 'never'}</span>
            <AlertMark alerts={summary.alerts} />
            {#if stack.reserved}<span class="badge warn">reserved name</span>{/if}
            {#if stack.policy === 'waiting'}<span class="badge warn" title="Its unsafe settings have to be accepted by the Owner before it is deployed">waits for the Owner</span>{/if}
            {#if stack.policy === 'refused' && !stack.reserved}<span class="badge error" title="It cannot be deployed as it is: the reasons are below">refused</span>{/if}
            {#if stack.policy === 'accepted'}<span class="badge" title="The Owner accepted settings that can give its containers control of the server">unsafe, accepted</span>{/if}
            {#if summary.pending_changes}<span class="badge warn" title="compose.yaml was saved but not applied: press Apply changes">changes not applied</span>{#if deployed}<span class="muted">Apply them before an update</span>{/if}{/if}
            {#if volumeChanges.length}<span class="badge warn volume-changes">{volumeChangesMark(volumeChanges)}</span>{/if}
            {#if summary.update_available}<span class="badge info" title="The registry has a newer image under the tag a service follows">Update available</span>{/if}
          </div>
          {#if deployed && !stack.reserved}
            <StackUse stack={name} />
            <div class="row small last-check">
              <span class="muted">{summary.last_check.finished_at ? `Last check for updates: ${fromNow(summary.last_check.finished_at)}` : 'Never checked for updates'}</span>
              <button class="small" disabled={checking || summary.last_check.running} onclick={checkNow} title="Ask the registries whether they have a newer image for the services of every stack. Nothing is downloaded">{checking || summary.last_check.running ? 'Checking…' : 'Check now'}</button>
              <a href="https://github.com/PhotonRing/Marineris-Server/blob/main/docs/updates.md" target="_blank" rel="noopener noreferrer">How updates work</a>
            </div>
          {/if}
          {#if !stack.reserved && summary.services.length}
            {@const choice = stackChoice(summary, unsafe)}
            <AutomaticChoice label="Update automatically" {choice} disabled={off} onchoose={(on) => chooseAutomatic(choice.service, on)} />
            {#if summary.automatic_skipped}<p class="small skipped">{describeSkipped(summary.automatic_skipped)}</p>{/if}
          {/if}
        </div>
      </div>
      <div class="row">
        {#if stack.reserved}
          <!-- Its name is Marineris's: it can only be deleted. -->
        {:else if !deployed}
          <button class="primary" disabled={off} onclick={() => stackAction('deploy', `${name} deployed`)} title="Create and start the containers described in compose.yaml"><Rocket size={16} aria-hidden="true" />{busy === 'deploy' ? 'Deploying…' : 'Deploy'}</button>
        {:else}
          <button class:primary={summary.pending_changes} disabled={off} onclick={() => stackAction('deploy', `${name}: changes applied`)}
            title={summary.pending_changes ? 'Apply the saved compose.yaml: only the services whose definition changed are recreated' : 'Nothing new to apply: compose.yaml has not changed since the last deployment. Applying again recreates nothing that is up to date.'}
            ><CheckCheck size={16} aria-hidden="true" />{busy === 'deploy' ? 'Applying…' : 'Apply changes'}</button>
          {#if anyStopped}
            <button disabled={off} onclick={() => stackAction('start', `${name} started`)} title="Start the containers that are stopped"><Play size={16} aria-hidden="true" />Start</button>
          {/if}
          <button disabled={off || !anyRunning} onclick={() => stackAction('restart', `${name} restarted`)} title="Restart every container, without applying any change"><RotateCw size={16} aria-hidden="true" />Restart</button>
          <button disabled={off || !!noStackUpdate} onclick={() => askUpdate('')} title={noStackUpdate || 'Look for newer images, then recreate only the services that have one. If one does not start properly, their previous images come back'}><Download size={16} aria-hidden="true" />Update</button>
          <button disabled={off} onclick={() => stackAction('down', `${name} stopped`)} title="Stop and remove the containers. Volumes, files and settings are kept: Deploy starts the stack again"><Square size={16} aria-hidden="true" />Stop</button>
        {/if}
        {#if !stack.reserved}
          <button class="ghost" disabled={off || lockedOut} onclick={() => ((renameOpen = true), (newName = name), (renameError = ''))} title={lockedOut ? 'Only the Owner can rename this stack' : 'Give the stack another name (a running stack is restarted under its new name; its data is kept)'}><Pencil size={16} aria-hidden="true" />Rename</button>
        {/if}
        <button class="danger" disabled={updating || lockedOut} onclick={() => ((deleteOpen = true), (deleteConfirm = ''), (deleteVolumes = false))} title={lockedOut ? 'Only the Owner can delete this stack' : stack.reserved ? 'Remove the entry and the files of this stack; containers and volumes are not touched' : 'Remove the containers and files of the stack (volumes only if you choose so)'}><Trash2 size={16} aria-hidden="true" />Delete</button>
      </div>
    </div>

    <ShareWait busy={['deploy', 'compose', 'save', 'recreate', 'start', 'restart'].includes(busy)} compose={stack.compose} shares={form?.shares} />
    <div role="alert">
      {#if mountFailure}
        <div class="alert error spread">
          <span class="mount-failure">{mountFailure}</span>
          <button onclick={() => (mountFailure = '')}>Close</button>
        </div>
      {/if}
    </div>

    {#if !stack.reserved}<UpdateProblem problem={summary.update_problem} />{/if}

    {#if stack.reserved}
      <div class="alert warning">
        “{name}” is the name of Marineris's own Compose project, so this stack can only be read and deleted. To keep it, create a stack under
        another name from this file, then delete this one: no container or volume is touched.
      </div>
    {/if}

    {#if lockedOut && !stack.reserved}
      <div class="alert">
        Only the Owner can edit, rename or delete this stack: they accepted settings that can give its containers control of the server. You can
        still start, stop and restart it{stack.policy === 'accepted' ? ', deploy it as it is, update its images' : ''} and change its icons.
      </div>
    {/if}

    {#if automaticOff.length}
      <div class="alert warning spread" role="status">
        <span>{describeOff(automaticOff, isOwner)}</span>
        <button onclick={() => (automaticOff = [])}>Close</button>
      </div>
    {/if}

    {#if stack.policy === 'waiting'}
      <div class="alert warning spread">
        {#if isOwner}
          <span>This stack waits for you: it has settings that can give its containers control of the server. It is deployed only once you accept them. {#if deployed}{stopNote}{/if}</span>
          <button disabled={updating} onclick={() => askAccept()} title="See the unsafe settings of this stack and accept them">Review and accept</button>
        {:else}
          <span>This stack waits for the Owner, who alone can accept the settings below. Until then it {lockedOut ? 'cannot be deployed' : 'can be edited, not deployed'}. {#if deployed}{stopNote}{/if}</span>
        {/if}
      </div>
      {#if !isOwner}<PolicyFindings check={stack} />{/if}
    {:else if stack.policy === 'refused' && !stack.reserved}
      <div class="alert error">
        This stack cannot be deployed as it is, for the reasons below. {lockedOut ? 'Only the Owner can correct or delete it; it can still be started, restarted and stopped.' : 'It can still be edited, started, restarted, stopped and deleted.'}
        {#if deployed}{stopNote}{/if}
      </div>
      <PolicyFindings check={stack} />
    {/if}

    {#if !stack.reserved}
      <AutomaticFailure stack={name} update={summary.automatic_failure} onclosed={loadSummary} logsOf={(s) => summary.services.some((v) => v.name === s && v.containers.length)} onlogs={showLogs} />
    {/if}
    {#if !stack.reserved}<UpdateProgress bind:this={progress} {summary} {lost} onlogs={showLogs} />{/if}

    <div class={{ 'stack-layout': !stack.reserved }}>
      {#if !stack.reserved}
        <nav class="card service-list" aria-label="Services">
          {#each summary.services as s (s.name)}
            <button class="service-item" class:active={selected === s.name} onclick={() => choose(s.name)}>
              <AppIcon src={s.icon} name={s.name} size={32} />
              <span class="service-text">
                <span class="service-name">{s.name}{#if s.main}<span class="main-star" title="Main service: its icon is the stack's"><Star size={13} aria-label="main service" /></span>{/if}</span>
                <span class="muted small service-image">{s.image}</span>
                {#if s.update_check?.state === 'update_available'}<span><span class="badge info">Update available</span></span>{/if}
              </span>
              <span class="dot {s.state === 'running' ? 'ok' : s.state === 'not_deployed' ? '' : s.state === 'stopped' || s.state === 'unhealthy' ? 'error' : 'warn'}" title={s.state}></span>
            </button>
          {/each}
          <button class="service-item" class:active={selected === '' && tab === 'logs'} onclick={openAllLogs}>
            <span class="app-icon tile-initials file-icon" aria-hidden="true"><ScrollText size={18} /></span>
            <span class="service-text"><span class="service-name">Logs · all services</span><span class="muted small">live, merged by time</span></span>
          </button>
          <button class="service-item" class:active={selected === '' && tab !== 'logs'} onclick={() => choose('')}>
            <span class="app-icon tile-initials file-icon" aria-hidden="true">{'{ }'}</span>
            <span class="service-text"><span class="service-name">compose.yaml</span><span class="muted small">whole stack and .env</span></span>
          </button>
        </nav>
      {/if}

      <section class="card service-panel" bind:this={panel}>
        {#if selected === '' && tab === 'logs'}
          <h3>Logs · all services</h3>
          <LiveLog path={`${base}/logs/live`} name={`${name}, all services`} who="service" />
        {:else if selected === ''}
          <h3>compose.yaml</h3>
          {#if outdated}
            <div class="alert warning outdated" role="status">
              <span><strong>The stored file is no longer the one you started from.</strong> Your text below is not saved{readOnly ? '' : '; saving it replaces the stored file'}.</span>
              <details>
                <summary>Stored file</summary>
                <pre class="stored" aria-label="Stored compose.yaml">{stack.compose}</pre>
                {#if stack.env}<pre class="stored" aria-label="Stored .env">{stack.env}</pre>{/if}
              </details>
              <button onclick={showStored} title="Replace the text below with the stored file">Discard my text</button>
            </div>
          {/if}
          {#if volumeChanges.length}
            <ul class="alert warning volume-changes" aria-label="Changes to volumes">
              {#each volumeChanges as c (c.name)}<li>Volume <code>{c.name}</code>: {describeVolumeChange(c)}</li>{/each}
            </ul>
          {/if}
          <div class="field">
            <label for="sc">compose.yaml</label>
            <textarea id="sc" class="code tall" bind:value={compose} readonly={readOnly} spellcheck="false"></textarea>
          </div>
          <div class="field">
            <label for="se">.env <span class="muted small">(encrypted at rest; used for ${'{'}VARIABLE{'}'} interpolation)</span></label>
            <textarea id="se" class="code" bind:value={envText} readonly={readOnly} spellcheck="false" placeholder="TZ=Europe/Paris"></textarea>
          </div>
          {#if !readOnly}
            <div class="help small muted mt">Labels: <code>io.marineris.main: "true"</code> picks the service whose icon represents the stack; <code>io.marineris.icon: jellyfin</code> (a <a href="https://dashboardicons.com" target="_blank" rel="noopener noreferrer">dashboard-icons</a> name or an https URL) sets a service's icon.</div>
            <PolicyFindings {check} />
            <div class="row end mt">
              <button onclick={runCheck} title="Check the file against the security policy without saving it">Check policy</button>
              <button onclick={() => saveCompose(false)} disabled={off} title="Save the file; running containers are not changed until you apply">Save</button>
              <button class="primary" onclick={() => saveCompose(true)} disabled={off} title="Save the file and apply it: services whose definition changed are recreated">{busy === 'compose' ? 'Applying…' : deployed ? 'Save & apply' : 'Save & deploy'}</button>
            </div>
          {/if}
        {:else if svc && form}
          <div class="spread">
            <div class="row service-head">
              <AppIcon src={svc.icon} name={svc.name} size={40} />
              <div>
                <h3 class="no-margin">{svc.name}</h3>
                <div class="row small"><StateBadge state={svc.state} /><span class="muted mono">{svc.image}</span></div>
                {#if svc.update_check}<UpdateCheck check={svc.update_check} />{/if}
                {#key svc.name}
                  <AutomaticChoice label={`Update ${svc.name} automatically`} choice={serviceChoice(summary, svc, unsafe)} disabled={off} onchoose={(on) => chooseAutomatic(svc.name, on)} />
                {/key}
                {#if svc.containers.length}
                  <div class="muted small" id="previous-image">
                    {#if !svc.previous_image}No previous image to return to: there is one after an update.
                    {:else if svc.previous_image.gone}The previous image, replaced {fromNow(svc.previous_image.replaced_at)}, is no longer on the server: there is nothing to return to.
                    {:else}Previous image: replaced {fromNow(svc.previous_image.replaced_at)}.{/if}
                  </div>
                {/if}
                {#if sayFollowers(svc)}<div class="muted small">{sayFollowers(svc)}</div>{/if}
              </div>
            </div>
            <div class="row">
              {#if running(svc)}
                <button class="small" disabled={off} onclick={() => serviceAction('stop', `${selected} stopped`)} title="Stop this service's container (it stays in place; Start runs it again)"><Square size={14} aria-hidden="true" />Stop</button>
              {:else}
                <button class="small" disabled={off || !svc.containers.length} onclick={() => serviceAction('start', `${selected} started`)} title={svc.containers.length ? "Start this service's container" : 'No container yet: deploy the stack first'}><Play size={14} aria-hidden="true" />Start</button>
              {/if}
              <button class="small" disabled={off || !running(svc)} onclick={() => serviceAction('restart', `${selected} restarted`)} title="Restart the container, without applying any change"><RotateCw size={14} aria-hidden="true" />Restart</button>
              <button class="small" disabled={off} onclick={() => serviceAction('recreate', `${selected} recreated`)} title="Replace the container with a new one built from the saved definition (applies saved changes; volumes keep their data)"><RefreshCcw size={14} aria-hidden="true" />{busy === 'recreate' ? 'Recreating…' : 'Recreate'}</button>
              <button class="small" disabled={off || !!noUpdate} onclick={() => askUpdate(selected)} aria-label={`Update ${svc.name}`} title={noUpdate || 'Look for a newer image, then recreate the container with it. If it does not start properly, the previous image comes back'}><Download size={14} aria-hidden="true" />Update</button>
              <button class="small" disabled={off || !!noReturn} onclick={() => askUpdate(selected, true)} aria-describedby={svc.containers.length ? 'previous-image' : undefined} title={noReturn || 'Recreate the container with the image it ran before its last update. Its data stays as it is'}><Undo2 size={14} aria-hidden="true" />Return to previous image</button>
            </div>
          </div>

          <div class="tabs mt" role="tablist">
            {#each tabs as [id, label] (id)}
              <button role="tab" aria-selected={tab === id} class:active={tab === id} onclick={() => openTab(id)}>{label}</button>
            {/each}
          </div>

          {#if tab === 'overview'}
            <div class="grid">
              <div class="field">
                <label for="img">Image</label>
                <input id="img" class="mono" bind:value={form.image} disabled={svc.build || lockedOut} />
              </div>
              <div class="field">
                <label for="rp">Restart policy</label>
                <select id="rp" bind:value={form.restart} disabled={lockedOut}>
                  {#each restartPolicies as p (p)}<option value={p}>{p || '(not set: no)'}</option>{/each}
                </select>
              </div>
            </div>
            <h4>Containers</h4>
            {#if svc.containers.length}
              <div class="table-wrap">
                <table>
                  <thead><tr><th>Name</th><th>State</th><th>Ports</th><th>Networks</th></tr></thead>
                  <tbody>
                    {#each svc.containers as c (c.id)}
                      <tr>
                        <td class="mono small">{c.name}</td>
                        <td><span class="badge {c.state === 'running' ? 'ok' : 'error'}">{c.state}</span> <span class="muted small">{c.status}</span>{#if c.health && c.health !== 'none'} <span class="badge {c.health === 'healthy' ? 'ok' : 'warn'}">{c.health}</span>{/if}</td>
                        <td class="mono small">{c.ports.join(', ') || '—'}</td>
                        <td class="small">{c.networks.join(', ')}{#if c.routable} <span class="badge ok" title="Reachable by Caddy: can be published with a route">routable</span>{/if}</td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            {:else}
              <p class="muted">No container: deploy the stack to create it.</p>
            {/if}
          {:else if tab === 'logs'}
            {#if logChoices.length > 1}
              <div class="field">
                <select bind:value={logsFrom} aria-label="Container">
                  <option value="">All {svc.containers.length} containers</option>
                  {#each logChoices as c (c)}<option value={c}>{c}</option>{/each}
                </select>
              </div>
            {/if}
            <LiveLog path={logsFrom ? `/api/containers/${logsFrom}/logs/live` : `${base}/services/${encodeURIComponent(selected)}/logs/live`}
              name={logsFrom || selected} who={!logsFrom && logChoices.length > 1 ? 'container' : ''} container={logsFrom || (logChoices.length === 1 ? logChoices[0] : '')} />
          {:else if tab === 'metrics'}
            <ServiceGraphs path={`${base}/services/${encodeURIComponent(selected)}/measurements`} stack={name} onservice={(service) => showTab(service, 'metrics')} />
          {:else if tab === 'env'}
            {#if long.has('environment')}
              <div class="alert warning">The environment is written in a form this editor cannot change: edit it in compose.yaml.</div>
            {/if}
            <p class="muted small">Values are stored in compose.yaml. For secrets, tick “.env” and put the value in the stack's .env (encrypted at rest).</p>
            <EnvEditor bind:vars={form.environment} disabled={long.has('environment') || lockedOut} />
          {:else if tab === 'mounts'}
            <MountsEditor {volumeChanges} bind:shares={form.shares} envFileReaders={summary.env_file_readers} service={selected} user={svc?.user} bind:mounts={form.mounts} bind:error={wrongMount} declared={summary.volumes} {dockerVolumes} bindRoots={summary.bind_roots} disabled={lockedOut} />
          {:else if tab === 'network'}
            <div class="grid">
              <div class="field">
                <span class="label">Networks</span>
                {#if long.has('networks')}<div class="alert warning">Networks use the long syntax: edit them in compose.yaml.</div>{/if}
                <ListEditor bind:items={form.networks} placeholder="default" addLabel="Add network" disabled={long.has('networks') || lockedOut} suggestions={['default', ...networkNames]} />
                <div class="help small muted">To publish the service with a route, attach it to <code>marineris-apps</code> (declared as an external network) or let the Routes page attach it.</div>
              </div>
              <div class="field">
                <span class="label">Published ports</span>
                {#if long.has('ports')}<div class="alert warning">Ports use the long syntax: edit them in compose.yaml.</div>{/if}
                <ListEditor bind:items={form.ports} placeholder="127.0.0.1:8080:80" addLabel="Add port" disabled={long.has('ports') || lockedOut} />
                <div class="help small muted">Usually not needed: routes reach the container directly. A published port bypasses Caddy, Authelia and CrowdSec.</div>
              </div>
            </div>
          {:else if tab === 'labels'}
            {#if long.has('labels')}
              <div class="alert warning">The labels are written in a form this editor cannot change: edit them in compose.yaml.</div>
            {/if}
            <p class="muted small">Docker labels of the service's containers. Start typing <code>io.marineris</code> for the ones Marineris reads.</p>
            <EnvEditor bind:vars={form.labels} unsetOption={false} suggestions={labelSuggestions} keyPlaceholder="io.marineris.main" addLabel="Add label" disabled={long.has('labels') || lockedOut} />
          {:else if tab === 'icon'}
            <div class="row">
              <AppIcon src={svc.icon} name={svc.name} size={64} />
              <div class="muted small">
                {#if svc.icon_source === 'custom'}The routes to this service show this icon too, unless they have one of their own.{:else}No icon yet: initials are shown.{/if}
                {#if svc.main}<div>This is the stack's main service: its icon represents the stack.</div>
                {:else}<div>To use it for the stack, add the label <code>io.marineris.main</code> = <code>true</code> in the Labels tab.</div>{/if}
              </div>
            </div>
            <div class="tabs mt">
              <button class:active={iconMode === 'name'} onclick={() => (iconMode = 'name')}>By name</button>
              <button class:active={iconMode === 'url'} onclick={() => (iconMode = 'url')}>From a URL</button>
              <button class:active={iconMode === 'upload'} onclick={() => (iconMode = 'upload')}>Upload</button>
            </div>
            {#if iconMode === 'name'}
              <div class="field"><label for="in">Icon name (<a href="https://dashboardicons.com" target="_blank" rel="noopener noreferrer">dashboard-icons</a>)</label><input id="in" bind:value={iconName} placeholder="jellyfin" /></div>
            {:else if iconMode === 'url'}
              <div class="field"><label for="iu">Image URL</label><input id="iu" bind:value={iconURL} placeholder="https://…/icon.png" /></div>
            {:else}
              <input type="file" accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml,image/x-icon" onchange={pickIconFile} aria-label="Icon file" />
            {/if}
            <p class="muted small">The image is downloaded once by the server and served by Marineris: browsers never load it from elsewhere.</p>
            <div class="row end">
              {#if svc.icon_source === 'custom'}<button onclick={() => run('icon', () => del(`${base}/icons/${encodeURIComponent(selected)}`), 'Icon removed')} title="Remove this icon (initials are shown, here and on the routes that follow it)">Remove icon</button>{/if}
              <button class="primary" onclick={saveIcon} disabled={!!busy} title="Download or upload the chosen icon for this service">Set icon</button>
            </div>
          {:else if tab === 'terminal'}
            <div class="alert">
              <strong>Coming in Phase 3.</strong> A terminal in the browser needs Docker's <code>exec</code> API, which the socket proxy refuses
              today on purpose; it will come with its own audit trail and step-up confirmation. Meanwhile, over SSH:
              <pre class="mt">docker exec -it {svc.containers[0]?.name || `${name}-${svc.name}-1`} sh</pre>
            </div>
          {/if}

          {#if !lockedOut && ['overview', 'env', 'mounts', 'network', 'labels'].includes(tab)}
            <div class="row end mt">
              {#if dirty}<span class="muted small">Unsaved changes</span>{/if}
              <button onclick={resetForm} disabled={!dirty || !!busy} title="Discard the changes made in this form">Reset</button>
              <button onclick={() => saveService(false)} disabled={!dirty || off} title="Save into compose.yaml; the container keeps running as it is until you recreate it">Save</button>
              <button class="primary" onclick={() => saveService(true)} disabled={!dirty || off} title="Save into compose.yaml and recreate this service's container with the change">{busy === 'save' ? 'Applying…' : 'Save & recreate'}</button>
            </div>
          {/if}
        {/if}
      </section>
    </div>
    <UpdateDialog bind:open={askOpen} stack={name} services={summary.services} service={ask.service} returning={ask.returning} onconfirm={() => startUpdate(ask)} />
  {:else if !error}
    <p class="muted">Loading…</p>
  {/if}
</div>

<AcceptDialog bind:open={acceptOpen} {stack} deploys={!!afterAccept} onaccepted={accepted} onchanged={loadStack} />

<Modal bind:open={deleteOpen} title="Delete stack">
  {#if stack?.reserved}
    <p>This removes <strong>{name}</strong> from the list and deletes its files. No container or volume is touched.</p>
  {:else}
    <p>This stops and removes the containers of <strong>{name}</strong> and deletes its files.</p>
    <DeleteVolumes stack={name} bind:checked={deleteVolumes} />
  {/if}
  <div class="field">
    <label for="dc">Type the stack name to confirm</label>
    <input id="dc" bind:value={deleteConfirm} autocomplete="off" />
  </div>
  {#snippet actions()}
    <button onclick={() => (deleteOpen = false)}>Cancel</button>
    <button class="danger" disabled={updating || deleteConfirm !== name} onclick={doDelete}>Delete</button>
  {/snippet}
</Modal>

<Modal bind:open={renameOpen} title="Rename stack">
  <form id="rename-form" class="stack" onsubmit={doRename}>
    {#if renameError}<div class="alert error">{renameError}</div>{/if}
    <div class="field">
      <label for="rn">New name</label>
      <input id="rn" bind:value={newName} autocomplete="off" pattern="[a-z0-9][a-z0-9_\-]*" />
      <div class="help">Lowercase letters, digits, "-" and "_".</div>
    </div>
    {#if deployed}
      <p class="muted small">
        The stack is running: it is stopped and started again under its new name (a short interruption). Its volumes keep their data, and routes
        to its containers follow the new container names.
      </p>
    {/if}
  </form>
  {#snippet actions()}
    <button onclick={() => (renameOpen = false)}>Cancel</button>
    <button class="primary" type="submit" form="rename-form" disabled={off || !newName.trim() || newName.trim() === name}>{busy === 'rename' ? 'Renaming…' : 'Rename'}</button>
  {/snippet}
</Modal>

<style>
  .outdated {
    display: grid;
    gap: 0.6rem;
    margin-bottom: 1rem;
    white-space: normal;
  }
  .outdated > button {
    justify-self: start;
  }
  .outdated > details {
    min-width: 0;
  }
  .mount-failure {
    flex: 1 1 18rem; /* on a phone, its button goes under it */
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .skipped {
    margin: 0.2rem 0 0;
    max-width: 60ch;
  }
  .stored {
    margin: 0.6rem 0 0;
    max-height: 20rem;
  }
</style>
