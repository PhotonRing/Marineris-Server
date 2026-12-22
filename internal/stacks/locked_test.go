package stacks

import (
	"context"
	"errors"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

// Whichever way a stack names a volume of a locked one, the Owner has to accept
// it.
func TestTheVolumesOfALockedStackNeedTheOwner(t *testing.T) {
	d := installation(t, "marineris", "marineris-apps")
	d.volumes = append(d.volumes, docker.Volume{Name: "broken_data", Driver: "local", Stack: "broken"})
	m := NewManager("/opt/marineris/data/stacks", "", nil, nil, d, "marineris-apps")
	locked := []LockedStack{
		{Name: "home", Compose: []byte(volume("data: {}, named: {name: \"${N}\"}, shared: {external: true}")), Env: []byte("N=chosen")},
		{Name: "broken", Compose: []byte("services: [")},
	}
	m.SetLocked(func(context.Context) ([]LockedStack, error) { return locked, nil })
	for name, want := range map[string]Level{
		"home_data": Unsafe, "chosen": Unsafe, "broken_data": Unsafe,
		"shared": "", "home_other": "", "vpn_data": "",
	} {
		for form, y := range map[string]string{
			"external":       volume(name + ": {external: true}"),
			"name":           volume("v: {name: " + name + "}"),
			"pre_start hook": undeclared("'" + name + ":/v'"),
		} {
			vs, err := m.Check(t.Context(), "s", []byte(y), nil)
			if err != nil {
				t.Fatal(err)
			}
			if want == "" && len(vs) != 0 || want != "" && (len(vs) != 1 || vs[0].Level != want || vs[0].Value != name) {
				t.Errorf("%s, %s: %+v", name, form, vs)
			}
		}
	}
	if vs, err := m.Check(t.Context(), "home", locked[0].Compose, locked[0].Env); err != nil || len(vs) != 0 {
		t.Errorf("the stack itself: %+v %v", vs, err)
	}

	m.SetLocked(func(context.Context) ([]LockedStack, error) { return nil, errors.New("disk") })
	if vs, err := m.Check(t.Context(), "s", []byte(volume("v: {}")), nil); err != nil || NewReview(vs, nil).Policy != StateRefused {
		t.Errorf("without the list: %+v %v", vs, err)
	}
}
