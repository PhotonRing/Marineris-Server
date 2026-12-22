package stacks

import (
	"context"
	"errors"
	"testing"
)

// Without the portal hosts a stack is not fully checked: nothing is deployed.
func TestStacksAreRefusedWithoutThePortalHosts(t *testing.T) {
	m := manager(t)
	m.SetPortalHosts(func(context.Context) (map[string]bool, error) { return nil, errors.New("disk") })
	const plain = "services: {a: {image: x}}"
	if vs, err := m.Check(t.Context(), "s", []byte(plain), nil); err != nil || NewReview(vs, nil).Policy != StateRefused {
		t.Errorf("check: %+v %v", vs, err)
	}
	if _, err := m.Deployable(t.Context(), "s", []byte(plain), nil, nil); err == nil {
		t.Error("deployable")
	}
	cs, _ := m.docker.List(t.Context())
	if m.Survey(t.Context(), cs).Complete() {
		t.Error("the survey says it is complete")
	}
}
