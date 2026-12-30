package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

func containerRef(r *http.Request) (string, error) {
	ref := r.PathValue("id")
	if err := validate.ContainerName(ref); err != nil {
		return "", badRequest("invalid container reference")
	}
	return ref, nil
}

func (s *Server) handleContainerList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	list, err := s.Docker.List(r.Context())
	if err != nil {
		return dockerErr(err)
	}
	seesAll, err := s.seesOverrides(r.Context(), rc)
	if err != nil {
		return err
	}
	type view struct {
		docker.Container
		// LogsHidden: this User may not read its log.
		LogsHidden bool `json:"logs_hidden,omitempty"`
		// UpdateRunning: its stack is being updated, and cannot be changed.
		UpdateRunning bool `json:"update_running,omitempty"`
		// ServicePage: its service has a page, which has its measurements.
		ServicePage bool `json:"service_page,omitempty"`
	}
	updating, err := s.Store.RunningUpdates(r.Context())
	if err != nil {
		return err
	}
	stored, err := s.Store.ListStacks(r.Context())
	if err != nil {
		return err
	}
	pages := servicesWithPage(stored)
	out := make([]view, len(list))
	for i, c := range list {
		out[i] = view{c, !seesAll && s.logMayQuoteOverride(c), updating[c.Stack], !c.System && pages[stackService{c.Stack, c.Service}]}
	}
	return ok(w, out)
}

// logMayQuoteOverride tells the containers whose log is for those who may see
// the Overrides: Caddy and Authelia write parts of their configuration there,
// and so does the short-lived container that validates Authelia's.
func (s *Server) logMayQuoteOverride(c docker.Container) bool {
	return c.Helper || c.Name == "marineris-caddy" || c.Name == s.Config.AutheliaContainer ||
		c.System && (c.Service == configmgr.Caddy || c.Service == configmgr.Authelia)
}

// mayReadLog refuses, and audits, the reading of a log this User may not read.
// c is the container Docker found: a name, an ID or the start of one all lead here.
func (s *Server) mayReadLog(r *http.Request, rc *reqCtx, route string, c docker.Container) error {
	if !s.logMayQuoteOverride(c) {
		return nil
	}
	if allowed, err := s.seesOverrides(r.Context(), rc); err != nil || allowed {
		return err
	}
	s.audit(r, rc, errNotAllowed.Code, route, false, c.Name)
	return &Error{Status: http.StatusForbidden, Code: errNotAllowed.Code,
		Message: "the logs of Caddy and Authelia may quote an Override: only the Owner and Proxy & SSO Administrators read them"}
}

func (s *Server) handleContainerGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	d, err := s.Docker.Inspect(r.Context(), ref)
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, d)
}

func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	// Docker takes a name, an ID or the start of one: decide on the container
	// it finds, and read that one.
	c, err := s.Docker.Inspect(r.Context(), ref)
	if err != nil {
		return dockerErr(err)
	}
	if err := s.mayReadLog(r, rc, "GET /api/containers/{id}/logs", c.Container); err != nil {
		return err
	}
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	logs, err := s.Docker.Logs(r.Context(), c.ID, tail)
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, map[string]string{"logs": logs})
}

// changingContainer is changingStack for the stack a container belongs to, if
// any. It returns the container as it was before its turn.
func (s *Server) changingContainer(ctx context.Context, ref string) (c *docker.Detail, end func(), err error) {
	if c, err = s.Docker.Inspect(ctx, ref); err != nil {
		return nil, nil, dockerErr(err)
	}
	if c.Stack == "" {
		return c, func() {}, nil
	}
	end, err = s.changingStack(ctx, c.Stack)
	return c, end, err
}

func (s *Server) handleContainerAction(action string) func(http.ResponseWriter, *http.Request, *reqCtx) error {
	return func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
		if err := s.requireDocker(); err != nil {
			return err
		}
		ref, err := containerRef(r)
		if err != nil {
			return err
		}
		c, end, err := s.changingContainer(r.Context(), ref)
		if err != nil {
			return err
		}
		defer end()
		ctx := context.WithoutCancel(r.Context())
		// Without a stack of Marineris, nothing says what follows it.
		st, err := s.Store.GetStack(ctx, c.Stack)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		var before []docker.Container
		if st != nil && action != "stop" {
			if before, err = s.Docker.List(ctx); err != nil {
				return dockerErr(err)
			}
		}
		err = s.Docker.Action(ctx, ref, action)
		s.audit(r, rc, "container."+action, ref, err == nil, "")
		if err != nil {
			return dockerErr(err)
		}
		if startsAgain(before, action, func(o docker.Container) bool { return o.ID == c.ID }) {
			if err := s.restartFollowers(ctx, r, rc, st, before, []string{c.Service}); err != nil {
				return err
			}
		}
		return ok(w, map[string]bool{"ok": true})
	}
}

