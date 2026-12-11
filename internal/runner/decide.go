package runner

import (
	"fmt"
	"strings"
	"time"

	"github.com/rengotaku/myroutine/internal/eventlog"
	"github.com/rengotaku/myroutine/internal/ledger"
)

// 未対応のまま何日たったら「続ける／頻度を下げる／やめる」を聞くか（ADR 0009）。
// 間隔（step_cadence）のあるステップは発火が週や月に 1 回なので、長めに待つ。
const (
	askAfterDaysDaily   = 5
	askAfterDaysCadence = 7
)

const decideUsage = "Usage: myroutine decide <id> keep|slower|stop"

// askAfterDays は slug のステップで、聞くまでに待つ日数。
func (r *Runner) askAfterDays(slug string) int {
	for _, s := range r.steps {
		if s.Slug == slug && s.Cadence != "" && s.Cadence != "daily" {
			return askAfterDaysCadence
		}
	}
	return askAfterDaysDaily
}

// localDay は t の日付（r.now() の地域の 0 時）。
func (r *Runner) localDay(t time.Time) time.Time {
	t = t.In(r.now().Location())
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// daysBetween は from の日付から to の日付までの日数（同じ日なら 0）。
func (r *Runner) daysBetween(from, to time.Time) int {
	d := r.localDay(to).Sub(r.localDay(from)).Hours() / 24
	if d < 0 {
		return 0
	}
	return int(d + 0.5) // 夏時間の 23 / 25 時間を 1 日に丸める
}

// askLines は、見送りが続いた要対応の本文の下に足す行。答えごとにコマンドを 1 行ずつ出す
// （「keep|slower|stop」を 1 行にすると、貼ったときにパイプとして keep が記録される）。
func askLines(id string, days int) string {
	s := fmt.Sprintf("\n      %d 日対応されていません。続ける（keep）・頻度を下げる（slower）・やめる（stop）を決める", days)
	for _, d := range []string{ledger.DecisionKeep, ledger.DecisionSlower, ledger.DecisionStop} {
		s += "\n      → $ myroutine decide " + id + " " + d
	}
	return s
}

// slowerApplies は slower で曜日による間引きを効かせるかどうか。毎日動くステップだけに効かせる。
// 曜日や間隔の決まったステップは、答えた曜日に動かないことがあり、間引くと二度と表示されない。
func (r *Runner) slowerApplies(slug string) bool {
	for _, s := range r.steps {
		if s.Slug == slug {
			return (s.Cadence == "" || s.Cadence == "daily") && s.Weekday == 0
		}
	}
	return false
}

// reviewActions は、要対応を表示する前に、見送りの日数と人の答え（decided）を当てる。
//   - 答えが stop、または slower で今日が答えた曜日でない要対応は表示から外し、件数を情報に出す
//   - 答えが無い、または keep の要対応は、未対応の日数がしきい値以上なら decide の行を足す
//
// 履歴（history.tsv・actions.jsonl）には外した要対応も今までどおり残す。表示だけを変える。
// 履歴が読めないときは何も外さない（隠すより、出し過ぎる側に倒す）。
func (r *Runner) reviewActions(items []eventlog.ActionItem) ([]eventlog.ActionItem, *eventlog.InfoItem) {
	path := ledger.Path(r.cfg.LogDir)
	entries, err := r.loadLedger()
	if err != nil {
		r.diag.warn("要対応の履歴を読めないため、見送りの判定を省きます: " + err.Error())
		return items, nil
	}
	decisions, err := ledger.Decisions(path)
	if err != nil {
		r.diag.warn("decide の記録を読めないため、見送りの判定を省きます: " + err.Error())
		return items, nil
	}
	firstAt := map[string]time.Time{}
	for _, e := range ledger.Open(entries) {
		firstAt[e.ID] = e.FirstAt
	}

	now := r.now()
	var shown []eventlog.ActionItem
	var hidden []string
	hiddenStep := 0
	for _, a := range items {
		d, decided := decisions[a.ID]
		if decided {
			switch d.Decision {
			case ledger.DecisionStop:
				hidden = append(hidden, a.ID+"（stop）")
				if hiddenStep == 0 {
					hiddenStep = a.Step
				}
				continue
			case ledger.DecisionSlower:
				if r.slowerApplies(slugOfID(a.ID)) && now.In(d.At.Location()).Weekday() != d.At.Weekday() {
					hidden = append(hidden, a.ID+"（slower）")
					if hiddenStep == 0 {
						hiddenStep = a.Step
					}
					continue
				}
				shown = append(shown, a) // 週 1 回の表示日。聞き直さない
				continue
			}
		}
		first, open := firstAt[a.ID]
		if !open {
			shown = append(shown, a) // 今回はじめて出た
			continue
		}
		base := first
		if decided && d.Decision == ledger.DecisionKeep && d.At.After(base) {
			base = d.At
		}
		days := r.daysBetween(base, now)
		if days >= r.askAfterDays(slugOfID(a.ID)) {
			a.Text += askLines(a.ID, r.daysBetween(first, now))
		}
		shown = append(shown, a)
	}
	if shown == nil {
		shown = []eventlog.ActionItem{}
	}
	if len(hidden) == 0 {
		return shown, nil
	}
	info := &eventlog.InfoItem{
		Step: hiddenStep,
		ID:   "myroutine.decided",
		Text: fmt.Sprintf("decide の答えで表示を止めた要対応 %d 件: %s\n      戻すときは myroutine decide <id> keep", len(hidden), strings.Join(hidden, ", ")),
	}
	return shown, info
}

// runDecide は `myroutine decide <id> keep|slower|stop`。未対応の要対応にだけ答えを記録する。
func (r *Runner) runDecide(args []string) int {
	if len(args) != 2 || !ledger.ValidDecision(args[1]) {
		r.diag.line(decideUsage)
		return 1
	}
	id, decision := args[0], args[1]
	entries, err := r.loadLedger()
	if err != nil {
		r.diag.line("ERROR: 要対応の履歴を読めません: " + err.Error())
		return 1
	}
	open := false
	for _, e := range ledger.Open(entries) {
		if e.ID == id {
			open = true
			break
		}
	}
	if !open {
		r.diag.line("ERROR: 未対応の要対応ではありません: " + id)
		r.diag.line("       何も記録していません")
		return 1
	}
	if r.opt.DryRun {
		r.diag.info(fmt.Sprintf("[dry-run] decide を書く予定: %s %s", id, decision))
		return 0
	}
	ev := ledger.Event{Ev: ledger.EvDecided, At: r.ledgerStamp(), ID: id, Decision: decision}
	if err := ledger.Append(ledger.Path(r.cfg.LogDir), []ledger.Event{ev}); err != nil {
		r.diag.line("ERROR: 履歴を書き込めません: " + err.Error())
		return 1
	}
	r.diag.info(fmt.Sprintf("decide: %s %s", id, decision))
	if decision == ledger.DecisionStop {
		r.diag.info("ステップごとやめるなら、order から " + slugOfID(id) + " を外す（理由はコミットメッセージに書く）")
	}
	return 0
}
