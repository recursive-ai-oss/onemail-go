#!/usr/bin/env bash
# Usage: fuzz.sh SHARD SHARDS
#
# Runs share SHARD (1 to SHARDS) of the Fuzz targets in this checkout, with a
# go.work that joins its modules in place. Environment:
#
#   FUZZ_OUT        directory for results, outside the checkout (required)
#   PARSER_SECONDS  fuzzing time of a target that parses outside input (900)
#   WRITER_SECONDS  fuzzing time of a writer or builder (300)
#   TARGETS         extended regular expression over "directory FuzzName" (.)
#
# FUZZ_OUT gets summary.md, corpus/ (the grown corpus, laid out as under
# $GOCACHE/fuzz) and, per target that did not pass, crashers/<target>/ with the
# log and the failing input, if the go command wrote one.
#
# A target that runs for two minutes or more and makes fewer than 8 executions
# a second is STARVED: it passed without really being fuzzed. The slowest honest
# one, which renders pages, makes about 15 to 30.
#
# Exit status 1 if a target did not pass, or if "go test -list" and the
# sources disagree about which targets exist.
set -uo pipefail

shard=${1:?usage: fuzz.sh SHARD SHARDS}
shards=${2:?usage: fuzz.sh SHARD SHARDS}
out=${FUZZ_OUT:?}
parser=${PARSER_SECONDS:-900}
writer=${WRITER_SECONDS:-300}
export TARGETS=${TARGETS:-.}
for n in "$shard" "$shards" "$parser" "$writer"; do
	[[ $n =~ ^[1-9][0-9]*$ ]] || { echo "fuzz.sh: not a positive whole number: $n" >&2; exit 2; }
done

# These take input that is mostly the program's own, so they get less time.
writers='^(FuzzBuild|FuzzCompose|FuzzEdit|FuzzEncapsulate|FuzzEncoder|FuzzSafeName|FuzzSign)$'
module=recursiveai.org/go/onemail

cd "$(dirname "$0")/.." || exit 2
export LC_ALL=C
mkdir -p "$out/log" "$out/corpus" "$out/crashers"

# Every target as "directory FuzzName": once from the sources, once from the go command.
declared=$(grep -rE '^func Fuzz[A-Za-z0-9_]*\(' --include='*_test.go' . |
	sed -E 's/^([^:]*)\/[^/:]*:func (Fuzz[A-Za-z0-9_]*)\(.*/\1 \2/; s/^\.\///' | sort)
: >"$out/log/list.log"
for m in . crypto render cmd/onemail; do
	# A package that does not build fails this; its targets then show as missing.
	(cd "$m" && go test -list '^Fuzz' ./...) >>"$out/log/list.log" 2>&1
