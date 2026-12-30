package format

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/rengotaku/myroutine/internal/eventlog"
	"github.com/rengotaku/myroutine/internal/render"
	"github.com/rengotaku/myroutine/internal/textwidth"
)

func renderBlock(b render.Block, width int, color bool) string {
	var out bytes.Buffer
	render.Render(&out, []render.Block{b}, render.Options{Width: width, Color: color})
	return out.String()
}

// TestTimeoutRendersAsFailure は指摘1（timeout が成功として描画される）の
// 回帰テスト。timeout ステータスは fail と同様に、失敗アイコン・tail・
// rc・全文ログ導線を出し、かつタイムアウトであることが note から読み取れる
// ことを確認する。
func TestTimeoutRendersAsFailure(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1, Log: "/tmp/x.txt"})

	block := st.Step(eventlog.StepEvent{
		N:          1,
		Name:       "ハングするステップ",
		Status:     "timeout",
		RC:         1,
		DurationMs: 600000,
		Note:       "600s",
		Tail:       []string{"line 1", "line 2"},
	})

	got := renderBlock(block, 100, false)

	if !strings.Contains(got, iconFail) {
		t.Fatalf("timeout ステップは失敗アイコンで描画されるべき。got:\n%s", got)
	}
	if strings.Contains(got, iconOK) {
		t.Fatalf("timeout ステップに成功アイコンが混ざってはいけない。got:\n%s", got)
	}
	if !strings.Contains(got, "timeout（600 秒）") {
		t.Fatalf("note の制限秒数を活かしてタイムアウトと分かる表示にすべき。got:\n%s", got)
	}
	if !strings.Contains(got, "│ line 1") || !strings.Contains(got, "│ line 2") {
		t.Fatalf("timeout ステップでも tail が展開されるべき。got:\n%s", got)
	}
	if !strings.Contains(got, "全文: /tmp/x.txt") {
		t.Fatalf("timeout ステップでも全文ログへの導線が出るべき。got:\n%s", got)
	}
}

// TestTimeoutWithoutRCDoesNotShowStrayRC は rc=0 のタイムアウト（プロセスが
// シグナルで落ちて rc が意味を持たない場合）で "rc=0" のような無意味な表示を
// 付けないことを確認する。
func TestTimeoutWithoutRCDoesNotShowStrayRC(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})

	block := st.Step(eventlog.StepEvent{N: 1, Name: "x", Status: "timeout", RC: 0, Note: "5s"})
	got := renderBlock(block, 100, false)

	if strings.Contains(got, "rc=") {
		t.Fatalf("rc=0 のときは rc= を出すべきではない。got:\n%s", got)
	}
	if !strings.Contains(got, "timeout（5 秒）") {
		t.Fatalf("rc が 0 でも timeout であることは表示すべき。got:\n%s", got)
	}
}

// TestDisabledStepNotRenderedImmediately は指摘2（disabled が即時描画される）
// の回帰テスト。disabled の step イベントは skip 同様、即時描画せず空の
// Block を返す（summary の disabled 一覧だけで「⊘ 無効」を出す）ことを
// 確認する。
func TestDisabledStepNotRenderedImmediately(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})

	block := st.Step(eventlog.StepEvent{N: 1, Name: "無効ステップ", Status: "disabled", Note: "reason"})
	if len(block.Lines) != 0 {
		t.Fatalf("disabled の step イベントは即時描画してはいけない。got: %+v", block.Lines)
	}

	// pendingSkip にも溜めない（skip とは別の系統）。summary が
	// disabled を含んでいなくても FlushSkips に混入しないことを確認する。
	skipBlock := st.FlushSkips()
	if len(skipBlock.Lines) != 0 {
		t.Fatalf("disabled は pendingSkip に混ざってはいけない。got: %+v", skipBlock.Lines)
	}
}

