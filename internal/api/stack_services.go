package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/icons"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updatecheck"
	"github.com/photonring/marineris-server/internal/updates"
	"github.com/photonring/marineris-server/internal/validate"
)

// Status of a service or a stack, from its containers.
const (
	stateRunning     = "running"
	stateStarting    = "starting"
	stateUnhealthy   = "unhealthy"
	statePartial     = "partial"
	stateStopped     = "stopped"
	stateNotDeployed = "not_deployed"
)

// containersState sums up the state of a set of containers.
func containersState(cs []docker.Container) string {
	if len(cs) == 0 {
		return stateNotDeployed
	}
	running := 0 // or about to: Docker starts again those that end
	state := stateRunning
	for _, c := range cs {
		if c.State == "running" || c.State == "restarting" {
			running++
		}
		switch {
		case c.Health == "unhealthy":
			state = stateUnhealthy
		case c.Health == "starting" || c.State == "restarting":
			if state == stateRunning {
				state = stateStarting
			}
		}
	}
	switch {
	case running == 0:
		return stateStopped
	case running < len(cs) && state == stateRunning:
		return statePartial
	}
	return state
}

type serviceView struct {
	stacks.Service
	Main       bool               `json:"main"`
	Icon       string             `json:"icon"`
	IconSource string             `json:"icon_source"` // "" or "custom"
	State      string             `json:"state"`
	Containers []docker.Container `json:"containers"`
	// Check is whether it has an Update available; null without a container.
	Check *updatecheck.State `json:"update_check"`
	// Previous is the image it can return to; null without one.
	Previous *updates.PreviousImage `json:"previous_image"`
	// Automatic: it is chosen for Automatic updates, which a Pinned one never is.
	Automatic bool `json:"automatic"`
	Pinned    bool `json:"pinned"`
	// Followers are the services with a container that share its network, IPC or
	// PID namespace, directly or not: what recreates or restarts it does the same
	// to them.
	Followers []string `json:"followers"`
}

type stackSummary struct {
	Main     string        `json:"main"`
	Icon     string        `json:"icon"`
	State    string        `json:"state"`
	Services []serviceView `json:"services"`
	// For the mounts editor: volumes declared in the file, and where bind
	// mounts may come from besides the stack's folder.
	Volumes []string `json:"volumes"`
	// Shares are those of the volumes that are Network shares.
	Shares []stacks.ShareView `json:"shares"`
	// EnvFileReaders are the services that receive the whole of .env, the passwords of
	// the shares included.
	EnvFileReaders []string `json:"env_file_readers"`
	// VolumeChanges are the volumes that Docker has otherwise than the file says.
	VolumeChanges []volumeChange `json:"volume_changes"`
	BindRoots     []string       `json:"bind_roots"`
	// PendingChanges: the file is not known to be the one the containers were made
	// from (Stack.PendingChanges).
	PendingChanges bool `json:"pending_changes"`
	// Update is the Update that runs, or the last one; null when there was none.
	Update *updateView `json:"update"`
	// AutomaticFailure is the last Automatic update that failed, until it is closed
	// or an Update succeeds; null without one.
	AutomaticFailure *updateView `json:"automatic_failure"`
	// Alerts is its mark, absent without an open Alert about it.
	Alerts *stackMark `json:"alerts,omitempty"`
	// UpdateAvailable: one of the services has an Update available.
	UpdateAvailable bool      `json:"update_available"`
	LastCheck       checkView `json:"last_check"`
	// UpdateProblem is what keeps every stack from being updated (updateProblem).
	UpdateProblem string `json:"update_problem,omitempty"`
	// MayChooseAutomatic: the caller may change which services are Automatic.
	MayChooseAutomatic bool `json:"may_choose_automatic"`
	// AutomaticSkipped is why the services chosen are not updated automatically
	// for now (automaticSkipped).
	AutomaticSkipped string `json:"automatic_skipped,omitempty"`
}