done
listed=$(awk -v module="$module" '
	/^Fuzz/ { name[++n] = $1; next }
	$1 == "ok" {
		dir = substr($2, length(module) + 2)
		for (i = 1; i <= n; i++) print (dir == "" ? "." : dir), name[i]
		n = 0
	}' "$out/log/list.log" | sort)

# The share: longest targets first, each to the shard with the least time so far.
selected=$(awk -v writers="$writers" -v parser="$parser" -v writer="$writer" \
	'$0 ~ ENVIRON["TARGETS"] { print ($2 ~ writers ? writer : parser), $1, $2 }' <<<"$declared") || exit 2
[ -n "$selected" ] || { echo "fuzz.sh: no target matches $TARGETS" >&2; exit 1; }
share=$(sort -k1,1nr -k2 <<<"$selected" | awk -v shard="$shard" -v shards="$shards" '{
	min = 1
	for (i = 2; i <= shards; i++) if (load[i] < load[min]) min = i
	load[min] += $1
	if (min == shard) print
}')

# Two targets at a time with two workers each: a hosted runner has 4 cores.
jobs=2
# Refuse a share that the job's time limit would cut off (GitHub allows 6 hours).
minutes=$(awk -v jobs="$jobs" '{ t = $1 + 60; sum += t; if (t > max) max = t }
	END { t = sum / jobs; if (max > t) t = max; print int(t / 60) + 1 }' <<<"$share")
echo "share $shard of $shards: $(grep -c . <<<"$share") of $(grep -c . <<<"$selected") targets, $jobs at once, about $minutes minutes"
if ((minutes > 320)); then
	echo "fuzz.sh: too long for one job; give fewer seconds or select fewer targets" >&2
	exit 1
fi

summary=$out/summary.md
printf '| target | seconds | executions | new inputs | result |\n|---|--:|--:|--:|---|\n' >"$summary"

# shellcheck disable=SC2329 # run by xargs below
one() { # seconds directory name
	local secs=$1 dir=$2 name=$3 key log start rc execs new result input corpus
	key=${dir//\//_}_$name
	[ "$dir" != . ] || key=root_$name
	log=$out/log/$key.log
	start=$SECONDS
	# Minimising is bounded by runs, not by time: with a large seed, such as a
	# whole PST, a time limit is used up on every new input.
	# The outer limit covers the build and a fuzzer that never comes back.
	(cd "$dir" && timeout -k 10 $((secs + 300)) go test -run '^$' -fuzz "^$name\$" -fuzztime "${secs}s" -fuzzminimizetime 10x -parallel 2 .) >"$log" 2>&1
	rc=$?
	execs=$(grep -oE 'execs: [0-9]+' "$log" | tail -1 | grep -oE '[0-9]+')
	new=$(grep -oE 'new interesting: [0-9]+' "$log" | tail -1 | grep -oE '[0-9]+')
	if ((rc == 0)); then
		result=ok
		if ((${execs:-0} == 0)); then
			result='NO EXECUTIONS'
		elif ((secs >= 120 && execs < 8 * secs)); then
			result=STARVED
		fi
	elif grep -qE '\[(build|setup) failed\]' "$log"; then
		result='BUILD FAILED'
	elif grep -qE 'signal: killed|out of memory|cannot allocate memory' "$log"; then
		result='OUT OF MEMORY'
	elif ((rc == 124 || rc == 137)) || grep -qE 'deadlocked!|fuzzing process hung' "$log"; then
		result=HANG
	elif grep -qE 'Failing input written|^ *--- FAIL' "$log"; then
		result=CRASH
	else
		result=FAILED
	fi

	corpus=$(go env GOCACHE)/fuzz/$module
	[ "$dir" = . ] || corpus=$corpus/$dir
	if [ -d "$corpus/$name" ]; then
		mkdir -p "$out/corpus/${corpus#*/fuzz/}"
		cp -r "$corpus/$name" "$out/corpus/${corpus#*/fuzz/}/"
	fi
	if [ "$result" != ok ]; then
		mkdir -p "$out/crashers/$key"
		cp "$log" "$out/crashers/$key/log.txt"
		input=$(sed -nE 's/.*Failing input written to (testdata[^ ]*).*/\1/p' "$log" | head -1)
		[ -z "$input" ] || cp "$dir/$input" "$out/crashers/$key/"
	fi
	printf '| %s %s | %d | %d | %d | %s |\n' "$dir" "$name" $((SECONDS - start)) "${execs:-0}" "${new:-0}" "$result" |
		tee -a "$summary"
}
export -f one
export out module summary
[ -z "$share" ] || xargs -r -n 3 -P "$jobs" bash -c 'one "$@"' one <<<"$share"

status=0
ran=$(($(grep -c '^| ' "$summary") - 1)) # less the heading
passed=$(grep -c '| ok |$' "$summary")
want=$(grep -c . <<<"$share")
echo "$passed of $want targets passed"
((passed == want && ran == want)) || status=1
if [ "$declared" != "$listed" ]; then
	status=1
	{
		printf '\nThe sources (<) and "go test -list" (>) disagree; a package that does not build also shows here:\n\n```\n'
		diff <(echo "$declared") <(echo "$listed") | grep '^[<>]'
		printf '```\n'
	} | tee -a "$summary"
fi
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then cat "$summary" >>"$GITHUB_STEP_SUMMARY"; fi
exit $status
