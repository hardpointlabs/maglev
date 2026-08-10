package maglev

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"
)

var fuzzBackends = []string{"backend-0", "backend-1", "backend-2", "backend-3", "backend-4"}

// checkInvariants verifies the internal state of a Maglev instance is
// consistent after every mutation.
func checkInvariants(t *testing.T, mm *Maglev) {
	t.Helper()

	if mm.n != uint64(len(mm.nodeList)) {
		t.Fatalf("n = %d, nodeList len = %d", mm.n, len(mm.nodeList))
	}
	if !sort.StringsAreSorted(mm.nodeList) {
		t.Fatalf("nodeList is not sorted: %v", mm.nodeList)
	}
	if mm.n == 0 {
		if len(mm.lookup) != 0 {
			t.Fatalf("empty instance has stale lookup of len %d", len(mm.lookup))
		}
		return
	}
	if uint64(len(mm.lookup)) != mm.m {
		t.Fatalf("lookup len = %d, want %d", len(mm.lookup), mm.m)
	}
	if uint64(len(mm.permutation)) != mm.n {
		t.Fatalf("permutation rows = %d, want %d", len(mm.permutation), mm.n)
	}

	seen := make([]bool, mm.n)
	for i, slot := range mm.lookup {
		if slot < 0 {
			t.Fatalf("lookup[%d] = %d, want a valid backend index", i, slot)
		}
		if uint64(slot) >= mm.n {
			t.Fatalf("lookup[%d] = %d out of range (n = %d)", i, slot, mm.n)
		}
		seen[slot] = true
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("backend index %d never appears in the lookup table", i)
		}
	}
}

// FuzzGetReturnsBackendAndDeterministic ensures Get always returns a backend
// from the node list and returns the same result for the same key.
func FuzzGetReturnsBackendAndDeterministic(f *testing.F) {
	for _, seed := range []string{"IP1", "IP2", "IPasdasdwni2", "", "æøå/😀", "\x00\x01\xff"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, key string) {
		mm, err := NewMaglev(fuzzBackends, lookupSizeM)
		if err != nil {
			t.Fatalf("NewMaglev failed: %v", err)
		}

		node, err := mm.Get(key)
		if err != nil {
			t.Fatalf("Get(%q) failed: %v", key, err)
		}
		if sort.SearchStrings(mm.nodeList, node) == len(mm.nodeList) {
			t.Fatalf("Get(%q) returned %q, which is not a backend", key, node)
		}

		again, err := mm.Get(key)
		if err != nil {
			t.Fatalf("Get(%q) failed on second call: %v", key, err)
		}
		if node != again {
			t.Fatalf("Get(%q) is not deterministic: %q != %q", key, node, again)
		}
	})
}

// FuzzAddRemoveRoundTrip ensures that removing a backend and re-adding it
// restores the exact same mapping for every key. The lookup table is a
// deterministic function of the backend set, so this must hold.
func FuzzAddRemoveRoundTrip(f *testing.F) {
	f.Add(int64(0))
	f.Add(int64(2))
	f.Add(int64(4))
	f.Add(int64(-1))
	f.Add(int64(100))

	f.Fuzz(func(t *testing.T, removeIdx int64) {
		mm, err := NewMaglev(fuzzBackends, lookupSizeM)
		if err != nil {
			t.Fatalf("NewMaglev failed: %v", err)
		}

		idx := int(removeIdx % int64(len(fuzzBackends)))
		if idx < 0 {
			idx += len(fuzzBackends)
		}
		removed := fuzzBackends[idx]

		before := make(map[string]string)
		for i := 0; i < 256; i++ {
			key := fmt.Sprintf("IP%d", i)
			node, err := mm.Get(key)
			if err != nil {
				t.Fatalf("Get(%q) failed: %v", key, err)
			}
			before[key] = node
		}

		if err := mm.Remove(removed); err != nil {
			t.Fatalf("Remove(%q) failed: %v", removed, err)
		}
		checkInvariants(t, mm)
		if err := mm.Add(removed); err != nil {
			t.Fatalf("Add(%q) failed: %v", removed, err)
		}
		checkInvariants(t, mm)

		for key, want := range before {
			node, err := mm.Get(key)
			if err != nil {
				t.Fatalf("Get(%q) failed: %v", key, err)
			}
			if node != want {
				t.Fatalf("key %q mapped to %q after remove/re-add of %q, want %q", key, node, removed, want)
			}
		}
	})
}

// FuzzSetOrderIndependent ensures the lookup table does not depend on the
// order backends are supplied in.
func FuzzSetOrderIndependent(f *testing.F) {
	f.Add(int64(1), int64(0))
	f.Add(int64(5), int64(1))
	f.Add(int64(12), int64(2))
	f.Add(int64(0), int64(3))

	f.Fuzz(func(t *testing.T, n, seed int64) {
		if n < 0 || n > int64(lookupSizeM) {
			return
		}

		r := rand.New(rand.NewSource(seed))
		backends := make([]string, n)
		for i := range backends {
			backends[i] = fmt.Sprintf("backend-%d-%d", seed, r.Int())
		}

		reversed := make([]string, n)
		for i := range backends {
			reversed[i] = backends[int(n)-1-i]
		}

		mm1, err := NewMaglev(backends, lookupSizeM)
		if err != nil {
			t.Fatalf("NewMaglev failed: %v", err)
		}
		mm2, err := NewMaglev(reversed, lookupSizeM)
		if err != nil {
			t.Fatalf("NewMaglev failed: %v", err)
		}
		checkInvariants(t, mm1)
		checkInvariants(t, mm2)

		for i := 0; i < 64; i++ {
			key := fmt.Sprintf("key-%d-%d", seed, i)
			node1, err1 := mm1.Get(key)
			node2, err2 := mm2.Get(key)
			if (err1 == nil) != (err2 == nil) {
				t.Fatalf("Get(%q) disagreement: err1=%v err2=%v", key, err1, err2)
			}
			if err1 == nil && node1 != node2 {
				t.Fatalf("key %q mapped to %q in one order and %q in the other", key, node1, node2)
			}
		}
	})
}

// FuzzAddKeepsInvariants exercises Add with arbitrary backend names and
// verifies the lookup table stays consistent.
func FuzzAddKeepsInvariants(f *testing.F) {
	f.Add("new-backend")
	f.Add("")
	f.Add("backend-1")
	f.Add("\x00weird\xff")
	f.Add("a-long-name-that-might-collide")

	f.Fuzz(func(t *testing.T, backend string) {
		mm, err := NewMaglev([]string{"backend-0", "backend-1"}, lookupSizeM)
		if err != nil {
			t.Fatalf("NewMaglev failed: %v", err)
		}

		before := uint64(len(mm.nodeList))
		err = mm.Add(backend)
		if err != nil {
			if uint64(len(mm.nodeList)) != before {
				t.Fatalf("failed Add(%q) mutated nodeList: %v", backend, mm.nodeList)
			}
			return
		}
		if uint64(len(mm.nodeList)) != before+1 {
			t.Fatalf("successful Add(%q) did not add a backend: %v", backend, mm.nodeList)
		}
		checkInvariants(t, mm)
	})
}
