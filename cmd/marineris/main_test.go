package main

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// The names reserved for Marineris are those of its compose file.
func TestSystemContainersAreThoseOfTheComposeFile(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			ContainerName string `yaml:"container_name"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, s := range doc.Services {
		want = append(want, s.ContainerName)
	}
	slices.Sort(want)
	if got := slices.Sorted(slices.Values(systemContainers)); !slices.Equal(got, want) {
		t.Fatalf("systemContainers = %v, deploy/compose.yml has %v", got, want)
	}
}
