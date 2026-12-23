package protocol

import "testing"

func TestOnlyCompleteFrames(t *testing.T) {
	for _, bad := range []string{`{"op":"command","name":"health\nspace"}`, `{"op":"command","name":"health;space"}`, `{"op":"command","name":"health","op":"command"}`, `{"op":"command","name":"space","arg":"other"}`, `{"op":"command","name":" health"}`, `{"op":"upload","name":"../report-3.json"}`, `{"op":"command","name":"\u0068ealth"}`} {
		v := SafeFrame([]byte(bad))
		if Allowed("readonly", v.Op, v.Name, []string{"command"}) {
			t.Fatal("unexpected SSH I/O")
		}
	}
	if !Allowed("readonly", "command", "space", []string{"connect", "command"}) || Allowed("readonly", "command", "space", []string{"connect"}) {
		t.Fatal("connection is not a command grant")
	}
	if !ReportBody([]byte(`{"health":1,"space":30,"uptime":6}`)) || ReportBody([]byte(`{"health":1,"space":230,"uptime":6}`)) {
		t.Fatal("report validation")
	}
}
