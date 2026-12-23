package deploytest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Each deploy pulled an image and nothing removed one: by 2026-12-23 the host
// held 89 of them, and its disk was 0.2 GB above the 10 GB the camera samples
// need free. deploy/prune-images.sh removes every tag of a repository but the
// ones it is told to keep; this drives it against a docker that only records.
func TestPruneImagesKeepsWhatItIsGivenAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "docker.log")
	// A docker with five tags, one untagged layer, and one tag it refuses to
	// remove (in use by a stopped container, say).
	fake := `#!/bin/sh
echo "$*" >> "` + log + `"
case "$1" in
  images) printf 'aaa\nbbb\nccc\nddd\n<none>\nstuck\n' ;;
  rmi) [ "$2" = "repo/x:stuck" ] && exit 1 ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	out, ok := run(t, map[string]string{"PATH": dir + ":" + os.Getenv("PATH")}, "",
		"bash", abs(t, "deploy/prune-images.sh"), "repo/x", "bbb", "ddd", "")
	if !ok {
		t.Fatalf("a tag it could not remove failed the prune:\n%s", out)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var removed []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, "rmi ") {
			removed = append(removed, strings.TrimPrefix(l, "rmi "))
		}
		// The daemon is shared: a daemon-wide prune would take other
		// services' untagged images too.
		if strings.HasPrefix(l, "image prune") || strings.HasPrefix(l, "system prune") {
			t.Errorf("pruned beyond the repository: %q", l)
		}
	}
	sort.Strings(removed)
	if strings.Join(removed, " ") != "repo/x:aaa repo/x:ccc repo/x:stuck" {
		t.Errorf("removed %v; want every tag but bbb and ddd, and never <none>", removed)
	}
	mustContain(t, out, "could not remove repo/x:stuck", "a tag it could not remove was not said")
	mustContain(t, out, "removed 2 old repo/x image(s)", "the count is wrong")
}

// What the deploys keep: every image either environment runs or would roll
// back to, since they share one Docker daemon, and the service's image only.
func TestTheDeploysPruneAfterTheyServe(t *testing.T) {
	fnBody := func(text, name string) string {
		return find(text, regexp.MustCompile(`(?ms)^`+name+`\(\) \{(.*?)^\}`), 1)
	}
	// One deploy of a repository at a time, from before it pulls to after it
	// prunes: prod and dev share the daemon, and a prune must not take an
	// image the other has pulled and not yet recorded.
	for _, s := range [][3]string{{"deploy.sh", "do_deploy", "website-go"}, {"static.sh", "do_install", "website-static"}} {
		body := fnBody(directives(read(t, "deploy/"+s[0])), s[1])
		lock := strings.Index(body, "images_lock "+s[2])
		pull := strings.Index(body, "docker pull")
		if pull < 0 {
			pull = strings.Index(body, "resolve_image")
		}
		prune := strings.Index(body, "prune")
		if lock < 0 || pull < lock || prune < lock {
			t.Errorf("%s takes no %s lock before it pulls and prunes", s[0], s[2])
		}
	}
	deploy := directives(read(t, "deploy/deploy.sh"))
	keep := fnBody(deploy, "prune_images")
	for _, k := range []string{"env_get GO_PROD_TAG", "env_get GO_DEV_TAG", ".previous-prod", ".previous-dev", `"$GO_IMAGE"`} {
		mustContain(t, keep, k, "prune_images does not keep "+k)
	}
	body := fnBody(deploy, "do_deploy")
	served := strings.Index(body, `ok "${env_name} is serving`)
	pruned := strings.Index(body, "prune_images")
	failed := strings.Index(body, "health check failed")
	if served < 0 || pruned < served || pruned > failed {
		t.Error("deploy.sh prunes outside the healthy branch, before the release is serving")
	}

	static := directives(read(t, "deploy/static.sh"))
	install := fnBody(static, "do_install")
	verified := strings.Index(install, "do_verify")
	call := strings.Index(install, `prune-images.sh" "$REGISTRY_IMAGE" "$sha"`)
	if verified < 0 || call < verified {
		t.Error("static.sh prunes images before the bundle it installed is verified")
	}
}
