package stacks

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/docker/compose/v5/pkg/api"
)

// sharesFile is a stack whose app and web use the share films, whose vpn follows
// app, and whose db has an ordinary volume. app and db have volumes without a name.
func sharesFile(server string) string {
	return `services:
  app: {image: x, volumes: ['/cache', 'films:/films'], depends_on: [db]}
  web: {image: x, volumes: ['films:/from-image']}
  vpn: {image: x, network_mode: 'service:app', volumes: ['data:/from-image']}
  db: {image: x, volumes: ['/more', 'data:/data']}
volumes:
  data: {}
` + nfsShare("films", server)
}

func nfsShare(name, server string) string {
	return "  " + name + ": {driver_opts: {type: nfs, o: 'addr=" + server + "', device: ':/films'}}\n"
}

const ordinaryFilms = "  films: {}\n"

func (s *testServer) changes(name, service string) (ShareChanges, error) {
	st := s.stacks[name]
	return s.m.ShareChanges(s.t.Context(), name, st.Compose, st.Env, service)
}

func (s *testServer) apply(name, service string, confirmed ShareChanges) (RecreatedShares, error) {
	st := s.stacks[name]
	return s.m.RecreateShares(s.t.Context(), Definition{Name: name, Compose: st.Compose, Env: st.Env}, service, confirmed)
}

// asked are the changes of a stack, which have to be there.
func (s *testServer) asked(name, service string) ShareChanges {
	s.t.Helper()
	c, err := s.changes(name, service)
	s.must(err)
	if len(c.Shares) == 0 {
		s.t.Fatalf("%s %s: no share changed", name, service)
	}
	return c
}

// containers are the IDs of the containers of a stack, by service.
func (s *testServer) containers(name string) map[string]string {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	out := map[string]string{}
	for id, c := range s.e.containers {
		if c.labels[api.ProjectLabel] == name && c.labels[api.ConfigHashLabel] != "holder" && c.labels[api.OneoffLabel] == "False" {
			out[c.labels[api.ServiceLabel]] = id
		}
	}
	return out
}

func (s *testServer) optionsOf(volume string) string {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	return s.e.options[volume]["o"]
}

func deployedShares(t *testing.T) (*testServer, map[string]string) {
	t.Helper()
	s := newTestServer(t)
	s.save("s", sharesFile("old"))
	s.deploy("s")
	before, _ := s.e.mounted("s")
	return s, before
}

func TestAChangedShareIsAppliedOnceConfirmed(t *testing.T) {
	for _, c := range []struct {
		service  string
		services []string // named by the question
		with     []string // recreated with the service
		same     []string // whose container stays
	}{
		{"", []string{"app", "vpn", "web"}, nil, []string{"db"}},
		{"app", []string{"app", "vpn", "web"}, []string{"web"}, []string{"db"}},
		{"web", []string{"app", "vpn", "web"}, []string{"app"}, []string{"db"}},
	} {
		t.Run("service "+c.service, func(t *testing.T) {
			s, before := deployedShares(t)
			ids, volumes := s.containers("s"), s.e.unnamedLeft()
			s.save("s", sharesFile("new"))
			asked := s.asked("s", c.service)
			if want := (ShareChanges{Shares: []string{"films"}, Services: c.services}); !want.Same(&asked) {
				t.Fatalf("asked %+v, want %+v", asked, want)
			}
			if !maps.Equal(ids, s.containers("s")) || s.optionsOf("s_films") != "addr=old" {
				t.Fatal("asking changed something")
			}
			done, err := s.apply("s", c.service, asked)
			s.must(err)
			if !slices.Equal(done.Volumes, []string{"s_films"}) || !slices.Equal(done.Services, c.with) {
				t.Errorf("done: %+v", done)
			}
			if got := s.optionsOf("s_films"); got != "addr=new" {
				t.Errorf("the share is %q", got)
			}
			sameMounts(t, s.e, "s", before)
			if n := s.e.unnamedLeft(); n != volumes {
				t.Errorf("%d volumes without a name, want %d", n, volumes)
			}
			now := s.containers("s")
			for _, name := range []string{"app", "web", "db"} {
				if stays := slices.Contains(c.same, name); (now[name] == ids[name]) != stays {
					t.Errorf("%s: container %s, then %s", name, ids[name], now[name])
				}
			}
			if after, err := s.changes("s", c.service); err != nil || len(after.Shares) != 0 {
				t.Errorf("afterwards: %+v, %v", after, err)
			}
		})
	}
}