// stackServices describes the services of a stack: definition, containers,
// status and icon. The main service (whose icon is the stack's) is the one
// labelled io.marineris.main, else the first one published by a route, else
// the first one of the file.
func (s *Server) stackServices(ctx context.Context, st *store.Stack, containers []docker.Container) (stackSummary, error) {
	sum := stackSummary{Services: []serviceView{}, Shares: []stacks.ShareView{}, Volumes: stacks.TopVolumes([]byte(st.Compose)), EnvFileReaders: stacks.EnvFileReaders([]byte(st.Compose)), BindRoots: []string{},
		PendingChanges: st.PendingChanges(hasContainers(containers, st.Name))}
	if s.Stacks != nil {
		sum.BindRoots = s.Stacks.BindRoots()
	}
	defs, err := stacks.Services([]byte(st.Compose))
	if err != nil {
		return sum, badRequest(err.Error())
	}
	iconVersions, err := s.Store.ImageVersions(ctx, store.ImageService)
	if err != nil {
		return sum, err
	}
	routes, err := s.Store.ListRoutes(ctx)
	if err != nil {
		return sum, err
	}
	routed := map[string]bool{} // containers published by a route
	for _, rt := range routes {
		if rt.Kind == store.RouteContainer {
			routed[rt.Target.Container] = true
		}
	}
	firstRouted := ""
	for _, def := range defs {
		v := serviceView{Service: def, Containers: []docker.Container{}, Followers: []string{}}
		for _, c := range containers {
			if c.Stack == st.Name && c.Service == def.Name {
				v.Containers = append(v.Containers, c)
			}
		}
		v.State = containersState(v.Containers)
		key := st.Name + "/" + def.Name
		if t, ok := iconVersions[key]; ok {
			// It ends as hubIcon does: the Stacks page shows an icon per stack.
			v.Icon = "/api/stacks/" + st.Name + "/icons/" + def.Name + "/image?v=" + strconv.FormatInt(t.UnixNano(), 36)
			v.IconSource = "custom"
		}
		for _, c := range v.Containers {
			if routed[c.Name] && firstRouted == "" {
				firstRouted = def.Name
			}
		}
		if def.Main() && sum.Main == "" {
			sum.Main = def.Name
		}
		sum.Services = append(sum.Services, v)
	}
	if sum.Main == "" {
		sum.Main = firstRouted
	}
	if sum.Main == "" && len(defs) > 0 {
		sum.Main = defs[0].Name
	}
	var all []docker.Container
	for i := range sum.Services {
		v := &sum.Services[i]
		v.Main = v.Name == sum.Main
		if v.Main {
			sum.Icon = v.Icon
		}
		all = append(all, v.Containers...)
	}
	sum.State = containersState(all)
	if sum.State == stateRunning || sum.State == stateStarting {
		// Services without any container (not started yet) make it partial.
		for _, v := range sum.Services {
			if len(v.Containers) == 0 {
				sum.State = statePartial
			}
		}
	}
	return sum, nil
}

// askContainers lists the containers, none without Docker.
func (s *Server) askContainers(ctx context.Context) ([]docker.Container, error) {
	if s.Docker == nil {
		return nil, nil
	}
	return s.Docker.List(ctx)
}

// listContainers is askContainers for what does without Docker: no container
// when it fails.
func (s *Server) listContainers(ctx context.Context) []docker.Container {
	cs, err := s.askContainers(ctx)
	if err != nil {
		return nil
	}
	return cs
}