func (s *Server) handleContainerRemove(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	_, end, err := s.changingContainer(r.Context(), ref)
	if err != nil {
		return err
	}
	defer end()
	err = s.Docker.Remove(r.Context(), ref)
	s.audit(r, rc, "container.remove", ref, err == nil, "")
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

// dockerErr turns Docker API errors into user-facing errors. Messages from
// the Docker daemon (and the socket proxy) are shown: they carry no secrets
// and are needed to understand failures.
func dockerErr(err error) error {
	var ae *Error
	var pe *stacks.PolicyError
	if errors.As(err, &ae) || errors.As(err, &pe) || errors.Is(err, stacks.ErrOwnProject) || errors.Is(err, stacks.ErrOwnProjectUnknown) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "No such container") || strings.Contains(msg, "not found"):
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: msg}
	case strings.Contains(msg, "protected") || strings.Contains(msg, "system container"):
		return err
	}
	return &Error{Status: http.StatusBadGateway, Code: "docker", Message: msg}
}

// --- Stacks ----------------------------------------------------------------

type stackView struct {
	*store.Stack
	Env string `json:"env"`
	// Reserved: the stack has the name of Marineris's own Compose project, so
	// it can only be opened and deleted.
	Reserved bool `json:"reserved"`
	// Version identifies the file and the .env shown: accepting the stack
	// sends it back.
	Version string `json:"version"`
	// Locked: only the Owner edits, renames and deletes it.
	Locked bool `json:"locked"`
	// Images are shown with the settings to accept.
	Images []stacks.ServiceImage `json:"images"`
	// AutomaticOff, in the answer of a change: the services that are no longer
	// updated automatically, because the stack has an unsafe setting.
	AutomaticOff []string `json:"automatic_off,omitempty"`
	stacks.Review
}

func (s *Server) stackView(ctx context.Context, st *store.Stack, env string, review stacks.Review) stackView {
	v := stackView{Stack: st, Env: env, Version: stackVersion(st.Compose, env), Locked: locked(st), Images: []stacks.ServiceImage{}, Review: review}
	if s.Stacks != nil {
		v.Images = s.Stacks.Images(ctx, st.Name, []byte(st.Compose), []byte(env))
	}
	return v
}

// storedStack returns the stack of the request, to read it.
func (s *Server) storedStack(ctx context.Context, r *http.Request) (*store.Stack, error) {
	return s.Store.GetStack(ctx, r.PathValue("name"))
}

// changeableStack returns the stack of the request, unless its name is
// Marineris's own: such a stack is only opened and deleted. It is for the
// handlers that do not act on Docker.
func (s *Server) changeableStack(ctx context.Context, r *http.Request) (*store.Stack, error) {
	st, err := s.actionableStack(ctx, r)
	if errors.Is(err, stacks.ErrOwnProjectUnknown) {
		return s.storedStack(ctx, r)
	}
	return st, err
}

// actionableStack is changeableStack for the handlers that act on Docker: they
// also need to know what Marineris's own project is called.
func (s *Server) actionableStack(ctx context.Context, r *http.Request) (*store.Stack, error) {
	if err := s.requireStacks(); err != nil {
		return nil, err
	}
	st, err := s.storedStack(ctx, r)
	if err != nil {
		return nil, err
	}
	if err := s.Stacks.CheckName(ctx, st.Name); err != nil {
		return nil, err
	}
	return st, nil
}

func (s *Server) stackEnv(st *store.Stack) (string, error) {
	if st.Env == "" {
		return "", nil
	}
	b, err := s.Box.Open(st.Env, "stack-env:"+st.Name)
	return string(b), err
}

func (s *Server) sealEnv(name, env string) (string, error) {
	if env == "" {
		return "", nil
	}
	return s.Box.Seal([]byte(env), "stack-env:"+name)
}