func TestAServiceWithoutTheChangedShareAsksNothing(t *testing.T) {
	s, _ := deployedShares(t)
	s.save("s", sharesFile("new"))
	if c, err := s.changes("s", "db"); err != nil || len(c.Shares) != 0 {
		t.Errorf("%+v, %v", c, err)
	}
}

// A service recreated because of a share has its other changed shares applied too.
func TestTheSharesOfTheServicesRecreatedTooAreApplied(t *testing.T) {
	file := func(server string) string {
		return "services: {a: {image: x, volumes: ['one:/one']}, b: {image: x, volumes: ['one:/one', 'two:/two']}, c: {image: x, volumes: ['two:/two']}, d: {image: x, volumes: ['three:/three']}}\nvolumes:\n" +
			nfsShare("one", server) + nfsShare("two", server) + nfsShare("three", server)
	}
	s := newTestServer(t)
	s.save("s", file("old"))
	s.deploy("s")
	s.save("s", file("new"))
	asked := s.asked("s", "a")
	if want := (ShareChanges{Shares: []string{"one", "two"}, Services: []string{"a", "b", "c"}}); !want.Same(&asked) {
		t.Fatalf("asked %+v", asked)
	}
	_, err := s.apply("s", "a", asked)
	s.must(err)
	if s.optionsOf("s_one") != "addr=new" || s.optionsOf("s_two") != "addr=new" || s.optionsOf("s_three") != "addr=old" {
		t.Errorf("shares: %v", s.e.options)
	}
}

// A file can give one volume of Docker two declarations: it is as the file says once
// it is as one of them.
func TestAShareDeclaredTwiceIsAppliedOnce(t *testing.T) {
	file := func(server string) string {
		named := func(key, server string) string {
			return strings.Replace(nfsShare(key, server), "{driver_opts", "{name: films, driver_opts", 1)
		}
		return "services: {a: {image: x, volumes: ['one:/one']}, b: {image: x, volumes: ['two:/two']}}\nvolumes:\n" + named("one", server) + named("two", server+"-too")
	}
	s := newTestServer(t)
	s.save("s", file("old"))
	s.deploy("s")
	if c, err := s.changes("s", ""); err != nil || len(c.Shares) != 0 {
		t.Fatalf("just deployed: asked %+v, %v", c, err)
	}
	s.save("s", file("new"))
	_, err := s.apply("s", "", s.asked("s", ""))
	s.must(err)
	if got := s.optionsOf("films"); !strings.HasPrefix(got, "addr=new") {
		t.Errorf("the share is %q", got)
	}
	if c, err := s.changes("s", ""); err != nil || len(c.Shares) != 0 {
		t.Errorf("applied: asked %+v, %v", c, err)
	}
}

func TestAConfirmationOfSomethingElseStopsNothing(t *testing.T) {
	s, _ := deployedShares(t)
	s.save("s", sharesFile("new"))
	ids := s.containers("s")
	for _, confirmed := range []ShareChanges{{}, {Shares: []string{"films"}, Services: []string{"app"}}, {Shares: []string{"data"}, Services: []string{"app", "vpn", "web"}}} {
		done, err := s.apply("s", "", confirmed)
		var changed *SharesChangedError
		if !errors.As(err, &changed) || !changed.Now.Same(new(s.asked("s", ""))) || len(done.Volumes) != 0 {
			t.Errorf("%+v: %+v, %v", confirmed, done, err)
		}
	}
	if !maps.Equal(ids, s.containers("s")) || s.optionsOf("s_films") != "addr=old" {
		t.Error("something changed")
	}
}

// What Docker has decides: an ordinary volume stays whatever the file and the
// request say, and an external one too.
func TestOnlyASharesVolumeIsEverDeleted(t *testing.T) {
	confirmed := ShareChanges{Shares: []string{"films"}, Services: []string{"app", "vpn", "web"}}
	share := nfsShare("films", "old")
	for name, c := range map[string]struct{ first, then string }{
		"ordinary, a share in the file":       {ordinaryFilms, share},
		"ordinary, another driver":            {ordinaryFilms, "  films: {driver_opts: {type: tmpfs, device: tmpfs}}\n"},
		"a folder of the server":              {"  films: {driver_opts: {type: none, o: bind, device: /srv/films}}\n", share},
		"external now":                        {share, "  films: {external: true, name: s_films}\n"},
		"a share that is also external":       {share, nfsShare("films", "new") + "  same: {external: true, name: s_films}\n"},
		"a share, and an unchanged statement": {share, share},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			s.m.bindRoots = []string{"/srv"}
			base := strings.TrimSuffix(sharesFile("old"), share)
			s.save("s", base+c.first)
			s.deploy("s")
			labels, options := s.e.named["s_films"], maps.Clone(s.e.options["s_films"])
			var deleted []string
			s.e.refuse(func(method, path string) bool {
				if method == http.MethodDelete && strings.HasPrefix(path, "volumes/") {
					deleted = append(deleted, path)
				}
				return false
			})
			s.save("s", base+c.then)
			for _, service := range []string{"", "app"} {
				if asked, err := s.changes("s", service); err != nil || len(asked.Shares) != 0 {
					t.Errorf("asked %+v, %v", asked, err)
				}
				if _, err := s.apply("s", service, confirmed); err == nil {
					t.Error("applied")
				}
			}
			s.e.refuse(nil)
			if len(deleted) != 0 || s.e.named["s_films"] == nil || !maps.Equal(labels, s.e.named["s_films"]) || !maps.Equal(options, s.e.options["s_films"]) {
				t.Errorf("deleted %v", deleted)
			}
		})
	}
}

