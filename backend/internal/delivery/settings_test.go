package delivery

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
	"testing"
)

func TestConfiguration(t *testing.T) {
	valid := settings([]byte(`{"enabled":true,"delay":3,"label":"test"}`))
	if string(JSON(valid)) != `{"delay":3,"enabled":true,"label":"test"}` {
		t.Fatal(valid)
	}
	for _, s := range []string{`{}`, `[]`, `{"key":1,"key":2}`, `{"token":"x"}`, `{"db_password":"x"}`,
		`{"n":9007199254740992}`, `{"nested":{"x":1}}`, `{"a":true} false`, `{"a":null}`, `{"a":0.5}`, strings.Repeat("x", 65537)} {
		func() {
			defer func() {
				if err := recover(); err == nil || ProblemFor(err).Status != 400 {
					t.Fatal("invalid configuration accepted")
				}
			}()
			settings([]byte(s))
		}()
	}
}
