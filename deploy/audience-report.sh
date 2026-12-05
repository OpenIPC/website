#!/bin/bash
# Yesterday's audience, people only, as a self-contained HTML page.
#
# Every audience figure this project has had was produced by retyping awk over
# the access log: the 2026-08-25 study, the traffic table in #142, the
# 2026-09-20 proposal. Each run cost a working day, each found a trap the last
# one had missed, and none of the numbers can be compared with each other
# because the method drifted between them. This is the method, written down and
# run nightly, so that next month's number means the same thing as this one
# (#180).
#
# GoAccess does the report. What it cannot do is decide who is a person, and on
# this site that is the whole difficulty: about nine requests in ten are
# automated, and `--ignore-crawlers` only knows the ones that say so.
#
#   deploy/audience-report.sh [log] [outdir]
#   deploy/audience-report.sh --visitors [log]   # the visitor count on its own
#
# Installed as /usr/local/sbin/openipc-audience-report by
# deploy/install-metrics.sh and run by cron; see deploy/cron.d/openipc-metrics.
set -euo pipefail

# Overridable so the country split can be exercised without the installed
# database -- and so a run by hand can point at a copy.
db=${OPENIPC_GEOIP_DB:-/var/lib/GeoIP/dbip-country-lite.mmdb}

# Page views outside the wall, in one day, before a reader counts as engaged
# (#184). Five is a judgement, not a discovery: on 2026-09-21 the wall-excluded
# day split into 290 addresses with one view, 145 with two to four, 57 with
# five to nine and 64 with ten or more, and the ambiguous band is the middle
# one. Set it deliberately rather than tuning it to flatter a month, and if it
# moves, say so in the memo -- a threshold that drifts makes the series it
# feeds incomparable, which is the thing #180 exists to stop.
#
# It is applied PER DAY, never pooled across a period: over a month a crawler
# fetching one page a day clears five and is counted as a reader, where per day
# it never does.
ENGAGED_MIN=${ENGAGED_MIN:-5}

# Page views before a visitor whose every page claims another site as its
# referrer is taken for a crawler rather than a reader; see every_page in
# visitors(). Overridable for a run by hand, like the threshold above.
EVERY_PAGE_MIN=${EVERY_PAGE_MIN:-3}

# Page views before a visitor none of whose pages was reached from the site
# itself is taken for a crawler; see none_inside in visitors().
NONE_INSIDE_MIN=${NONE_INSIDE_MIN:-5}

# The site's own hosts: openipc.org and the mirrors that serve it, and Google's
# translation proxy. A reader moving from one to another is still on the site.
OWN_HOSTS='^(www[.])?openipc[.](org|ru|cloud|link|kz)$|^xn--e1agocfd3c[.]xn--p1ai$|^openipc-org[.]translate[.]goog$'

# Self-declared crawlers that GoAccess's own list misses, plus the tools nobody
# means to count. GoAccess handles the rest under --ignore-crawlers. The beacon
# count applies it too (visitors): a crawler that renders pages runs the
# JavaScript and says what it is.
BOT_UA='bot|crawler|spider|slurp|bingpreview|headless|phantomjs|curl/|wget/|python-requests|go-http-client|libwww|scrapy|facebookexternalhit|semrush|ahrefs|mj12|dotbot|petalbot|yandexbot|censys|zgrab|masscan'