// Docker is asked again just before the deletion.
func TestAVolumeThatIsNoShareAnyMoreIsNotDeleted(t *testing.T) {
	s, before := deployedShares(t)
	s.save("s", sharesFile("new"))
	asked := s.asked("s", "")
	s.e.refuse(func(method, path string) bool {
		if method == http.MethodDelete && strings.HasPrefix(path, "containers/") {
			s.e.options["s_films"] = nil // the engine holds its lock here
		}
		return false
	})
	done, err := s.apply("s", "", asked)
	s.e.refuse(nil)
	if err == nil || !strings.Contains(err.Error(), "s_films was not deleted: it is not a Network share") || len(done.Volumes) != 0 {
		t.Fatalf("%+v, %v", done, err)
	}
	if !slices.Contains(s.left(), "s_films") {
		t.Error("the volume is gone")
	}
	sameMounts(t, s.e, "s", before) // and the services are back
}

func TestAShareOfOthersIsNotApplied(t *testing.T) {
	byName := "services: {feed: {image: x, volumes: ['theirs:/d']}}\nvolumes: {theirs: {name: s_films}}\n"
	external := strings.Replace(byName, "name: s_films", "name: s_films, external: true", 1)
	holding := func(name string, labels map[string]string) func(s *testServer) {
		return func(s *testServer) {
			s.e.containers["feed"] = &engineContainer{name: name, labels: labels, mounts: map[string]map[string]any{"/d": {"Type": "volume", "Name": "s_films"}}}
		}
	}
	for name, c := range map[string]struct {
		prepare func(s *testServer)
		service string
		why     string
	}{
		"in a saved file":    {func(s *testServer) { s.save("series", byName) }, "", `the stack "series" uses it too`},
		"in it, one service": {func(s *testServer) { s.save("series", byName) }, "web", `the stack "series" uses it too`},
		"external":           {func(s *testServer) { s.save("series", external) }, "", `the stack "series" uses it too`},
		"in the last deployed file": {func(s *testServer) {
			s.save("series", external)
			s.deploy("series")
			stop(s.t, s.m, "series")
			s.save("series", ownCompose)
		}, "", `the stack "series" uses it too`},
		"a file cannot be read": {func(s *testServer) { s.save("series", "services: [") }, "", `the file of the stack "series" cannot be read`},
		"a .env cannot be read": {func(s *testServer) {
			s.save("series", ownCompose)
			s.deploy("series")
			unreadableEnv(s.t, s.m, "series")
		}, "", `the file of the stack "series" cannot be read`},
		"a container made by hand": {holding("by-hand", nil), "", `the container "by-hand" uses it`},
		"a one-off container of the stack": {holding("s-app-run-1", map[string]string{api.ProjectLabel: "s", api.ServiceLabel: "app", api.OneoffLabel: "True", api.ConfigHashLabel: "h"}),
			"", `the container "s-app-run-1" uses it`},
		"a service gone from the file": {holding("s-old-1", map[string]string{api.ProjectLabel: "s", api.ServiceLabel: "old", api.OneoffLabel: "False", api.ConfigHashLabel: "h"}),
			"app", "apply the changes of the whole stack"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := deployedShares(t)
			c.prepare(s)
			s.save("s", sharesFile("new"))
			ids := s.containers("s")
			_, err := s.changes("s", c.service)
			var held *ShareHeldError
			if !errors.As(err, &held) || held.Share != "films" || !strings.Contains(held.Error(), c.why) {
				t.Errorf("%v, want %q", err, c.why)
			}
			if _, err := s.apply("s", c.service, ShareChanges{Shares: []string{"films"}, Services: []string{"app", "vpn", "web"}}); !errors.As(err, &held) {
				t.Errorf("applied: %v", err)
			}
			if !maps.Equal(ids, s.containers("s")) || s.optionsOf("s_films") != "addr=old" {
				t.Error("something changed")
			}
		})
	}
}

