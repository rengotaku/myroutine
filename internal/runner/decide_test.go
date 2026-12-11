package runner

import (
	"strings"
	"testing"
	"time"

	"github.com/rengotaku/myroutine/internal/eventlog"
	"github.com/rengotaku/myroutine/internal/ledger"
)

var jst = time.FixedZone("", 9*3600)

// 2026-12-11（木）9:00
var decideNow = time.Date(2026, 12, 11, 9, 0, 0, 0, jst)

func decideRunner(t *testing.T) (*Runner, *strings.Builder) {
	t.Helper()
	var buf strings.Builder
	epoch := decideNow.Unix()
	r := &Runner{
		cfg:   Config{LogDir: t.TempDir(), NowEpoch: &epoch},
		diag:  &diag{w: &buf},
		steps: []*Step{{N: 1, Slug: "net", Cadence: "daily"}, {N: 2, Slug: "mon", Cadence: "monthly"}},
	}
	return r, &buf
}

func daysAgo(n int) string { return decideNow.AddDate(0, 0, -n).Format(time.RFC3339) }

func appendEvents(t *testing.T, r *Runner, evs ...ledger.Event) {
	t.Helper()
	if err := ledger.Append(ledger.Path(r.cfg.LogDir), evs); err != nil {
		t.Fatal(err)
	}
}

func seen(id string, ago int) ledger.Event {
	return ledger.Event{Ev: ledger.EvSeen, At: daysAgo(ago), ID: id, Slug: slugOfID(id), Text: "x"}
}

func decided(id, d string, ago int) ledger.Event {
	return ledger.Event{Ev: ledger.EvDecided, At: daysAgo(ago), ID: id, Decision: d}
}

func actItem(step int, id string) eventlog.ActionItem {
	return eventlog.ActionItem{Step: step, ID: id, Text: "本文"}
}

func asked(a eventlog.ActionItem) bool {
	for _, d := range []string{"keep", "slower", "stop"} {
		if !strings.Contains(a.Text, "→ $ myroutine decide "+a.ID+" "+d+"\n") && !strings.HasSuffix(a.Text, "→ $ myroutine decide "+a.ID+" "+d) {
			return false
		}
	}
	return !strings.Contains(a.Text, "|")
}

func TestReviewActionsAskThreshold(t *testing.T) {
	r, _ := decideRunner(t)
	appendEvents(t, r,
		seen("net.a", 5), // 間隔なし: 5 日で聞く
		seen("net.b", 4), // 4 日はまだ
		seen("mon.c", 7), // 間隔あり: 7 日で聞く
		seen("mon.d", 6), // 6 日はまだ
	)
	got, hidden := r.reviewActions([]eventlog.ActionItem{
		actItem(1, "net.a"), actItem(1, "net.b"), actItem(2, "mon.c"), actItem(2, "mon.d"), actItem(1, "net.new"),
	})
	if hidden != nil {
		t.Fatalf("hidden = %+v", hidden)
	}
	want := map[string]bool{"net.a": true, "net.b": false, "mon.c": true, "mon.d": false, "net.new": false}
	if len(got) != len(want) {
		t.Fatalf("got %d items", len(got))
	}
	for _, a := range got {
		if asked(a) != want[a.ID] {
			t.Errorf("%s: asked = %v, want %v\n%s", a.ID, asked(a), want[a.ID], a.Text)
		}
	}
	if !strings.Contains(got[0].Text, "5 日対応されていません") {
		t.Errorf("日数が本文に無い: %q", got[0].Text)
	}
}

func TestReviewActionsDecisions(t *testing.T) {
	r, _ := decideRunner(t)
	appendEvents(t, r,
		seen("net.stop", 20), decided("net.stop", "stop", 10),
		// 7 日前の 12/4 も木曜 → 今日は表示日
		seen("net.slow-day", 20), decided("net.slow-day", "slower", 7),
		seen("net.slow-off", 20), decided("net.slow-off", "slower", 3),
		// keep は答えた日から数え直す。表示する日数は未対応になってからの日数
		seen("net.keep-recent", 10), decided("net.keep-recent", "keep", 2),
		seen("net.keep-old", 10), decided("net.keep-old", "keep", 5),
		// 間隔のあるステップは答えた曜日に動かないことがあるので、slower でも間引かない
		seen("mon.slow", 20), decided("mon.slow", "slower", 3),
	)
	got, hidden := r.reviewActions([]eventlog.ActionItem{
		actItem(1, "net.stop"), actItem(1, "net.slow-day"), actItem(1, "net.slow-off"),
		actItem(1, "net.keep-recent"), actItem(1, "net.keep-old"), actItem(2, "mon.slow"),
	})
	byID := map[string]eventlog.ActionItem{}
	for _, a := range got {
		byID[a.ID] = a
	}
	if _, ok := byID["net.stop"]; ok {
		t.Error("stop が表示されている")
	}
	if _, ok := byID["net.slow-off"]; ok {
		t.Error("slower が表示日以外に表示されている")
	}
	if a, ok := byID["net.slow-day"]; !ok || asked(a) {
		t.Errorf("slower の表示日: ok=%v asked=%v", ok, asked(a))
	}
	if a, ok := byID["mon.slow"]; !ok || asked(a) {
		t.Errorf("間隔のあるステップの slower: ok=%v asked=%v", ok, asked(a))
	}
	if asked(byID["net.keep-recent"]) {
		t.Error("keep から 2 日で聞き直している")
	}
	if a := byID["net.keep-old"]; !asked(a) || !strings.Contains(a.Text, "10 日対応されていません") {
		t.Errorf("keep から 5 日で聞き直していない: %q", a.Text)
	}
	if hidden == nil || !strings.Contains(hidden.Text, "2 件") ||
		!strings.Contains(hidden.Text, "net.stop（stop）") || !strings.Contains(hidden.Text, "net.slow-off（slower）") {
		t.Fatalf("hidden = %+v", hidden)
	}
}

func TestRunDecide(t *testing.T) {
	r, out := decideRunner(t)
	appendEvents(t, r, seen("net.a", 3))

	for _, args := range [][]string{{"net.a"}, {"net.a", "later"}, {"net.zzz", "stop"}} {
		if code := r.runDecide(args); code != 1 {
			t.Errorf("%v: code = %d", args, code)
		}
	}
	if ds, _ := ledger.Decisions(ledger.Path(r.cfg.LogDir)); len(ds) != 0 {
		t.Fatalf("失敗時に書いている: %+v", ds)
	}

	if code := r.runDecide([]string{"net.a", "stop"}); code != 0 {
		t.Fatalf("code = %d: %s", code, out.String())
	}
	ds, err := ledger.Decisions(ledger.Path(r.cfg.LogDir))
	if err != nil || ds["net.a"].Decision != "stop" {
		t.Fatalf("decisions = %+v, err = %v", ds, err)
	}
	if !strings.Contains(out.String(), "order から net を外す") {
		t.Errorf("stop の案内が無い: %s", out.String())
	}

	// decided は要対応の開閉に関わらず、壊れた行としても数えない
	entries, skipped, err := ledger.Load(ledger.Path(r.cfg.LogDir))
	if err != nil || skipped != 0 || len(ledger.Open(entries)) != 1 {
		t.Fatalf("entries = %+v skipped = %d err = %v", entries, skipped, err)
	}
}