// TestDisabledOnlyRenderedOnceViaSummary は disabled ステップが、即時描画
// パスとサマリの「⊘ 無効」ブロックの両方で二重に出ないことを、Summary()
// の出力全体で確認する。
func TestDisabledOnlyRenderedOnceViaSummary(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})

	// 即時描画は空のはず。
	immediate := st.Step(eventlog.StepEvent{N: 1, Name: "無効ステップ", Status: "disabled", Note: "reason"})
	if len(immediate.Lines) != 0 {
		t.Fatalf("disabled は即時描画してはいけない")
	}

	blocks := st.Summary(eventlog.SummaryEvent{
		Disabled: []eventlog.DisabledItem{{N: 1, Name: "無効ステップ", Reason: "reason"}},
	})
	var out bytes.Buffer
	render.Render(&out, blocks, render.Options{Width: 100})
	got := out.String()

	count := strings.Count(got, "無効ステップ")
	if count != 1 {
		t.Fatalf("disabled ステップは summary で1回だけ出るべき。got %d 回:\n%s", count, got)
	}
}

// TestStepPosOverridesNForProgress は指摘3（[n/total] の分母と分子の基準が
// 違う）の回帰テスト。pos が入力にあれば進捗表示にはそちらを使い、n は
// フィールドとしては消えない（別の場所で対応付けに使えるように）ことを
// 確認する。
func TestStepPosOverridesNForProgress(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 2})

	block := st.Step(eventlog.StepEvent{N: 9, Pos: 2, Name: "B", Status: "ok"})
	got := renderBlock(block, 100, false)

	if !strings.Contains(got, "[2/2]") {
		t.Fatalf("進捗表示は pos/total を使うべき。got:\n%s", got)
	}
	if strings.Contains(got, "[9/2]") {
		t.Fatalf("進捗表示に n をそのまま使ってはいけない（分母とずれる）。got:\n%s", got)
	}
}

// TestStepPosFallsBackToNWhenAbsent は pos を持たない古い入力（zero value）
// でも、従来どおり n をそのまま進捗番号として使えることを確認する
// （後方互換）。
func TestStepPosFallsBackToNWhenAbsent(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 3})

	block := st.Step(eventlog.StepEvent{N: 3, Name: "C", Status: "ok"}) // Pos は zero value
	got := renderBlock(block, 100, false)

	if !strings.Contains(got, "[3/3]") {
		t.Fatalf("pos が無いときは n にフォールバックすべき。got:\n%s", got)
	}
}

// 名前が名前列より長いと Pad が詰める分を持たず、要約とくっついて語の境目が
// 消える（「…棚卸しreview 0」）。名前を切り詰めて空白を必ず残すこと。
func TestLongNameKeepsGapBeforeSummary(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1, Log: "/tmp/x.txt"})
	block := st.Step(eventlog.StepEvent{
		N: 1, Pos: 1,
		Name:       "外部出力ガード advisory の棚卸し",
		Status:     "ok",
		DurationMs: 1000,
		Summary:    "review 0 / code-ratio 0",
	})
	if len(block.Lines) == 0 {
		t.Fatalf("行が無い")
	}
	got := block.Lines[0].Text
	if strings.Contains(got, "棚卸しreview") {
		t.Errorf("名前と要約がくっついている: %q", got)
	}
	if !strings.Contains(got, " review 0 / code-ratio 0") {
		t.Errorf("要約の前に空白が無い: %q", got)
	}
}

func TestStartLine(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 24})

	got := renderBlock(st.Start(eventlog.StartEvent{N: 7, Pos: 5, Name: "Brew Update", At: "08:38:41"}), 100, false)

	want := "  ▶ [5/24] Brew Update" + strings.Repeat(" ", nameCol-len("Brew Update")) + colSep + "開始 08:38\n"
	if got != want {
		t.Fatalf("開始行が違う。got %q want %q", got, want)
	}
}

// 開始行の「開始」と結果行の一言は、名前の長さ（全角・列幅超えを含む）に
// かかわらず同じカラムから始まる。
func TestStartWordAlignsWithResultWord(t *testing.T) {
	names := []string{"AWS SSO Login", "ネット疎通確認", "Dotfiles 差分チェック＋同期", "とても長いステップ名がここに入って列幅を超えるケース"}
	for _, name := range names {
		st := NewState(false)
		st.Run(eventlog.RunEvent{Total: 23})
		start := renderBlock(st.Start(eventlog.StartEvent{N: 3, Pos: 3, Name: name, At: "08:55:00"}), 200, false)
		result := renderBlock(st.Step(eventlog.StepEvent{N: 3, Pos: 3, Name: name, Status: "ok", Summary: "問題なし", DurationMs: 1600}), 200, false)

		startCol := textwidth.Width(start[:strings.Index(start, "開始")])
		resultCol := textwidth.Width(result[:strings.Index(result, "問題なし")])
		if startCol != resultCol {
			t.Errorf("%q: 開始の位置 %d と一言の位置 %d がずれている\nstart:  %q\nresult: %q", name, startCol, resultCol, start, result)
		}
	}
}

