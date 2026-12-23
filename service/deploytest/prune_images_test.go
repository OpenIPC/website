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
	pruned := false
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, "rmi ") {
			removed = append(removed, strings.TrimPrefix(l, "rmi "))
		}
		if l == "image prune -f" {
			pruned = true
		}
	}
	sort.Strings(removed)
	if strings.Join(removed, " ") != "repo/x:aaa repo/x:ccc repo/x:stuck" {
		t.Errorf("removed %v; want every tag but bbb and ddd, and never <none>", removed)
	}
	if !pruned {
		t.Error("the layers no tag holds were not pruned")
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