# How many visitors, as opposed to how many requests. GoatCounter answers this
# for pages -- every number it stores is already deduplicated, one visitor per
# page per eight-hour session -- but it cannot answer it for the site, because
# the deduplication is per page and a reader of three pages is three rows.
# Summing its columns is not a visitor count, and its own dashboard totals have
# the same property.
#
# The session it deduplicates on is a hash of address and User-Agent, held in
# memory for eight hours and never written down, so the figure cannot be
# recovered from its database afterwards. It can be recomputed here: the beacon
# request is in this log, and the same pair identifies the same visitor.
# Counting a day's distinct pairs is slightly looser than GoatCounter -- someone
# who returns after nine hours is two sessions there and one visitor here.
#
#   deploy/audience-report.sh --visitors [log]
#
# Printed by the nightly run as well. No goaccess, no country database and no
# root for this mode, so it can be run against any log by hand.
visitors() {
  awk -F'"' -v engaged_min="$ENGAGED_MIN" -v every_page_min="$EVERY_PAGE_MIN" -v none_inside_min="$NONE_INSIDE_MIN" -v own="$OWN_HOSTS" -v bots="$BOT_UA" '
    function decode(s,   out, hi, lo) {
      out = ""
      while (match(s, /%[0-9A-Fa-f][0-9A-Fa-f]/)) {
        hi = hex[substr(s, RSTART + 1, 1)]
        lo = hex[substr(s, RSTART + 2, 1)]
        out = out substr(s, 1, RSTART - 1) sprintf("%c", hi * 16 + lo)
        s = substr(s, RSTART + RLENGTH)
      }
      return out s
    }

    # The reader'"'"'s own language, from the same line the country split
    # geolocates (#317): the Accept-Language primary subtag, lower case. A
    # field that is absent -- a row from before #143 -- is unknown; anything
    # that is not the shape of a language tag is other. An engaged reader
    # always sent the header (see quiet below), so neither should be common.
    function lang_of(line,   al) {
      if (!match(line, /al="[^"]*"/)) return "unknown"
      al = tolower(substr(line, RSTART + 4, RLENGTH - 5))
      sub(/[,;].*/, "", al); sub(/-.*/, "", al)
      return al ~ /^[a-z][a-z][a-z]?$/ ? al : "other"
    }

    BEGIN {
      for (i = 0; i <= 9; i++) hex[i "" ] = i
      split("a b c d e f", letters, " ")
      for (i = 1; i <= 6; i++) { hex[letters[i]] = 9 + i; hex[toupper(letters[i])] = 9 + i }
    }

    # The beacon, and only the beacon: a client that ran the JavaScript. The
    # script it runs is /api/a/c.js, which is a static fetch and says nothing
    # about whether it executed.
    $2 !~ /\/api\/a\/count/ { next }

    {
      split($1, addr, " ")
      visitor = addr[1] "|" $6

      width = 0
      if (match($2, /[?&]s=[0-9]+/)) width = substr($2, RSTART + 3, RLENGTH - 3) + 0
      # Absent is not the same as empty. A log spanning the #143 rollout holds
      # rows written before al= existed at all, and reading those as "this
      # client sent no Accept-Language" would take real readers -- and every
      # page they read -- out of the audience on exactly the day someone looks.
      # Only a field that is present and empty says anything about the client.
      language = ""
      has_language = 0
      if (match($0, /al="[^"]*"/)) {
        has_language = 1
        language = substr($0, RSTART + 4, RLENGTH - 5)
      }
      path = ""
      if (match($2, /[?&]p=[^& ]*/)) path = decode(substr($2, RSTART + 3, RLENGTH - 3))

      # The calendar day of the request. The threshold below is defined per
      # day, and a log is one day only by convention -- the nightly is handed
      # a rotated file, but both modes take an arbitrary path and a log that
      # spans two days would otherwise pool a visitor two shallow days into
      # one engaged one.
      stamp = ""
      if (match($0, /\[[0-9][0-9]\/[A-Za-z][A-Za-z][A-Za-z]\/[0-9][0-9][0-9][0-9]/))
        stamp = substr($0, RSTART + 1, RLENGTH - 1)

      calls++
      seen[visitor] = 1

      # A device that does not exist. The fleet crawling /snapshots since the
      # beacon went up announces macOS and reports a 1,366 px viewport, and no
      # Mac has ever had one. This is the test rather than the browser version
      # it also shares, because the version moves and the contradiction does
      # not.
      if ($6 ~ /Macintosh/ && width == 1366) impossible[visitor] = 1

      # A crawler that says so. Baiduspider-render and YandexRenderResourcesBot
      # render pages and run the beacon, five pages deep and more: in November
      # 2026 the first was most of the engaged readers asking for zh, at 900
      # to 1,700 beacon calls a day from 116.179/16.
      if (tolower($6) ~ bots) declared[visitor] = 1

      # Every real browser sends Accept-Language. This used to be a second
      # bot signal, cross-checked against the fingerprint above; that only
      # worked while one fleet dominated both, and once the snapshot crawler
      # left it fired on every run. It now separates reader-shaped visits
      # instead of second-guessing the fingerprint.
      if (has_language && (language == "-" || language == "")) quiet[visitor] = 1

      # The gallery and the images in it, in any locale. Kept apart from the
      # rest of the site because the population reading them is not the
      # population reading the site: in the first three hours measured, 369 of
      # the 518 non-crawler visitors touched nothing else, 349 of those viewed
      # exactly one image and left, and only 103 had asked for the stylesheet.
      # That is the proxy-checker the beacon was installed to identify, and
      # folding it into a people count overstates the audience threefold.
      #
      # Only page views decide any of that. #183 sends clicks that leave the
      # site through the same endpoint, carrying e=true and a name rather than
      # a path -- ext:github.com, business-mail, tg-join. Counted as pages they
      # would promote a visitor who looked at one image and clicked a link into
      # a reader, and put an event name in the list of what people read. Both
      # tests: e=true is the marker GoatCounter sets, and a page path here is
      # always window.location.pathname, so it begins with a slash.
      event = ($2 ~ /[?&]e=true/) || (path != "" && substr(path, 1, 1) != "/")

      if (path != "" && !event) {
        if (path ~ /^\/(ru\/|zh\/)?(open-wall|snapshots)(\/|$)/) wall[visitor]++
        # Depth, counted outside the wall only. views_by below includes wall
        # views because wall-once needs them; this one must not, or a gallery
        # visitor who scrolled five images would read as an engaged reader,
        # which is the population the wall split exists to keep separate.
        #
        # One line kept per visitor, the first: it is what the country split
        # geolocates, and keeping the line belonging to THAT visitor is what
        # makes the two populations the same. See engaged_countries.
        else {
          if (!(visitor in elsewhere)) rep[visitor] = $0
          elsewhere[visitor] = 1
          depth = ++site_views[stamp SUBSEP visitor]
          if (depth > deepest[visitor] + 0) deepest[visitor] = depth
          spans[stamp] = 1
        }
        views[path SUBSEP visitor] = 1
        views_by[visitor]++

        # Where the page says it came from (r=, document.referrer), against
        # the page itself (the Referer the beacon carries). A reader who
        # arrives from a search engine and reads on brings their own pages as
        # the referrer of every page after the first; a client that opens each
        # page cold while claiming a search result does not. See every_page
        # and none_inside in END. The same host, or another host of the site, is
        # inside; none says nothing either way, and neither does a page whose
        # own address is missing, which cannot be compared.
        if (match($2, /[?&]r=[^& ]*/)) {
          from = tolower(decode(substr($2, RSTART + 3, RLENGTH - 3)))
          here = tolower($4)
          sub(/^[a-z]+:\/\//, "", from); sub(/[\/?#].*/, "", from); sub(/:.*/, "", from)
          sub(/^[a-z]+:\/\//, "", here); sub(/[\/?#].*/, "", here); sub(/:.*/, "", here)
          if (from != "" && (from == here || from ~ own)) inside[visitor]++
          else if (from != "" && here != "" && here != "-") offsite[visitor]++
        }
      }
    }

    END {
      for (v in seen) {
        total++
        if (v in impossible) { crawlers++; continue }
        if (v in declared) { self_declared++; continue }
        # Every page a landing page. From 2026-11-09 a fleet running headless
        # Chrome on Linux, a few thousand addresses in five /16s, came on
        # alternate days for three hours, read /ru/cameras, /zh/cameras and
        # the boards five pages deep, and claimed google.com as the referrer
        # of every one of them. It sent Accept-Language and a 1920 px screen,
        # so nothing above caught it, and the November memo read 744 engaged
        # readers a day against 210 in October.
        #
        # Measured on the days it came and the days it did not (23, 24, 26
        # and 30 November, 2 December): at three pages or more this takes 99%
        # of that fleet and 1-2% of everyone else, the reader who searched
        # three times. At two it takes 6% of everyone else. The browser
        # version is not the test, because it moves and this does not.
        if (views_by[v] + 0 >= every_page_min && offsite[v] + 0 == views_by[v]) { every_page++; continue }
        # Deep outside the wall, and not one page reached from the site.
        # Counted as engagement is, per day on the pages outside the wall,
        # so two shallow days do not add up to one deep one. On 3 December the same
        # fleet came back sending no referrer at all, from 4,071 addresses,
        # and read five pages or more as 697 visitors; the rule above saw
        # nothing to judge. A reader reaches the second page by a link on the
        # first, and that page names ours as its referrer.
        #
        # At five pages this takes 685 of the 697 on 3 December, and none to
        # four visitors a day of about 220 engaged on the days it did not come
        # (24 November, 2 and 4 December): some automated (five pages hours
        # apart, an agent), some readers whose browser withholds the referrer.
        # At three pages it would take a tenth of everyone else.
        if (deepest[v] + 0 >= none_inside_min && !(v in inside)) { none_inside++; continue }
        if (v in elsewhere) {
          # Reader-shaped, but every real browser sends Accept-Language. Its
          # own line rather than a share of the audience: on 2026-09-21, with
          # the wall crawler gone, 62 of 154 visitors sent none, all of them
          # reporting an 800 px viewport and no browser token, all of them
          # asking for /ru or /zh. Counting those as readers overstates the
          # audience by a third.
          #
          # Named rather than dropped, because a few privacy setups do strip
          # the header and this is the report where someone can judge that
          # and add them back. The rule is the one the wall split follows: an
          # ambiguous population gets a line, never a share of "people".
          if (v in quiet) no_language++
          else {
            readers++; person[v] = 1
            # A reader who went past the page they landed on. Readers is a
            # low bar by design -- one page outside the wall -- and a number
            # that low moves with whatever was linked somewhere yesterday.
            # This is the one that answers "did anyone stay", and it is a
            # SUBSET of readers rather than its own classification: every
            # test above has already been applied, so the impossible device
            # and the visitor with no Accept-Language cannot reach it.
            if (deepest[v] + 0 >= engaged_min) {
              engaged++
              engaged_line[v] = rep[v]
              engaged_lang[lang_of(rep[v])]++
            }
          }
        }
        else if (v in wall) { wall_only++; if (views_by[v] == 1) wall_once++ }
        # Events but no page view at all. analytics.js counts every turbo:load,
        # so this is a page beacon that was blocked or lost rather than a way
        # of browsing; it is kept out of the counts above rather than quietly
        # making someone a reader, and printed only when it happens.
        else events_only++
      }

      for (k in views) {
        split(k, part, SUBSEP)
        if (part[2] in person) page[part[1]]++
      }

      printf "calls %d\n", calls
      printf "visitors %d\n", total
      printf "crawler %d\n", crawlers
      printf "self-declared %d\n", self_declared
      printf "every-page-offsite %d\n", every_page
      printf "every-page-min %d\n", every_page_min
      printf "none-inside %d\n", none_inside
      printf "none-inside-min %d\n", none_inside_min
      printf "wall-only %d\n", wall_only
      printf "wall-once %d\n", wall_once
      printf "readers %d\n", readers
      printf "engaged %d\n", engaged
      printf "engaged-min %d\n", engaged_min
      for (sp in spans) days++
      printf "days %d\n", days
      # Internal, for the country split below: one log line per engaged
      # VISITOR, which is the address and User-Agent pair counted above and
      # not merely the address. visitor_report never prints these and neither
      # does anything else -- an address in the output would make this report
      # the individual record the privacy page says the site does not keep.
      for (v in engaged_line) printf "engaged-line %s\n", engaged_line[v]
      for (l in engaged_lang) printf "engaged-lang %d %s\n", engaged_lang[l], l
      printf "events-only %d\n", events_only
      printf "no-language %d\n", no_language
      for (p in page) printf "page %d %s\n", page[p], p
    }
  ' "$1"
}

# The block the nightly prints and `--visitors` prints on its own.
#
# Takes the counts rather than the log, because the nightly needs the same
# numbers twice -- once here and once for the history below -- and a second
# pass over a seventy-megabyte log to re-derive them would be a pass nobody
# reading the output could account for.
visitor_report() {
  local counts=$1

  local calls total crawler declared every_page every_page_min none_inside none_inside_min wall_only wall_once readers engaged engaged_min events_only quiet days
  calls=$(awk '$1 == "calls" { print $2 }' <<< "$counts")
  total=$(awk '$1 == "visitors" { print $2 }' <<< "$counts")
  crawler=$(awk '$1 == "crawler" { print $2 }' <<< "$counts")
  declared=$(awk '$1 == "self-declared" { print $2 }' <<< "$counts")
  every_page=$(awk '$1 == "every-page-offsite" { print $2 }' <<< "$counts")
  every_page_min=$(awk '$1 == "every-page-min" { print $2 }' <<< "$counts")
  none_inside=$(awk '$1 == "none-inside" { print $2 }' <<< "$counts")
  none_inside_min=$(awk '$1 == "none-inside-min" { print $2 }' <<< "$counts")
  wall_only=$(awk '$1 == "wall-only" { print $2 }' <<< "$counts")
  wall_once=$(awk '$1 == "wall-once" { print $2 }' <<< "$counts")
  readers=$(awk '$1 == "readers" { print $2 }' <<< "$counts")
  engaged=$(awk '$1 == "engaged" { print $2 }' <<< "$counts")
  engaged_min=$(awk '$1 == "engaged-min" { print $2 }' <<< "$counts")
  events_only=$(awk '$1 == "events-only" { print $2 }' <<< "$counts")
  quiet=$(awk '$1 == "no-language" { print $2 }' <<< "$counts")
  days=$(awk '$1 == "days" { print $2 }' <<< "$counts")

  printf '  beacon requests     %8d\n' "$calls"
  printf '  ran the JavaScript  %8d visitors\n' "$total"
  printf '    impossible device %8d  macOS at 1366px, the snapshot crawler\n' "$crawler"
  printf '    self-declared bot %8d  names itself a crawler in its User-Agent\n' "$declared"
  printf '    all pages offsite %8d  %d+ pages, each claiming another site sent it\n' \
    "$every_page" "$every_page_min"
  printf '    none from inside  %8d  %d+ pages, not one reached by a link on the site\n' \
    "$none_inside" "$none_inside_min"
  printf '    open wall only    %8d  %d of them one view and gone\n' "$wall_only" "$wall_once"
  printf '    readers           %8d  reached a page outside the wall\n' "$readers"
  printf '      engaged         %8d  read %d+ pages outside the wall, in one day\n' \
    "$engaged" "$engaged_min"
  [ "${days:-1}" -le 1 ] ||
    printf '  NOTE: this log spans %d days. Engagement is counted per day, so the\n           figures above are the busiest day of each visitor, not a total.\n' "$days"
  [ "$quiet" -eq 0 ] ||
    printf '    no Accept-Language%8d  reader-shaped, but no browser omits that header\n' "$quiet"
  [ "$events_only" -eq 0 ] ||
    printf '    events, no page   %8d  a click counted where the page view did not\n' "$events_only"

  # The fingerprint above names one fleet, and a fingerprint is always one
  # release behind whoever it describes. This is the check that does not
  # depend on getting it right: `open wall only` is BY CONSTRUCTION the
  # visitors the fingerprint did not catch -- the classifier takes the
  # impossible ones first -- so a crawl it has stopped recognising lands
  # there whatever it has changed about itself.
  #
  # More of them than readers means the gallery is being collected rather
  # than looked at. On 2026-09-20, before the ids changed, that read 661
  # against 395 and would have said so; in the ninety minutes after, 8
  # against 142.
  #
  # The previous version cross-checked the fingerprint against
  # Accept-Language and warned when the two disagreed. That only held while
  # one fleet dominated both signals: the moment the snapshot crawler left it
  # fired on every run, which is how a warning becomes a line people skip.
  if [ "$wall_only" -gt "$readers" ]; then
    printf '  WARNING: %d visitors touched only the gallery against %d who read the site.\n' \
      "$wall_only" "$readers"
    printf '           The wall is being collected, not browsed. If the fingerprint above\n'
    printf '           is not catching it, that is where to look first.\n'
  fi

  if [ "$readers" -gt 0 ]; then
    echo '  pages, counted once per reader'
    # The ten busiest, taken by awk rather than `head` on purpose: head closes
    # the pipe as soon as it has them, sort dies of SIGPIPE once its output
    # passes the 64KB pipe buffer, and `set -o pipefail` turns that into a
    # failed nightly. A day of reader paths is well past 64KB. Verified: the
    # head version exits 141 on 6,000 paths.
    awk '$1 == "page" { print }' <<< "$counts" |
      sort -k2,2nr -k3,3 |
      awk 'NR <= 10 { printf "    %6d  %s\n", $2, $3 }'
  fi
}

# Which run came before this date, read from engaged.tsv because that file has
# a row for EVERY run -- including a day on which nobody was engaged, and
# including a day on which no country could be resolved. The country history
# cannot answer it: a zero day leaves no rows there, and asking it would skip
# back past that day to an older, larger one and report the difference as
# movement.
#
# Prints the previous date, its engaged count and the threshold that produced
# it, tab separated, or nothing when this is the first run.
previous_run() {
  local history=$1 day=$2

  [ -f "$history" ] || return 0
  # Explicit string comparison: awk treats a field that looks numeric as a
  # number, and mawk and gawk need not agree on what looks numeric.
  awk -v d="$day" -F'\t' '
    /^#/ { next }
    ($1 "") < (d "") { p_day = $1; p_engaged = $4; p_min = $5 }
    END { if (p_day != "") printf "%s\t%s\t%s\n", p_day, p_engaged, p_min }
  ' "$history"
}

# 20260921 when it came from a log filename, 2026-09-21 when it came from
# `date`, and the nightly and a hand run of an archived log take different
# branches. Two formats in one column break the ordering these files depend on.
iso_day() {
  if [[ $1 =~ ^[0-9]{8}$ ]]; then printf '%s-%s-%s\n' "${1:0:4}" "${1:4:2}" "${1:6:2}"
  else printf '%s\n' "$1"
  fi
}

# One row a day, so that a month of them can be compared with the month before
# it -- which is the whole ask of #184 and the reason #180 wrote the method
# down instead of retyping awk. The threshold is stored with the count because
# it DEFINES the count: ENGAGED_MIN is overridable, and a delta between two
# different definitions is not a change in the audience.
#
# Re-running a day replaces its row rather than appending a second one, so a
# re-run after a fix does not leave the series with two answers for one date.
record_history() {
  local counts=$1 outdir=$2 day=$3 prev=$4
  local history="$outdir/engaged.tsv" scratch
  local total readers engaged prev_day prev_engaged prev_min

  total=$(awk '$1 == "visitors" { print $2 }' <<< "$counts")
  readers=$(awk '$1 == "readers" { print $2 }' <<< "$counts")
  engaged=$(awk '$1 == "engaged" { print $2 }' <<< "$counts")

  # The header is written, not sorted into place. A comment character sorts
  # ahead of a digit by byte, but the default locale collates punctuation as
  # though it were absent and puts the line in the middle of the series.
  # LC_ALL=C on the sort for the same reason: the order of this file is the
  # comparison.
  scratch=$(mktemp)
  [ -f "$history" ] && awk -v d="$day" -F'\t' '!/^#/ && $1 != d' "$history" > "$scratch"
  printf '%s\t%s\t%s\t%s\t%s\n' "$day" "$total" "$readers" "$engaged" "$ENGAGED_MIN" >> "$scratch"
  {
    printf '# date\tvisitors\treaders\tengaged\tthreshold'
    printf ' -- beacon; engaged = threshold+ pages outside the wall in one day\n'
    LC_ALL=C sort "$scratch"
  } > "$history"
  rm -f "$scratch"

  IFS=$'\t' read -r prev_day prev_engaged prev_min <<< "$prev"

  if [ -z "$prev_day" ]; then
    printf '  no previous run to compare with; the series starts here\n'
  elif [ "$prev_min" != "$ENGAGED_MIN" ]; then
    printf '  engaged, previous   %8d  on %s at a threshold of %s, not %s -- not comparable\n' \
      "$prev_engaged" "$prev_day" "$prev_min" "$ENGAGED_MIN"
  else
    awk -v prev="$prev_engaged" -v prev_day="$prev_day" -v engaged="$engaged" '
      BEGIN {
        delta = engaged - prev
        if (prev > 0) printf "  engaged, previous   %8d  on %s (%+d, %+.0f%%)\n", prev, prev_day, delta, 100 * delta / prev
        else          printf "  engaged, previous   %8d  on %s (%+d)\n", prev, prev_day, delta
      }'
  fi
}

# Where the readers who stayed actually are.
#
# The population is the same one the count above reports, and keeping it that
# way is the whole difficulty. An engaged reader is an address AND a
# User-Agent, so filtering the log by the ADDRESSES of engaged readers is a
# different set: it drags in every other browser at those addresses, and the
# fixture has exactly that shape -- one address running an engaged Firefox and
# a one-page iPhone. GoAccess would have counted both.
#
# So nothing is filtered here. visitors() hands over one line per engaged
# visitor, its own, and that is all GoAccess ever sees. The country totals then
# reconcile with the engaged count by construction rather than by argument.
#
# GoAccess is also the only thing on this host that can read the country
# database -- there is no mmdblookup and no python binding -- so the split is
# taken from its CSV.
#
# Those lines never leave $work, which the trap removes. Only counts are
# printed.
engaged_countries() {
  local counts=$1 work=$2 outdir=$3 day=$4 prev=$5
  local history="$outdir/engaged-countries.tsv" scratch status
  local prev_day prev_engaged prev_min

  IFS=$'\t' read -r prev_day prev_engaged prev_min <<< "$prev"

  sed -n 's/^engaged-line //p' <<< "$counts" > "$work/engaged.log"
  : > "$work/engaged-by-country"

  # Three outcomes, and they must not be confused. A day with nobody engaged is
  # a real result and its rows are rewritten empty, so a re-run cannot leave
  # yesterday's countries standing. A day whose lookup FAILED is not a result
  # at all: it says so and leaves the rows alone, because overwriting them with
  # nothing would record a fact nobody established.
  if [ -s "$work/engaged.log" ]; then
    if [ ! -r "$db" ]; then
      printf '  no country database at %s; the engaged split needs one\n' "$db"
      return 0
    fi

    status=0
    goaccess "$work/engaged.log" -o csv \
      --log-format='%h - %^ [%d:%t %^] "%r" %s %b "%R" "%u" xff="%^" cache=%^ rt=%T urt="%^" al="%^" peer=%^' \
      --date-format='%d/%b/%Y' --time-format='%H:%M:%S' \
      --no-progress --geoip-database "$db" \
      > "$work/engaged.csv" 2> "$work/engaged.err" || status=$?

    if [ "$status" -ne 0 ]; then
      printf '  WARNING: the country split failed -- goaccess exited %d: %s\n' \
        "$status" "$(head -1 "$work/engaged.err")"
      return 0
    fi

    # Three things about this CSV, each of which cost a run to find.
    #
    # It is CRLF, so an anchored match needs the carriage return gone first or
    # nothing at the end of a line is ever found.
    #
    # Empty columns are written as bare commas, so a split on the quote-comma
    # does not separate them. That is what sorts the rows for free: a continent
    # row is "0",,"geolocation",... and its first two columns arrive welded
    # together, leaving a percentage in $3, while a country row is
    # "0","0","geolocation",... and splits cleanly. Testing $3 therefore keeps
    # the countries and drops the continents, which would otherwise be counted
    # a second time on top of the countries inside them.
    #
    # The same welding puts the tail of a row at ,,,"CN China", so the country
    # is not $NF either -- it is matched off the end of the line, which is where
    # it always is. $6 is the visitor count.
    awk -F'","' '
      { sub(/\r$/, "") }
      $3 != "geolocation" { next }
      match($0, /"[A-Z][A-Z] [^"]*"$/) {
        printf "%s\t%s\n", $6, substr($0, RSTART + 1, RLENGTH - 2)
      }
    ' "$work/engaged.csv" | LC_ALL=C sort -rn > "$work/engaged-by-country"

    if [ ! -s "$work/engaged-by-country" ]; then
      printf '  WARNING: the country split parsed no rows from %s engaged readers; goaccess output changed?\n' \
        "$(wc -l < "$work/engaged.log")"
      return 0
    fi
  fi

  scratch=$(mktemp)
  [ -f "$history" ] && awk -v d="$day" -F'\t' '!/^#/ && $1 != d' "$history" > "$scratch"
  awk -v d="$day" -F'\t' '{ printf "%s\t%s\t%s\n", d, $2, $1 }' "$work/engaged-by-country" >> "$scratch"
  {
    printf '# date\tcountry\tengaged readers -- beacon, %s via goaccess\n' "$(basename "$db")"
    LC_ALL=C sort "$scratch"
  } > "$history"
  rm -f "$scratch"

  [ -s "$work/engaged-by-country" ] || return 0

  # Where these figures come from, printed with them. #184 asks that every
  # number in the memo name its source, and a country column is the one most
  # likely to be quoted away from the report that produced it.
  if [ -n "$prev_day" ] && [ "$prev_min" = "$ENGAGED_MIN" ]; then
    printf '  engaged readers by country, against %s  [beacon; %s via goaccess]\n' \
      "$prev_day" "$(basename "$db")"
  else
    printf '  engaged readers by country  [beacon; %s via goaccess]\n' "$(basename "$db")"
  fi

  # A country missing from the previous day had no engaged readers that day, so
  # absence is zero and every row can carry a change. The column is dropped on
  # a first run, where every number would read "+itself", and when the previous
  # run used a different threshold, where the two are not the same measurement.
  awk -v d="$prev_day" -F'\t' '/^#/ { next } $1 == d { printf "PREV\t%s\t%s\n", $2, $3 }' \
    "$history" > "$work/engaged-prev"

  local comparable=
  [ -n "$prev_day" ] && [ "$prev_min" = "$ENGAGED_MIN" ] && comparable=1

  awk -F'\t' -v have_prev="$comparable" \
      -v total="$(awk -F'\t' '{ s += $1 } END { print s + 0 }' "$work/engaged-by-country")" '
    FILENAME ~ /engaged-prev$/ { if ($1 == "PREV") was[$2] = $3; next }
    shown >= 10 { next }
    {
      shown++
      share = total > 0 ? 100 * $1 / total : 0
      if (have_prev) printf "    %6d  %3.0f%%  %-22s (%+d)\n", $1, share, $2, $1 - ($2 in was ? was[$2] : 0)
      else           printf "    %6d  %3.0f%%  %s\n", $1, share, $2
    }
  ' "$work/engaged-prev" "$work/engaged-by-country"
}


# The day's numbers the monthly memo needs, as address-free rows (#316).
#
# The origin deletes its access logs after 14 days -- the promise on /privacy,
# held by service/deploytest -- so a memo written on the 1st for the month that
# just closed could only see the second half of it. This runs over each day's
# log while it still exists and keeps what the memo needs from it, never an
# address: page views, the locale the site served, the reader's browser
# language, sections, the #183 events by name, the hosts on the beacon's
# referer, and completed firmware downloads.
#
#   deploy/audience-report.sh --daily [log...]       # rows for every day in the logs
#   deploy/audience-report.sh --record-daily [log] [outdir] [earlier log...]
#
# One row per day per kind and key: date, kind, key, count. Every day carries a
# `covered` row, so a day nobody read is a zero and not a gap. The memo reads
# the same rows from daily.tsv for the days the series holds, and runs --daily
# itself over whatever raw log is left for the days it does not -- one
# aggregator, so the two sources cannot drift apart.
#
# Names, hosts and languages come from the client, so three rules hold for each
# before it is kept, and anything that fails one is counted under `other`:
#   - the shape a real one has;
#   - no address of any kind -- a dotted-quad host, or an event naming one
#     (ext:192.168.1.10), would put an address in a file that outlives the
#     logs, which is what /privacy says the site does not keep;
#   - at most DAILY_KEYS distinct keys per kind per day, the busiest, so
#     inventing valid-looking names cannot grow the file (Qodo on #363). A
#     real day has a few dozen events and a handful of referer hosts.
DAILY_KEYS=${DAILY_KEYS:-100}
daily() {
  zcat -f "$@" | awk -F'"' '
    function urldecode(s) { gsub(/%2[Ff]/, "/", s); gsub(/%3[Aa]/, ":", s); return s }
    function add(kind, key) { n[day SUBSEP kind SUBSEP key]++ }
    function addressless(v) { return v !~ /[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/ }
    BEGIN {
      split("Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec", mn, " ")
      for (i = 1; i <= 12; i++) num[mn[i]] = sprintf("%02d", i)
    }
    {
      if (!match($1, /\[[0-9][0-9]\/[A-Za-z][A-Za-z][A-Za-z]\/[0-9][0-9][0-9][0-9]/)) next
      stamp = substr($1, RSTART + 1, RLENGTH - 1)
      day = substr(stamp, 8, 4) "-" num[substr(stamp, 4, 3)] "-" substr(stamp, 1, 2)
      if (!(day in seen)) { seen[day] = 1; n[day SUBSEP "covered" SUBSEP "-"] = 1 }
      requests[day]++

      req = $2
      split($3, st, " "); code = st[1]
      split(req, r, " "); path = r[2]

      # A completed full-image download: status 200 on the download path. The
      # SoC is the segment after /socs/, the edition fw_release=, kept together
      # so the memo can let an FPV edition override the SoC segment.
      if (code == "200" && path ~ /\/socs\/[^\/]+\/download_full_image/) {
        soc = path; sub(/.*\/socs\//, "", soc); sub(/\/download_full_image.*/, "", soc)
        rel = "none"
        if (match(path, /[?&]fw_release=[^&]*/)) { rel = substr(path, RSTART + 12, RLENGTH - 12); if (rel == "") rel = "none" }
        if (soc !~ /^[a-z0-9_-]+$/ || length(soc) > 32) soc = "other"
        if (rel !~ /^[a-z0-9_-]+$/ || length(rel) > 32) rel = "other"
        add("fw", soc "/" rel)
        next
      }

      if (req !~ /\/api\/a\/count/) next

      p = ""
      if (match(req, /[?&]p=[^& ]*/)) p = urldecode(substr(req, RSTART + 3, RLENGTH - 3))

      # #183 events: the name is p= (not a path) or is flagged e=true.
      if ((req ~ /[?&]e=true/) || (p != "" && substr(p, 1, 1) != "/")) {
        add("event", p ~ /^[a-z0-9][a-z0-9:._-]*$/ && length(p) <= 64 && addressless(p) ? p : "other")
        next
      }
      if (p == "" || substr(p, 1, 1) != "/") next

      add("pv", "-")

      # The locale the SITE served, from the path prefix.
      loc = "en"
      if (p ~ /^\/ru(\/|$)/) loc = "ru"
      else if (p ~ /^\/zh(\/|$)/) loc = "zh"
      add("locale", loc)

      # The reader'"'"'s own language, Accept-Language primary subtag.
      lang = "unknown"
      if (match($0, /al="[^"]*"/)) {
        al = tolower(substr($0, RSTART + 4, RLENGTH - 5))
        sub(/[,;].*/, "", al); sub(/-.*/, "", al)
        if (al ~ /^[a-z][a-z][a-z]?$/) lang = al
      }
      add("lang", lang)

      q = p; sub(/^\/(ru|zh)(\/|$)/, "/", q)
      if (q ~ /^\/(supported-hardware|cameras)(\/|$)/)                              s = "hardware+wizard"
      else if (q ~ /^\/(low-latency|teleoperation|edge-ai)(\/|$)/)                  s = "low-latency"
      else if (q ~ /^\/get-started(\/|$)/)                                          s = "get-started"
      else if (q ~ /^\/(open-wall|snapshots)(\/|$)/)                                s = "open-wall"
      else if (q ~ /^\/(ecosystem|web-interface|stages-of-firmware-development|firmware-explorer|tools|utilities)(\/|$)/) s = "ecosystem"
      else if (q ~ /^\/(community|our-team|green_life)(\/|$)/)                       s = "community"
      else if (q ~ /^\/(business|video-encoding|isp-sensors|reverse-engineering|turnkey-hardware|digital-twins|donate)(\/|$)/) s = "business+donate"
      else s = "other"
      add("section", s)

      if (q ~ /^\/business(\/|$)/) add("page", "business")
      if (q ~ /^\/donate(\/|$)/)   add("page", "donate")

      # The beacon carries the page it counts as its referer, so a host here
      # other than openipc.org is mostly one of the mirrors.
      ref = $4
      if (ref != "" && ref != "-") {
        host = tolower(ref); sub(/^[a-z]+:\/\//, "", host); sub(/\/.*/, "", host); sub(/:.*/, "", host)
        if (host != "" && host !~ /openipc\.org$/) add("refhost", host ~ /^[a-z0-9.-]+$/ && length(host) <= 253 && addressless(host) ? host : "other")
      }
    }
    END {
      for (k in n) { split(k, part, SUBSEP); printf "%s\t%s\t%s\t%d\n", part[1], part[2], part[3], n[k] }
    }
  ' | LC_ALL=C sort -t$'\t' -k1,1 -k2,2 -k4,4nr -k3,3 | awk -F'\t' -v cap="$DAILY_KEYS" '
    # The busiest DAILY_KEYS keys of each kind each day stand; the rest are
    # folded into that kind'"'"'s `other`. Sorted busiest first above, so the
    # cut is by count and the same input always keeps the same keys.
    function flush() { if (fold > 0) printf "%s\tother\t%d\n", group, fold + 0; fold = 0 }
    {
      g = $1 "\t" $2
      if (g != group) { flush(); group = g; kept = 0 }
      if ($3 == "other") { fold += $4; next }
      if (++kept > cap) { fold += $4; next }
      print
    }
    END { flush() }
  ' | LC_ALL=C sort
}

# Which day a log IS: the date most of its lines carry.
main_day() {
  zcat -f "$1" | awk -F'[' '{ d = substr($2, 1, 11); if (++n[d] > most) { most = n[d]; main = d } }
    END { print main }' | {
    IFS= read -r d || true
    if [ -n "$d" ]; then date -u -d "${d//\// }" +%Y-%m-%d; fi
  }
}

# The day a log is, into daily.tsv, and only that day.
#
# A rotated log is not a calendar day. logrotate runs from a systemd timer with
# a random delay, so on this host access.log.1 starts somewhere between 00:00
# and 01:00 -- on 2026-10-01, at 00:21 for the 30th -- and the first part of its
# day is at the end of the log before it. So the earlier log is read too, and
# both are cut to the one day: without it every day would be short by up to an
# hour, and without the cut the minutes past the next midnight would stand as a
# partial row for a day that has not been recorded yet. Re-recording a day
# replaces its rows, as engaged.tsv does.
#
# A log with no dated line at all says nothing about which day it is, so the
# caller may name the day it expects: the nightly knows it ran for yesterday.
# That day is then recorded as covered with nothing in it, which is a zero and
# not a gap (Qodo on #363). Without a name, an empty log is an error.
record_daily() {
  local log=$1 outdir=$2 expected=$3
  shift 3
  local history="$outdir/daily.tsv" main scratch

  main=$(main_day "$log")
  [ -n "$main" ] || main=$expected
  [ -n "$main" ] || { echo "audience-report: no dated lines in $log" >&2; return 1; }

  mkdir -p "$outdir"
  scratch=$(mktemp)
  (
    flock 9
    [ -f "$history" ] && awk -v d="$main" -F'\t' '!/^#/ && $1 != d' "$history" > "$scratch"
    {
      daily "$log" "$@" | awk -v d="$main" -F'\t' '$1 == d'
      # Always: a day whose log held nothing of it is covered, and zero.
      printf '%s\tcovered\t-\t1\n' "$main"
    } | LC_ALL=C sort -u >> "$scratch"
    {
      printf '# date\tkind\tkey\tcount -- the day'"'"'s numbers for the monthly memo; no addresses (#316)\n'
      LC_ALL=C sort "$scratch"
    } > "$history"
  ) 9> "$outdir/.history.lock"
  rm -f "$scratch"
  printf '  daily series        %s  %d rows\n' "$main" "$(awk -v d="$main" -F'\t' '$1 == d' "$history" | wc -l)"
}

# The log before this one in logrotate's numbering, if it is there:
# access.log.1 -> access.log.2.gz, access.log.5.gz -> access.log.6.gz.
earlier_log() {
  local base n
  [[ $1 =~ ^(.*)\.([0-9]+)(\.gz)?$ ]] || return 0
  base=${BASH_REMATCH[1]} n=$(( BASH_REMATCH[2] + 1 ))
  for f in "$base.$n.gz" "$base.$n"; do [ -r "$f" ] && { echo "$f"; return 0; }; done
}

if [ "${1:-}" = '--daily' ]; then
  shift
  [ $# -gt 0 ] || set -- /var/log/nginx/org.openipc.access.log.1
  daily "$@"
  exit 0
fi

# By hand, for a day the nightly missed or to backfill the retained logs:
#   for n in $(seq 2 13); do
#     openipc-audience-report --record-daily /var/log/nginx/org.openipc.access.log.$n.gz
#   done
# The earlier log is found by its number when none is given.
if [ "${1:-}" = '--record-daily' ]; then
  day_log=${2:-/var/log/nginx/org.openipc.access.log.1}
  day_out=${3:-/srv/www/shared/reports}
  shift $(( $# < 3 ? $# : 3 ))
  [ $# -gt 0 ] || set -- $(earlier_log "$day_log")
  record_daily "$day_log" "$day_out" "" "$@"
  exit 0
fi
# The same engaged readers by the language their browser asks for (#317).
#
# The memo already split page views by Accept-Language, but page views are
# mostly automated here, and a people count by language had to wait for a
# population that is bot-filtered and deduplicated: this one, the engaged
# readers above, counted from each one's own line. No database is needed, so
# unlike the country split it cannot fail half way.
#
# Every day writes an `all` row with its engaged total, zero included. A day
# with nobody engaged is then a recorded zero rather than missing, and the
# memo can check, day by day, that the languages add up to the engaged count
# in engaged.tsv -- the same population, or the split is withheld.
engaged_languages() {
  local counts=$1 outdir=$2 day=$3 prev=$4
  local history="$outdir/engaged-languages.tsv" scratch engaged
  local prev_day prev_engaged prev_min

  IFS=$'\t' read -r prev_day prev_engaged prev_min <<< "$prev"
  engaged=$(awk '$1 == "engaged" { print $2 }' <<< "$counts")

  scratch=$(mktemp)
  [ -f "$history" ] && awk -v d="$day" -F'\t' '!/^#/ && $1 != d' "$history" > "$scratch"
  {
    printf '%s\tall\t%s\n' "$day" "$engaged"
    awk -v d="$day" '$1 == "engaged-lang" { printf "%s\t%s\t%s\n", d, $3, $2 }' <<< "$counts"
  } >> "$scratch"
  {
    printf '# date\tlanguage\tengaged readers -- beacon, Accept-Language primary subtag; "all" is the day'"'"'s total\n'
    LC_ALL=C sort "$scratch"
  } > "$history"
  rm -f "$scratch"

  [ "${engaged:-0}" -gt 0 ] || return 0

  local comparable=
  [ -n "$prev_day" ] && [ "$prev_min" = "$ENGAGED_MIN" ] && comparable=1
  if [ -n "$comparable" ]; then
    printf '  engaged readers by browser language, against %s  [beacon; Accept-Language]\n' "$prev_day"
  else
    printf '  engaged readers by browser language  [beacon; Accept-Language]\n'
  fi
  awk -F'\t' -v d="$day" -v p="$prev_day" -v have_prev="$comparable" -v total="$engaged" '
    /^#/ || $2 == "all" { next }
    $1 == p { was[$2] = $3 }
    $1 == d { now[$2] = $3 }
    END {
      for (l in now) printf "%d\t%s\t%d\n", now[l], l, now[l] - ((l in was) ? was[l] : 0)
    }
  ' "$history" | LC_ALL=C sort -t$'\t' -k1,1nr -k2,2 | awk -F'\t' -v have_prev="$comparable" -v total="$engaged" '
    NR > 10 { next }
    {
      share = 100 * $1 / total
      if (have_prev) printf "    %6d  %3.0f%%  %-8s (%+d)\n", $1, share, $2, $3
      else           printf "    %6d  %3.0f%%  %s\n", $1, share, $2
    }'
}

if [ "${1:-}" = '--visitors' ]; then
  visitor_log=${2:-/var/log/nginx/org.openipc.access.log.1}
  [ -r "$visitor_log" ] || { echo "audience-report: cannot read ${visitor_log}" >&2; exit 1; }
  printf 'audience-report --visitors %s\n' "$visitor_log"
  visitor_report "$(visitors "$visitor_log")"
  exit 0
fi

# Monthly, from cron. DB-IP publish a new file each month under a predictable
# name; the previous one keeps working, so a failed fetch is a stale country
# column rather than a missing report, and the script says so instead of
# failing the run.
if [ "${1:-}" = '--refresh-country-db' ]; then
  mkdir -p "$(dirname "$db")"
  for month in "$(date -u +%Y-%m)" "$(date -u -d '1 month ago' +%Y-%m)"; do
    url="https://download.db-ip.com/free/dbip-country-lite-${month}.mmdb.gz"
    if curl -sfL --max-time 300 "$url" | gunzip > "${db}.new" 2>/dev/null && [ -s "${db}.new" ]; then
      mv "${db}.new" "$db"
      echo "country database updated from ${month} ($(stat -c%s "$db") bytes)"
      exit 0
    fi
  done
  rm -f "${db}.new"
  echo 'country database not updated; keeping the one already installed' >&2
  exit 0
fi

log=${1:-/var/log/nginx/org.openipc.access.log.1}
outdir=${2:-/srv/www/shared/reports}

# The mirrors, for logs written before #174 put set_real_ip_from in place. After
# that the address in the log is the visitor's own and these never appear; until
# then all three passed the "fetched the stylesheet" test as one enormous
# person each. Harmless to keep: they cannot match a real client address.
MIRRORS='^(194\.58\.109\.202|87\.199\.131\.93|2\.29\.12\.216)$'


# One address making more than this many page views in a day is not a person
# reading the site. Measured: the busiest genuine session in the 2026-09-20
# sample was well under a hundred, and the client that broke the old "fetched
# the CSS" heuristic on 2026-09-19 was far above it.
PAGE_VIEW_CEILING=200

[ -r "$log" ] || { echo "audience-report: cannot read ${log}" >&2; exit 1; }
command -v goaccess >/dev/null || { echo 'audience-report: goaccess not installed' >&2; exit 1; }

day=$(basename "$log" | grep -oE '[0-9]{8}' || true)
[ -n "$day" ] || day=$(date -u -d yesterday +%Y-%m-%d)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# 1. Addresses that fetched the stylesheet. A browser rendering a page asks for
#    it; a crawler reading HTML does not. This is the strongest single signal
#    available from the origin, and on its own it is not enough -- hence 2.
#    The static bundle (#304) serves its stylesheet under /_astro/<name>.<hash>.css;
#    the retired /assets/application-<hash>.css path is kept in the union so a log
#    that spans the cutover, or an archived one replayed by hand, still resolves
#    its readers.
awk '$7 ~ /\/(_astro\/.*|assets\/application-.*)\.css/ { print $1 }' "$log" | sort -u > "$work/fetched-css"

# 2. Take the ones that also behaved like a reader. An address is dropped if it
#    announces itself as a robot, is one of the mirrors, or asked for more pages
#    in a day than a person plausibly reads.
grep -Ev "$MIRRORS" "$work/fetched-css" > "$work/candidates" || true

awk -v bots="$BOT_UA" -v ceiling="$PAGE_VIEW_CEILING" '
  NR == FNR { candidate[$1]; next }
  !($1 in candidate) { next }
  {
    ua = tolower($0)
    sub(/.*" "/, "", ua); sub(/" xff=.*/, "", ua)
    if (ua ~ bots) { robot[$1] = 1; next }
    # A page view, not an asset: HTML is what a person reads.
    if ($7 !~ /\.(css|js|png|jpe?g|svg|woff2?|ico|map|webp|gz|bin)$/ && $9 ~ /^(200|304)$/) pages[$1]++
  }
  END { for (ip in candidate) if (!(ip in robot) && pages[ip] <= ceiling) print ip }
' "$work/candidates" "$log" | sort -u > "$work/humans"

# Field one, not anywhere in the line. `grep -Ff` would admit a request from
# 11.2.3.40 because 1.2.3.4 is a substring of it, and any request whose URL,
# referrer or user agent happens to quote an approved address.
awk 'NR == FNR { keep[$1]; next } ($1 in keep)' "$work/humans" "$log" > "$work/human.log" || true

mkdir -p "$outdir"
report="$outdir/${day}.html"

geo=()
[ -r "$db" ] && geo=(--geoip-database "$db")

# --ignore-crawlers still earns its place: the prefilter above is per address,
# and a crawler sharing an address with a person would otherwise bring its
# requests along with it.
# The static-file list is this site's, not GoAccess's default: without .webp
# and .woff2 the WebUI gallery's thumbnails and the icon font sit in the
# top-PAGES panel, above the pages.
#
# no-query-string finishes that job. The icon font is requested as
# `bootstrap-icons.woff2?24e3eb84...`, and the extension match does not see
# past the query string, so it stayed at the top of the pages panel with 889
# hits until the string was dropped. Dropping it also folds `/open-wall?page=2`
# into `/open-wall`, which is what this report wants to count anyway -- it
# answers "what do people read", not "how did they get there".
#
# http-method and http-protocol off, or the top-pages panel splits every URL
# by protocol and lists "/" three times -- 31,735 on HTTP/2 and 17,568 on
# HTTP/1.1 in the first run of this, which is a fact about clients rather than
# about what people read.
goaccess "$work/human.log" -o "$report" \
  --log-format='%h - %^ [%d:%t %^] "%r" %s %b "%R" "%u" xff="%^" cache=%^ rt=%T urt="%^" al="%^" peer=%^' \
  --date-format='%d/%b/%Y' --time-format='%H:%M:%S' \
  --http-method=no --http-protocol=no \
  --static-file=.webp --static-file=.woff2 --static-file=.woff \
  --static-file=.svg --static-file=.map --static-file=.bin \
  --no-query-string \
  --ignore-crawlers --html-report-title="openipc.org — people, ${day}" \
  "${geo[@]}" >/dev/null 2>&1

# The counts this filtered out, printed because a prefilter nobody can see is a
# prefilter nobody can check.
printf 'audience-report %s\n' "$day"
printf '  all requests        %8d\n' "$(wc -l < "$log")"
printf '  fetched stylesheet  %8d addresses\n' "$(wc -l < "$work/fetched-css")"
printf '  judged people       %8d addresses\n' "$(wc -l < "$work/humans")"
printf '  their requests      %8d\n' "$(wc -l < "$work/human.log")"
printf '  report              %s\n' "$report"

# The visitor count, from the beacon rather than from the stylesheet. Two
# methods that disagree are worth more than one that cannot be checked: the
# addresses above are judged by what they fetched, these by what they ran, and
# the crawler that runs JavaScript passes the first test and fails the second.
beacon_counts=$(visitors "$log")
visitor_report "$beacon_counts"

# Both histories are read-modify-write against files a hand run or a backfill
# can touch at the same time as cron, so both updates happen under one lock --
# and the previous run is read inside it, or the comparison could describe a
# state that no longer exists by the time the row is written.
iso=$(iso_day "$day")
(
  flock 9
  previous=$(previous_run "$outdir/engaged.tsv" "$iso")
  record_history "$beacon_counts" "$outdir" "$iso" "$previous"
  engaged_countries "$beacon_counts" "$work" "$outdir" "$iso" "$previous"
  engaged_languages "$beacon_counts" "$outdir" "$iso" "$previous"
) 9> "$outdir/.history.lock"

# After the lock above is released: record_daily takes the same lock itself.
# shellcheck disable=SC2046
record_daily "$log" "$outdir" "$iso" $(earlier_log "$log")