// 名前列を固定幅にしても、狭い端末で開始時刻を切り捨てずに折り返す。
func TestStartLineWrapsOnNarrowTerminal(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 24})

	got := renderBlock(st.Start(eventlog.StartEvent{N: 7, Pos: 5, Name: "Brew Update", At: "08:38:41"}), 40, false)

	if !strings.Contains(got, "開始 08:38") {
		t.Fatalf("幅 40 で開始時刻が消えた: %q", got)
	}
	for _, l := range strings.Split(strings.TrimRight(got, "\n"), "\n") {
		if w := textwidth.Width(l); w > 40 {
			t.Errorf("幅 40 を超える行がある（%d）: %q", w, l)
		}
	}
}

func TestStartLineFallsBackToNAndOmitsMissingTime(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 3})

	got := renderBlock(st.Start(eventlog.StartEvent{N: 2, Name: "B"}), 100, false)

	if got != "  ▶ [2/3] B\n" {
		t.Fatalf("got %q", got)
	}
}

func TestStepEndTimeNotShown(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 2})

	got := renderBlock(st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: "A", Status: "ok", Summary: "対象なし", DurationMs: 8100, EndedAt: "08:45:09"}), 100, false)

	// 終了時刻は「開始＋所要時間」で求まり、新しい情報が無いので出さない
	if strings.Contains(got, "終了") {
		t.Fatalf("終了時刻を出してはいけない。got:\n%s", got)
	}
	if !strings.Contains(got, "対象なし  8.1s") {
		t.Fatalf("一言の直後に所要時間が続くべき。got:\n%s", got)
	}
}

// TestResultLineFormatIsUniform は成功・失敗・skip の結果行が
// 「記号 [位置/全件] 名前  一言  所要時間」の同じ書式で出ることを確認する。
func TestResultLineFormatIsUniform(t *testing.T) {
	cases := []struct {
		ev   eventlog.StepEvent
		want string
	}{
		{eventlog.StepEvent{N: 1, Pos: 1, Name: "A", Status: "ok", Summary: "3 件更新", DurationMs: 1200}, "✓ [1/9] A" + strings.Repeat(" ", 31) + "  3 件更新  1.2s"},
		{eventlog.StepEvent{N: 2, Pos: 2, Name: "B", Status: "fail", RC: 2, DurationMs: 300}, "✗ [2/9] B" + strings.Repeat(" ", 31) + "  失敗（終了コード 2）  0.3s"},
		{eventlog.StepEvent{N: 3, Pos: 3, Name: "C", Status: "skip", Note: "コマンド: tmux"}, "⊘ [3/9] C" + strings.Repeat(" ", 31) + "  skip（tmux が無い）"},
		{eventlog.StepEvent{N: 4, Pos: 4, Name: "D", Status: "skip", Note: "コマンド: git, コマンド: zsh"}, "skip（git・zsh が無い）"},
		{eventlog.StepEvent{N: 5, Pos: 5, Name: "E", Status: "skip", Note: "declined (destructive)"}, "skip（確認で N）"},
		{eventlog.StepEvent{N: 6, Pos: 6, Name: "F", Status: "skip", Note: "dry-run (destructive)"}, "skip（dry-run）"},
	}
	for _, c := range cases {
		st := NewState(false)
		st.Run(eventlog.RunEvent{Total: 9})
		got := renderBlock(st.Step(c.ev), 120, false)
		if !strings.Contains(got, c.want) {
			t.Errorf("%q が無い。got:\n%s", c.want, got)
		}
	}
}

func TestSkipReasonShortensHomePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("HOME が取れない")
	}
	if got := skipReason("パス: " + home + "/.oh-my-zsh"); got != "~/.oh-my-zsh が無い" {
		t.Fatalf("got %q", got)
	}
}

