package platform

import "testing"

func TestOccupancyScopesNormalizeAndRejectWildcards(t *testing.T) {
	got := checkOccupancyScopes([]string{"server:b", "server:a", "server:b"}, "read")
	if len(got) != 2 || got[0] != "server:a" || got[1] != "server:b" {
		t.Fatalf("scopes = %#v", got)
	}
	for _, bad := range [][]string{{}, {"*"}, {"server:../etc"}, {"Server:ok"}, {"server:"}} {
		failed := false
		func() {
			defer func() {
				if recover() != nil {
					failed = true
				}
			}()
			checkOccupancyScopes(bad, "write")
		}()
		if !failed {
			t.Fatalf("scope %#v should be rejected", bad)
		}
	}
}

func TestOccupancyTTLBounds(t *testing.T) {
	if got := checkTTL(0); got != occupancyTTLDefault {
		t.Fatalf("default TTL = %d", got)
	}
	for _, ttl := range []int{occupancyTTLMin, occupancyTTLMax} {
		if got := checkTTL(ttl); got != ttl {
			t.Fatalf("TTL %d became %d", ttl, got)
		}
	}
	for _, bad := range []int{1, occupancyTTLMin - 1, occupancyTTLMax + 1} {
		failed := false
		func() {
			defer func() {
				if recover() != nil {
					failed = true
				}
			}()
			checkTTL(bad)
		}()
		if !failed {
			t.Fatalf("TTL %d should be rejected", bad)
		}
	}
}
