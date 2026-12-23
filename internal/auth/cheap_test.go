package auth

import (
	"strings"
	"testing"
)

// Hashes made at one cost are checked at the other: the cost is in the hash.
func TestCheapHashesAreCheckedLikeTheOthers(t *testing.T) {
	time, memory, dummy := argonTime, argonMemory, dummyHash
	t.Cleanup(func() { argonTime, argonMemory, dummyHash = time, memory, dummy })
	ctx := t.Context()
	real, err := HashPassword(ctx, "Valles-Marineris-2026!")
	if err != nil {
		t.Fatal(err)
	}
	CheapHashesForTests()
	cheap, err := HashPassword(ctx, "Valles-Marineris-2026!")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(real, "$argon2id$v=19$m=65536,t=3,p=4$") || !strings.HasPrefix(cheap, "$argon2id$v=19$m=64,t=1,p=4$") {
		t.Fatalf("real %s, cheap %s", real, cheap)
	}
	for _, hash := range []string{real, cheap} {
		if ok, err := VerifyPassword(ctx, hash, "Valles-Marineris-2026!"); err != nil || !ok {
			t.Errorf("%s: right password refused: %v", hash, err)
		}
		if ok, err := VerifyPassword(ctx, hash, "another"); err != nil || ok {
			t.Errorf("%s: wrong password accepted, or %v", hash, err)
		}
	}
	// The hash of an unknown user costs what a real one does.
	if p, err := parsePHC(dummyHash); err != nil || p.memory != argonMemory || p.time != argonTime {
		t.Errorf("the hash of an unknown user: %+v, %v", p, err)
	}
}