func TestStepWithoutEndedAtHasNoEndTime(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 2})

	got := renderBlock(st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: "A", Status: "ok", DurationMs: 8100}), 100, false)

	if strings.Contains(got, "終了") {
		t.Fatalf("ended_at が無い古いイベントに終了時刻を付けてはいけない。got:\n%s", got)
	}
}

func TestCadenceSkipsGatheredAndOtherSkipsShownInline(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 25})
	st.Step(eventlog.StepEvent{N: 6, Name: "Brew Update", Status: "skip", Note: "cadence: weekly（月曜のみ）", Cadence: "weekly・月曜のみ", NextDue: "10-12"})
	st.Step(eventlog.StepEvent{N: 15, Name: "外部出力ガード advisory の棚卸し", Status: "skip", Note: "cadence: weekly（前回 2026-09-30）", Cadence: "weekly", LastRun: "09-30", NextDue: "10-07"})
	inline := renderBlock(st.Step(eventlog.StepEvent{N: 9, Pos: 9, Name: "Progress", Status: "skip", Note: "コマンド: claude"}), 120, false)

	got := renderBlock(st.FlushSkips(), 120, false)

	for _, want := range []string{
		"今日は対象外 2 件（実行間隔による skip）",
		"[6]   Brew Update                       weekly・月曜のみ  次回 10-12",
		"[15]  外部出力ガード advisory の棚卸し  weekly            次回 10-07（前回 09-30）",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q が無い。got:\n%s", want, got)
		}
	}
	// 前提不足の skip は末尾にまとめず、その場で結果行として出す（二重に出さない）
	if strings.Contains(got, "Progress") {
		t.Errorf("前提不足の skip を末尾に出してはいけない。got:\n%s", got)
	}
	if !strings.Contains(inline, "⊘ [9/25] Progress") || !strings.Contains(inline, "skip（claude が無い）") {
		t.Errorf("前提不足の skip がその場で出ていない。got:\n%s", inline)
	}
}

// TestResultLineWrapsInsteadOfTruncating は 80 カラムでも一言と所要時間が
// 切り捨てられず、折り返して残ることを確認する。
func TestResultLineWrapsInsteadOfTruncating(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 25})
	summary := strings.Repeat("あ", 19) + "い" // 40 カラム（上限ちょうど）
	got := renderBlock(st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: "Worktree 同期", Status: "ok", Summary: summary, DurationMs: 1200}), 80, false)
	flat := strings.ReplaceAll(strings.ReplaceAll(got, "\n", ""), " ", "")
	if !strings.Contains(flat, "い1.2s") {
		t.Fatalf("一言の末尾と所要時間が残っていない。got:\n%s", got)
	}
}

// 末尾には、critical かどうかに関係なく失敗・timeout したステップ名と、
// 状態ごとの件数が出る。
func TestSummaryTalliesFailuresAndCounts(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 6})
	for _, ev := range []eventlog.StepEvent{
		{N: 1, Name: "A", Status: "ok"},
		{N: 2, Name: "B", Status: "fail", RC: 1},
		{N: 3, Name: "C", Status: "timeout"},
		{N: 4, Name: "D", Status: "skip", Note: "tmux が無い"},
		{N: 5, Name: "E", Status: "skip", Note: "cadence: weekly"},
		{N: 6, Name: "F", Status: "disabled", Note: "reason"},
	} {
		st.Step(ev)
	}

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{}) {
		got.WriteString(renderBlock(b, 100, false))
	}

	for _, want := range []string{"✗ 失敗 2 件: B, C", "成功 1 件 / 失敗 2 件 / skip 1 件 / 対象外 1 件"} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("末尾に %q が無い:\n%s", want, got.String())
		}
	}
}

// 失敗が無ければ失敗の行は出さず、件数の行だけを出す。
func TestSummaryOmitsFailureLineWhenNoFailure(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})
	st.Step(eventlog.StepEvent{N: 1, Name: "A", Status: "ok"})

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{}) {
		got.WriteString(renderBlock(b, 100, false))
	}
	if strings.Contains(got.String(), "✗ 失敗") {
		t.Errorf("失敗が無いのに失敗の行が出た:\n%s", got.String())
	}
	if !strings.Contains(got.String(), "成功 1 件 / 失敗 0 件 / skip 0 件 / 対象外 0 件") {
		t.Errorf("件数の行が無い:\n%s", got.String())
	}
}

