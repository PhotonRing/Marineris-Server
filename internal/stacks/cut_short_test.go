package stacks

import (
	"maps"
	"testing"
)

// A deployment can be cut short between any two steps of Compose's replacement
// of a container: the next one ends with the right names and volumes.
func TestADeploymentEndsAReplacementCutShort(t *testing.T) {
	const compose = "services:\n  app: {image: x, volumes: ['/cache']}\n  db: {image: x, container_name: base, volumes: ['/cache']}\n"
	for _, name := range []string{"s-app-1", "base"} {
		for step, cut := range map[string]func(e *testEngine, old string){
			"created": func(e *testEngine, old string) {
				c := *e.containers[old]
				c.name, c.running = old+"_"+c.name, false
				e.containers["0000000000ff"] = &c
			},
			"the former one removed": func(e *testEngine, old string) {
				c := e.containers[old]
				c.name, c.running = old+"_"+c.name, false
				delete(e.containers, old)
				e.containers["0000000000ff"] = c
			},
			"running under that name since": func(e *testEngine, old string) {
				c := e.containers[old]
				c.name = old + "_" + c.name
				delete(e.containers, old)
				e.containers["0000000000ff"] = c
			},
		} {
			t.Run(name+", "+step, func(t *testing.T) {
				e, m := newTestEngine(t)
				before := deployed(t, e, m, compose)
				if len(before) != 4 {
					t.Fatalf("deployed: %v", before)
				}
				e.mu.Lock()
				for id, c := range maps.Clone(e.containers) {
					if c.name == name {
						cut(e, id)
					}
				}
				e.mu.Unlock()
				if err := m.Deploy(t.Context(), "s", []byte(compose), nil, nil); err != nil {
					t.Fatal(err)
				}
				sameMounts(t, e, "s", before)
				if len(e.containers) != 2 {
					t.Errorf("%d containers, want 2", len(e.containers))
				}
			})
		}
	}
}

// A name that only looks like Compose's own stays.
func TestADeploymentKeepsTheNamesOfTheFile(t *testing.T) {
	e, m := newTestEngine(t)
	const compose = "services: {app: {image: x, container_name: 0123456789ab_app}}\n"
	before := deployed(t, e, m, compose)
	if err := m.Deploy(t.Context(), "s", []byte(compose), nil, nil); err != nil {
		t.Fatal(err)
	}
	sameMounts(t, e, "s", before)
}