// A container of "docker compose run" is nobody's to replace: a running one makes
// the change wait, and one that ended stays, with its volumes. Any deployment of
// the whole stack clears away those that ended, as "up --remove-orphans" does.
func TestAOneOffContainerIsNeverRemoved(t *testing.T) {
	unnamed := strings.Repeat("ab", 32)
	for _, service := range []string{"app", "vpn"} { // vpn follows app
		for _, running := range []bool{true, false} {
			for _, asked := range []string{"", "web"} {
				t.Run(fmt.Sprintf("of %s, running %v, service %s", service, running, asked), func(t *testing.T) {
					s, _ := deployedShares(t)
					oneOff := &engineContainer{name: "s-run-1", running: running,
						labels: map[string]string{api.ProjectLabel: "s", api.ServiceLabel: service, api.OneoffLabel: "True", api.ConfigHashLabel: "h"},
						mounts: map[string]map[string]any{"/d": {"Type": "volume", "Name": unnamed}}}
					if !running {
						oneOff.ended = "exited"
					}
					s.e.containers["one-off"] = oneOff
					s.save("s", sharesFile("new"))
					ids := s.containers("s")
					confirmed := ShareChanges{Shares: []string{"films"}, Services: []string{"app", "vpn", "web"}}
					_, err := s.changes("s", asked)
					var held *ShareHeldError
					if errors.As(err, &held) != running || running && !strings.Contains(held.Error(), `the container "s-run-1" runs a command of the service "`+service+`"`) {
						t.Errorf("asked: %v", err)
					}
					_, err = s.apply("s", asked, confirmed)
					if errors.As(err, &held) != running || !running && err != nil {
						t.Errorf("applied: %v", err)
					}
					if maps.Equal(ids, s.containers("s")) != running || (s.optionsOf("s_films") == "addr=old") != running {
						t.Error("the change was applied, or was not")
					}
					if (running || asked != "") && (s.e.containers["one-off"] != oneOff || oneOff.running != running) {
						t.Error("the one-off container was touched")
					}
				})
			}
		}
	}
}

// Deploying the whole stack takes away the container of a service that is gone.
func TestAServiceGoneFromTheFileLetsTheShareGo(t *testing.T) {
	s, _ := deployedShares(t)
	s.save("s", "services: {web: {image: x, volumes: ['films:/from-image']}}\nvolumes:\n"+nfsShare("films", "new"))
	asked := s.asked("s", "")
	if !slices.Equal(asked.Services, []string{"app", "web"}) {
		t.Errorf("asked %+v", asked)
	}
	_, err := s.apply("s", "", asked)
	s.must(err)
	if got := s.containers("s"); len(got) != 1 || got["web"] == "" || s.optionsOf("s_films") != "addr=new" {
		t.Errorf("containers %v, share %q", got, s.optionsOf("s_films"))
	}
}

func TestADoubtAboutASharesVolumeStopsNothing(t *testing.T) {
	for name, refused := range map[string]func(method, path string) bool{
		"containers":  func(_, path string) bool { return path == "containers/json" },
		"an image":    func(_, path string) bool { return strings.HasPrefix(path, "images/") },
		"the holders": func(_, path string) bool { return path == "containers/create" },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := deployedShares(t)
			s.save("s", sharesFile("new"))
			asked, ids := s.asked("s", ""), s.containers("s")
			s.e.refuse(refused)
			done, err := s.apply("s", "", asked)
			s.e.refuse(nil)
			if err == nil || len(done.Volumes) != 0 || !maps.Equal(ids, s.containers("s")) || s.optionsOf("s_films") != "addr=old" {
				t.Errorf("%+v, %v", done, err)
			}
		})
	}
	t.Run("the volumes", func(t *testing.T) {
		s, _ := deployedShares(t)
		s.save("s", sharesFile("new"))
		s.m.docker = oneVolume{Docker: s.m.docker, err: errors.New("no answer")}
		if c, err := s.changes("s", ""); err == nil || !strings.Contains(err.Error(), "no answer") {
			t.Errorf("%+v, %v", c, err)
		}
	})
}