func (s *Server) handleStackList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	list, err := s.Store.ListStacks(r.Context())
	if err != nil {
		return err
	}
	out := []map[string]any{}
	// Docker is asked once for all stacks, whatever their number.
	dctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cs := s.listContainers(dctx)
	var survey *stacks.Survey
	if s.Stacks != nil {
		survey = s.Stacks.Survey(dctx, cs)
	}
	running := map[string]int{}
	total := map[string]int{}
	for _, c := range cs {
		if c.Stack != "" {
			total[c.Stack]++
			if c.State == "running" {
				running[c.Stack]++
			}
		}
	}
	checks, err := s.checkStates(dctx, list, cs)
	if err != nil {
		return err
	}
	updating, err := s.Store.RunningUpdates(r.Context())
	if err != nil {
		return err
	}
	marks, err := s.stackMarks(r.Context())
	if err != nil {
		return err
	}
	problem := ""
	if len(list) > 0 {
		problem = s.updateProblem(dctx)
	}
	for _, st := range list {
		item := map[string]any{
			"name": st.Name, "created_at": st.CreatedAt, "updated_at": st.UpdatedAt, "deployed_at": st.DeployedAt,
			"containers": total[st.Name], "running": running[st.Name],
			"reserved": survey != nil && survey.OwnProject(st.Name), "locked": locked(st),
			"update_available": anyAvailable(checks[st.Name]),
			"update_running":   updating[st.Name],
		}
		if problem != "" {
			item["update_problem"] = problem
		}
		if mark := marks[st.Name]; mark != nil {
			item["alerts"] = mark
		}
		if policy, known := s.listedPolicy(r.Context(), survey, st); known {
			item["policy"] = policy
		}
		// A stack whose file cannot be read is still listed, without details.
		if sum, err := s.stackServices(r.Context(), st, cs); err == nil {
			item["state"], item["main"], item["icon"], item["services"] = sum.State, sum.Main, sum.Icon, len(sum.Services)
			item["pending_changes"] = sum.PendingChanges
		} else {
			var ae *Error
			if !errors.As(err, &ae) {
				return err
			}
		}
		out = append(out, item)
	}
	return ok(w, out)
}

// listedPolicy is the state of a stack in the list, the one its own page gives
// with the reasons. It is unknown when Docker did not answer or when what is
// stored cannot be read.
func (s *Server) listedPolicy(ctx context.Context, survey *stacks.Survey, st *store.Stack) (stacks.State, bool) {
	if survey == nil || !survey.Complete() {
		return "", false
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return "", false
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return "", false
	}
	vs, err := survey.Check(ctx, st.Name, []byte(st.Compose), []byte(env))
	if err != nil || survey.OwnProject(st.Name) {
		return stacks.StateRefused, true
	}
	return stacks.NewReview(vs, accepted).Policy, true
}

type stackRequest struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
}

func (s *Server) requireStacks() error {
	if s.Stacks == nil {
		return &Error{Status: http.StatusServiceUnavailable, Code: "docker_unavailable", Message: "stack management is not available"}
	}
	return nil
}

func (s *Server) handleStackCheck(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	var req stackRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Name == "" {
		req.Name = "check"
	}
	// The editor of a stored stack shows what is already accepted.
	var accepted []stacks.Acceptance
	st, err := s.Store.GetStack(r.Context(), req.Name)
	if err == nil {
		accepted, err = s.acceptances(st)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	review, err := s.reviewStack(r.Context(), req.Name, req.Compose, req.Env, accepted)
	if err != nil {
		return badRequest(err.Error())
	}
	return ok(w, review)
}

func (s *Server) handleStackCreate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	var req stackRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validate.StackName(req.Name); err != nil {
		return fieldError("name", err.Error())
	}
	ctx := r.Context()
	// Saving acts on no container: it does not wait for Docker to answer.
	if err := s.Stacks.CheckName(ctx, req.Name); errors.Is(err, stacks.ErrOwnProject) {
		return fieldError("name", err.Error())
	}
	review, err := s.reviewStack(ctx, req.Name, req.Compose, req.Env, nil)
	if err != nil {
		return badRequest(err.Error())
	}
	env, err := s.sealEnv(req.Name, req.Env)
	if err != nil {
		return err
	}
	st := &store.Stack{Name: req.Name, Compose: req.Compose, Env: env}
	if err := s.Store.CreateStack(ctx, st); err != nil {
		return err
	}
	s.audit(r, rc, "stack.create", st.Name, true, "")
	return ok(w, s.stackView(ctx, st, req.Env, review))
}

func (s *Server) handleStackGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	st, err := s.Store.GetStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return err
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return err
	}
	view := s.stackView(r.Context(), st, env, stacks.NewReview(nil, nil))
	if s.Stacks != nil {
		view.Reserved = errors.Is(s.Stacks.CheckName(r.Context(), st.Name), stacks.ErrOwnProject)
		if view.Review, err = s.reviewStack(r.Context(), st.Name, st.Compose, env, accepted); err != nil {
			// The stack is opened all the same, to be corrected.
			view.Review = stacks.NewReview([]stacks.Violation{{Message: err.Error(), Level: stacks.Refused}}, nil)
		}
	}
	return ok(w, view)
}

