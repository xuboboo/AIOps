package module

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// platform answers every authorization from one rule and remembers how large
// each request was.
type platform struct {
	rule    func(Item) bool
	batches []int
}

func (p *platform) RoundTrip(req *http.Request) (*http.Response, error) {
	var in struct{ Items []Item }
	if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
		return nil, err
	}
	p.batches = append(p.batches, len(in.Items))
	ds := make([]Decision, len(in.Items))
	for i, it := range in.Items {
		if p.rule(it) {
			ds[i] = Decision{Allow: true, Groups: []string{"a", "b"}, Owner: "a"}
		}
	}
	raw, _ := json.Marshal(map[string]any{"decisions": ds, "subject": "u"})
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
}
func request(p *platform) *Request {
	return &Request{C: &C{Context: context.Background(), R: &http.Request{Header: http.Header{}}, Subject: "u"},
		S: &Server{Name: "demo", Client: &http.Client{Transport: p}}}
}

// A thousand records that share a target are asked in requests of at most five
// hundred distinct items, and each keeps its own answer.
func TestIndexAsksEachItemOnce(t *testing.T) {
	p := &platform{rule: func(it Item) bool { return !strings.HasSuffix(it.ID, "0") }}
	r := request(p)
	monitors, items := []Item{}, []Item{}
	for i := range 1001 {
		monitors = append(monitors, r.Item("monitor", "read", fmt.Sprintf("monitor-%d", i)))
		items = append(items, monitors[i], r.Item("server", "read", "server"))
	}
	x := r.Index(items)
	if len(p.batches) != 3 || len(x) != 1002 {
		t.Fatal(len(p.batches), len(x))
	}
	asked := 0
	for _, n := range p.batches {
		if n > 500 {
			t.Fatal("request larger than the platform accepts", n)
		}
		asked += n
	}
	if asked != 1002 {
		t.Fatal("an item was asked for twice", asked)
	}
	for i, it := range monitors {
		if held := x[it].Allow; held != (i%10 != 0) {
			t.Fatal("decision attached to the wrong item", i, held)
		}
	}
	server := r.Item("server", "read", "server")
	if !x.Held("a", server) || !x.Held("b", server) || x.Held("c", server) {
		t.Fatal("held groups read from the wrong decision")
	}
	if x.Held("a", server, monitors[10]) {
		t.Fatal("a refused item was held")
	}
	if x.Held("a", server, r.Item("server", "read", "never-asked")) {
		t.Fatal("an item that was never authorized was held")
	}
}

// Nothing to authorize is no request at all, and an empty list of requirements
// is met, as it is for Batch.
func TestIndexNothingToAsk(t *testing.T) {
	p := &platform{}
	x := request(p).Index(nil)
	if len(p.batches) != 0 || len(x) != 0 || !x.Held("a") {
		t.Fatal(p.batches, len(x))
	}
}

// A record is owned only by the group the decision names, and only when allowed.
func TestOwned(t *testing.T) {
	if !Owned(Decision{Allow: true, Owner: "a"}, "a") {
		t.Fatal("owning group not recognized")
	}
	for _, d := range []Decision{{Allow: true, Owner: "a"}, {Owner: "a"}, {Allow: true}} {
		if Owned(d, "b") || Owned(d, "") {
			t.Fatal("record treated as owned", d)
		}
	}
}
