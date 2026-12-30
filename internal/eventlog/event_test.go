package eventlog

import (
	"strings"
	"testing"
)

func TestParseStep(t *testing.T) {
	ev, err := Parse([]byte(`{"ev":"step","n":1,"name":"AWS SSO Login","slug":"aws-sso","status":"ok","rc":0,"duration_ms":8100,"summary":"","note":"","tail":[]}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.Ev != "step" || ev.Step == nil {
		t.Fatalf("got %+v", ev)
	}
	if ev.Step.N != 1 || ev.Step.Name != "AWS SSO Login" || ev.Step.Status != "ok" {
		t.Fatalf("got %+v", ev.Step)
	}
}

func TestParseUnknownEv(t *testing.T) {
	ev, err := Parse([]byte(`{"ev":"future-event","foo":"bar"}`))
	if err != nil {
		t.Fatalf("unknown ev should not error, got %v", err)
	}
	if ev.Ev != "future-event" || ev.Step != nil || ev.Run != nil || ev.Summary != nil {
		t.Fatalf("got %+v, want empty payload fields", ev)
	}
}

func TestParseBrokenJSON(t *testing.T) {
	_, err := Parse([]byte(`{"ev":"step", not json`))
	if err == nil {
		t.Fatalf("expected error for broken json")
	}
}

func TestParseBrokenJSONInsideKnownEv(t *testing.T) {
	// ev は読めるが、後続フィールドの型が壊れている場合もエラーを返す
	// （呼び出し側で該当行を無視できるように）。
	_, err := Parse([]byte(`{"ev":"step","n":"not-a-number"}`))
	if err == nil {
		t.Fatalf("expected error for malformed step payload")
	}
}

func TestParseSummary(t *testing.T) {
	ev, err := Parse([]byte(`{"ev":"summary","wall_ms":73000,"actions":[{"step":3,"id":"x","text":"a — b","streak_days":2,"new":true}],"todos":[],"infos":[],"resolved":["old-id"],"disabled":[]}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.Summary == nil || ev.Summary.WallMs != 73000 || len(ev.Summary.Actions) != 1 {
		t.Fatalf("got %+v", ev.Summary)
	}
	if ev.Summary.Resolved[0] != "old-id" {
		t.Fatalf("got %+v", ev.Summary.Resolved)
	}
}

func TestParseStart(t *testing.T) {
	ev, err := Parse([]byte(`{"ev":"start","n":5,"pos":4,"name":"Brew Update","slug":"brew","at":"08:38:12"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.Ev != "start" || ev.Start == nil {
		t.Fatalf("got %+v", ev)
	}
	if ev.Start.N != 5 || ev.Start.Pos != 4 || ev.Start.Name != "Brew Update" || ev.Start.At != "08:38:12" {
		t.Fatalf("got %+v", ev.Start)
	}
}

func TestParseStepEndedAt(t *testing.T) {
	ev, err := Parse([]byte(`{"ev":"step","n":1,"name":"a","slug":"a","status":"ok","rc":0,"duration_ms":1,"ended_at":"08:45:03"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.Step == nil || ev.Step.EndedAt != "08:45:03" {
		t.Fatalf("got %+v", ev.Step)
	}
}

func TestEncodeEventRoundTrip(t *testing.T) {
	line, err := EncodeEvent("step", &StepEvent{N: 2, Name: "<B>", Slug: "b", Status: "disabled", Tail: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(line)
	if !strings.HasPrefix(s, `{"ev":"step","n":2,`) {
		t.Errorf("ev が先頭にない: %s", s)
	}
	if strings.Contains(s, `"pos"`) {
		t.Errorf("pos を持たないステップに pos が出た: %s", s)
	}
	if !strings.Contains(s, `"name":"<B>"`) || !strings.Contains(s, `"tail":[]`) {
		t.Errorf("HTML エスケープ・空配列の扱いが違う: %s", s)
	}
	ev, err := Parse(line)
	if err != nil || ev.Ev != "step" || ev.Step.Name != "<B>" {
		t.Fatalf("読み戻せない: %v %+v", err, ev)
	}

	line, _ = EncodeEvent("start", &StartEvent{N: 1, Pos: 1, Name: "A", Slug: "a", At: "08:38:00"})
	if string(line) != `{"ev":"start","n":1,"pos":1,"name":"A","slug":"a","at":"08:38:00"}` {
		t.Errorf("start = %s", line)
	}
}

// attempt / retried / human は、値が無いとき JSON に出さない（古い読み手の入力を変えない）。
func TestOptionalFieldsOmittedWhenEmpty(t *testing.T) {
	stepLine, err := EncodeEvent("step", &StepEvent{N: 1, Name: "A", Slug: "a", Status: "ok", Tail: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stepLine), `"attempt"`) {
		t.Errorf("attempt が無いのに JSON に出た: %s", stepLine)
	}
	startLine, err := EncodeEvent("start", &StartEvent{N: 1, Name: "A", Slug: "a", At: "08:00:00"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(startLine), `"attempt"`) {
		t.Errorf("start の attempt が無いのに JSON に出た: %s", startLine)
	}
	sumLine, err := EncodeEvent("summary", &SummaryEvent{
		Actions:  []ActionItem{{Step: 1, ID: "a.bad", Text: "壊れている"}},
		Todos:    []TodoItem{},
		Infos:    []InfoItem{},
		Resolved: []string{},
		Disabled: []DisabledItem{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sumLine), `"retried"`) {
		t.Errorf("retried が無いのに JSON に出た: %s", sumLine)
	}
	if strings.Contains(string(sumLine), `"human"`) {
		t.Errorf("human が付かない要対応に human が出た: %s", sumLine)
	}
}

// attempt / retried / human は、値があるときだけ出て読み戻せる。
func TestOptionalFieldsPresentWhenSet(t *testing.T) {
	stepLine, err := EncodeEvent("step", &StepEvent{N: 1, Name: "A", Slug: "a", Status: "ok", Attempt: 2, Tail: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stepLine), `"attempt":2`) {
		t.Errorf("attempt が出ない: %s", stepLine)
	}
	ev, err := Parse(stepLine)
	if err != nil || ev.Step == nil || ev.Step.Attempt != 2 {
		t.Fatalf("attempt を読み戻せない: %v %+v", err, ev.Step)
	}
	startLine, err := EncodeEvent("start", &StartEvent{N: 1, Name: "A", Slug: "a", At: "08:00:00", Attempt: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(startLine), `"attempt":2`) {
		t.Errorf("start の attempt が出ない: %s", startLine)
	}
	sumLine, err := EncodeEvent("summary", &SummaryEvent{
		Actions:  []ActionItem{{Step: 1, ID: "a.pick", Text: "選ぶ", Human: true}},
		Todos:    []TodoItem{},
		Infos:    []InfoItem{},
		Resolved: []string{},
		Disabled: []DisabledItem{},
		Retried:  []RetriedItem{{N: 1, Name: "A", Slug: "a", Status: "ok"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sumLine), `"human":true`) {
		t.Errorf("human が出ない: %s", sumLine)
	}
	if !strings.Contains(string(sumLine), `"retried":[{"n":1,"name":"A","slug":"a","status":"ok"}]`) {
		t.Errorf("retried が出ない: %s", sumLine)
	}
	res, err := Encode(JSONResult{Steps: []JSONStep{}, Retried: []RetriedItem{{N: 1, Name: "A", Slug: "a", Status: "ok"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res), `"retried":[{"n":1,"name":"A","slug":"a","status":"ok"}]`) {
		t.Errorf("--json の retried が出ない: %s", res)
	}
	noRes, err := Encode(JSONResult{Steps: []JSONStep{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(noRes), `"retried"`) {
		t.Errorf("再実行が無いのに --json に retried が出た: %s", noRes)
	}
}
