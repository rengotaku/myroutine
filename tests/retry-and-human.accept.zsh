#!/bin/zsh
# 失敗したステップの再実行と、人の判断の印の受け入れ検査（#83）。
# 使い方: zsh tests/retry-and-human.accept.zsh <myroutine の実行ファイル>
# 使い捨てのステップを作って外から動かし、JSONL・履歴・日次ログ・終了コードだけを見る。
emulate -R zsh
setopt pipefail
BIN=${1:A}
[[ -x $BIN ]] || { print -ru2 -- "実行ファイルが無い: $1"; exit 2 }
T=$(mktemp -d -t mraccept-XXXXXX) || exit 1
trap 'rm -rf -- "$T"' EXIT
export MYROUTINE_SUMMARY_CHECK=0 MYROUTINE_ACTION_CHECK=0 NO_COLOR=1
integer pass=0 fail=0
check() { # <名前> <条件の終了コード> [詳細]
  if (( $2 == 0 )); then print -r -- "PASS  $1"; (( pass++ ))
  else print -r -- "FAIL  $1"; [[ -n ${3:-} ]] && print -r -- "$3" | head -6 | sed 's/^/        /'; (( fail++ )); fi
}
fresh() {
  rm -rf -- $T/s $T/l $T/c; mkdir -p $T/s $T/l $T/c; : > $T/s/order
  export MYROUTINE_STEPS_DIR=$T/s MYROUTINE_LOG_DIR=$T/l COUNT=$T/c
}
# ステップを作る。中では n（何回目の実行か）が使える。実行順は $COUNT/trace に残る
step() { # <slug> <宣言> <step_run の中身>
  print -r -- "step_name=\"名前-$1\"
$2
step_run() {
  print x >> \$COUNT/$1; print -r -- $1 >> \$COUNT/trace
  local n=\$(wc -l < \$COUNT/$1); n=\${n// /}
  $3
}" > $T/s/$1.sh
  print -r -- $1 >> $T/s/order
}
run() { rc=0; $BIN "$@" > $T/out 2> $T/err || rc=$? }
times() { [[ -f $COUNT/$1 ]] && wc -l < $COUNT/$1 | tr -d ' ' || print 0 }
q() { jq -rs "$1" $T/out 2>/dev/null }   # JSONL 全体を配列にして引く

# ---- 再実行 ----
fresh
step flaky "step_critical=true" 'add_info note "情報$n"; if (( n == 1 )); then add_action bad "1 回目の要対応" --cmd "x"; return 1; fi; emit_summary "二回目"'
step after "" ':'
run --jsonl
check "R1 1 回目だけ失敗するステップは 2 回実行される" $(( $(times flaky) == 2 ? 0 : 1 )) "実行回数 $(times flaky)"
check "R2 再実行は全ステップの後" $([[ $(paste -sd, $COUNT/trace) == flaky,after,flaky ]]; print $?) "$(paste -sd, $COUNT/trace)"
check "R3 critical でも再実行で成功すれば終了コード 0" $(( rc == 0 ? 0 : 1 )) "rc=$rc"
check "R4 1 回目の step は fail で attempt なし、2 回目は ok で attempt 2" $([[ $(q '[.[]|select(.ev=="step" and .slug=="flaky")|"\(.status):\(.attempt // 0)"]|join(",")') == "fail:0,ok:2" ]]; print $?) "$(q '[.[]|select(.ev=="step" and .slug=="flaky")|"\(.status):\(.attempt // 0)"]|join(",")')"
check "R5 1 回目の要対応と critical の要対応が残らない" $([[ $(q '.[]|select(.ev=="summary")|.actions|length') == 0 ]]; print $?) "$(q '.[]|select(.ev=="summary")|.actions')"
check "R6 情報が二重に出ない" $([[ $(q '[.[]|select(.ev=="summary")|.infos[]|select(.id=="flaky.note")|.text]|join("/")') == "情報2" ]]; print $?) "$(q '.[]|select(.ev=="summary")|.infos')"
check "R7 summary.retried に最終の状態が入る" $([[ $(q '.[]|select(.ev=="summary")|(.retried // [])|map("\(.slug):\(.status)")|join(",")') == "flaky:ok" ]]; print $?) "$(q '.[]|select(.ev=="summary")|.retried')"
check "R8 履歴の「成功した slug」に入り、前回成功日も書かれる" $([[ $(cut -f4 $T/l/history.tsv) == *flaky* && -s $T/l/last-run/flaky ]]; print $?) "$(cat $T/l/history.tsv)"
check "R9 日次ログに再実行の見出しがある" $(grep -q '── \[1\] 名前-flaky（再実行） ──' $T/l/*.txt; print $?) "$(grep '──' $T/l/*.txt)"

fresh
step dead "step_critical=true" 'add_action bad "$n 回目の要対応" --cmd "x"; return 3'
run --jsonl
check "R10 直らないステップも 2 回で止まる" $(( $(times dead) == 2 ? 0 : 1 )) "実行回数 $(times dead)"
check "R11 2 回とも失敗した critical は終了コード 1" $(( rc == 1 ? 0 : 1 )) "rc=$rc"
check "R12 要対応は 2 回目の分だけ、critical は 1 件" $([[ $(q '[.[]|select(.ev=="summary")|.actions[]|.id+"="+(.text|split("\n")[0])]|sort|join(",")') == "dead.__critical=名前-dead が失敗（critical）— 要確認,dead.bad=2 回目の要対応" ]]; print $?) "$(q '[.[]|select(.ev=="summary")|.actions[]|.id+"="+(.text|split("\n")[0])]|sort|join(",")')"
check "R13 失敗したステップは履歴の「成功した slug」に入らない" $([[ $(cut -f4 $T/l/history.tsv) != *dead* && $(cut -f5 $T/l/history.tsv) == dead=* ]]; print $?) "$(cat $T/l/history.tsv)"

fresh
step noretry "step_retry=false" 'return 1'
run --jsonl
check "R14 step_retry=false は 1 回だけ" $(( $(times noretry) == 1 ? 0 : 1 )) "実行回数 $(times noretry)
$(head -3 $T/err)"

fresh
step destr "step_destructive=true" 'return 1'
run --jsonl -y
check "R15 破壊的ステップは 1 回だけ" $(( $(times destr) == 1 ? 0 : 1 )) "実行回数 $(times destr)"

fresh
step one "" 'return 1'
run --jsonl one
check "R16 ステップを指定した実行では再実行しない" $([[ $(times one) == 1 && $(q '.[]|select(.ev=="summary")|has("retried")') == false ]]; print $?) "実行回数 $(times one)"
run --jsonl -n
check "R17 dry-run では再実行しない" $(( $(times one) == 2 ? 0 : 1 )) "実行回数 $(times one)（指定実行の 1 回 + dry-run の 1 回）"

fresh
step slow "step_timeout=1" '(( n == 1 )) && sleep 5; return 0'
run --jsonl
check "R18 時間切れも再実行する" $([[ $(q '[.[]|select(.ev=="step" and .slug=="slow")|.status]|join(",")') == "timeout,ok" ]]; print $?) "$(q '[.[]|select(.ev=="step" and .slug=="slow")|.status]|join(",")')"

fresh
step pa "step_parallel=true" '(( n == 1 )) && return 1; return 0'
step pb "step_parallel=true" '(( n == 1 )) && return 1; return 0'
step tail "" ':'
run --jsonl
check "R19 並列のステップも、全部の後に実行順で再実行する" $([[ $(paste -sd, $COUNT/trace | sed 's/^p[ab],p[ab],//') == tail,pa,pb ]]; print $?) "$(paste -sd, $COUNT/trace)"

fresh
step stop "step_abort_on_fail=true" 'return 1'
step never "" ':'
run --jsonl
check "R20 中断した実行では再実行しない" $([[ $(times stop) == 1 && $(times never) == 0 ]]; print $?) "stop $(times stop) 回 / never $(times never) 回"

fresh
step week "step_cadence=weekly" '(( n == 1 )) && return 1; return 0'
run --jsonl; first=$(times week); run --jsonl
check "R21 週次のステップは、再実行の成功で次の週まで動かない" $([[ $first == 2 && $(times week) == 2 ]]; print $?) "1 回目の実行で $first 回 / 2 回目までに $(times week) 回"

fresh
step hang "" 'if (( n == 2 )); then : > $COUNT/second; sleep 20; fi; return 1'
$BIN --jsonl > $T/out 2> $T/err & bgpid=$!
for i in {1..100}; do [[ -f $COUNT/second ]] && break; sleep 0.1; done
if [[ -f $COUNT/second ]]; then kill -TERM $bgpid; wait $bgpid 2>/dev/null; st=0; [[ -s $T/l/history.tsv ]] && st=1; else wait $bgpid 2>/dev/null; st=1; fi
check "R22 再実行の途中で止めたら履歴を書かない" $st "$(cat $T/l/history.tsv 2>/dev/null)"

fresh
step flaky "" '(( n == 1 )) && return 1; return 0'
run
check "R23 人が読むまとめに、再実行で成功したことと最終の件数が出る" $(grep -q '再実行で成功 1 件: 名前-flaky' $T/out && grep -q '成功 1 件 / 失敗 0 件' $T/out; print $?) "$(tail -8 $T/out)"

# ---- 人の判断の印 ----
fresh
step ask "" 'add_action pick "どちらにするか" --cmd "x" --human; add_action broken "壊れている" --cmd "y"'
run --jsonl
check "H1 --human の要対応に human:true が付き、ほかには付かない" $([[ $(q '[.[]|select(.ev=="summary")|.actions[]|"\(.id):\(.human // false)"]|sort|join(",")') == "ask.broken:false,ask.pick:true" ]]; print $?) "$(q '.[]|select(.ev=="summary")|.actions')$(head -3 $T/err)"
run
check "H2 見出しが分かれ、要対応の件数に数えない" $(grep -q '人の判断が要るもの 1 件' $T/out && grep -q '要対応 1 件' $T/out; print $?) "$(grep -E '件' $T/out)"
check "H3 人の判断が要るものが要対応より先に出る" $([[ $(grep -n -E '人の判断が要るもの|⚠ 要対応|✗ 要対応' $T/out | head -1) == *人の判断が要るもの* ]]; print $?) "$(grep -n -E '人の判断|要対応' $T/out)"
check "H4 履歴に要対応と同じように残る" $([[ $(tail -1 $T/l/history.tsv | cut -f3) == *ask.pick* ]]; print $?) "$(cat $T/l/history.tsv)"

fresh
step only "" 'add_action pick "選ぶ" --cmd "x" --human'
run
check "H5 人の判断だけのとき「要対応なし」と出さない" $(grep -q '人の判断が要るもの 1 件' $T/out && ! grep -q '要対応なし' $T/out; print $?) "$(tail -8 $T/out)"

fresh
step both "" 'add_action a "本文" --cmd "x" --human --duty || return 7'
step val "" 'add_action b "本文" --cmd --human || return 7'
run --jsonl
check "H6 --human と --duty の併用、--cmd の値の位置の --human はエラーで積まない" $([[ $(q '[.[]|select(.ev=="step")|.rc]|unique|join(",")') == 7 && $(q '.[]|select(.ev=="summary")|.actions|length') == 0 ]]; print $?) "$(q '[.[]|select(.ev=="step")|"\(.slug)=\(.rc)"]|join(",")')"

print -r -- "$pass passed, $fail failed"
(( fail == 0 ))
