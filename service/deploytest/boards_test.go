package deploytest

import (
	"regexp"
	"strings"
	"testing"
)

// The board catalogue (firmware#659): its two API addresses reach the web role
// of their own environment, the search is rate limited, and its files are
// served from the environment's own directory, which deploy creates, the web
// container mounts (the import writes there) and the backup keeps.
func TestBoardCatalogueServing(t *testing.T) {
	envs := map[string]struct{ port, dir string }{
		"org.openipc":     {"3002", "/srv/www/shared/boards"},
		"org.openipc.dev": {"3012", "/srv/www/shared/dev-boards"},
	}
	for name, e := range envs {
		c := vhost(t, name)
		tree := blockRe(c, regexp.MustCompile(`location = /api/v1/boards \{`))
		mustContain(t, tree, "proxy_pass http://127.0.0.1:"+e.port+";", name+": the board tree does not reach its web role")
		for _, re := range []string{`location = /api/v1/boards \{`, `location \^~ /api/v1/boards/models/ \{`, `location = /api/v1/boards/search \{`} {
			b := blockRe(c, regexp.MustCompile(re))
			mustContain(t, b, "proxy_pass http://127.0.0.1:"+e.port+";", name+": "+re+" does not reach its web role")
			// megabytes of JSON; nginx compresses only text/html by default
			mustContain(t, b, "gzip_types application/json;", name+": "+re+" is sent uncompressed")
			mustContain(t, b, "gzip_proxied any;", name+": "+re+" is proxied and so never compressed")
		}
		search := blockRe(c, regexp.MustCompile(`location = /api/v1/boards/search \{`))
		mustContain(t, search, "proxy_pass http://127.0.0.1:"+e.port+";", name+": the board search does not reach its web role")
		mustContain(t, search, "limit_req zone=boards_search", name+": the board search has no rate limit")
		files := blockRe(c, regexp.MustCompile(`location \^~ /board-files/ \{`))
		mustContain(t, files, "alias "+e.dir+"/;", name+": the board files come from another environment's directory")
		// A gallery asks for dozens of thumbnails at once. In a zone of their
		// own: counted in per_subnet they crowded out the page's fonts (a 429
		// on dev), and inheriting its 20 would shed thumbnails.
		mustContain(t, files, "limit_conn board_files 400;", name+": the board files do not have their own concurrency zone, or it is too small for a product line's thumbnails")
		mustNotContain(t, files, "per_subnet", name+": the board files count against the zone every other request needs")
		mustContain(t, files, "Strict-Transport-Security", name+": add_header in /board-files/ drops the inherited HSTS")
		mustContain(t, files, "image/webp webp;", name+": a WebP photo in /board-files/ is served as a download")
		mustContain(t, files, "text/plain uboot", name+": a U-Boot console would download instead of opening")
		// A missing file's 404 must not be kept for a month by a browser or a
		// mirror: add_header without `always` leaves error answers alone.
		mustContain(t, files, `add_header Cache-Control "public, max-age=2592000";`, name+": the month of cache is not on successful answers only")
	}
	// Each board's own page and their sitemap (internal/boards/page.go) reach
	// the web role of their environment; a board's older ?model= address is
	// sent to its page from the seam; the shell has no address of its own; and
	// the web container reads the shell out of its environment's bundle.
	for name, e := range envs {
		c := vhost(t, name)
		for _, re := range []string{`location ~ "\^/\(\?:\(\?:ru\|zh\)/\)\?cameras/boards/\[a-z0-9\]\[a-z0-9-\]\{0,127\}\$" \{`, `location = /sitemap-boards.xml \{`} {
			b := blockRe(c, regexp.MustCompile(re))
			mustContain(t, b, "proxy_pass http://127.0.0.1:"+e.port+";", name+": "+re+" does not reach its web role")
			mustContain(t, b, "gzip_proxied any;", name+": "+re+" is proxied and so never compressed")
			mustContain(t, b, "Strict-Transport-Security", name+": "+re+" drops the inherited HSTS")
		}
		seam := blockRe(c, regexp.MustCompile(`location / \{\n\s+(?:#|limit_conn)`))
		mustContain(t, seam, "if ($openipc_board_model_target) { return 301 $openipc_board_model_target; }", name+": an older ?model= address is not sent to the board's page")
		shell := blockRe(c, regexp.MustCompile(`location ~ "\^/\(\?:\(\?:ru\|zh\)/\)\?_shell/\(\?:board\|camera\)\(\?:/\|\$\)" \{`))
		mustContain(t, shell, "try_files /.no-such-file @fallback;", name+": the board shell is served at its own address, tokens and all")
	}
	for _, m := range []string{"- /srv/www/static/prod:/srv/static:ro", "- /srv/www/static/dev:/srv/static:ro"} {
		mustContain(t, read(t, "deploy/docker-compose.yml"), m, "the web container does not mount "+m)
	}
	robots := read(t, "frontend/apps/site/public/robots.txt")
	mustContain(t, robots, "Sitemap: https://openipc.org/sitemap-boards.xml", "robots.txt does not name the boards' sitemap")

	rate := read(t, "deploy/nginx/conf.d/openipc-boards-rate.conf")
	mustContain(t, rate, "zone=boards_search", "the boards_search zone is not declared")
	mustContain(t, rate, "zone=board_files", "the board_files zone is not declared")

	compose := read(t, "deploy/docker-compose.yml")
	for _, m := range []string{"- /srv/www/shared/boards:/srv/boards", "- /srv/www/shared/dev-boards:/srv/boards"} {
		mustContain(t, compose, m, "the web container does not mount "+m)
	}
	deploy := read(t, "deploy/deploy.sh")
	mustContain(t, deploy, `ensure_uid_1000_root "$boards_root"`, "deploy.sh does not create the boards directory owned by uid 1000")
	for _, d := range []string{"/srv/www/shared/boards ", "/srv/www/shared/dev-boards "} {
		mustContain(t, deploy, d, "deploy.sh's target_for does not name "+d)
	}
	mustContain(t, read(t, "deploy/install-go-service.sh"), "wall dev-wall boards dev-boards", "the installer does not create the boards directories")
	backup := read(t, "deploy/backup-db.sh")
	mustContain(t, backup, "BOARDS_ROOT=/srv/www/shared/boards", "the backup leaves out the board files, which nothing can rebuild")
	// A file corrected in place keeps its length; only its contents say it changed.
	mustContain(t, backup, "xargs -0r sha256sum", "the backup decides the board files changed by names and sizes alone")
	// Each file's bytes once, under its sum: a whole tar per change put every
	// unchanged photo up again and kept each copy for good. Never staged in
	// ${WORK} either, the host's small /tmp tmpfs.
	mustContain(t, backup, `key="boards/sha256/${sum:0:2}/${sum}"`, "the board files are not stored by their contents")
	mustContain(t, backup, `boards/sets/boards-${STAMP}-${BOARDS_ID}.sha256`, "a board set is not kept as its list of sums")
	mustNotContain(t, backup, "boards_tar", "the board files go up as a whole tar again")
	// A blob must hold the bytes its name says: what goes up is a copy, hashed
	// again, not the file a writer could still be changing.
	mustContain(t, backup, `s3 cp --only-show-errors "$BOARDS_COPY"`, "a board file goes up without being hashed as it is sent")
	// An empty mark must not swallow the list: NR == FNR holds for the second
	// file when the first is empty, and then nothing would ever go up.
	mustNotContain(t, backup, "NR == FNR", "the first night's empty mark hides every board file")
	for _, l := range strings.Split(backup, "\n") {
		if strings.Contains(l, "boards/") && (strings.Contains(l, " s3 rm") || strings.Contains(l, "--delete")) {
			t.Errorf("the backup deletes board files: %s", strings.TrimSpace(l))
		}
	}
	restore := read(t, "deploy/RESTORE.md")
	if !strings.Contains(restore, "Restore the board catalogue's files") {
		t.Error("RESTORE.md does not say how to bring the board files back")
	}
	mustContain(t, restore, "sha256sum -c --quiet /root/boards.sha256", "the board restore does not check the files it brought back")
	// read -r sum p would strip a name's trailing space; the list is by column.
	mustContain(t, restore, "p=${line:66}", "the board restore splits names on whitespace")
	mustContain(t, restore, "tarpack.py unpack", "RESTORE.md does not say how to rebuild a donor snapshot or an old set")
}
