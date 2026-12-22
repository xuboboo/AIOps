package controlledssh

import "testing"

func TestReadOnly(t *testing.T) {
	for _, v := range []string{"", "health\nspace", "health;echo marker", "uptime | cat", "space/..", "*", "sudo health", "health\u0000"} {
		if IsCheck(v) {
			t.Fatal("non-canonical check accepted")
		}
	}
	for _, v := range []string{"1\n2", "1;", "101", "0.5", "-1", "+3", "1\t", "0001", "secret"} {
		if _, ok := parse("space", []byte(v)); ok {
			t.Fatal("unsanitized output accepted")
		}
	}
	for _, v := range []string{"0", "21\n", "100"} {
		if _, ok := parse("space", []byte(v)); !ok {
			t.Error("valid check rejected")
		}
	}
}