// 狭い端末でも件数の行を切り捨てずに折り返す。
func TestSummaryCountsWrapOnNarrowTerminal(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})
	st.Step(eventlog.StepEvent{N: 1, Name: "A", Status: "ok"})

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{}) {
		got.WriteString(renderBlock(b, 40, false))
	}
	// 実行間隔の skip が無いので「今日は対象外」の行は出ない。「対象外 0 件」は件数の行にしか無い。
	// 折り返しは語の途中でも起きるので、各行の前後の空白を落として連結してから探す
	var joined strings.Builder
	for _, l := range strings.Split(got.String(), "\n") {
		joined.WriteString(strings.TrimSpace(l))
	}
	if !strings.Contains(joined.String(), "対象外 0 件") {
		t.Errorf("幅 40 で対象外の件数が消えた:\n%s", got.String())
	}
	for _, l := range strings.Split(strings.TrimRight(got.String(), "\n"), "\n") {
		if w := textwidth.Width(l); w > 40 {
			t.Errorf("幅 40 を超える行がある（%d）: %q", w, l)
		}
	}
}

// 同じステップから続けて出た要対応は、番号を 1 件目にだけ付ける。番号を繰り返すと
// 別々のステップから出たように見える（#60）。2 件目は本文の開始位置を 1 件目にそろえ、
// 間に空行を入れない。件数は要対応の数のまま。
func TestActionsFromSameStepShareNumber(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{
		Actions: []eventlog.ActionItem{
			{Step: 8, ID: "chrome.relaunch", Text: "再起動待ち\n      動作中: 1 / インストール済み: 2\n      → $ open -a Chrome", New: true},
			{Step: 8, ID: "chrome.stalled", Text: "自動更新が止まっている\n      → $ open chrome://settings/help", New: true},
			{Step: 16, ID: "word.review", Text: "棚卸しする\n      → $ /routine.ai-word-review"},
		},
	}) {
		got.WriteString(renderBlock(b, 100, false))
	}
	want := `  ✗ 要対応 3 件

  ▸ [8] 再起動待ち  NEW
              動作中: 1 / インストール済み: 2
              → $ open -a Chrome
      ▸ 自動更新が止まっている  NEW
              → $ open chrome://settings/help

  ▸ [16] 棚卸しする
              → $ /routine.ai-word-review
`
	if out := got.String(); !strings.Contains(out, want) {
		t.Errorf("同じステップの要対応がまとまっていない:\n--- got\n%s--- want (部分一致)\n%s", out, want)
	}
}

// 要対応のコマンド行だけを着色する。説明の行と、きょう回すもの・情報のコマンド行には付けない。
func TestActionCommandLineIsColored(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1})
	st.Step(eventlog.StepEvent{N: 1, Name: "A", Status: "ok"})

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{
		Actions: []eventlog.ActionItem{{Step: 4, ID: "a", Text: "停止\n      1 件の差分があります。\n      → $ /routine.dotfiles-diff-fix"}},
		Todos:   []eventlog.TodoItem{{Step: 9, ID: "t", Text: "回す\n      → $ /routine.progress-report"}},
	}) {
		got.WriteString(renderBlock(b, 100, true))
	}
	out := got.String()

	if !strings.Contains(out, "\x1b[1;36m$ /routine.dotfiles-diff-fix\x1b[0m") {
		t.Errorf("要対応のコマンド行が着色されていない:\n%q", out)
	}
	if strings.Contains(out, "\x1b[1;36m$ /routine.progress-report") {
		t.Errorf("きょう回すもののコマンド行まで着色された:\n%q", out)
	}
	if strings.Contains(out, "\x1b[1;36m      1 件") || strings.Contains(out, "\x1b[1;36m1 件") {
		t.Errorf("説明の行まで着色された:\n%q", out)
	}
}

