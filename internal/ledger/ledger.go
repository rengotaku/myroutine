// Package ledger は要対応の履歴（actions.jsonl）の読み書きを持つ。
//
// 1 行 1 イベントの追記専用ファイルで、実行ごとの「出た（seen）」「出なくなった
// （cleared）」と、人が打った「片付けた（done）」を残す。読むときに id ごとに畳み、
// 開いている要対応と閉じた要対応を分ける。runner（書く）と view（読む）が共有する。
package ledger

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const FileName = "actions.jsonl"

const (
	EvSeen    = "seen"
	EvCleared = "cleared"
	EvDone    = "done"
	// EvDecided は、人が `myroutine decide` で答えた「続ける／頻度を下げる／やめる」。
	// 要対応の開閉には関わらない（畳むときは読み飛ばし、Decisions が拾う）。
	EvDecided = "decided"
)

// 見送りが続いた要対応への答え。
const (
	DecisionKeep   = "keep"   // 続ける。答えた日から同じ日数が過ぎたらもう一度聞く
	DecisionSlower = "slower" // 頻度を下げる。答えた日と同じ曜日にだけ表示する
	DecisionStop   = "stop"   // やめる。表示しない（記録は続ける）
)

// ValidDecision は decide に渡せる答えかどうか。
func ValidDecision(s string) bool {
	return s == DecisionKeep || s == DecisionSlower || s == DecisionStop
}

// Status は畳んだあとの要対応の状態。
type Status string

const (
	StatusOpen    Status = "open"
	StatusDone    Status = "done"
	StatusCleared Status = "cleared"
)

// Event は actions.jsonl の 1 行。seen だけが slug / step_name / text を持つ。
type Event struct {
	Ev       string `json:"ev"`
	At       string `json:"at"`
	ID       string `json:"id"`
	Slug     string `json:"slug,omitempty"`
	StepName string `json:"step_name,omitempty"`
	Text     string `json:"text,omitempty"`
	Decision string `json:"decision,omitempty"` // decided のときだけ
}

// Entry は id ごとに畳んだ 1 件。同じ id が閉じたあとにまた出たら別の Entry になる。
type Entry struct {
	ID       string
	Slug     string
	StepName string
	Text     string // 最新の本文
	FirstAt  time.Time
	LastAt   time.Time // 最後に seen した時刻
	Seen     int
	Status   Status
	ClosedAt time.Time // open のときはゼロ値
}

// Path は状態ディレクトリ内の actions.jsonl のパス。
func Path(logDir string) string { return filepath.Join(logDir, FileName) }

// Append はイベントを 1 回の書き込みで追記する（上書きしない）。
func Append(path string, evs []Event) error {
	if len(evs) == 0 {
		return nil
	}
	var buf []byte
	for _, e := range evs {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		buf = append(append(buf, b...), '\n')
	}
	// 前回が改行なしで途切れていたら、先に改行を足して新しい行を壊さない
	if last, ok := lastByte(path); ok && last != 10 {
		buf = append([]byte{10}, buf...)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Load はファイルを畳んで、開いた順の Entry と、読み飛ばした行数を返す。
// ファイルが無いのは 0 件として正常。壊れた行（JSON でない・時刻や id が不正・
// 未知の ev）は飛ばして skipped に数える。
func Load(path string) (entries []Entry, skipped int, err error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	defer f.Close()

	openIdx := map[string]int{} // id → entries 内の、いま開いている件
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) != nil || e.ID == "" {
			skipped++
			continue
		}
		at, perr := time.Parse(time.RFC3339, e.At)
		if perr != nil {
			skipped++
			continue
		}
		switch e.Ev {
		case EvSeen:
			if i, ok := openIdx[e.ID]; ok {
				en := &entries[i]
				en.Seen++
				en.Text, en.Slug, en.StepName = e.Text, e.Slug, e.StepName
				en.LastAt = at
				continue
			}
			entries = append(entries, Entry{
				ID: e.ID, Slug: e.Slug, StepName: e.StepName, Text: e.Text,
				FirstAt: at, LastAt: at, Seen: 1, Status: StatusOpen,
			})
			openIdx[e.ID] = len(entries) - 1
		case EvDecided:
			continue // 開閉には関わらない
		case EvCleared, EvDone:
			i, ok := openIdx[e.ID]
			if !ok {
				continue // 開いていない id への閉じは何もしない
			}
			entries[i].Status = StatusCleared
			if e.Ev == EvDone {
				entries[i].Status = StatusDone
			}
			entries[i].ClosedAt = at
			delete(openIdx, e.ID)
		default:
			skipped++
		}
	}
	if err := sc.Err(); err != nil {
		return entries, skipped, fmt.Errorf("%s を読めません: %w", path, err)
	}
	return entries, skipped, nil
}

// Decision は id ごとの最新の答え。
type Decision struct {
	Decision string
	At       time.Time
}

// Decisions は decided イベントを id ごとに畳み、最後の答えを返す。答えは要対応が
// 閉じて再び開いても引き継ぐ（同じ id は同じ種類の催促なので、やめたものは
// やめたままにする）。ファイルが無いのは 0 件として正常。壊れた行は飛ばす。
func Decisions(path string) (map[string]Decision, error) {
	out := map[string]Decision{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Ev != EvDecided || e.ID == "" || !ValidDecision(e.Decision) {
			continue
		}
		at, perr := time.Parse(time.RFC3339, e.At)
		if perr != nil {
			continue
		}
		out[e.ID] = Decision{Decision: e.Decision, At: at}
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("%s を読めません: %w", path, err)
	}
	return out, nil
}

// Open は未対応（open）の Entry だけを返す。
func Open(entries []Entry) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Status == StatusOpen {
			out = append(out, e)
		}
	}
	return out
}

// lastByte はファイル末尾の 1 バイト。ファイルが無い・空・読めないときは ok=false。
func lastByte(path string) (b byte, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return 0, false
	}
	var one [1]byte
	if _, err := f.ReadAt(one[:], st.Size()-1); err != nil {
		return 0, false
	}
	return one[0], true
}