func (s *Server) handleStackServices(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	st, err := s.Store.GetStack(ctx, r.PathValue("name"))
	if err != nil {
		return err
	}
	cs := s.listContainers(ctx)
	sum, err := s.stackServices(ctx, st, cs)
	if err != nil {
		return err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return err
	}
	if sum.Shares, err = stacks.Shares([]byte(st.Compose), []byte(env)); err != nil {
		return badRequest(err.Error())
	}
	// Before the states: those of a check that ends in between are then shown
	// as still running, and asked for again.
	if sum.LastCheck, err = s.lastCheck(ctx); err != nil {
		return err
	}
	checks, err := s.checkStates(ctx, []*store.Stack{st}, cs)
	if err != nil {
		return err
	}
	sum.UpdateAvailable = anyAvailable(checks[st.Name])
	var previous map[string]updates.PreviousImage
	if s.updates != nil {
		if previous, err = s.updates.PreviousImages(ctx, st.Name, cs); err != nil {
			return err
		}
	}
	s.addFollowers(ctx, st, sum.Services)
	sum.VolumeChanges = s.volumeChanges(ctx, st)
	for i := range sum.Services {
		if state, known := checks[st.Name][sum.Services[i].Name]; known {
			sum.Services[i].Check = &state
		}
		if p, ok := previous[sum.Services[i].Name]; ok {
			sum.Services[i].Previous = &p
		}
	}
	if sum.Update, err = s.stackUpdate(ctx, st.Name); err != nil {
		return err
	}
	failures, err := s.Store.AutomaticFailures(ctx)
	if err != nil {
		return err
	}
	for _, u := range failures {
		if u.Stack == st.Name {
			sum.AutomaticFailure = viewUpdate(u)
		}
	}
	marks, err := s.stackMarks(ctx)
	if err != nil {
		return err
	}
	sum.Alerts = marks[st.Name]
	sum.UpdateProblem = s.updateProblem(ctx)
	if err := s.showAutomatic(ctx, rc, st, &sum); err != nil {
		return err
	}
	return ok(w, sum)
}

// lookupService returns a stack and checks that it defines the service. stack
// is storedStack, changeableStack or actionableStack.
func (s *Server) lookupService(ctx context.Context, r *http.Request, stack stackLoader) (*store.Stack, string, error) {
	st, err := stack(ctx, r)
	if err != nil {
		return nil, "", err
	}
	svc, err := serviceOf(st, r)
	return st, svc, err
}

// serviceOf returns the service of the request, which the stack has to define.
func serviceOf(st *store.Stack, r *http.Request) (string, error) {
	name := r.PathValue("service")
	defs, err := stacks.Services([]byte(st.Compose))
	if err != nil {
		return "", badRequest(err.Error())
	}
	for _, d := range defs {
		if d.Name == name {
			return name, nil
		}
	}
	return "", &Error{Status: http.StatusNotFound, Code: "not_found", Message: "no such service in this stack"}
}

