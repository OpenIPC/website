package deploytest

import (
	"net/netip"
	"regexp"
	"strings"
	"testing"
)

// Networks the TSPU cuts off from the origin are answered with a 301 to the
// mirror (conf.d/openipc-blocked-nets.conf). An address rule is silent when it
// is wrong, and this one is wrong in two loud ways if it slips: keyed on the
// reader instead of the peer it sends the mirror's own requests back to the
// mirror, and missing a mirror it does the same to that one.
func TestBlockedNetsGoToTheMirror(t *testing.T) {
	conf := read(t, "deploy/nginx/conf.d/openipc-blocked-nets.conf")
	list := read(t, "deploy/nginx/conf.d/openipc-blocked-nets.list")
	v := vhost(t, "org.openipc")
	geo := directives(conf)

	t.Run("the geo is keyed on the peer, not on the address realip rewrote", func(t *testing.T) {
		mustMatch(t, `geo \$realip_remote_addr \$openipc_blocked_net \{`, geo,
			"keyed on $remote_addr, a reader behind openipc.ru is Russian and the mirror's request is sent back to the mirror")
		mustMatch(t, `(?m)^\s+default 0;`, geo, "everything not listed must be served")
		mustMatch(t, `(?m)^\s+include /etc/nginx/conf\.d/openipc-blocked-nets\.list;`, geo, "the generated list is not loaded")
	})

	t.Run("every mirror nginx trusts is let through", func(t *testing.T) {
		trusted := regexp.MustCompile(`(?m)^\s*set_real_ip_from\s+([0-9a-f.:]+);`).FindAllStringSubmatch(read(t, "deploy/nginx/nginx.conf"), -1)
		if len(trusted) == 0 {
			t.Fatal("no set_real_ip_from in nginx.conf")
		}
		for _, m := range trusted {
			mustMatch(t, `(?m)^\s+`+regexp.QuoteMeta(m[1])+`/(32|128)\s+0;`, geo,
				m[1]+" proxies this site and is not exempt: a mirror inside a listed network (openipc.ru's host is in a Russian AS) would be sent to openipc.ru, and loop")
		}
	})

	t.Run("the list is CIDRs and nothing else, and covers what was measured", func(t *testing.T) {
		var nets []netip.Prefix
		for i, l := range lines(list) {
			if strings.HasPrefix(l, "#") {
				continue
			}
			cidr, ok := strings.CutSuffix(l, " 1;")
			p, err := netip.ParsePrefix(cidr)
			if !ok || err != nil || p != p.Masked() {
				t.Fatalf("line %d is not `<network> 1;`: %q", i+1, l)
			}
			nets = append(nets, p)
		}
		if len(nets) < 10000 {
			t.Errorf("%d networks; Russia's ASes announce some fourteen thousand -- was the list cut short?", len(nets))
		}
		in := func(a string) bool {
			addr := netip.MustParseAddr(a)
			for _, p := range nets {
				if p.Contains(addr) {
					return true
				}
			}
			return false
		}
		// Cameras whose uploads froze at 22-25 KB on 2026-10-02/03.
		for _, a := range []string{"85.172.115.165", "195.46.172.210", "83.220.65.156", "31.13.178.4"} {
			if !in(a) {
				t.Errorf("%s, a camera the TSPU cut off, is not in the list", a)
			}
		}
		// The origin itself, and the GitHub address the CI pushes come from.
		for _, a := range []string{"37.27.251.71", "140.82.112.3"} {
			if in(a) {
				t.Errorf("%s is in the list and would be sent away", a)
			}
		}
	})

	t.Run("the redirect is the HTTPS vhost's, and on port 80 only ipctool's and its report's", func(t *testing.T) {
		servers := strings.Split("\n"+directives(v), "\nserver {")
		if len(servers) != 3 {
			t.Fatalf("expected two server blocks in org.openipc, found %d", len(servers)-1)
		}
		plain, tls := servers[1], servers[2]
		mustContain(t, tls, "listen 443", "the second server block is not the HTTPS one")
		mustMatch(t, `if \(\$openipc_blocked_net\) \{\s*return 301 https://openipc\.ru\$request_uri;`, tls,
			"the cut-off networks are not sent to the mirror, or lose their path and query on the way")
		// A 308 for anything but GET and HEAD, ahead of the 301: against a 301
		// a POST may come back as a GET, and its body is lost
		// (OpenIPC/majestic#448).
		mustMatch(t, `if \(\$openipc_blocked_body\) \{\s*return 308 https://openipc\.ru\$request_uri;\s*\}\s*if \(\$openipc_blocked_net\)`, tls,
			"a cut-off network's POST is not given a 308 ahead of the 301, so its body does not follow")
		mustMatch(t, `map "\$openipc_blocked_net:\$request_method" \$openipc_blocked_body \{`, conf,
			"the method map behind the 308 is gone")
		tools := block(plain, "location ~ ^/(ipctool|ipctool-mips32|ipctool-arm64)$ {")
		mustMatch(t, `if \(\$openipc_blocked_net\) \{\s*return 302 http://openipc\.ru\$request_uri;`, tools,
			"a cut-off network fetching ipctool is not sent to the mirror's plain HTTP, where it gets through")
		// A 307, not a 302: the report is a POST and its body has to follow.
		report := block(plain, "location = /api/v1/reports {")
		mustMatch(t, `if \(\$openipc_blocked_net\) \{\s*return 307 http://openipc\.ru\$request_uri;`, report,
			"a cut-off network's report is not sent to the mirror's plain HTTP, and freezes at its first kilobytes")
		if strings.Count(plain, "openipc_blocked_net") != 2 {
			t.Error("port 80 redirects more than ipctool and its report")
		}
		mustNotContain(t, directives(vhost(t, "org.openipc.dev")), "openipc_blocked_net",
			"dev would send its testers to the production mirror")
	})

	// The redirect makes openipc.ru the only way in from Russia, so whatever
	// the origin accepts a reader sending, the mirror has to accept too: a
	// report up to the origin's own limit, not the catch-all's 1m.
	t.Run("openipc.ru takes a report as large as the origin does", func(t *testing.T) {
		mirror := directives(read(t, "deploy/nginx/mirrors/ru.openipc.snippet"))
		up := find(mirror, regexp.MustCompile(`(?s)(location ~ \^/api/v1/\(\?:reports\$\|club/\) \{.*?\n\})`), 1)
		if up == "" {
			t.Fatal("the mirror has no location for /api/v1/reports and /api/v1/club/; the catch-all's 1m refuses a report with a photo in it")
		}
		origin := block(v, "location = /api/v1/reports {")
		for _, d := range []string{"client_max_body_size", "client_body_timeout", "proxy_request_buffering", "proxy_read_timeout", "proxy_send_timeout"} {
			re := regexp.MustCompile(`(?m)^\s*` + d + `\s+(\S+);`)
			if want, got := find(origin, re, 1), find(up, re, 1); want == "" || got != want {
				t.Errorf("%s is %q on the origin's report upload and %q on the mirror's", d, want, got)
			}
		}
		mustMatch(t, `X-Forwarded-For\s+\$proxy_add_x_forwarded_for;`, up, "the reader's address is not forwarded")
		mustMatch(t, `proxy_ssl_verify\s+on;`, up, "the origin's certificate is not verified")
	})

	// A camera on a cut-off network enrols and sends its training samples
	// through the mirror too: whatever the origin's samples location takes, the
	// mirror's has to, not the API catch-all's 1m (OpenIPC/majestic#448).
	t.Run("openipc.ru takes a sample as large as the origin does", func(t *testing.T) {
		mirror := directives(read(t, "deploy/nginx/mirrors/ru.openipc.snippet"))
		up := find(mirror, regexp.MustCompile(`(?s)(location \^~ /api/v1/samples \{.*?\n\})`), 1)
		if up == "" {
			t.Fatal("the mirror has no location for /api/v1/samples; the API catch-all's 1m refuses a large sample")
		}
		origin := block(v, "location ^~ /api/v1/samples {")
		re := regexp.MustCompile(`(?m)^\s*client_max_body_size\s+(\S+);`)
		if want, got := find(origin, re, 1), find(up, re, 1); want == "" || got != want {
			t.Errorf("client_max_body_size is %q on the origin's samples and %q on the mirror's", want, got)
		}
		mustMatch(t, `proxy_pass\s+https://openipc\.org;`, up, "the samples are not proxied to the origin")
		mustMatch(t, `X-Forwarded-For\s+\$proxy_add_x_forwarded_for;`, up, "the camera's address is not forwarded, so every camera behind the mirror shares one limit")
		mustMatch(t, `proxy_ssl_verify\s+on;`, up, "the origin's certificate is not verified")
	})

	// The origin's port 80 sends a cut-off network's ipctool download to the
	// mirror's port 80, and the report page on openipc.ru names it to uget and
	// ipctool: there, it has to be served, not redirected to HTTPS.
	t.Run("openipc.ru's port 80 carries ipctool and the report", func(t *testing.T) {
		mirror := directives(read(t, "deploy/nginx/mirrors/ru.openipc.snippet"))
		tools := find(mirror, regexp.MustCompile(`(?s)(location ~ \^/\(\?:ipctool\|ipctool-mips32\|ipctool-arm64\)\$ \{.*?\n\})`), 1)
		up := find(mirror, regexp.MustCompile(`(?s)(location ~ \^/api/v1/\(\?:reports\|boards/identify\)\$ \{.*?\n\})`), 1)
		if tools == "" || up == "" {
			t.Fatal("the mirror's port 80 has no location for ipctool or for the report")
		}
		origin := block(v, "location = /api/v1/reports {")
		for _, d := range []string{"client_max_body_size", "client_body_timeout", "proxy_request_buffering", "proxy_read_timeout", "proxy_send_timeout"} {
			re := regexp.MustCompile(`(?m)^\s*` + d + `\s+(\S+);`)
			if want, got := find(origin, re, 1), find(up, re, 1); want == "" || got != want {
				t.Errorf("%s is %q on the origin's report upload and %q on the mirror's port 80", d, want, got)
			}
		}
		mustMatch(t, `proxy_ssl_session_reuse\s+off;`, up, "a cached failed verify of the origin answers every later report 502 until a reload")
		// Over HTTPS the origin's /ipctool is a redirect to GitHub.
		mustMatch(t, `proxy_pass\s+http://openipc\.org;`, tools, "ipctool is not proxied from the origin's port 80, the only place it is served")
		mustMatch(t, `proxy_pass\s+https://openipc\.org;`, up, "the report is not proxied to the origin")
		mustMatch(t, `proxy_ssl_verify\s+on;`, up, "the origin's certificate is not verified")
	})
}