// 再実行で 1 回目 fail・2 回目 ok の 2 つの step イベントを渡すと、
// 末尾は成功 1 件 / 失敗 0 件になり、失敗したステップ名に出ない。
func TestRetriedStepCountsFinalResultOnly(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1, Log: "/tmp/x.txt"})
	first := st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: "flaky", Slug: "flaky", Status: "fail", RC: 1})
	second := st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: "flaky", Slug: "flaky", Status: "ok", Summary: "二回目", Attempt: 2})
	if !strings.Contains(renderBlock(second, 100, false), "flaky（再実行）") {
		t.Errorf("再実行の結果行に「（再実行）」が付かない: %s", renderBlock(second, 100, false))
	}
	start := st.Start(eventlog.StartEvent{N: 1, Pos: 1, Name: "flaky", Slug: "flaky", At: "08:00:00", Attempt: 2})
	if !strings.Contains(renderBlock(start, 100, false), "flaky（再実行）") {
		t.Errorf("再実行の開始行に「（再実行）」が付かない: %s", renderBlock(start, 100, false))
	}
	_ = first

	var got strings.Builder
	for _, b := range st.Summary(eventlog.SummaryEvent{Retried: []eventlog.RetriedItem{{N: 1, Name: "flaky", Slug: "flaky", Status: "ok"}}}) {
		got.WriteString(renderBlock(b, 100, false))
	}
	out := got.String()
	if !strings.Contains(out, "成功 1 件 / 失敗 0 件") {
		t.Errorf("最終結果の件数になっていない:\n%s", out)
	}
	if strings.Contains(out, "失敗 1 件:") {
		t.Errorf("再実行で成功したステップが失敗したステップ名に残った:\n%s", out)
	}
	if !strings.Contains(out, "再実行で成功 1 件: flaky") {
		t.Errorf("再実行で成功した件数の行が無い:\n%s", out)
	}
}

// 人の判断が要るものは、要対応とは別の見出しで、要対応より前に出て、
// 要対応の件数に数えない。人の判断だけのときは「要対応なし」と出さない。
func TestHumanActionsHaveOwnHeading(t *testing.T) {
	mk := func(actions []eventlog.ActionItem) string {
		st := NewState(false)
		st.Run(eventlog.RunEvent{Total: 1})
		var got strings.Builder
		for _, b := range st.Summary(eventlog.SummaryEvent{Actions: actions}) {
			got.WriteString(renderBlock(b, 100, false))
		}
		return got.String()
	}
	out := mk([]eventlog.ActionItem{
		{Step: 1, ID: "a.pick", Text: "選ぶ\n      → $ x", Human: true},
		{Step: 1, ID: "a.broken", Text: "壊れている\n      → $ y"},
	})
	if !strings.Contains(out, "人の判断が要るもの 1 件") || !strings.Contains(out, "要対応 1 件") {
		t.Errorf("見出しと件数が分かれていない:\n%s", out)
	}
	if strings.Index(out, "人の判断が要るもの") > strings.Index(out, "要対応 1 件") {
		t.Errorf("人の判断が要るものが要対応より後に出た:\n%s", out)
	}
	only := mk([]eventlog.ActionItem{{Step: 1, ID: "a.pick", Text: "選ぶ\n      → $ x", Human: true}})
	if !strings.Contains(only, "人の判断が要るもの 1 件") || strings.Contains(only, "要対応なし") {
		t.Errorf("人の判断だけのときに要対応なしと出た:\n%s", only)
	}
}

// 名前が長いステップでも、再実行の印（（再実行））は切り詰めずに残す。
func TestRetrySuffixKeptForLongName(t *testing.T) {
	st := NewState(false)
	st.Run(eventlog.RunEvent{Total: 1, Log: "/tmp/x.txt"})
	name := "とても長いステップ名がここに入って列幅を超えるケース"
	start := renderBlock(st.Start(eventlog.StartEvent{N: 1, Pos: 1, Name: name, At: "08:00:00", Attempt: 2}), 120, false)
	if !strings.Contains(start, "（再実行）") {
		t.Errorf("長い名前で開始行の（再実行）が消えた: %s", start)
	}
	result := renderBlock(st.Step(eventlog.StepEvent{N: 1, Pos: 1, Name: name, Status: "ok", Summary: "二回目", Attempt: 2}), 120, false)
	if !strings.Contains(result, "（再実行）") {
		t.Errorf("長い名前で結果行の（再実行）が消えた: %s", result)
	}
}