// handleServiceUpdate changes one service of a stack's compose file (the
// fields the UI's tabs edit) and, with deploy, recreates that service.
func (s *Server) handleServiceUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	var req struct {
		stacks.ServiceEdit
		Deploy bool `json:"deploy"`
		// Version is that of the file the form was filled from, if it is to be
		// the one that changes.
		Version string `json:"version"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	st, end, err := s.stackToChange(ctx, r, rc, s.changeableStack)
	if err != nil {
		return err
	}
	defer end()
	svc, err := serviceOf(st, r)
	if err != nil {
		return err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return err
	}
	if req.Version != "" && req.Version != stackVersion(st.Compose, env) {
		return errStackChanged
	}
	compose, nextEnv, err := stacks.EditService([]byte(st.Compose), []byte(env), svc, req.ServiceEdit)
	var refused *stacks.FieldError
	if errors.As(err, &refused) {
		return &Error{Status: http.StatusBadRequest, Code: "invalid", Message: refused.Message, Details: map[string]string{"field": refused.Field}}
	}
	if err != nil {
		return badRequest(err.Error())
	}
	sealed := st.Env
	if string(nextEnv) != env { // the password of a share
		env = string(nextEnv)
		if sealed, err = s.sealEnv(st.Name, env); err != nil {
			return err
		}
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return err
	}
	review, err := s.reviewStack(ctx, st.Name, string(compose), env, accepted)
	if err != nil {
		return badRequest(err.Error())
	}
	if err := review.Refusal(); err != nil {
		return err
	}
	pending := s.pendingChanges(ctx, st) // besides this one
	st, automaticOff, err := s.saveStack(ctx, st, string(compose), sealed, review)
	if err != nil {
		return err
	}
	s.audit(r, rc, "stack.service.update", st.Name+"/"+svc, true, "")
	// Saved all the same when it waits for the Owner: the answer says so.
	deploy, sharesChanged := req.Deploy && review.Err() == nil, false
	if deploy {
		err := s.deploy(r, rc, deployment{st: st, service: svc, pending: pending})
		if sharesChanged = isAboutShares(err); sharesChanged {
			deploy = false
		} else if err != nil {
			return err
		}
	}
	view := s.stackView(ctx, st, env, review)
	view.AutomaticOff = automaticOff
	return ok(w, struct {
		stackView
		Deployed bool `json:"deployed"`
		// SharesChanged: saved, and not recreated because of a changed Network
		// share. Recreating the service asks, or says why it cannot be.
		SharesChanged bool `json:"shares_changed,omitempty"`
	}{view, deploy, sharesChanged})
}

// pendingChanges is Stack.PendingChanges, without the containers at hand.
func (s *Server) pendingChanges(ctx context.Context, st *store.Stack) bool {
	return st.PendingChanges(hasContainers(s.listContainers(ctx), st.Name))
}

func hasContainers(cs []docker.Container, stack string) bool {
	return slices.ContainsFunc(cs, func(c docker.Container) bool { return c.Stack == stack })
}

// deployment gives containers to a stack from the file it has in the store. The
// caller has the stack's turn, and read or stored st in it.
type deployment struct {
	st *store.Stack
	// service is the only one recreated (Manager.Recreate); "" deploys the stack.
	service string
	// pending: the stack has changes that service may not be the only one to
	// need; it then still has them afterwards, unless every service was recreated.
	pending bool
	// renamed: the stack was just taken down under its former name, and attached
	// are those of its containers to put back on the apps network. It has no
	// container a follower could be cut off from, and the audit log says that it
	// was renamed: only a failure is added.
	renamed  bool
	attached []string
	// confirmed are the changed Network shares to make again.
	confirmed *stacks.ShareChanges
}

// audited is what the audit log calls a deployment.
func (d deployment) audited() (action, target string) {
	if d.service != "" {
		return "stack.recreate", d.st.Name + "/" + d.service
	}
	return "stack.deploy", d.st.Name
}

// deploy does a deployment, then recreates the services that share a namespace
// of one it replaced (updates.Followers).
func (s *Server) deploy(r *http.Request, rc *reqCtx, d deployment) error {
	ctx, st := context.WithoutCancel(r.Context()), d.st
	def, err := s.definitionOf(st)
	if err != nil {
		return err
	}
	shares, err := s.sharesToRecreate(ctx, r, rc, d, def)
	if err != nil {
		return err
	}
	var followers *updates.Followers
	if !d.renamed {
		if followers, err = s.followersBefore(ctx, def); err != nil {
			return err
		}
	}
	action, target := d.audited()
	downloaded := s.downloading(ctx, st)
	var with []string // recreated because they use the same shares
	switch {
	case len(shares.Shares) > 0:
		with, err = s.recreateShares(ctx, r, rc, def, d.service, shares)
	case d.service == "":
		err = s.Stacks.Deploy(ctx, st.Name, def.Compose, def.Env, def.Accepted)
	default:
		err = s.Stacks.Recreate(ctx, st.Name, def.Compose, def.Env, def.Accepted, []string{d.service})
	}
	var followed []string
	var left error                            // of the followers: what was asked is done
	if err == nil || len(shares.Shares) > 0 { // some may have new containers though one failed
		followed, left = followers.Recreate(ctx, err != nil)
	}
	downloaded(ctx)
	if err != nil || !d.renamed {
		s.audit(r, rc, action, target, err == nil && left == nil, recreatedToo(slices.Concat(with, followed), errors.Join(err, left)))
	}
	if err != nil {
		return dockerErr(errors.Join(err, left))
	}
	var services []string // every one
	recreated := append([]string{d.service}, with...)
	if d.service != "" && d.pending && slices.ContainsFunc(serviceNames(st.Compose), func(name string) bool {
		return !slices.Contains(recreated, name) && !slices.Contains(followed, name)
	}) {
		services = recreated
	}
	if err := s.markApplied(ctx, st, services, followed); err != nil {
		return err
	}
	s.fetchServiceIcons(st)
	s.attachAgain(ctx, st.Name, d.attached)
	return leftBehind(left)
}

// handleServiceAction starts, stops or restarts the containers of a service,
// or recreates it.
func (s *Server) handleServiceAction(action string) func(http.ResponseWriter, *http.Request, *reqCtx) error {
	return func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
		if err := s.requireStacks(); err != nil {
			return err
		}
		if err := s.requireDocker(); err != nil {
			return err
		}
		var confirmed *stacks.ShareChanges
		if action == "recreate" {
			var err error
			if confirmed, err = confirmedShares(r); err != nil {
				return err
			}
		}
		ctx := context.WithoutCancel(r.Context())
		end, err := s.changingStack(r.Context(), r.PathValue("name"))
		if err != nil {
			return err
		}
		defer end()
		st, svc, err := s.lookupService(ctx, r, s.actionableStack)
		if err != nil {
			return err
		}
		if action == "recreate" {
			if err := s.deploy(r, rc, deployment{st: st, service: svc, pending: s.pendingChanges(ctx, st), confirmed: confirmed}); err != nil {
				return err
			}
			return ok(w, map[string]bool{"ok": true})
		}
		cs, err := s.Docker.List(ctx)
		if err != nil {
			return dockerErr(err)
		}
		n := 0
		for _, c := range cs {
			if c.Stack != st.Name || c.Service != svc {
				continue
			}
			n++
			err := s.Docker.Action(ctx, c.Name, action)
			s.audit(r, rc, "container."+action, c.Name, err == nil, errString(err))
			if err != nil {
				return dockerErr(err)
			}
		}
		if n == 0 {
			return &Error{Status: http.StatusConflict, Code: "not_deployed", Message: "the service has no container: deploy the stack first"}
		}
		if startsAgain(cs, action, func(c docker.Container) bool { return c.Stack == st.Name && c.Service == svc }) {
			if err := s.restartFollowers(ctx, r, rc, st, cs, []string{svc}); err != nil {
				return err
			}
		}
		return ok(w, map[string]bool{"ok": true})
	}
}

// handleStackRestart restarts every container of a stack.
func (s *Server) handleStackRestart(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	end, err := s.changingStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	st, err := s.actionableStack(ctx, r)
	if err != nil {
		return err
	}
	cs, err := s.Docker.List(ctx)
	if err != nil {
		return dockerErr(err)
	}
	for _, c := range s.ownInOrder(ctx, st, cs) {
		if err := s.Docker.Action(ctx, c.Name, "restart"); err != nil {
			s.audit(r, rc, "stack.restart", st.Name, false, err.Error())
			return dockerErr(err)
		}
	}
	s.audit(r, rc, "stack.restart", st.Name, true, "")
	return ok(w, map[string]bool{"ok": true})
}

// --- Service icons -----------------------------------------------------------

func (s *Server) handleServiceIcon(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	st, svc, err := s.lookupService(ctx, r, s.storedStack)
	if err != nil {
		return err
	}
	im, err := s.Store.GetImage(ctx, store.ImageService, st.Name+"/"+svc)
	if err != nil {
		return err
	}
	serveImage(w, im)
	return nil
}

func (s *Server) handleServiceIconSet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		Data string `json:"data"` // base64
		URL  string `json:"url"`
		Name string `json:"name"` // dashboard-icons slug
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	st, svc, err := s.lookupService(ctx, r, s.changeableStack)
	if err != nil {
		return err
	}
	var ct string
	var data []byte
	switch {
	case req.Data != "":
		if ct, data, err = decodeImage(req.Data); err != nil {
			return err
		}
	case req.URL != "" || req.Name != "":
		ref := req.URL
		if req.Name != "" {
			ref = req.Name
		}
		if ct, data, err = s.fetchIcon(ctx, ref); err != nil {
			return err
		}
	default:
		return badRequest("give data, url or name")
	}
	if err := s.Store.SetImage(ctx, store.ImageService, st.Name+"/"+svc, ct, data); err != nil {
		return err
	}
	s.audit(r, rc, "stack.service.icon", st.Name+"/"+svc, true, ct)
	return ok(w, map[string]any{"ok": true, "content_type": ct})
}

func (s *Server) handleServiceIconDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	st, svc, err := s.lookupService(ctx, r, s.changeableStack)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteImage(ctx, store.ImageService, st.Name+"/"+svc); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

// fetchIcon downloads an icon from an https URL or a dashboard-icons name.
func (s *Server) fetchIcon(ctx context.Context, ref string) (string, []byte, error) {
	ref = strings.TrimSpace(ref)
	if s.Icons == nil {
		return "", nil, &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "icon download is disabled"}
	}
	u := ref
	if !strings.Contains(ref, "://") {
		var err error
		if u, err = icons.SlugURL(ref); err != nil {
			return "", nil, fieldError("name", err.Error())
		}
	}
	fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ct, data, err := s.Icons.Fetch(fctx, u)
	if err != nil {
		return "", nil, &Error{Status: http.StatusBadGateway, Code: "icon_fetch", Message: err.Error()}
	}
	return ct, data, nil
}

// fetchServiceIcons gives an icon to the services of a stack that have none,
// in the background: the one named by their io.marineris.icon label, else
// the dashboard-icons icon named after their image ("jellyfin/jellyfin" →
// "jellyfin"). Failures are ignored: the UI shows initials instead.
func (s *Server) fetchServiceIcons(st *store.Stack) {
	if s.Icons == nil {
		return
	}
	defs, err := stacks.Services([]byte(st.Compose))
	if err != nil {
		return
	}
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		have, err := s.Store.ImageVersions(ctx, store.ImageService)
		if err != nil {
			return
		}
		for _, d := range defs {
			key := st.Name + "/" + d.Name
			if _, ok := have[key]; ok {
				continue
			}
			ref := d.Icon()
			if ref == "" {
				ref = icons.SuggestSlug(d.Image)
			}
			if ref == "" {
				continue
			}
			ct, data, err := s.fetchIcon(ctx, ref)
			if err != nil {
				s.Log.Debug("no icon for service", "service", key, "icon", ref, "err", err)
				continue
			}
			if err := s.Store.SetImage(ctx, store.ImageService, key, ct, data); err != nil {
				s.Log.Warn("storing a service icon failed", "service", key, "err", err)
			}
		}
	}()
}

// handleStackRename renames a stack. A deployed stack is taken down and
// deployed again under its new name; its volumes keep their data (their
// current names are written into the file) and routes to its containers
// follow the new container names, stopped or not.
func (s *Server) handleStackRename(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	st, end, err := s.stackToChange(ctx, r, rc, s.actionableStack)
	if err != nil {
		return err
	}
	defer end()
	oldName, newName := st.Name, strings.TrimSpace(req.Name)
	if err := validate.StackName(newName); err != nil {
		return fieldError("name", err.Error())
	}
	if newName == oldName {
		return ok(w, map[string]string{"name": newName})
	}
	if err := s.Stacks.CheckName(ctx, newName); errors.Is(err, stacks.ErrOwnProject) {
		return fieldError("name", err.Error())
	} else if err != nil {
		return err
	}
	if _, err := s.Store.GetStack(ctx, newName); err == nil {
		return &Error{Status: http.StatusConflict, Code: "conflict", Message: "a stack named " + newName + " already exists"}
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return err
	}
	// Without an answer, a stack that runs would not be deployed again.
	cs, err := s.askContainers(ctx)
	if err != nil {
		return dockerErr(err)
	}
	var own []docker.Container
	for _, c := range cs {
		if c.Stack == oldName {
			own = append(own, c)
		}
	}
	deployed := len(own) > 0
	mayHaveVolumes := deployed || st.DeployedAt != nil // a stopped stack has some too
	compose, err := s.Stacks.PinVolumes(ctx, oldName, []byte(st.Compose), mayHaveVolumes)
	if err != nil {
		return dockerErr(err)
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return err
	}
	review, err := s.reviewStack(ctx, newName, string(compose), env, accepted)
	if err != nil {
		return badRequest(err.Error())
	}
	// Its volumes are still those of the stack it is about to stop being.
	review = stacks.NewReview(slices.DeleteFunc(review.Findings, func(v stacks.Violation) bool { return v.VolumeOf == oldName }), accepted)
	if err := review.Err(); err != nil {
		return err
	}
	accepted = stacks.KeepAccepted(review.Findings, accepted)
	next := *st
	next.Name, next.Compose = newName, string(compose)
	if next.Env, err = s.sealEnv(newName, env); err != nil {
		return err
	}
	if next.Acceptances, err = s.sealAcceptances(newName, accepted); err != nil {
		return err
	}
	follow, err := s.renamedContainers(ctx, st, &next, env, cs)
	if err != nil {
		return err
	}
	if next.FormerVolumes, err = s.Stacks.FormerVolumes(ctx, s.asStored(st), mayHaveVolumes); err != nil {
		return dockerErr(err)
	}
	defer s.services.Changing(newName)()
	// Without a container too: a stopped stack still has volumes to take along.
	if err := s.Stacks.Move(ctx, oldName, newName); err != nil {
		return dockerErr(err)
	}
	rerouted, err := s.renameStack(ctx, st, &next, follow)
	if err != nil {
		// It keeps its name: so does what its next deployment needs.
		if berr := s.Stacks.Move(ctx, newName, oldName); berr != nil {
			s.Log.Error("giving a stack its volumes back failed", "stack", oldName, "err", berr)
		}
		return err
	}
	// Before the deployment: from then on, the containers of that name are its own.
	if err := s.Measurements.RenameProject(ctx, oldName, newName); err != nil {
		s.Log.Error("the measurements of a stack did not follow its new name", "stack", newName, "former", oldName, "err", err)
	}
	if err := s.Stacks.Remove(oldName); err != nil {
		s.Log.Warn("removing the old stack folder failed", "stack", oldName, "err", err)
	}
	s.audit(r, rc, "stack.rename", oldName, true, "renamed to "+newName)
	// Route icons linked to the stack or its services follow it.
	if links, err := s.Store.ListRoutes(ctx); err == nil {
		for _, rt := range links {
			if l := rt.Hub.IconLink; l == oldName || strings.HasPrefix(l, oldName+"/") {
				if err := s.Store.SetRouteIconLink(ctx, rt.ID, newName+strings.TrimPrefix(l, oldName)); err != nil {
					return err
				}
			}
		}
	}
	// Whatever comes of the deployment, which goes on without it.
	var unapplied error
	if rerouted {
		unapplied = s.commit(ctx, rc, "stack "+oldName+" renamed to "+newName, affectsCaddy, nil)
	}
	if deployed {
		var attached []string
		for _, c := range own {
			if c.Routable {
				attached = append(attached, follow(c.Name))
			}
		}
		if err := s.deploy(r, rc, deployment{st: &next, renamed: true, attached: attached}); err != nil {
			return err
		}
	}
	if unapplied != nil {
		return unapplied
	}
	return ok(w, map[string]string{"name": newName})
}

// handleStackStart starts the stopped containers of a stack.
func (s *Server) handleStackStart(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	end, err := s.changingStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	st, err := s.actionableStack(ctx, r)
	if err != nil {
		return err
	}
	cs, err := s.Docker.List(ctx)
	if err != nil {
		return dockerErr(err)
	}
	n := 0
	var started []string
	for _, c := range s.ownInOrder(ctx, st, cs) {
		if c.State != "running" {
			n++
			started = append(started, c.Service)
			if err := s.Docker.Action(ctx, c.Name, "start"); err != nil {
				s.audit(r, rc, "stack.start", st.Name, false, err.Error())
				return dockerErr(err)
			}
		}
	}
	s.audit(r, rc, "stack.start", st.Name, true, strconv.Itoa(n)+" containers started")
	if err := s.restartFollowers(ctx, r, rc, st, cs, started); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

// stackIcon is an icon a route can reuse: a stack's (its main service's) or
// a service's own.
type stackIcon struct {
	Stack   string `json:"stack"`
	Service string `json:"service,omitempty"`
	Icon    string `json:"icon"`
}

// handleStackIcons lists the icons a route can link to: those of the
// services, and of the stacks (their main service's).
func (s *Server) handleStackIcons(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	list, err := s.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	cs := s.listContainers(ctx)
	out := []stackIcon{}
	for _, st := range list {
		sum, err := s.stackServices(ctx, st, cs)
		if err != nil {
			continue
		}
		for _, v := range sum.Services {
			if v.IconSource != "custom" {
				continue
			}
			if v.Main {
				out = append(out, stackIcon{Stack: st.Name, Icon: v.Icon})
			}
			out = append(out, stackIcon{Stack: st.Name, Service: v.Name, Icon: v.Icon})
		}
	}
	return ok(w, out)
}

// MoveRouteIconsToServices runs once (Marineris 0.1.3): before, a route kept
// its own copy of its app's icon and a service without an icon showed its
// route's. Now services own their icons and routes follow them, so the icon
// of a route to a stack's container moves to that service when the service
// has none, and the route follows it. Routes whose service already has an
// icon keep theirs (a deliberate, different icon). It needs Docker to know
// which service a container belongs to: when Docker is not reachable yet it
// does nothing and is tried again later.
func (s *Server) MoveRouteIconsToServices(ctx context.Context) (bool, error) {
	const task = "route-icons-to-services"
	if done, err := s.Store.Done(ctx, task); err != nil || done {
		return done, err
	}
	if s.Docker == nil {
		return false, nil
	}
	cs, err := s.Docker.List(ctx)
	if err != nil {
		return false, nil //nolint:nilerr // Docker not reachable yet: try later
	}
	byName := map[string]docker.Container{}
	for _, c := range cs {
		byName[c.Name] = c
	}
	have, err := s.Store.ImageVersions(ctx, store.ImageService)
	if err != nil {
		return false, err
	}
	routes, err := s.Store.ListRoutes(ctx)
	if err != nil {
		return false, err
	}
	for _, rt := range routes {
		c, ok := byName[rt.Target.Container]
		if rt.Kind != store.RouteContainer || !rt.Hub.HasIcon || !ok || c.Stack == "" || c.Service == "" {
			continue
		}
		key := c.Stack + "/" + c.Service
		if _, hasIcon := have[key]; hasIcon {
			continue
		}
		if _, err := s.Store.GetStack(ctx, c.Stack); err != nil {
			continue // not a stack managed by Marineris
		}
		ic, err := s.Store.GetRouteIcon(ctx, rt.ID)
		if err != nil {
			return false, err
		}
		if err := s.Store.SetImage(ctx, store.ImageService, key, ic.ContentType, ic.Data); err != nil {
			return false, err
		}
		if err := s.Store.DeleteRouteIcon(ctx, rt.ID); err != nil {
			return false, err
		}
		if err := s.Store.SetRouteIconLink(ctx, rt.ID, ""); err != nil {
			return false, err
		}
		have[key] = time.Now()
		s.Log.Info("route icon moved to its service", "route", rt.Name, "service", key)
	}
	return true, s.Store.MarkDone(ctx, task)
}