// Wherever it fails, no volume without a name is lost, and deploying again, after
// the question if the share is still the old one, finishes the work.
func TestAShareThatFailsHalfwayLosesNothing(t *testing.T) {
	for name, refused := range map[string]func(s *testServer) func(method, path string) bool{
		"a container stays": func(s *testServer) func(method, path string) bool {
			id := s.containers("s")["web"]
			return func(method, path string) bool { return method == http.MethodDelete && path == "containers/"+id }
		},
		"a container does not stop": func(s *testServer) func(method, path string) bool {
			id := s.containers("s")["app"]
			return func(_, path string) bool { return path == "containers/"+id+"/stop" }
		},
		"Docker does not say what the volume is": func(*testServer) func(method, path string) bool {
			return func(method, path string) bool { return method == http.MethodGet && path == "volumes/s_films" }
		},
		"the volume stays": func(*testServer) func(method, path string) bool {
			return func(method, path string) bool { return method == http.MethodDelete && path == "volumes/s_films" }
		},
		"the volume is not made again": func(*testServer) func(method, path string) bool {
			return func(_, path string) bool { return path == "volumes/create" }
		},
		"the containers are not made again": func(s *testServer) func(method, path string) bool {
			gone := false
			return func(method, path string) bool {
				gone = gone || method == http.MethodDelete && path == "volumes/s_films"
				return gone && path == "containers/create"
			}
		},
		"the containers do not start": func(*testServer) func(method, path string) bool {
			return func(_, path string) bool { return strings.HasSuffix(path, "/start") }
		},
	} {
		for _, service := range []string{"", "app"} {
			t.Run(fmt.Sprintf("%s, service %s", name, service), func(t *testing.T) {
				s, before := deployedShares(t)
				volumes := s.e.unnamedLeft()
				s.save("s", sharesFile("new"))
				asked := s.asked("s", service)
				s.e.refuse(refused(s))
				if _, err := s.apply("s", service, asked); err == nil {
					t.Fatal("no error")
				}
				s.e.refuse(nil)
				if n := s.e.unnamedLeft(); n != volumes {
					t.Errorf("%d volumes without a name after the failure, want %d", n, volumes)
				}
				again, err := s.changes("s", "")
				s.must(err)
				if len(again.Shares) > 0 {
					_, err := s.apply("s", "", again)
					s.must(err)
				} else {
					s.deploy("s")
				}
				if got := s.optionsOf("s_films"); got != "addr=new" {
					t.Errorf("the share is %q", got)
				}
				sameMounts(t, s.e, "s", before)
				if n := s.e.unnamedLeft(); n != volumes {
					t.Errorf("%d volumes without a name in the end, want %d", n, volumes)
				}
			})
		}
	}
}

func TestARenamedStacksShareKeepsItsNameInDocker(t *testing.T) {
	s, _ := deployedShares(t)
	s.rename("s", "cinema")
	s.deploy("cinema")
	st := s.stacks["cinema"]
	s.save("cinema", strings.Replace(string(st.Compose), "addr=old", "addr=new", 1))
	done, err := s.apply("cinema", "", s.asked("cinema", ""))
	s.must(err)
	if !slices.Equal(done.Volumes, []string{"s_films"}) || s.optionsOf("s_films") != "addr=new" || slices.Contains(s.left(), "cinema_films") {
		t.Errorf("%+v, %v", done, s.left())
	}
	// It is still the stack's: it goes with it.
	s.down("cinema", true)
	if left := s.left(); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// Recreating a service leaves stopped another one that someone stopped, not one
// that Docker could not start.
func TestAStoppedServiceStaysStopped(t *testing.T) {
	for failed, want := range map[string]string{"": "created", "error while mounting volume": "running"} {
		t.Run(want, func(t *testing.T) {
			s, _ := deployedShares(t)
			web := s.e.containers[s.containers("s")["web"]]
			web.running, web.ended, web.failed = false, "exited", failed
			s.save("s", sharesFile("new"))
			_, err := s.apply("s", "app", s.asked("s", "app"))
			s.must(err)
			now := s.containers("s")
			if got := s.e.containers[now["web"]].state(); got != want {
				t.Errorf("web is %s, want %s", got, want)
			}
			if got := s.e.containers[now["app"]].state(); got != "running" {
				t.Errorf("app is %s", got)
			}
		})
	}
}

// What only changes images or names never makes a share again.
func TestNothingElseAppliesAChangedShare(t *testing.T) {
	s, _ := deployedShares(t)
	s.save("s", sharesFile("new"))
	d := Definition{Name: "s", Compose: s.stacks["s"].Compose}
	s.must(s.m.ReplaceContainers(t.Context(), d, []string{"app"}))
	d.Returning = true
	s.must(s.m.ReplaceContainers(t.Context(), d, []string{"app"}))
	s.rename("s", "cinema")
	s.deploy("cinema")
	if got := s.optionsOf("s_films"); got != "addr=old" {
		t.Errorf("the share is %q", got)
	}
}
