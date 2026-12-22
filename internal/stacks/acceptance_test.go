package stacks

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

const unsafeCompose = `services:
  app:
    image: x
    cap_add: [NET_ADMIN, SYS_ADMIN]
    devices: ["${DEVICE}:/dev/ttyUSB0"]
`

// accept is what the Owner accepts when shown the findings of a file.
func accept(t *testing.T, compose, env string) []Acceptance {
	t.Helper()
	vs, err := manager(t).Check(t.Context(), "media", []byte(compose), []byte(env))
	if err != nil {
		t.Fatal(err)
	}
	var out []Acceptance
	for _, s := range UnsafeSettings(vs) {
		out = append(out, Acceptance{Setting: s, By: "owner"})
	}
	return out
}

func TestDeployableNeedsEveryUnsafeSettingAccepted(t *testing.T) {
	t.Parallel()
	const env = "DEVICE=/dev/ttyACM0"
	const gpu = namedApp + "    gpus: [{driver: nvidia}"
	hooks := "services:\n  app:\n    image: x\n    pre_start:\n      - {image: x, privileged: true}\n"
	for name, tc := range map[string]struct {
		accepted, compose, env string
		want                   State
	}{
		"as accepted":             {unsafeCompose, unsafeCompose, env, StateAccepted},
		"another order":           {unsafeCompose, strings.Replace(unsafeCompose, "NET_ADMIN, SYS_ADMIN", "SYS_ADMIN, NET_ADMIN", 1), env, StateAccepted},
		"another image":           {unsafeCompose, strings.Replace(unsafeCompose, "image: x", "image: y", 1), env, StateAccepted},
		"a setting removed":       {unsafeCompose, strings.Replace(unsafeCompose, "NET_ADMIN, ", "", 1), env, StateAccepted},
		"a setting added":         {unsafeCompose, unsafeCompose + "    privileged: true\n", env, StateWaiting},
		"a value changed":         {unsafeCompose, strings.Replace(unsafeCompose, "NET_ADMIN", "SYS_PTRACE", 1), env, StateWaiting},
		"a value from .env":       {unsafeCompose, unsafeCompose, "DEVICE=/dev/sda", StateWaiting},
		"another service":         {unsafeCompose, strings.Replace(unsafeCompose, "app:", "web:", 1), env, StateWaiting},
		"a refused setting":       {unsafeCompose, unsafeCompose + "    volumes: ['/etc:/x']\n", env, StateRefused},
		"nothing unsafe":          {unsafeCompose, namedApp, "", StateClear},
		"the same one again":      {gpu + "]\n", gpu + ", {driver: nvidia}]\n", "", StateWaiting},
		"never accepted":          {namedApp, unsafeCompose, env, StateWaiting},
		"accepted in another way": {hooks, namedApp + "    privileged: true\n", "", StateWaiting},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := manager(t)
			accepted := accept(t, tc.accepted, env)
			vs, err := m.Check(t.Context(), "media", []byte(tc.compose), []byte(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			if got := NewReview(vs, accepted).Policy; got != tc.want {
				t.Errorf("state %q, want %q", got, tc.want)
			}
			project, err := m.Deployable(t.Context(), "media", []byte(tc.compose), []byte(tc.env), accepted)
			if deployable := tc.want == StateClear || tc.want == StateAccepted; deployable != (err == nil) || deployable != (project != nil) {
				t.Errorf("deployable: %v", err)
			}
			var pe *PolicyError
			if err != nil && (!errors.As(err, &pe) || pe.State() != tc.want || len(pe.Violations) == 0) {
				t.Errorf("refusal %v, want a policy error telling %q", err, tc.want)
			}
		})
	}
}

const namedApp = "services:\n  app:\n    image: x\n"

func TestAcceptancesEndWithTheirSetting(t *testing.T) {
	t.Parallel()
	const env = "DEVICE=/dev/ttyACM0"
	accepted := accept(t, unsafeCompose, env)
	vs, err := manager(t).Check(t.Context(), "media", []byte(strings.Replace(unsafeCompose, "NET_ADMIN, ", "", 1)), []byte(env))
	if err != nil {
		t.Fatal(err)
	}
	kept := KeepAccepted(vs, accepted)
	if len(accepted) != 3 || len(kept) != 2 || slices.ContainsFunc(kept, func(a Acceptance) bool { return a.Value == "NET_ADMIN" }) {
		t.Errorf("kept %v of %v", kept, accepted)
	}
}

// A refusal is written in the audit log: it names the settings, not the values
// .env may have given them.
func TestPolicyErrorsHoldNoValue(t *testing.T) {
	t.Parallel()
	for _, compose := range []string{
		"services:\n  app:\n    image: x\n    volumes: ['/opt/${X}:/x']\n",
		"services:\n  app:\n    image: x\n    cap_add: ['${X}']\n",
		"services:\n  app:\n    image: x\n    privileged: '${X}'\n",
	} {
		_, err := manager(t).Deployable(t.Context(), "media", []byte(compose), []byte("X=hunter2"), nil)
		if err == nil || strings.Contains(strings.ToLower(err.Error()), "hunter2") {
			t.Errorf("%s: %v", compose, err)
		}
	}
}

func TestSettingsWrittenInTheFile(t *testing.T) {
	t.Parallel()
	const compose = `services:
  app:
    image: "x:${TAG}"
    cap_add: [SYS_ADMIN, "${CAP}"]
    devices: ["${DEVICE}:/dev/ttyUSB0"]
    ports: ["${PORT}:80"]
    privileged: true
`
	m := manager(t)
	got := m.WrittenInFile(t.Context(), "media", []byte(compose))
	want := []Setting{{"app", "cap_add", "SYS_ADMIN"}, {"app", "privileged", "true"}}
	if !SameSettings(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Docker still knows the options .env gave to a volume that exists.
	d := installation(t, "marineris", "marineris-apps")
	d.volumes = append(d.volumes, docker.Volume{Name: "media_disk", Driver: "local", Options: map[string]string{"type": "ext4", "device": "/dev/hunter2"}})
	m.docker = d
	const disk = "services:\n  app:\n    image: x\n    volumes: ['disk:/d']\nvolumes:\n  disk:\n    driver_opts: {type: ext4, device: '${DISK}'}\n"
	vs, err := m.Check(t.Context(), "media", []byte(disk), []byte("DISK=/dev/hunter2"))
	if err != nil || len(UnsafeSettings(vs)) != 1 || !strings.Contains(UnsafeSettings(vs)[0].Value, "hunter2") {
		t.Fatalf("findings: %v %v", vs, err)
	}
	for _, s := range m.WrittenInFile(t.Context(), "media", []byte(disk)) {
		if strings.Contains(s.Value, "hunter2") {
			t.Errorf("told as written in the file: %v", s)
		}
	}
}
