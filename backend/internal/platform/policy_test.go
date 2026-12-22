package platform

import (
	"bytes"
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"slices"
	"testing"
)

func rejected(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("unsafe input accepted")
		}
	}()
	f()
}
func TestVault(t *testing.T) {
	s := Server{key: bytes.Repeat([]byte{1}, 32)}
	sealed := s.seal("resource-a", []byte("fixture"))
	if string(s.open("resource-a", sealed)) != "fixture" {
		t.Fatal("roundtrip")
	}
	rejected(t, func() { s.open("resource-b", sealed) })
	other := Server{key: bytes.Repeat([]byte{2}, 32)}
	rejected(t, func() { other.open("resource-a", sealed) })
}
func TestAuditDiff(t *testing.T) {
	for _, s := range []string{`{"token":"not-a-real-secret"}`, `{"removed":-1}`, `{"added":null}`, `{"updated":4294967296}`, `null`, `[]`} {
		rejected(t, func() { validDiff(json.RawMessage(s)) })
	}
	if validDiff(json.RawMessage(`{"updated":5}`))["updated"] != uint32(5) {
		t.Fatal("counter")
	}
}
func TestImmutableSet(t *testing.T) {
	a := Item{Permission: "sample.host.read", Type: "host", ID: "a"}
	b := Item{Permission: "sample.host.read", Type: "host", ID: "b"}
	if !slices.Equal(sortedItems([]Item{a, b}), sortedItems([]Item{b, a})) {
		t.Fatal("order sensitive")
	}
	rejected(t, func() { sortedItems([]Item{a, b, a}) })
	rejected(t, func() { sortedItems(nil) })
}