func (s *Server) handleStackUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	var req struct {
		stackRequest
		// Version is that of the file the editor was filled from, if it is to
		// be the one that is replaced.
		Version string `json:"version"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	st, end, err := s.stackToChange(ctx, r, rc, s.changeableStack)
	if err != nil {
		return err
	}
	defer end()
	if req.Version != "" {
		stored, err := s.stackEnv(st)
		if err != nil {
			return err
		}
		if req.Version != stackVersion(st.Compose, stored) {
			return errStackChanged
		}
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return err
	}
	review, err := s.reviewStack(ctx, st.Name, req.Compose, req.Env, accepted)
	if err != nil {
		return badRequest(err.Error())
	}
	env, err := s.sealEnv(st.Name, req.Env)
	if err != nil {
		return err
	}
	st, automaticOff, err := s.saveStack(ctx, st, req.Compose, env, review)
	if err != nil {
		return err
	}
	s.audit(r, rc, "stack.update", st.Name, true, "")
	view := s.stackView(ctx, st, req.Env, review)
	view.AutomaticOff = automaticOff
	return ok(w, view)
}

func (s *Server) handleStackDeploy(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	end, err := s.changingStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	ctx := context.WithoutCancel(r.Context())
	st, err := s.actionableStack(ctx, r)
	if err != nil {
		return err
	}
	if err := s.deploy(r, rc, deployment{st: st}); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) handleStackDown(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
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
	name := st.Name
	err = s.Stacks.Stop(ctx, name)
	s.audit(r, rc, "stack.down", name, err == nil, errString(err))
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) handleStackDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	name := r.PathValue("name")
	ctx := context.WithoutCancel(r.Context())
	_, end, err := s.stackToChange(ctx, r, rc, s.storedStack)
	if err != nil {
		return err
	}
	defer end()
	removeVolumes := r.URL.Query().Get("volumes") == "true"
	kept := []stacks.KeptVolume{}
	detail := "volumes removed: " + strconv.FormatBool(removeVolumes)
	own := false
	switch err := s.Stacks.CheckName(ctx, name); {
	case errors.Is(err, stacks.ErrOwnProject):
		// Containers, volumes and measurements of that name may be Marineris's:
		// only the entry and the folder go.
		own = true
		detail = "containers and volumes left untouched"
	case err != nil:
		return err
	default:
		if removeVolumes {
			// Docker files volumes under the name their stack had when it was
			// first deployed: they can be another one's by now.
			if err := s.ownerOfVolumes(r, rc, func(v stacks.LockedVolume) bool { return v.Project == name && v.Stack != name }); err != nil {
				return err
			}
		}
		stay, err := s.Stacks.Down(ctx, name, removeVolumes)
		if err != nil {
			return dockerErr(err)
		}
		for _, v := range stay {
			kept = append(kept, v)
			detail += ", " + v.Name + " kept"
		}
	}
	if err := s.Stacks.Remove(name); err != nil {
		return err
	}
	previous, err := s.Store.PreviousImages(ctx, name)
	if err != nil {
		return err
	}
	if err := s.deleteStack(ctx, name); err != nil {
		return err
	}
	if !own {
		if err := s.Measurements.DeleteProject(ctx, name); err != nil {
			s.Log.Error("the measurements of a deleted stack are still there", "stack", name, "err", err)
		}
	}
	var forgotten []string
	for _, p := range previous {
		forgotten = append(forgotten, p.ID)
	}
	s.cleanImages(forgotten)
	if err := s.Store.DeleteImagesWithPrefix(ctx, store.ImageService, name+"/"); err != nil {
		return err
	}
	s.audit(r, rc, "stack.delete", name, true, detail)
	return ok(w, map[string]any{"ok": true, "kept_volumes": kept})
}

// --- Volumes & networks ----------------------------------------------------

func (s *Server) handleVolumeList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	v, err := s.Docker.Volumes(r.Context())
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, v)
}

func (s *Server) handleVolumeDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := validate.ContainerName(name); err != nil {
		return badRequest("invalid volume name")
	}
	if s.Stacks != nil {
		if err := s.ownerOfVolumes(r, rc, func(v stacks.LockedVolume) bool { return v.Name == name }); err != nil {
			return err
		}
	}
	err := s.Docker.RemoveVolume(r.Context(), name)
	s.audit(r, rc, "volume.remove", name, err == nil, errString(err))
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) handleNetworkList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	n, err := s.Docker.Networks(r.Context())
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, n)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
